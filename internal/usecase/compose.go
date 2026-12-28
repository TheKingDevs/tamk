package usecase

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/download"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

// Jetpack Compose support.
//
// Version set (pinned roots; transitive dependencies are resolved by
// maven_resolver.go with highest-version-wins):
//
//   - Compose BOM 2026.12.00 pins ui/foundation/animation/runtime to
//     1.13.1 and material3 to 1.5.0. The roots below name the BOM
//     versions explicitly because tamk resolves coordinates, not BOM
//     imports.
//   - activity-compose 1.13.0 (latest stable) provides ComponentActivity
//     and setContent; lifecycle 2.11.1 (latest stable) provides the
//     runtime/viewmodel integration Compose expects.
//   - These libraries declare minCompileSdk 37 with
//     minCompileMinorSdk 1 (compile level 37.1) and minSdk 24 in
//     their AAR metadata, so Compose projects compile against a
//     downloaded 37.1 android.jar (cached under TAMK_HOME/cache/sdk)
//     and the template starts at minSdk 24 / targetSdk 36.
//   - The Compose compiler plugin ships inside the Kotlin distribution
//     (lib/compose-compiler-plugin.jar, version-matched to kotlinc by
//     construction), so no separate plugin artifact is downloaded and
//     the plugin can never drift from the compiler. It is loaded with
//     -Xplugin; its plugin id is
//     androidx.compose.compiler.plugins.kotlin.
//   - kotlin-stdlib comes from the compiler distribution (2.5.0),
//     never from Maven, so the DEX carries exactly one stdlib.
//
// composeCompileSDK is the compile level the pinned Compose graph
// declares in its AAR metadata (37.1, not 37.0).
var composeCompileSDK = compileSDK{Major: 37, Minor: 1}

const (
	composeBOMVersion       = "2026.12.00"
	composeVersion          = "1.13.1"
	material3Version        = "1.5.0"
	activityComposeVersion  = "1.13.0"
	lifecycleVersion        = "2.11.1"
	coreKtxVersion          = "1.20.0"
	composeMinSDK           = config.DefaultMinSDK
	composeTargetSDK        = config.DefaultTargetSDK
	composeCompilerPluginID = "androidx.compose.compiler.plugins.kotlin"
)

func composeRoots() []mavenCoordinate {
	return []mavenCoordinate{
		{Group: "androidx.activity", Artifact: "activity-compose", Version: activityComposeVersion},
		{Group: "androidx.compose.material3", Artifact: "material3", Version: material3Version},
		{Group: "androidx.compose.foundation", Artifact: "foundation", Version: composeVersion},
		{Group: "androidx.compose.foundation", Artifact: "foundation-layout", Version: composeVersion},
		{Group: "androidx.compose.ui", Artifact: "ui", Version: composeVersion},
		{Group: "androidx.compose.ui", Artifact: "ui-graphics", Version: composeVersion},
		{Group: "androidx.compose.ui", Artifact: "ui-text", Version: composeVersion},
		{Group: "androidx.compose.ui", Artifact: "ui-tooling-preview", Version: composeVersion},
		{Group: "androidx.compose.runtime", Artifact: "runtime", Version: composeVersion},
		{Group: "androidx.compose.animation", Artifact: "animation", Version: composeVersion},
		{Group: "androidx.lifecycle", Artifact: "lifecycle-runtime-ktx", Version: lifecycleVersion},
		{Group: "androidx.lifecycle", Artifact: "lifecycle-viewmodel-compose", Version: lifecycleVersion},
		{Group: "androidx.core", Artifact: "core-ktx", Version: coreKtxVersion},
	}
}

// ComposeRootCoordinates returns the pinned Compose roots recorded
// in new projects so Gradle export and the lockfile name the same set
// the build resolves.
func ComposeRootCoordinates() []string {
	roots := composeRoots()
	out := make([]string, 0, len(roots))
	for _, root := range roots {
		out = append(out, root.String())
	}
	return out
}

// skipMavenCoordinate drops artifacts the toolchain already provides.
func skipMavenCoordinate(coord mavenCoordinate) bool {
	if coord.Group != "org.jetbrains.kotlin" {
		return false
	}
	switch coord.Artifact {
	case "kotlin-stdlib", "kotlin-stdlib-common", "kotlin-stdlib-jdk7", "kotlin-stdlib-jdk8":
		return true
	}
	return false
}

func cacheDir(cfg *config.Config) string {
	return filepath.Join(cfg.TAMKHome, "cache")
}

