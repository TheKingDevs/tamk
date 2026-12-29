//go:build !windows

package tools

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/download"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

// Pinned build-tool versions downloaded by `tamk setup` (see
// versions.go for the policy). All artifacts come from the official
// distribution points: Google's Android repository and the
// Kotlin/bundletool releases.
const (
	buildToolsVersion = PinnedBuildToolsVersion
	kotlinVersion     = PinnedKotlinVersion
	bundletoolVersion = PinnedBundletoolVersion
)

// Download URLs are vars so tests can point them at a loopback
// fixture server instead of the network.
var (
	kotlinDownloadSHA256     = KotlinCompilerSHA256
	bundletoolDownloadSHA256 = BundletoolSHA256
	buildToolsDownloadSHA256 string // empty means the platform pin
	kotlinDownloadURL        = "https://github.com/JetBrains/kotlin/releases/download/v" + kotlinVersion +
		"/kotlin-compiler-" + kotlinVersion + ".zip"
	bundletoolDownloadURL = "https://github.com/google/bundletool/releases/download/" + bundletoolVersion +
		"/bundletool-all-" + bundletoolVersion + ".jar"
	// buildToolsDownloadURL overrides the platform URL when set
	// (tests only).
	buildToolsDownloadURL string
)

// buildToolsArchiveVersion is the version as it appears in the
// official archive file name: trailing .0 components are dropped
// (37.0.0 ships as build-tools_r37_linux.zip, 36.1.0 as r36.1,
// 35.0.1 as r35.0.1). Constructing the name from the full pin
// 404s for every .0.0 release.
func buildToolsArchiveVersion() string {
	version := buildToolsVersion
	for strings.HasSuffix(version, ".0") {
		version = strings.TrimSuffix(version, ".0")
	}
	return version
}

// buildToolsPlan decides what the official build-tools archive can
// provide on this platform. The archive's native binaries (aapt2,
// zipalign) are desktop Linux x86_64 / macOS builds: they cannot run
// on Termux (arm64 + bionic) or on non-amd64 Linux, so there only
// the multi-platform jars (lib/apksigner.jar, lib/d8.jar, which also
// provides r8) are extracted and the native tools must come from the
// platform package manager. Extracting a binary that cannot execute
// would be worse than missing: it would look installed and fail
// mid-build.
func buildToolsPlan(goos, goarch string, termux bool) (url string, jarsOnly bool, err error) {
	if buildToolsDownloadURL != "" {
		return buildToolsDownloadURL, termux || (goos == "linux" && goarch != "amd64"), nil
	}
	switch goos {
	case "linux", "android":
		url = "https://dl.google.com/android/repository/build-tools_r" + buildToolsArchiveVersion() + "_linux.zip"
		return url, termux || goarch != "amd64", nil
	case "darwin":
		return "https://dl.google.com/android/repository/build-tools_r" + buildToolsArchiveVersion() + "_macosx.zip", false, nil
	default:
		return "", false, fmt.Errorf("automatic tool download is not available on %s: install the Android build tools and the Kotlin compiler and put them on the PATH", goos)
	}
}

// buildToolsFiles is the subset of the build-tools archive tamk needs;
// extracting everything would also install LLVM/renderscript (~150 MB).
var buildToolsFiles = map[string]bool{
	toolAAPT2:            true,
	toolZipalign:         true,
	toolApkSigner:        true,
	toolD8:               true,
	"dexdump":            true,
	"lib/apksigner.jar":  true,
	"lib/d8.jar":         true,
	"lib64/libc++.so":    true,
	"lib64/libc++.so.1":  true,
	"NOTICE.txt":         true,
	"source.properties":  true,
	"runtime.properties": true,
}

// buildToolsJarFiles is the jars-only subset extracted where the
// archive's native binaries cannot run (Termux, non-amd64 Linux).
var buildToolsJarFiles = map[string]bool{
	"lib/apksigner.jar":  true,
	"lib/d8.jar":         true,
	"NOTICE.txt":         true,
	"source.properties":  true,
	"runtime.properties": true,
}

// allDownloadableTools is every tool Setup tries to provide.
var allDownloadableTools = []string{toolAAPT2, toolZipalign, toolKotlinc, toolApkSigner, toolD8, toolR8, toolBundletool}

