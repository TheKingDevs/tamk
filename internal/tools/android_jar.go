package tools

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// The base android.jar has exactly one managed home:
// ToolsDir/android.jar, extracted from the copy embedded in the
// binary. It is never downloaded. Setup used to fetch the platform
// archive and keep a second, byte-identical copy under
// development/sdk/; builds preferred that copy and only fell back
// to the managed one, so every installation carried the same
// 21 MB twice and paid a large download for what the binary
// already contained.
//
// Resolution order is now:
//  1. the file the user pointed at (TAMK_SDK_PATH, or a jar placed
//     under an explicit TAMK_DEV_DIR), when it exists — tamk never
//     creates, overwrites or removes it;
//  2. the managed copy, extracted from the embed on first use.
//
// A newer platform jar a library requires (for example the
// compileSdk a Compose BOM declares) is a different artifact,
// cached separately under cache/sdk/ by the build layer, and is
// not part of this deduplication.

// canonicalAndroidJarPath is the managed copy's home.
func canonicalAndroidJarPath(toolsDir string) string {
	return filepath.Join(toolsDir, "android.jar")
}

// legacyAndroidJarPath is where setup used to download the second
// copy. It is only a migration source now, and only when tamk
// chose the directory itself: under an explicit TAMK_DEV_DIR the
// directory is the user's and nothing in it is touched.
func legacyAndroidJarPath(cfg Config, toolsDir string) string {
	if cfg.DevDir == "" || cfg.DevDirExplicit {
		return ""
	}
	legacy := filepath.Join(cfg.DevDir, "sdk", "android.jar")
	if samePath(legacy, canonicalAndroidJarPath(toolsDir)) {
		return ""
	}
	if cfg.SDKPathExplicit && samePath(legacy, cfg.SDKPath) {
		return ""
	}
	return legacy
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// writeCanonicalAndroidJar extracts the embedded jar to its
// managed home atomically, so a build never reads a half-written
// platform jar and an interrupted extraction leaves the previous
// copy intact.
func writeCanonicalAndroidJar(toolsDir string) error {
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		return fmt.Errorf("create tools dir: %w", err)
	}
	tmp, err := os.CreateTemp(toolsDir, ".android-jar-*")
	if err != nil {
		return fmt.Errorf("extract android.jar: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(androidJar); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("extract android.jar: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("extract android.jar: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("extract android.jar: %w", err)
	}
	if err := os.Rename(tmpName, canonicalAndroidJarPath(toolsDir)); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("extract android.jar: %w", err)
	}
	return nil
}

// ensureCanonicalAndroidJar makes the managed copy current: it
// re-extracts when the version marker is stale (a newer binary
// may embed a newer jar) or when the file is missing or truncated,
// and is a no-op otherwise. It never downloads, so lazy callers
// (SDKJar during a build) work fully offline.
func ensureCanonicalAndroidJar(toolsDir string) error {
	jarPath := canonicalAndroidJarPath(toolsDir)
	if readVersion(toolsDir) == config.DisplayVersion() {
		if info, err := os.Stat(jarPath); err == nil && info.Size() == int64(len(androidJar)) {
			return nil
		}
	}
	if err := writeCanonicalAndroidJar(toolsDir); err != nil {
		return err
	}
	if err := writeVersion(toolsDir, config.DisplayVersion()); err != nil {
		return fmt.Errorf("write version: %w", err)
	}
	return nil
}

// userSDKJarExists reports whether the user pointed SDKPath at a
// file of their own that is there. When it is, setup must not
// extract the managed copy beside it: the user's jar is the one
// source, and a second copy would be exactly the duplication this
// layout removed.
func userSDKJarExists(cfg Config, toolsDir string) bool {
	if cfg.SDKPath == "" || samePath(cfg.SDKPath, canonicalAndroidJarPath(toolsDir)) {
		return false
	}
	info, err := os.Stat(cfg.SDKPath)
	return err == nil && !info.IsDir()
}

// resolveSDKJar is the single SDKJar implementation both tool
// managers share. ensure provisions the managed copy the way the
// platform manager does it (the system manager only extracts the
// jar; the embedded manager runs its full setup first).
func resolveSDKJar(cfg Config, toolsDir string, ensure func() error) (string, error) {
	migrateLegacyAndroidJar(cfg, toolsDir)

	canonical := canonicalAndroidJarPath(toolsDir)
	if cfg.SDKPath != "" && !samePath(cfg.SDKPath, canonical) {
		if info, err := os.Stat(cfg.SDKPath); err == nil && !info.IsDir() {
			logger.Debug(fmt.Sprintf("Using the Android platform file you pointed to: %s", cfg.SDKPath))
			return cfg.SDKPath, nil
		}
		// A pinned file that is not there must not silently
		// become a different platform jar; say so, then use the
		// built-in one so the build still works. A jar merely
		// absent under an explicit TAMK_DEV_DIR is the normal
		// case, not a mistake, so it stays verbose-only.
		if cfg.SDKPathExplicit {
			logger.Warn("The Android platform file you pointed to was not found, so the built-in one will be used instead.")
			logger.Debug(fmt.Sprintf("TAMK_SDK_PATH does not exist: %s", cfg.SDKPath))
		} else {
			logger.Debug(fmt.Sprintf("No Android platform file at %s; using the managed copy", cfg.SDKPath))
		}
	}

	if err := ensure(); err != nil {
		return "", err
	}
	if _, err := os.Stat(canonical); err != nil {
		return "", fmt.Errorf("android.jar not found after setup")
	}
	return canonical, nil
}

// legacyMigration is what one migration pass found, so tests can
// prove each outcome instead of inferring it from the filesystem.
type legacyMigration int

const (
	legacyAbsent legacyMigration = iota
	legacyRemovedDuplicate
	legacyKeptDivergent
	legacyKeptUntouched
)

// warnedDivergent remembers the divergent legacy copies already
// reported in this process: setup and the build that follows it
// both resolve the jar, and the warning is said once.
var (
	warnedDivergentMu sync.Mutex
	warnedDivergent   = make(map[string]bool)
)

// migrateLegacyAndroidJar removes the duplicate setup used to
// download, but only after proving it is byte-for-byte the jar
// embedded in this binary. A copy that differs is the user's —
// they replaced or edited it — so it is kept, named, and no
// longer used; pointing TAMK_SDK_PATH at it makes it the platform
// jar again explicitly. Migration never fails the caller: the
// managed copy works either way, and a cleanup problem is
// reported, not fatal.
func migrateLegacyAndroidJar(cfg Config, toolsDir string) legacyMigration {
	legacy := legacyAndroidJarPath(cfg, toolsDir)
	if legacy == "" {
		return legacyKeptUntouched
	}
	info, err := os.Lstat(legacy)
	if err != nil {
		return legacyAbsent
	}
	if !info.Mode().IsRegular() {
		// A symlink or directory at that path is something the
		// user arranged; leave it exactly as it is.
		logger.Debug(fmt.Sprintf("Leaving %s alone: it is not a regular file", legacy))
		return legacyKeptUntouched
	}

	identical, err := fileMatchesEmbeddedAndroidJar(legacy, info.Size())
	if err != nil {
		logger.Warn("An old duplicate of the Android platform could not be checked, so it was left in place.")
		logger.Debug(fmt.Sprintf("Could not check legacy android.jar at %s: %v", legacy, err))
		return legacyKeptUntouched
	}
	if !identical {
		warnedDivergentMu.Lock()
		already := warnedDivergent[legacy]
		warnedDivergent[legacy] = true
		warnedDivergentMu.Unlock()
		if !already {
			logger.Warn(fmt.Sprintf(
				"An old copy of the Android platform at %s differs from the built-in one, so it was kept but is no longer used. Set TAMK_SDK_PATH=%s to use it, or delete it to free the space.",
				config.DisplayPath(legacy), config.DisplayPath(legacy)))
		}
		return legacyKeptDivergent
	}

	if err := os.Remove(legacy); err != nil && !os.IsNotExist(err) {
		// IsNotExist is a concurrent tamk process winning the
		// same migration; the duplicate is gone either way.
		logger.Warn("An old duplicate of the Android platform could not be removed.")
		logger.Debug(fmt.Sprintf("Could not remove legacy android.jar at %s: %v", legacy, err))
		return legacyKeptUntouched
	}
	// The sdk/ directory only ever held this jar; remove it when
	// empty, keep it (and anything else in it) otherwise. The
	// sibling secret/ directory with the debug keystore is not
	// touched.
	_ = os.Remove(filepath.Dir(legacy))
	logger.Info(fmt.Sprintf("Removed a duplicate copy of the Android platform (%s freed)", humanBytes(info.Size())))
	logger.Debug(fmt.Sprintf("Removed legacy android.jar at %s; the managed copy is %s",
		legacy, canonicalAndroidJarPath(toolsDir)))
	return legacyRemovedDuplicate
}

var embeddedAndroidJarHash = sync.OnceValue(func() [sha256.Size]byte {
	return sha256.Sum256(androidJar)
})

// fileMatchesEmbeddedAndroidJar proves byte identity by size and
// SHA-256, streaming the file instead of loading it.
func fileMatchesEmbeddedAndroidJar(path string, size int64) (bool, error) {
	if size != int64(len(androidJar)) {
		return false, nil
	}
	f, err := os.Open(path) // #nosec G304 -- the legacy path tamk itself derived under its state root
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum == embeddedAndroidJarHash(), nil
}

func humanBytes(n int64) string {
	const mib = 1 << 20
	if n >= mib {
		return fmt.Sprintf("%.1f MiB", float64(n)/mib)
	}
	if n >= 1<<10 {
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