// artifactCachePath is where a resolved artifact file lives on disk.
func artifactCachePath(cfg *config.Config, artifact resolvedArtifact) string {
	return filepath.Join(cacheDir(cfg), "maven",
		filepath.FromSlash(strings.ReplaceAll(artifact.Coordinate.Group, ".", "/")),
		artifact.Coordinate.Artifact, artifact.Coordinate.Version, artifact.File)
}

// aarExtractDir is where an AAR artifact is unpacked.
func aarExtractDir(cfg *config.Config, artifact resolvedArtifact) string {
	return filepath.Join(cacheDir(cfg), "aar",
		filepath.FromSlash(strings.ReplaceAll(artifact.Coordinate.Group, ".", "/")),
		artifact.Coordinate.Artifact, artifact.Coordinate.Version)
}

func rootsHash(roots []mavenCoordinate) string {
	hasher := sha256.New()
	for _, root := range roots {
		hasher.Write([]byte(root.String()))
		hasher.Write([]byte{0})
	}
	return hex.EncodeToString(hasher.Sum(nil))[:16]
}

// ensureArtifacts resolves roots (or reuses the cached resolution) and
// downloads every missing artifact. The cached graph is only trusted
// when every artifact file is present; otherwise resolution runs again
// so a deleted cache self-heals. First Compose build therefore needs
// network; later builds are fully offline.
func ensureArtifacts(ctx context.Context, cfg *config.Config, roots []mavenCoordinate) ([]resolvedArtifact, error) {
	graphPath := filepath.Join(cacheDir(cfg), "graph-"+rootsHash(roots)+".json")
	if data, err := os.ReadFile(graphPath); err == nil {
		var artifacts []resolvedArtifact
		if json.Unmarshal(data, &artifacts) == nil && len(artifacts) > 0 {
			complete := true
			for _, artifact := range artifacts {
				path := artifactCachePath(cfg, artifact)
				if err := validateCoordinate(artifact.Coordinate); err != nil || !fileExists(path) {
					complete = false
					break
				}
				if artifact.SHA256 != "" && !verifySHA256(path, artifact.SHA256) {
					// Corrupted or tampered cache entry: re-resolve
					// and re-download instead of building with it.
					_ = os.Remove(path)
					complete = false
					break
				}
			}
			if complete {
				return artifacts, nil
			}
		}
	}

	resolver := newMavenResolver()
	resolver.skip = skipMavenCoordinate
	var artifacts []resolvedArtifact
	err := progress.Run(os.Stderr, "Preparing libraries", func() error {
		var resolveErr error
		artifacts, resolveErr = resolver.resolve(ctx, roots)
		return resolveErr
	})
	if err != nil {
		return nil, err
	}
	if err := downloadArtifacts(ctx, cfg, artifacts); err != nil {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(graphPath), 0o755); err == nil {
		if data, err := json.MarshalIndent(artifacts, "", "  "); err == nil {
			tmp := graphPath + ".tmp"
			if os.WriteFile(tmp, data, 0o644) == nil {
				_ = os.Rename(tmp, graphPath)
			}
		}
	}
	return artifacts, nil
}

// downloadArtifacts fetches missing artifacts in parallel (bounded),
// each through the hardened download path (HTTPS, status checked, size
// limited, atomic rename), then verifies each is a readable zip.
func downloadArtifacts(ctx context.Context, cfg *config.Config, artifacts []resolvedArtifact) error {
	// Only missing artifacts are fetched; the spinner counts those
	// really downloaded (n/total), never an invented percentage.
	missing := 0
	for _, artifact := range artifacts {
		if !fileExists(artifactCachePath(cfg, artifact)) {
			missing++
		}
	}
	if missing == 0 {
		return nil
	}
	spinner := progress.Start(os.Stderr, "Downloading libraries")
	spinner.SetDetail(fmt.Sprintf("0/%d", missing))
	type job struct{ artifact resolvedArtifact }
	jobs := make(chan job)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	downloaded := 0

	workers := currentBuildLimits().download
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				dest := artifactCachePath(cfg, j.artifact)
				if fileExists(dest) {
					continue
				}
				if err := download.ToFile(ctx, j.artifact.URL, dest, 128<<20); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("download %s: %w", j.artifact.Coordinate, err)
					}
					mu.Unlock()
					continue
				}
				if j.artifact.SHA256 != "" && !verifySHA256(dest, j.artifact.SHA256) {
					_ = os.Remove(dest)
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("downloaded %s failed SHA-256 verification", j.artifact.Coordinate)
					}
					mu.Unlock()
					continue
				}
				if reader, err := zip.OpenReader(dest); err != nil {
					_ = os.Remove(dest)
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("downloaded %s is not a valid archive: %w", j.artifact.Coordinate, err)
					}
					mu.Unlock()
				} else {
					reader.Close()
					mu.Lock()
					downloaded++
					spinner.SetDetail(fmt.Sprintf("%d/%d", downloaded, missing))
					mu.Unlock()
				}
			}
		}()
	}
	for _, artifact := range artifacts {
		jobs <- job{artifact: artifact}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		spinner.Fail()
		return firstErr
	}
	spinner.DoneMsg(fmt.Sprintf("Downloaded libraries (%d)", missing))
	return nil
}

