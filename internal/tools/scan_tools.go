package tools

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/pkg/download"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

// Optional deep-scan tools (jadx and apktool), provisioned only by
// the explicit `tamk setup --scan-tools`: together they download
// about 90 MB, which a user who only builds apps should never pay.
// Both artifacts are the official cross-platform releases and both
// run as jars through the resolved JDK — jadx through its CLI main
// class (the bundle jar's manifest main is the GUI), apktool with
// -jar — so no shell wrapper is generated and the same managed
// layout works on Termux, Linux, macOS and Windows. The one native
// piece is the aapt2 apktool bundles inside its jar for resource
// decoding; where that binary cannot run (Termux/arm64), apktool
// still decodes the manifest and smali and the scan reports what it
// actually got, never more.
const (
	JadxDownloadURL    = "https://github.com/skylot/jadx/releases/download/v" + PinnedJadxVersion + "/jadx-" + PinnedJadxVersion + ".zip"
	ApktoolDownloadURL = "https://github.com/iBotPeaches/Apktool/releases/download/v" + PinnedApktoolVersion + "/apktool_" + PinnedApktoolVersion + ".jar"
)

// Download endpoints and digests are vars so tests can point them
// at a loopback fixture instead of the network; production always
// carries the official URL and the pin from pins.go.
var (
	jadxDownloadURL       = JadxDownloadURL
	apktoolDownloadURL    = ApktoolDownloadURL
	jadxDownloadSHA256    = JadxSHA256
	apktoolDownloadSHA256 = ApktoolSHA256
)

// ScanToolNames is the optional deep-scan tool set, in report order.
var ScanToolNames = []string{ToolJadx, ToolApktool}

// ScanToolResolution is one resolved deep-scan tool: the file it
// lives in, where that copy came from, and the exact argv a scan
// runs (the JDK plus jar for managed/env jars, the executable
// itself for PATH copies). Resolving never downloads.
type ScanToolResolution struct {
	Name    string
	Path    string
	Origin  string // explicit, environment, managed, path
	Version string // pinned version for the managed copy, else ""
	Argv    []string
}

// scanToolSpec describes one pinned scan-tool artifact and the
// managed layout it installs into.
type scanToolSpec struct {
	name        string
	version     string
	url         func() string
	sha256      func() string
	sizeLimit   int64
	dirName     string
	jarRel      string // jar path inside the managed tool directory
	archiveFile string // downloaded artifact file name in staging
}

func scanToolSpecs() []scanToolSpec {
	return []scanToolSpec{
		{
			name: ToolJadx, version: PinnedJadxVersion,
			url:         func() string { return jadxDownloadURL },
			sha256:      func() string { return jadxDownloadSHA256 },
			sizeLimit:   256 << 20,
			dirName:     ToolJadx + "-" + PinnedJadxVersion,
			jarRel:      filepath.Join("lib", "jadx-"+PinnedJadxVersion+"-all.jar"),
			archiveFile: "jadx-" + PinnedJadxVersion + ".zip",
		},
		{
			name: ToolApktool, version: PinnedApktoolVersion,
			url:         func() string { return apktoolDownloadURL },
			sha256:      func() string { return apktoolDownloadSHA256 },
			sizeLimit:   64 << 20,
			dirName:     ToolApktool + "-" + PinnedApktoolVersion,
			jarRel:      "apktool_" + PinnedApktoolVersion + ".jar",
			archiveFile: "apktool_" + PinnedApktoolVersion + ".jar",
		},
	}
}

func scanToolSpecFor(name string) (scanToolSpec, bool) {
	for _, spec := range scanToolSpecs() {
		if spec.name == name {
			return spec, true
		}
	}
	return scanToolSpec{}, false
}

// ScanToolsDir is where the managed scan tools live, beside the
// build tools under the one TAMKHome root.
func ScanToolsDir(toolsDir string) string {
	return filepath.Join(toolsDir, "scan")
}

func (spec scanToolSpec) managedDir(toolsDir string) string {
	return filepath.Join(ScanToolsDir(toolsDir), spec.dirName)
}

func (spec scanToolSpec) managedJar(toolsDir string) string {
	return filepath.Join(spec.managedDir(toolsDir), spec.jarRel)
}