// DownloadMissingTools downloads the named tools that tamk can fetch
// on this platform into the managed tools directory, with measured
// byte progress. Native tools on Termux (aapt2, zipalign) and the
// JDK are not downloadable here and are left for pkg; the caller
// re-checks with CheckMissing and guides the user for the rest.
func (m *systemToolManager) DownloadMissingTools(ctx context.Context, names []string) error {
	return m.downloadMissingTools(ctx, names)
}

// downloadMissingTools fetches every requested build tool that
// neither the PATH, the Termux prefix nor the tools directory
// provides yet. It keeps going after a failure so one broken
// download does not hide the others, and reports all of them. A nil
// names list means every downloadable tool (the `tamk setup`
// path): setup also provisions the pinned copy of a tool whose
// resolved copy is older than the supported minimum, does not run
// at all, or is a managed copy reporting a version other than the
// pin, while a tool at or above the minimum is left alone — no
// download without need, and the build preflight (explicit names)
// never probes or downloads over a present tool.
func (m *systemToolManager) downloadMissingTools(ctx context.Context, names []string) error {
	provisioning := names == nil
	if provisioning {
		names = allDownloadableTools
	}
	want := make(map[string]bool)
	for _, name := range DownloadableNames(CheckMissing(ctx, m, names)) {
		want[name] = true
	}
	if provisioning {
		for _, name := range m.toolsNeedingProvision(ctx, names) {
			want[name] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	// Whatever downloads now must win over resolutions and
	// version probes cached earlier in this process.
	defer m.cache.Clear()
	defer m.clearProbeCache()

	var failures []string

	// apksigner/d8/r8 come from the build-tools archive (jars on
	// Termux, full subset on desktop); aapt2/zipalign only where
	// the archive's native binaries actually run.
	_, jarsOnly, planErr := buildToolsPlan(runtime.GOOS, runtime.GOARCH, config.IsTermuxEnv())
	needsBuildTools := want[toolApkSigner] || want[toolD8] || want[toolR8] ||
		(!jarsOnly && (want[toolAAPT2] || want[toolZipalign]))
	if needsBuildTools {
		if planErr != nil {
			failures = append(failures, planErr.Error())
		} else if err := m.downloadBuildTools(ctx, jarsOnly); err != nil {
			failures = append(failures, err.Error())
		}
	}
	if want[toolKotlinc] {
		if err := m.downloadKotlinCompiler(ctx); err != nil {
			failures = append(failures, err.Error())
		}
	}
	if want[toolBundletool] {
		if err := m.downloadBundletool(ctx); err != nil {
			failures = append(failures, err.Error())
		}
	}

	if len(failures) > 0 {
		// The raw failure (URL, DNS, socket detail) is
		// verbose-only; the error the user acts on is plain.
		logger.Debug("Build tool download failures: " + strings.Join(failures, "; "))
		return fmt.Errorf("could not download every build tool; check your connection and run 'tamk setup' again")
	}
	return nil
}

// toolsNeedingProvision probes the resolved copy of each named
// downloadable tool and returns the ones setup must (re)provision
// with the pinned copy: older than the supported minimum, not
// running at all (version unknown — a present-but-broken copy is
// exactly what re-running setup must heal, not leave in place),
// or a managed copy reporting a version other than the pin. A
// zipalign whose unknown version is benign (see versions.go) still
// triggers a download when it cannot align 16 KB native libraries:
// the capability is probed directly, never guessed. Probing
// happens only here, on the explicit setup path: resolution and
// builds never pay for it.
func (m *systemToolManager) toolsNeedingProvision(ctx context.Context, names []string) []string {
	downloadable := make(map[string]bool)
	for _, name := range downloadableNames(catalogToolsOf(names), runtime.GOOS, runtime.GOARCH, config.IsTermuxEnv()) {
		downloadable[name] = true
	}
	probes := m.probeAllTools(ctx, names)
	var needing []string
	for i, name := range names {
		if !downloadable[name] {
			continue
		}
		version, managed, resolved := probes[i].version, probes[i].managed, probes[i].resolved
		if !resolved {
			continue // missing: CheckMissing already wants it
		}
		reason := ""
		switch {
		case name == toolZipalign && !m.zipalignSupports16K(ctx):
			reason = "cannot align or verify 16 KB native libraries"
		case version == unknownVersion && name != toolZipalign:
			reason = "does not run"
		case BelowMinimum(name, version):
			reason = version + " is below the supported minimum"
		case managed && pinMismatch(name, version):
			reason = version + " is not the pinned version"
		}
		if reason != "" {
			logger.Debug(fmt.Sprintf("%s %s; setup will download the pinned copy", name, reason))
			needing = append(needing, name)
		}
	}
	return needing
}

func catalogToolsOf(names []string) []MissingTool {
	missing := make([]MissingTool, 0, len(names))
	for _, name := range names {
		tool, _ := CatalogTool(name)
		missing = append(missing, MissingTool{BuildTool: tool})
	}
	return missing
}

// probeResolvedTool probes the version of the copy of name that
// resolution would run, plus where the copy came from and whether
// it resolved at all. Jar-form references
// ("<java> -jar <jar>", "<java> -cp <jar> <class>") are split on
// their separators so paths with spaces survive, and the probe
// runs with the environment a build would give the tool.
func (m *systemToolManager) probeResolvedTool(ctx context.Context, name string) (version string, managed, resolved bool) {
	tool, err := m.resolveNamedTool(ctx, name)
	if err != nil {
		return unknownVersion, false, false
	}
	managed = m.isManagedReference(tool)
	if name == toolZipalign {
		return ZipalignVersion(tool), managed, true
	}
	argv := toolReferenceArgv(tool)
	switch name {
	case toolAAPT2, toolApkSigner, toolBundletool:
		argv = append(argv, "version")
	case toolKotlinc:
		argv = append(argv, "-version")
	default: // d8, r8
		argv = append(argv, "--version")
	}
	return probeVersion(ctx, argv, m.toolsDir), managed, true
}

// toolProbe is one probeResolvedTool result.
type toolProbe struct {
	version  string
	managed  bool
	resolved bool
}

// probeAllTools probes every named tool two at a time: each probe
// can be a JVM start, setup must not pay for them in series on a
// phone, and five at once thrash CPU and memory until healthy
// tools time out and report unknown. Results align with names,
// and each result is cached on the manager so setup's second
// probe round (validation after provisioning) only re-probes
// what a download or repair actually changed.
func (m *systemToolManager) probeAllTools(ctx context.Context, names []string) []toolProbe {
	probes := make([]toolProbe, len(names))
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			probes[i] = m.probeToolCached(ctx, name)
		}(i, name)
	}
	wg.Wait()
	return probes
}

