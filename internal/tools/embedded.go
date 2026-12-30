//go:build windows

package tools

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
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

//go:embed binaries/windows/apksigner.jar
var apksignerJar []byte

//go:embed binaries/windows/d8.jar
var d8Jar []byte

//go:embed binaries/windows/kotlinc.zip
var kotlinZip []byte

// Download URLs for tools not embedded in the binary.
const (
	// The pinned official build-tools archive provides aapt2.exe,
	// zipalign.exe and the apksigner/d8 jars at the same revision
	// every other platform uses. The previous unpinned
	// platform-tools-latest download could never carry a checksum.
	buildToolsDownloadURL   = "https://dl.google.com/android/repository/build-tools_r37_windows.zip"
	bundletoolDownloadURL   = "https://github.com/google/bundletool/releases/download/" + PinnedBundletoolVersion + "/bundletool-all-" + PinnedBundletoolVersion + ".jar"
	bundletoolDownloadFile  = "bundletool.jar"
	embeddedApkSignerSHA256 = "eefdd6aed9db9fb849e4c98a50d8741e19d1b674ba6547220bcb9c3ed152123a"
	embeddedD8SHA256        = "d43c8a94c9b1f1da1a7cc49c32b81e8cee1708b37ee8b530a81a0688222b42c0"
	embeddedKotlinSHA256    = "eed3e0c994d7588d27f74e80c5623a97118006d78ed2c5bb756af97903815a27"
)

// embeddedToolManager extracts and caches embedded tools.
type embeddedToolManager struct {
	cfg        Config
	cache      *cachedTool
	toolsDir   string
	extractDir string
	mu         sync.Once
}

func newEmbeddedManager(cfg Config) *embeddedToolManager {
	return &embeddedToolManager{
		cfg:      cfg,
		cache:    newCachedTool(),
		toolsDir: cfg.ToolsDir,
	}
}

func (m *embeddedToolManager) Setup() error {
	// Even an already-set-up installation may still carry the
	// duplicate platform jar setup used to download; migrating
	// it away is part of setup, not a reason to re-provision.
	migrateLegacyAndroidJar(m.cfg, m.toolsDir)
	m.repairNestedKotlinc()
	if m.IsSetup() && m.zipalignReady() {
		if userSDKJarExists(m.cfg, m.toolsDir) {
			return nil
		}
		// Repair a managed platform jar deleted by hand without
		// re-downloading every other tool.
		return ensureCanonicalAndroidJar(m.toolsDir)
	}

	if err := os.MkdirAll(m.toolsDir, 0o755); err != nil {
		return fmt.Errorf("create tools dir: %w", err)
	}

	// Download the pinned build-tools archive once: aapt2.exe,
	// zipalign.exe and the apksigner/d8 jars, checksum-verified.
	if err := m.downloadBuildTools(); err != nil {
		return fmt.Errorf("download build tools: %w", err)
	}

	// Extract kotlinc.zip, checksum-verified like every download.
	if err := download.VerifySHA256(kotlinZip, embeddedKotlinSHA256); err != nil {
		return fmt.Errorf("embedded code compiler failed its checksum: %w", err)
	}
	if err := m.extractZip(kotlinZip, toolKotlinc); err != nil {
		return fmt.Errorf("extract kotlinc: %w", err)
	}

	// Extract android.jar to its one managed home, unless the
	// user pointed at their own jar — then that file is the one
	// source and no managed copy is created beside it. The
	// version marker is still written last, below, so a setup
	// that fails partway is not mistaken for a complete one.
	if !userSDKJarExists(m.cfg, m.toolsDir) {
		if err := writeCanonicalAndroidJar(m.toolsDir); err != nil {
			return err
		}
	}

	// Write version marker
	if err := writeVersion(m.toolsDir, config.DisplayVersion()); err != nil {
		return fmt.Errorf("write version: %w", err)
	}

	return nil
}

// DownloadMissingTools on Windows is Setup: the embedded manager
// already downloads/extracts every tool it manages, and the JDK is
// the only prerequisite it cannot provide.
func (m *embeddedToolManager) DownloadMissingTools(_ context.Context, _ []string) error {
	return m.Setup()
}