// ResolveScanTool finds one deep-scan tool in the documented
// precedence: an explicit path (ScanOptions), then the TAMK_JADX /
// TAMK_APKTOOL environment override, then the managed pinned copy
// `tamk setup --scan-tools` provisioned, then PATH. An explicit or
// environment path that does not exist resolves to nothing instead
// of silently falling back to another copy: the caller named that
// copy on purpose.
func ResolveScanTool(toolsDir, name, explicit string) (ScanToolResolution, bool) {
	spec, ok := scanToolSpecFor(name)
	if !ok {
		return ScanToolResolution{}, false
	}
	if explicit != "" {
		return scanToolResolution(toolsDir, spec, explicit, "explicit")
	}
	envName := "TAMK_" + strings.ToUpper(name)
	if env := os.Getenv(envName); env != "" {
		return scanToolResolution(toolsDir, spec, env, "environment")
	}
	if jar := spec.managedJar(toolsDir); scanFileExists(jar) {
		resolution, ok := scanToolResolution(toolsDir, spec, jar, "managed")
		if ok {
			resolution.Version = spec.version
		}
		return resolution, ok
	}
	for _, candidate := range []string{name, name + ".bat", name + ".exe", name + ".jar"} {
		if found, err := exec.LookPath(candidate); err == nil {
			return scanToolResolution(toolsDir, spec, found, "path")
		}
	}
	return ScanToolResolution{}, false
}

func scanToolResolution(toolsDir string, spec scanToolSpec, toolPath, origin string) (ScanToolResolution, bool) {
	info, err := os.Stat(toolPath)
	if err != nil || info.IsDir() {
		return ScanToolResolution{}, false
	}
	return ScanToolResolution{
		Name:   spec.name,
		Path:   toolPath,
		Origin: origin,
		Argv:   scanToolArgv(toolsDir, spec.name, toolPath),
	}, true
}

// scanToolArgv builds the invocation for one copy: jars run through
// the resolved JDK (jadx by its CLI main class, because the bundle
// jar's manifest main is the GUI), executables run directly.
func scanToolArgv(toolsDir, name, toolPath string) []string {
	if !strings.HasSuffix(strings.ToLower(toolPath), ".jar") {
		return []string{toolPath}
	}
	java, err := ResolveJava(toolsDir)
	if err != nil {
		java = "java"
	}
	if name == ToolJadx {
		return []string{java, "-cp", toolPath, "jadx.cli.JadxCLI"}
	}
	return []string{java, "-jar", toolPath}
}

func scanFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// scanToolMarker records what setup installed, so a later run can
// prove the managed copy is still the pinned artifact byte for
// byte before deciding there is nothing to download.
type scanToolMarker struct {
	Name           string            `json:"name"`
	Version        string            `json:"version"`
	ArtifactSHA256 string            `json:"artifactSha256"`
	Files          map[string]string `json:"files"`
}

const scanToolMarkerFile = ".tamk-scan-tool.json"