// probeToolCached is probeResolvedTool with the manager's probe
// cache; clearProbeCache drops it whenever tools change under the
// manager (a download, a repair).
func (m *systemToolManager) probeToolCached(ctx context.Context, name string) toolProbe {
	m.probeMu.Lock()
	if probe, ok := m.probeCache[name]; ok {
		m.probeMu.Unlock()
		return probe
	}
	m.probeMu.Unlock()
	version, managed, resolved := m.probeResolvedTool(ctx, name)
	probe := toolProbe{version, managed, resolved}
	m.probeMu.Lock()
	if m.probeCache == nil {
		m.probeCache = make(map[string]toolProbe)
	}
	m.probeCache[name] = probe
	m.probeMu.Unlock()
	return probe
}

func (m *systemToolManager) clearProbeCache() {
	m.probeMu.Lock()
	m.probeCache = nil
	m.probeMu.Unlock()
}

func toolReferenceArgv(tool string) []string {
	if java, rest, ok := strings.Cut(tool, " -cp "); ok {
		if i := strings.LastIndex(rest, " "); i >= 0 {
			return []string{java, "-cp", rest[:i], rest[i+1:]}
		}
	}
	if java, jar, ok := strings.Cut(tool, " -jar "); ok {
		return []string{java, "-jar", jar}
	}
	return []string{tool}
}

func (m *systemToolManager) downloadBuildTools(ctx context.Context, jarsOnly bool) error {
	url, _, err := buildToolsPlan(runtime.GOOS, runtime.GOARCH, config.IsTermuxEnv())
	if err != nil {
		return err
	}
	label := "Downloading build tools"
	logger.Debug("Downloading Android build-tools " + buildToolsVersion)
	files := buildToolsFiles
	if jarsOnly {
		files = buildToolsJarFiles
	}
	return progress.RunBytes(os.Stderr, label, func(report func(written, total int64)) error {
		expected := buildToolsDownloadSHA256
		if expected == "" && buildToolsDownloadURL == "" {
			expected = buildToolsSHA256(runtime.GOOS)
		}
		zipPath, err := m.fetchToTempVerified(ctx, url, expected, report)
		if err != nil {
			return fmt.Errorf("download build tools: %w", err)
		}
		defer func() { _ = os.Remove(zipPath) }()

		dest := filepath.Join(m.toolsDir, "build-tools")
		// The archive wraps everything in one android-<api>/ directory.
		return extractZip(zipPath, dest, true, func(rel string) bool {
			return files[rel]
		})
	})
}