func (m *embeddedToolManager) downloadBuildTools() error {
	wanted := map[string]string{
		"aapt2.exe":         filepath.Join(m.toolsDir, "aapt2.exe"),
		"zipalign.exe":      filepath.Join(m.toolsDir, "zipalign.exe"),
		"lib/apksigner.jar": filepath.Join(m.toolsDir, "apksigner.jar"),
		"lib/d8.jar":        filepath.Join(m.toolsDir, "d8.jar"),
		"source.properties": filepath.Join(m.toolsDir, "source.properties"),
	}
	missing := false
	for _, dest := range wanted {
		if _, err := os.Stat(dest); err != nil {
			missing = true
		}
	}
	// A present but old zipalign (before Build-Tools 35, without
	// "-P") cannot align or verify 16 KB native libraries; presence
	// alone must not keep it in place across setup runs.
	if !missing && m.zipalignReady() {
		return nil
	}
	data, err := downloadFileVerified("build tools", buildToolsDownloadURL, BuildToolsWindowsSHA256)
	if err != nil {
		// Offline fallback: the embedded jars still cover signing
		// and dexing, but the native tools have no embedded copy.
		if writeErr := writeEmbeddedJar(filepath.Join(m.toolsDir, "apksigner.jar"), apksignerJar, embeddedApkSignerSHA256); writeErr != nil {
			return writeErr
		}
		if writeErr := writeEmbeddedJar(filepath.Join(m.toolsDir, "d8.jar"), d8Jar, embeddedD8SHA256); writeErr != nil {
			return writeErr
		}
		return fmt.Errorf("failed to download build tools: %w", err)
	}
	zipReader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("open build tools zip: %w", err)
	}
	found := map[string]bool{}
	for _, f := range zipReader.File {
		rel := f.Name
		if i := strings.Index(rel, "/"); i >= 0 {
			rel = rel[i+1:]
		}
		dest, ok := wanted[rel]
		if !ok {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(rel, ".exe") {
			mode = 0o755
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, 256<<20))
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		found[rel] = true
	}
	for rel := range wanted {
		if rel != "source.properties" && !found[rel] {
			return fmt.Errorf("%s not found in downloaded build tools", rel)
		}
	}
	return nil
}

func writeEmbeddedJar(dest string, data []byte, expectedSHA256 string) error {
	if err := download.VerifySHA256(data, expectedSHA256); err != nil {
		return fmt.Errorf("embedded tool failed its checksum: %w", err)
	}
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	return os.WriteFile(dest, data, 0o644)
}

func downloadFileVerified(label, url, expectedSHA256 string) ([]byte, error) {
	var data []byte
	err := progress.Run(os.Stderr, "Downloading "+label, func() error {
		var err error
		data, err = download.FetchVerified(context.Background(), url, 256<<20, expectedSHA256)
		return err
	})
	return data, err
}

func (m *embeddedToolManager) Bundletool(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolBundletool); ok {
		return p, nil
	}

	if !m.IsSetup() {
		if err := m.Setup(); err != nil {
			return "", err
		}
	}

	jarPath := filepath.Join(m.toolsDir, bundletoolDownloadFile)
	if _, err := os.Stat(jarPath); os.IsNotExist(err) {
		if err := m.downloadBundletool(); err != nil {
			return "", fmt.Errorf("failed to download bundletool: %w", err)
		}
	}

	javaPath, err := ResolveJava(m.toolsDir)
	if err != nil {
		return "", fmt.Errorf("bundletool requires Java: %w", err)
	}

	p := fmt.Sprintf("%s -jar %s", javaPath, jarPath)
	m.cache.Set(toolBundletool, p)
	return p, nil
}

func (m *embeddedToolManager) downloadBundletool() error {
	jarPath := filepath.Join(m.toolsDir, bundletoolDownloadFile)
	if _, err := os.Stat(jarPath); err == nil {
		return nil
	}

	data, err := downloadFileVerified("app bundle support", bundletoolDownloadURL, BundletoolSHA256)
	if err != nil {
		return fmt.Errorf("failed to download bundletool: %w", err)
	}

	return os.WriteFile(jarPath, data, 0o644)
}

func (m *embeddedToolManager) IsSetup() bool {
	ver := readVersion(m.toolsDir)
	if ver != config.DisplayVersion() {
		return false
	}
	// The version marker alone once claimed readiness while the
	// compiler sat nested one folder too deep and never resolved.
	_, err := os.Stat(filepath.Join(m.toolsDir, toolKotlinc, "bin", "kotlinc.bat"))
	return err == nil
}

// repairNestedKotlinc moves a compiler extracted as
// kotlinc/kotlinc/bin/... (zip root kept) to kotlinc/bin/... .
func (m *embeddedToolManager) repairNestedKotlinc() {
	nested := filepath.Join(m.toolsDir, toolKotlinc, toolKotlinc)
	if _, err := os.Stat(filepath.Join(nested, "bin", "kotlinc.bat")); err != nil {
		return
	}
	target := filepath.Join(m.toolsDir, toolKotlinc)
	entries, err := os.ReadDir(nested)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.Rename(filepath.Join(nested, entry.Name()), filepath.Join(target, entry.Name()))
	}
	_ = os.Remove(nested)
}