// managedScanToolHealthy reports whether the managed copy is the
// pinned artifact, intact: marker present, version and artifact
// digest matching the pin, and every recorded file still hashing
// to what setup wrote. Anything else is repaired by re-downloading.
func managedScanToolHealthy(toolsDir string, spec scanToolSpec) bool {
	dir := spec.managedDir(toolsDir)
	data, err := os.ReadFile(filepath.Join(dir, scanToolMarkerFile)) // #nosec G304 -- managed tools directory
	if err != nil {
		return false
	}
	var marker scanToolMarker
	if json.Unmarshal(data, &marker) != nil {
		return false
	}
	if marker.Name != spec.name || marker.Version != spec.version ||
		marker.ArtifactSHA256 != spec.sha256() || len(marker.Files) == 0 {
		return false
	}
	if _, ok := marker.Files[filepath.ToSlash(spec.jarRel)]; !ok {
		return false
	}
	for rel, want := range marker.Files {
		got, err := fileSHA256(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil || got != want {
			return false
		}
	}
	return true
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path) // #nosec G304 -- caller-owned managed path
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// InstallScanTools provisions the pinned jadx and apktool copies
// for `tamk setup --scan-tools`. The JDK is preflighted before any
// download: both tools are jars, and downloading 90 MB only to
// discover there is no Java to run them is the failure this order
// exists to prevent. A healthy pinned copy is left alone (no
// download); a missing, corrupt or outdated one is repaired;
// force re-downloads regardless.
func InstallScanTools(ctx context.Context, toolsDir string, force bool) error {
	java, err := scanToolsJava(toolsDir)
	if err != nil {
		return err
	}
	return installScanTools(ctx, toolsDir, force, java)
}

// scanToolsJava resolves the JDK the scan tools will run on and
// holds it to the same floor as the build tools.
func scanToolsJava(toolsDir string) (string, error) {
	java, err := ResolveJava(toolsDir)
	if err != nil {
		return "", fmt.Errorf("the scan tools run on the JDK: %w", err)
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	version := ProbeVersion(probeCtx, []string{java, "-version"})
	if version == unknownVersion || BelowMinimum(toolJava, version) {
		minimum, _ := MinimumVersion(toolJava)
		return "", fmt.Errorf("the scan tools need a JDK %s or newer (found %s): %s",
			minimum, version, JDKInstallGuidance())
	}
	return java, nil
}

func installScanTools(ctx context.Context, toolsDir string, force bool, java string) error {
	for _, spec := range scanToolSpecs() {
		if !force && managedScanToolHealthy(toolsDir, spec) {
			logger.Success(fmt.Sprintf("%s %s already installed", spec.name, spec.version))
			continue
		}
		if err := installScanTool(ctx, toolsDir, spec, java); err != nil {
			return err
		}
		logger.Success(fmt.Sprintf("%s %s ready", spec.name, spec.version))
	}
	return nil
}

// installScanTool downloads one pinned artifact into staging,
// verifies its digest before anything is extracted or executed,
// prepares and probes the tool there, and only then swaps it into
// the managed directory. An interrupted or tampered download never
// leaves a half-installed tool that later looks present.
func installScanTool(ctx context.Context, toolsDir string, spec scanToolSpec, java string) error {
	parent := ScanToolsDir(toolsDir)
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".tamk-scan-staging-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()

	artifact := filepath.Join(staging, spec.archiveFile)
	label := fmt.Sprintf("Downloading %s %s", spec.name, spec.version)
	logger.Debug(fmt.Sprintf("Downloading %s from %s", spec.name, spec.url()))
	err = progress.RunBytes(os.Stderr, label, func(report func(written, total int64)) error {
		downloadCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		return download.ToFileVerifiedWithProgress(downloadCtx, spec.url(), artifact, spec.sizeLimit, spec.sha256(), report)
	})
	if err != nil {
		return fmt.Errorf("download %s: %w", spec.name, err)
	}

	toolDir := filepath.Join(staging, "tool")
	if err := prepareScanTool(spec, artifact, toolDir); err != nil {
		return err
	}
	if err := writeScanToolMarker(spec, toolDir); err != nil {
		return err
	}
	// Probe the staged copy before it lands: setup only reports
	// ready for a tool that actually runs and reports the pin.
	jar := filepath.Join(toolDir, spec.jarRel)
	argv := scanToolArgvWithJava(spec.name, jar, java)
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	version := ProbeVersion(probeCtx, append(argv, "--version"))
	cancel()
	if version != spec.version {
		return fmt.Errorf("%s %s did not run as expected (reported %s); nothing was installed",
			spec.name, spec.version, version)
	}
	return swapScanToolDir(toolDir, spec.managedDir(toolsDir))
}

func scanToolArgvWithJava(name, jar, java string) []string {
	if name == ToolJadx {
		return []string{java, "-cp", jar, "jadx.cli.JadxCLI"}
	}
	return []string{java, "-jar", jar}
}

// prepareScanTool turns the verified artifact into the managed
// layout: jadx extracts only the CLI jar and its license files
// (the GUI launchers are not installed), apktool's jar is the
// artifact itself.
func prepareScanTool(spec scanToolSpec, artifact, toolDir string) error {
	if err := os.MkdirAll(toolDir, 0o750); err != nil {
		return err
	}
	if spec.name == ToolApktool {
		dest := filepath.Join(toolDir, spec.jarRel)
		if err := copyFile(artifact, dest, 0o644); err != nil {
			return err
		}
		return nil
	}
	allow := map[string]bool{
		"LICENSE":   true,
		"NOTICE":    true,
		"README.md": true,
		"lib/jadx-" + PinnedJadxVersion + "-all.jar": true,
	}
	if err := extractScanArchive(artifact, toolDir, allow); err != nil {
		return err
	}
	if !scanFileExists(filepath.Join(toolDir, spec.jarRel)) {
		return fmt.Errorf("%s archive did not contain %s", spec.name, filepath.ToSlash(spec.jarRel))
	}
	return nil
}

// extractScanArchive extracts the allowlisted entries of a verified
// archive under destDir. Traversal entries and symlinks are refused
// outright, even outside the allowlist: an archive that tries to
// escape is not the pinned artifact, whatever its digest said.
func extractScanArchive(archive, destDir string, allow map[string]bool) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("open downloaded archive: %w", err)
	}
	defer reader.Close()
	var total int64
	for _, entry := range reader.File {
		rel := path.Clean(entry.Name)
		if rel == "." {
			continue
		}
		if path.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") {
			return fmt.Errorf("archive entry %q escapes target directory", entry.Name)
		}
		if entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("archive entry %q is a symlink; refusing the archive", entry.Name)
		}
		if entry.FileInfo().IsDir() || !allow[rel] {
			continue
		}
		target := filepath.Join(destDir, filepath.FromSlash(rel))
		if target != destDir && !strings.HasPrefix(target, destDir+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry %q escapes target directory", entry.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		if entry.UncompressedSize64 > 512<<20 {
			return fmt.Errorf("extracted archive exceeds size limit")
		}
		if err := extractScanEntry(entry, target); err != nil {
			return err
		}
		total += int64(entry.UncompressedSize64) // #nosec G115 -- bounded by the check above
		if total > 512<<20 {
			return fmt.Errorf("extracted archive exceeds size limit")
		}
	}
	return nil
}