func (m *systemToolManager) downloadKotlinCompiler(ctx context.Context) error {
	return progress.RunBytes(os.Stderr, "Downloading the code compiler", func(report func(written, total int64)) error {
		zipPath, err := m.fetchToTempVerified(ctx, kotlinDownloadURL, kotlinDownloadSHA256, report)
		if err != nil {
			return fmt.Errorf("download the code compiler: %w", err)
		}
		defer func() { _ = os.Remove(zipPath) }()

		// The archive root is kotlinc/, which becomes toolsDir/kotlinc.
		return extractZip(zipPath, m.toolsDir, false, func(rel string) bool {
			return strings.HasPrefix(rel, "kotlinc/")
		})
	})
}

func (m *systemToolManager) downloadBundletool(ctx context.Context) error {
	dest := filepath.Join(m.toolsDir, "bundletool.jar")
	return progress.RunBytes(os.Stderr, "Downloading app bundle support", func(report func(written, total int64)) error {
		if err := download.ToFileVerifiedWithProgress(ctx, bundletoolDownloadURL, dest, 256<<20, bundletoolDownloadSHA256, report); err != nil {
			return fmt.Errorf("download app bundle support: %w", err)
		}
		return nil
	})
}

// fetchToTemp downloads url into a temp file inside the tools directory.
func (m *systemToolManager) fetchToTempVerified(ctx context.Context, url, expectedSHA256 string, report func(written, total int64)) (string, error) {
	if err := os.MkdirAll(m.toolsDir, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(m.toolsDir, ".tamk-tool-*.zip")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		return "", err
	}
	_ = os.Remove(tmpPath) // download.ToFile renames over the destination

	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := download.ToFileVerifiedWithProgress(ctx, url, tmpPath, 512<<20, expectedSHA256, report); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

// extractZip extracts the allowed entries of zipPath under destDir,
// atomically: extraction happens in a sibling temp directory that is
// renamed into place, so an interrupted setup never leaves half a tool
// that later looks installed. When stripFirst is set, the archive's single
// top-level directory is removed from every path.
func extractZip(zipPath, destDir string, stripFirst bool, allow func(rel string) bool) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open downloaded archive: %w", err)
	}
	defer reader.Close()

	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp(parent, ".tamk-extract-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	var total int64
	for _, f := range reader.File {
		rel := f.Name
		if stripFirst {
			if i := strings.Index(rel, "/"); i >= 0 {
				rel = rel[i+1:]
			} else {
				continue
			}
		}
		if rel == "" || !allow(rel) {
			continue
		}
		// Zip-slip guard: entries must stay inside the target directory,
		// and symlinks/special files are never materialized.
		target := filepath.Join(tmpDir, filepath.FromSlash(rel))
		if target != tmpDir && !strings.HasPrefix(target, tmpDir+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry %q escapes target directory", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) // #nosec G304 -- target containment inside tmpDir is checked immediately above
		if err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			out.Close()
			return err
		}
		written, err := io.Copy(out, io.LimitReader(rc, 1<<30))
		rc.Close()
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		total += written
		if total > 2<<30 {
			return fmt.Errorf("extracted archive exceeds size limit")
		}
	}

	// Scripts are repaired for this device before they land in
	// place (Termux only; see script_repair.go), so a freshly
	// downloaded launcher execs from the first build, not only
	// after a later setup repair pass.
	if _, err := repairManagedScripts(tmpDir); err != nil {
		return err
	}

	// Merge the extracted tree into destDir (destDir may already hold
	// other tools, e.g. toolsDir itself for kotlinc/).
	return mergeTree(tmpDir, destDir)
}

// mergeTree moves every entry of src into dst, replacing existing files.
func mergeTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o750)
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		// Same filesystem (sibling temp dir), so rename always works.
		_ = os.Remove(target)
		return os.Rename(path, target) // #nosec G122 -- merging the extracted tree from a sibling temp dir this process created
	})
}