func (m *embeddedToolManager) ToolsDir() string {
	return m.toolsDir
}

func (m *embeddedToolManager) extractZip(data []byte, targetDir string) error {
	dir := filepath.Join(m.toolsDir, targetDir)
	if info, err := os.Stat(filepath.Join(dir, "bin", "kotlinc.bat")); err == nil && !info.IsDir() {
		return nil
	}

	zipReader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}

	cleanDir := filepath.Clean(dir)
	var total int64
	for _, f := range zipReader.File {
		// The compiler zip carries its own root folder
		// (kotlinc/bin/...); strip it so the layout is
		// <tools>/kotlinc/bin/..., where resolvers look.
		name := strings.TrimPrefix(f.Name, targetDir+"/")
		fpath := filepath.Join(dir, name)
		// Zip-slip guard: entries must stay inside the target directory,
		// and symlinks/special files are never materialized.
		if fpath != cleanDir && !strings.HasPrefix(fpath, cleanDir+string(os.PathSeparator)) {
			return fmt.Errorf("zip entry %q escapes target directory", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(fpath, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(fpath), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		outFile, err := os.OpenFile(fpath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			outFile.Close()
			return err
		}
		written, err := io.Copy(outFile, io.LimitReader(rc, 1<<30))
		rc.Close()
		outFile.Close()
		if err != nil {
			return err
		}
		total += written
		if total > 2<<30 {
			return fmt.Errorf("extracted zip exceeds size limit")
		}
	}

	return nil
}

func (m *embeddedToolManager) AAPT2(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolAAPT2); ok {
		return p, nil
	}

	if !m.IsSetup() {
		if err := m.Setup(); err != nil {
			return "", err
		}
	}

	p := filepath.Join(m.toolsDir, "aapt2.exe")
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("aapt2 not found: %w", err)
	}

	m.cache.Set(toolAAPT2, p)
	return p, nil
}

func (m *embeddedToolManager) ApkSigner(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolApkSigner); ok {
		return p, nil
	}

	if !m.IsSetup() {
		if err := m.Setup(); err != nil {
			return "", err
		}
	}

	jarPath := filepath.Join(m.toolsDir, "apksigner.jar")
	if _, err := os.Stat(jarPath); err != nil {
		return "", fmt.Errorf("apksigner not found: %w", err)
	}

	javaPath, err := ResolveJava(m.toolsDir)
	if err != nil {
		return "", fmt.Errorf("apksigner requires Java: %w", err)
	}

	p := fmt.Sprintf("%s -jar %s", javaPath, jarPath)
	m.cache.Set(toolApkSigner, p)
	return p, nil
}

func (m *embeddedToolManager) Zipalign(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolZipalign); ok {
		return p, nil
	}

	if !m.IsSetup() {
		if err := m.Setup(); err != nil {
			return "", err
		}
	}

	p := filepath.Join(m.toolsDir, "zipalign.exe")
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("zipalign not found: %w", err)
	}

	m.cache.Set(toolZipalign, p)
	return p, nil
}

func (m *embeddedToolManager) D8(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolD8); ok {
		return p, nil
	}

	if !m.IsSetup() {
		if err := m.Setup(); err != nil {
			return "", err
		}
	}

	jarPath := filepath.Join(m.toolsDir, "d8.jar")
	if _, err := os.Stat(jarPath); err != nil {
		return "", fmt.Errorf("d8 not found: %w", err)
	}

	javaPath, err := ResolveJava(m.toolsDir)
	if err != nil {
		return "", fmt.Errorf("d8 requires Java: %w", err)
	}

	p := fmt.Sprintf("%s -jar %s", javaPath, jarPath)
	m.cache.Set(toolD8, p)
	return p, nil
}

func (m *embeddedToolManager) R8(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolR8); ok {
		return p, nil
	}

	if !m.IsSetup() {
		if err := m.Setup(); err != nil {
			return "", err
		}
	}

	javaPath, err := ResolveJava(m.toolsDir)
	if err != nil {
		return "", fmt.Errorf("R8 requires Java: %w", err)
	}

	// R8 ships inside the embedded d8.jar; its manifest main class is
	// D8, so R8 is launched by class name through -cp. (The previous
	// standalone r8.jar download URL no longer exists.)
	d8JarPath := filepath.Join(m.toolsDir, "d8.jar")
	if _, err := os.Stat(d8JarPath); err != nil {
		return "", fmt.Errorf("d8.jar not found for R8: %w", err)
	}
	p := fmt.Sprintf("%s -cp %s com.android.tools.r8.R8", javaPath, d8JarPath)
	m.cache.Set(toolR8, p)
	return p, nil
}