func extractScanEntry(entry *zip.File, target string) error {
	rc, err := entry.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644) // #nosec G304 -- containment checked by caller
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, io.LimitReader(rc, 512<<20))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func copyFile(src, dest string, mode os.FileMode) error {
	in, err := os.Open(src) // #nosec G304 -- verified staging artifact
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) // #nosec G304 -- staging destination
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// writeScanToolMarker hashes every installed file into the marker
// the health check stands on.
func writeScanToolMarker(spec scanToolSpec, toolDir string) error {
	files := map[string]string{}
	err := filepath.Walk(toolDir, func(current string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(toolDir, current)
		if err != nil {
			return err
		}
		sum, err := fileSHA256(current)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = sum
		return nil
	})
	if err != nil {
		return err
	}
	marker := scanToolMarker{
		Name:           spec.name,
		Version:        spec.version,
		ArtifactSHA256: spec.sha256(),
		Files:          files,
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(toolDir, scanToolMarkerFile), append(data, '\n'), 0o644)
}

// swapScanToolDir replaces the managed tool directory with the
// staged one, keeping the old copy until the new one is in place
// so a failed swap rolls back instead of losing the tool.
func swapScanToolDir(staged, dest string) error {
	parent := filepath.Dir(dest)
	backup := ""
	if _, err := os.Stat(dest); err == nil {
		tmp, err := os.MkdirTemp(parent, ".tamk-scan-backup-*")
		if err != nil {
			return err
		}
		backup = tmp
		if err := os.Remove(tmp); err != nil {
			return err
		}
		if err := os.Rename(dest, backup); err != nil {
			return err
		}
	}
	if err := os.Rename(staged, dest); err != nil {
		if backup != "" {
			_ = os.Rename(backup, dest)
		}
		return err
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

// ScanToolPin returns the pinned download for one scan tool, for
// doctor/lockfile reporting.
func ScanToolPin(name string) (ToolDownloadPin, bool) {
	spec, ok := scanToolSpecFor(name)
	if !ok {
		return ToolDownloadPin{}, false
	}
	return ToolDownloadPin{Name: spec.name, Version: spec.version, URL: spec.url(), SHA256: spec.sha256()}, true
}