// ensurePlatformJar returns an android.jar for the requested compile
// SDK, downloading and caching the official platform archive on first
// use. Only android.jar is extracted from the archive. The cache
// directory carries the full level (android-37.1), so a minor bump
// never reuses the previous minor's jar.
func ensurePlatformJar(ctx context.Context, cfg *config.Config, sdk compileSDK) (string, error) {
	var archive platformArchive
	effective := sdk
	if needsIndexResolution(sdk) {
		resolved, err := resolvePlatformArchive(ctx, sdk)
		if err != nil {
			return "", err
		}
		archive = resolved
	} else {
		zipName, eff, ok := staticPlatformArchive(sdk)
		if !ok {
			return "", fmt.Errorf("no downloadable platform for API %s", sdk)
		}
		archive = platformArchive{ZipName: zipName}
		effective = eff
	}
	dest := filepath.Join(cacheDir(cfg), "sdk", "android-"+effective.String(), "android.jar")
	if fileExists(dest) {
		return dest, nil
	}
	zipPath := filepath.Join(cacheDir(cfg), "sdk", archive.ZipName)
	url := "https://dl.google.com/android/repository/" + archive.ZipName
	err := progress.RunBytes(os.Stderr, fmt.Sprintf("Downloading Android platform %s", effective), func(report func(written, total int64)) error {
		return download.ToFileWithProgress(ctx, url, zipPath, 512<<20, report)
	})
	if err != nil {
		return "", fmt.Errorf("download Android platform %s: %w", effective, err)
	}
	defer os.Remove(zipPath)
	if err := verifyPlatformArchiveSHA1(zipPath, archive.SHA1); err != nil {
		return "", err
	}

	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("open platform archive: %w", err)
	}
	defer reader.Close()
	for _, f := range reader.File {
		if filepath.Base(f.Name) != "android.jar" || strings.Contains(f.Name, "..") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			rc.Close()
			return "", err
		}
		tmp, err := os.CreateTemp(filepath.Dir(dest), ".android-jar-*")
		if err != nil {
			rc.Close()
			return "", err
		}
		_, copyErr := io.Copy(tmp, io.LimitReader(rc, 512<<20))
		rc.Close()
		closeErr := tmp.Close()
		if copyErr != nil {
			os.Remove(tmp.Name())
			return "", copyErr
		}
		if closeErr != nil {
			os.Remove(tmp.Name())
			return "", closeErr
		}
		if err := os.Rename(tmp.Name(), dest); err != nil {
			os.Remove(tmp.Name())
			return "", err
		}
		return dest, nil
	}
	return "", fmt.Errorf("android.jar not found in platform archive %s", archive.ZipName)
}

// composeCompilerPluginJar locates compose-compiler-plugin.jar inside
// the Kotlin distribution that provides kotlinc. The plugin version is
// matched to the compiler by construction.
func composeCompilerPluginJar(kotlincPath string) string {
	// The Termux kotlin package links $PREFIX/bin/kotlinc into
	// $PREFIX/opt/kotlin/bin; without resolving the link, the
	// distribution lib/ next to the real binary is never found and
	// every Compose build fails on the missing plugin.
	if resolved, err := filepath.EvalSymlinks(kotlincPath); err == nil {
		kotlincPath = resolved
	}
	binDir := filepath.Dir(kotlincPath)
	candidates := []string{
		filepath.Join(filepath.Dir(binDir), "lib", "compose-compiler-plugin.jar"),
		filepath.Join(binDir, "..", "share", "kotlin", "lib", "compose-compiler-plugin.jar"),
		filepath.Join(binDir, "..", "lib", "kotlin", "lib", "compose-compiler-plugin.jar"),
	}
	for _, candidate := range candidates {
		if fileExists(candidate) {
			return filepath.Clean(candidate)
		}
	}
	return ""
}

// verifySHA256 checks a file against the checksum published in the
// artifact's module metadata.
func verifySHA256(path, want string) bool {
	f, err := os.Open(path) // #nosec G304 -- path is inside the tamk cache, built from validated coordinates
	if err != nil {
		return false
	}
	defer f.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return false
	}
	return hex.EncodeToString(hasher.Sum(nil)) == strings.ToLower(want)
}