func (m *embeddedToolManager) KotlinCompiler(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolKotlinc); ok {
		return p, nil
	}

	if !m.IsSetup() {
		if err := m.Setup(); err != nil {
			return "", err
		}
	}

	candidates := []string{
		filepath.Join(m.toolsDir, toolKotlinc, "bin", "kotlinc.bat"),
		filepath.Join(m.toolsDir, toolKotlinc, "bin", "kotlinc.exe"),
	}

	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			m.cache.Set(toolKotlinc, c)
			return c, nil
		}
	}

	return "", fmt.Errorf("kotlinc not found")
}

// Keytool resolves the JDK keytool; see the system manager.
func (m *embeddedToolManager) Keytool(_ context.Context) (string, error) {
	return ResolveKeytool(m.toolsDir)
}

// Java resolves the JDK java binary; see Keytool.
func (m *embeddedToolManager) Java(_ context.Context) (string, error) {
	return ResolveJava(m.toolsDir)
}

func (m *embeddedToolManager) SDKJar() (string, error) {
	return resolveSDKJar(m.cfg, m.toolsDir, m.Setup)
}

// Inspect is the read-only twin of the resolvers above: it reports
// what setup already provisioned and never downloads, extracts or
// writes. Before the first setup every managed tool is honestly
// absent, which is exactly what `tamk doctor` must show.
func (m *embeddedToolManager) Inspect(name string) ToolInspection {
	inspection := ToolInspection{Name: name}
	finish := func(path, reference string) ToolInspection {
		inspection.Present = path != ""
		inspection.Path = path
		inspection.Reference = reference
		if inspection.Reference == "" {
			inspection.Reference = path
		}
		if path != "" {
			rel, err := filepath.Rel(m.toolsDir, path)
			inspection.Managed = err == nil && rel != ".." &&
				!strings.HasPrefix(rel, ".."+string(os.PathSeparator))
		}
		return inspection
	}
	exists := func(path string) string {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
		return ""
	}
	jarReference := func(jar string, class string) string {
		java, err := ResolveJava(m.toolsDir)
		if err != nil {
			return jar
		}
		if class != "" {
			return fmt.Sprintf("%s -cp %s %s", java, jar, class)
		}
		return fmt.Sprintf("%s -jar %s", java, jar)
	}
	switch {
	case IsJDKTool(name) || name == toolJavac:
		path, err := ResolveJDKTool(name, m.toolsDir)
		if err != nil {
			return inspection
		}
		return finish(path, path)
	case name == toolAAPT2:
		return finish(exists(filepath.Join(m.toolsDir, "aapt2.exe")), "")
	case name == toolZipalign:
		return finish(exists(filepath.Join(m.toolsDir, "zipalign.exe")), "")
	case name == toolApkSigner:
		jar := exists(filepath.Join(m.toolsDir, "apksigner.jar"))
		return finish(jar, jarReference(jar, ""))
	case name == toolD8:
		jar := exists(filepath.Join(m.toolsDir, "d8.jar"))
		return finish(jar, jarReference(jar, "com.android.tools.r8.D8"))
	case name == toolR8:
		jar := exists(filepath.Join(m.toolsDir, "d8.jar"))
		return finish(jar, jarReference(jar, "com.android.tools.r8.R8"))
	case name == toolBundletool:
		jar := exists(filepath.Join(m.toolsDir, bundletoolDownloadFile))
		return finish(jar, jarReference(jar, ""))
	case name == toolKotlinc:
		for _, candidate := range []string{
			filepath.Join(m.toolsDir, toolKotlinc, "bin", "kotlinc.bat"),
			filepath.Join(m.toolsDir, toolKotlinc, "bin", "kotlinc.exe"),
		} {
			if path := exists(candidate); path != "" {
				return finish(path, path)
			}
		}
	}
	return inspection
}

// zipalignReady reports whether the managed zipalign.exe exists and
// can align and verify 16 KB native libraries ("-P", Build-Tools
// 35+). Setup re-downloads the pinned archive when it cannot.
func (m *embeddedToolManager) zipalignReady() bool {
	path := filepath.Join(m.toolsDir, "zipalign.exe")
	if _, err := os.Stat(path); err != nil {
		return false
	}
	return ZipalignSupports16K(context.Background(), path)
}
