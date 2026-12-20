package tools

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// stateDirs builds a fresh state layout the way config resolves it:
// development/ for the debug keystore, tools/<os>/ for the managed
// tools and the one canonical android.jar.
func stateDirs(t *testing.T) (devDir, toolsDir string) {
	t.Helper()
	home := t.TempDir()
	return filepath.Join(home, "development"), filepath.Join(home, "tools", runtime.GOOS)
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func countAndroidJars(t *testing.T, root string) int {
	t.Helper()
	count := 0
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "android.jar" {
			count++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return count
}

// A clean state gets exactly one base android.jar, extracted from
// the binary into the managed tools directory. Nothing is
// downloaded and no second copy appears under development/.
func TestResolveSDKJarCleanStateOneCopy(t *testing.T) {
	devDir, toolsDir := stateDirs(t)
	cfg := Config{DevDir: devDir, SDKPath: canonicalAndroidJarPath(toolsDir), ToolsDir: toolsDir}

	got, err := resolveSDKJar(cfg, toolsDir, func() error { return ensureCanonicalAndroidJar(toolsDir) })
	if err != nil {
		t.Fatalf("resolveSDKJar: %v", err)
	}
	if got != canonicalAndroidJarPath(toolsDir) {
		t.Errorf("SDKJar = %q, want canonical %q", got, canonicalAndroidJarPath(toolsDir))
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, androidJar) {
		t.Error("canonical android.jar differs from the embedded jar")
	}
	if n := countAndroidJars(t, filepath.Dir(filepath.Dir(toolsDir))); n != 1 {
		t.Errorf("android.jar copies in state = %d, want exactly 1", n)
	}
	if _, err := os.Stat(filepath.Join(devDir, "sdk")); !os.IsNotExist(err) {
		t.Errorf("development/sdk was created: %v", err)
	}
}

// The duplicate older setups downloaded into development/sdk/ is
// removed once proven byte-identical to the embedded jar. The
// debug keystore beside it is never touched.
func TestMigrateLegacyIdenticalDuplicateRemoved(t *testing.T) {
	devDir, toolsDir := stateDirs(t)
	legacy := filepath.Join(devDir, "sdk", "android.jar")
	writeFile(t, legacy, androidJar)
	keystore := filepath.Join(devDir, "secret", "debug.keystore")
	writeFile(t, keystore, []byte("debug-key"))
	// A newer platform jar cached for a library is a different
	// artifact and must survive migration untouched.
	newer := filepath.Join(filepath.Dir(filepath.Dir(toolsDir)), "cache", "sdk", "android-37.1", "android.jar")
	writeFile(t, newer, []byte("newer-platform"))

	cfg := Config{DevDir: devDir, SDKPath: canonicalAndroidJarPath(toolsDir), ToolsDir: toolsDir}
	got, err := resolveSDKJar(cfg, toolsDir, func() error { return ensureCanonicalAndroidJar(toolsDir) })
	if err != nil {
		t.Fatalf("resolveSDKJar: %v", err)
	}
	if got != canonicalAndroidJarPath(toolsDir) {
		t.Errorf("SDKJar = %q, want canonical %q", got, canonicalAndroidJarPath(toolsDir))
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("identical legacy duplicate still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(devDir, "sdk")); !os.IsNotExist(err) {
		t.Errorf("empty legacy sdk directory still exists: %v", err)
	}
	if data, err := os.ReadFile(keystore); err != nil || string(data) != "debug-key" {
		t.Errorf("debug keystore touched: %q, %v", data, err)
	}
	if data, err := os.ReadFile(newer); err != nil || string(data) != "newer-platform" {
		t.Errorf("cached newer platform jar touched: %q, %v", data, err)
	}
}

// A legacy copy that differs from the embedded jar is the user's:
// it is kept exactly as it is, and builds use the managed copy
// until the user points TAMK_SDK_PATH at it.
func TestMigrateLegacyDivergentCopyKept(t *testing.T) {
	devDir, toolsDir := stateDirs(t)
	legacy := filepath.Join(devDir, "sdk", "android.jar")
	own := append([]byte("user-edited"), androidJar...)
	writeFile(t, legacy, own)

	cfg := Config{DevDir: devDir, SDKPath: canonicalAndroidJarPath(toolsDir), ToolsDir: toolsDir}
	if outcome := migrateLegacyAndroidJar(cfg, toolsDir); outcome != legacyKeptDivergent {
		t.Fatalf("migration outcome = %v, want divergent kept", outcome)
	}
	got, err := resolveSDKJar(cfg, toolsDir, func() error { return ensureCanonicalAndroidJar(toolsDir) })
	if err != nil {
		t.Fatalf("resolveSDKJar: %v", err)
	}
	if got != canonicalAndroidJarPath(toolsDir) {
		t.Errorf("SDKJar = %q, want canonical %q", got, canonicalAndroidJarPath(toolsDir))
	}
	data, err := os.ReadFile(legacy)
	if err != nil || !bytes.Equal(data, own) {
		t.Errorf("divergent legacy copy changed: %v", err)
	}
}

// Same size, different bytes: the hash proof, not the size, is
// what allows removal.
func TestMigrateLegacySameSizeDifferentBytesKept(t *testing.T) {
	devDir, toolsDir := stateDirs(t)
	legacy := filepath.Join(devDir, "sdk", "android.jar")
	altered := bytes.Clone(androidJar)
	altered[0] ^= 0xff
	writeFile(t, legacy, altered)

	cfg := Config{DevDir: devDir, SDKPath: canonicalAndroidJarPath(toolsDir), ToolsDir: toolsDir}
	if outcome := migrateLegacyAndroidJar(cfg, toolsDir); outcome != legacyKeptDivergent {
		t.Fatalf("migration outcome = %v, want divergent kept", outcome)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Errorf("same-size divergent copy removed: %v", err)
	}
}

// A jar the user pointed at with TAMK_SDK_PATH wins, is never
// written to, and does not cause a managed copy to be extracted
// beside it. The identical legacy duplicate still goes away.
func TestResolveSDKJarExplicitOverrideRespected(t *testing.T) {
	devDir, toolsDir := stateDirs(t)
	own := filepath.Join(t.TempDir(), "my-sdk", "android.jar")
	writeFile(t, own, []byte("my-platform"))
	legacy := filepath.Join(devDir, "sdk", "android.jar")
	writeFile(t, legacy, androidJar)

	cfg := Config{DevDir: devDir, SDKPath: own, SDKPathExplicit: true, ToolsDir: toolsDir}
	got, err := resolveSDKJar(cfg, toolsDir, func() error { return ensureCanonicalAndroidJar(toolsDir) })
	if err != nil {
		t.Fatalf("resolveSDKJar: %v", err)
	}
	if got != own {
		t.Errorf("SDKJar = %q, want the user's %q", got, own)
	}
	if data, err := os.ReadFile(own); err != nil || string(data) != "my-platform" {
		t.Errorf("user jar touched: %q, %v", data, err)
	}
	if _, err := os.Stat(canonicalAndroidJarPath(toolsDir)); !os.IsNotExist(err) {
		t.Errorf("managed copy extracted beside the user's jar: %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("identical legacy duplicate still exists: %v", err)
	}
}

// Pointing TAMK_SDK_PATH at the legacy location itself, or
// TAMK_DEV_DIR at the directory holding it, makes that copy the
// user's explicit choice: even a byte-identical file stays.
func TestMigrateLegacyExplicitPathsUntouched(t *testing.T) {
	devDir, toolsDir := stateDirs(t)
	legacy := filepath.Join(devDir, "sdk", "android.jar")
	writeFile(t, legacy, androidJar)

	pinned := Config{DevDir: devDir, SDKPath: legacy, SDKPathExplicit: true, ToolsDir: toolsDir}
	if outcome := migrateLegacyAndroidJar(pinned, toolsDir); outcome != legacyKeptUntouched {
		t.Errorf("TAMK_SDK_PATH at legacy: outcome = %v, want untouched", outcome)
	}

	explicitDev := Config{DevDir: devDir, DevDirExplicit: true, SDKPath: legacy, ToolsDir: toolsDir}
	if outcome := migrateLegacyAndroidJar(explicitDev, toolsDir); outcome != legacyKeptUntouched {
		t.Errorf("TAMK_DEV_DIR explicit: outcome = %v, want untouched", outcome)
	}
	got, err := resolveSDKJar(explicitDev, toolsDir, func() error { return ensureCanonicalAndroidJar(toolsDir) })
	if err != nil {
		t.Fatalf("resolveSDKJar: %v", err)
	}
	if got != legacy {
		t.Errorf("SDKJar = %q, want the jar under the explicit dev dir %q", got, legacy)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Errorf("explicit legacy copy removed: %v", err)
	}
}

// A pinned path that does not exist falls back to the built-in
// jar; tamk never creates the file (or its directory) for the user.
func TestResolveSDKJarMissingExplicitFallsBack(t *testing.T) {
	devDir, toolsDir := stateDirs(t)
	own := filepath.Join(t.TempDir(), "missing", "android.jar")

	cfg := Config{DevDir: devDir, SDKPath: own, SDKPathExplicit: true, ToolsDir: toolsDir}
	got, err := resolveSDKJar(cfg, toolsDir, func() error { return ensureCanonicalAndroidJar(toolsDir) })
	if err != nil {
		t.Fatalf("resolveSDKJar: %v", err)
	}
	if got != canonicalAndroidJarPath(toolsDir) {
		t.Errorf("SDKJar = %q, want canonical %q", got, canonicalAndroidJarPath(toolsDir))
	}
	if _, err := os.Stat(filepath.Dir(own)); !os.IsNotExist(err) {
		t.Errorf("directory for the missing pinned jar was created: %v", err)
	}
}

// A truncated managed copy is repaired from the embed instead of
// failing every build until the tools directory is deleted.
func TestEnsureCanonicalRepairsTruncatedJar(t *testing.T) {
	_, toolsDir := stateDirs(t)
	if err := ensureCanonicalAndroidJar(toolsDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canonicalAndroidJarPath(toolsDir), []byte("truncated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureCanonicalAndroidJar(toolsDir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(canonicalAndroidJarPath(toolsDir))
	if err != nil || !bytes.Equal(data, androidJar) {
		t.Errorf("truncated managed jar not repaired: %v", err)
	}
}
