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
	aapt2DownloadURL       = "https://dl.google.com/android/maven2/com/android/tools/build/aapt2/8.4.1/aapt2-8.4.1-windows.zip"
	zipalignDownloadURL    = "https://dl.google.com/android/repository/platform-tools-latest-windows.zip"
	bundletoolDownloadURL  = "https://github.com/google/bundletool/releases/download/" + PinnedBundletoolVersion + "/bundletool-all-" + PinnedBundletoolVersion + ".jar"
	bundletoolDownloadFile = "bundletool.jar"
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
	if m.IsSetup() {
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

	// Download and extract aapt2.exe
	if err := m.downloadAAPT2(); err != nil {
		return fmt.Errorf("download aapt2: %w", err)
	}

	// Extract apksigner.jar
	apksignerPath := filepath.Join(m.toolsDir, "apksigner.jar")
	if err := os.WriteFile(apksignerPath, apksignerJar, 0o644); err != nil {
		return fmt.Errorf("extract apksigner: %w", err)
	}

	// Download and extract zipalign.exe
	if err := m.downloadZipalign(); err != nil {
		return fmt.Errorf("download zipalign: %w", err)
	}

	// Extract d8.jar
	d8Path := filepath.Join(m.toolsDir, "d8.jar")
	if err := os.WriteFile(d8Path, d8Jar, 0o644); err != nil {
		return fmt.Errorf("extract d8: %w", err)
	}

	// Extract kotlinc.zip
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

func (m *embeddedToolManager) downloadAAPT2() error {
	aapt2Path := filepath.Join(m.toolsDir, "aapt2.exe")
	if _, err := os.Stat(aapt2Path); err == nil {
		return nil
	}

	data, err := downloadFile("build tools", aapt2DownloadURL)
	if err != nil {
		return fmt.Errorf("failed to download aapt2: %w", err)
	}

	zipReader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("open aapt2 zip: %w", err)
	}

	for _, f := range zipReader.File {
		if strings.HasSuffix(f.Name, "aapt2.exe") {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()

			out, err := os.OpenFile(aapt2Path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				return err
			}
			defer out.Close()

			_, err = io.Copy(out, io.LimitReader(rc, 256<<20))
			return err
		}
	}

	return fmt.Errorf("aapt2.exe not found in downloaded zip")
}

func (m *embeddedToolManager) downloadZipalign() error {
	zipalignPath := filepath.Join(m.toolsDir, "zipalign.exe")
	if _, err := os.Stat(zipalignPath); err == nil {
		return nil
	}

	data, err := downloadFile("build tools", zipalignDownloadURL)
	if err != nil {
		return fmt.Errorf("failed to download zipalign: %w", err)
	}

	zipReader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("open platform-tools zip: %w", err)
	}

	for _, f := range zipReader.File {
		if strings.HasSuffix(f.Name, "zipalign.exe") {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()

			out, err := os.OpenFile(zipalignPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				return err
			}
			defer out.Close()

			_, err = io.Copy(out, io.LimitReader(rc, 256<<20))
			return err
		}
	}

	return fmt.Errorf("zipalign.exe not found in downloaded zip")
}

func downloadFile(label, url string) ([]byte, error) {
	var data []byte
	err := progress.Run(os.Stderr, "Downloading "+label, func() error {
		var err error
		data, err = download.Fetch(context.Background(), url, 256<<20)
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

	data, err := downloadFile("app bundle support", bundletoolDownloadURL)
	if err != nil {
		return fmt.Errorf("failed to download bundletool: %w", err)
	}

	return os.WriteFile(jarPath, data, 0o644)
}

func (m *embeddedToolManager) IsSetup() bool {
	ver := readVersion(m.toolsDir)
	return ver == config.DisplayVersion()
}

func (m *embeddedToolManager) ToolsDir() string {
	return m.toolsDir
}

func (m *embeddedToolManager) extractZip(data []byte, targetDir string) error {
	dir := filepath.Join(m.toolsDir, targetDir)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return nil
	}

	zipReader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}

	cleanDir := filepath.Clean(dir)
	var total int64
	for _, f := range zipReader.File {
		fpath := filepath.Join(dir, f.Name)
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
