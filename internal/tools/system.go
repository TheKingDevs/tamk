//go:build !windows

package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
)

// systemToolManager uses system-installed tools with embedded fallback.
type systemToolManager struct {
	cfg      Config
	cache    *cachedTool
	toolsDir string
}

func newSystemManager(cfg Config) *systemToolManager {
	return &systemToolManager{
		cfg:      cfg,
		cache:    newCachedTool(),
		toolsDir: cfg.ToolsDir,
	}
}

// Setup extracts android.jar and downloads every build tool that is not
// already available, so a clean machine can build after `tamk setup`
// without hunting down aapt2/kotlinc/d8/apksigner/zipalign/bundletool.
func (m *systemToolManager) Setup() error {
	if err := m.ensureAndroidJar(); err != nil {
		return err
	}
	return m.downloadMissingTools(context.Background())
}

// ensureAndroidJar extracts the embedded android.jar when the version
// marker is stale. It never downloads: lazy callers (SDKJar during a
// build) must not trigger a large tool download mid-build.
func (m *systemToolManager) ensureAndroidJar() error {
	if m.IsSetup() {
		return nil
	}

	if err := os.MkdirAll(m.toolsDir, 0o755); err != nil {
		return fmt.Errorf("create tools dir: %w", err)
	}

	jarPath := filepath.Join(m.toolsDir, "android.jar")
	if err := os.WriteFile(jarPath, androidJar, 0o644); err != nil {
		return fmt.Errorf("extract android.jar: %w", err)
	}

	if err := writeVersion(m.toolsDir, config.DisplayVersion()); err != nil {
		return fmt.Errorf("write version: %w", err)
	}

	return nil
}

// resolveTool finds a tool on the PATH/common locations first, then in the
// tools directory populated by `tamk setup` (build-tools/, kotlinc/bin/,
// or the directory root for jars).
func (m *systemToolManager) resolveTool(name string) (string, error) {
	if IsJDKTool(name) {
		return ResolveJDKTool(name, m.toolsDir)
	}
	if p, err := findTool(name); err == nil {
		return p, nil
	}
	candidates := []string{
		filepath.Join(m.toolsDir, name),
		filepath.Join(m.toolsDir, "bin", name),
		filepath.Join(m.toolsDir, "build-tools", name),
		filepath.Join(m.toolsDir, "build-tools", "lib", name),
		filepath.Join(m.toolsDir, "kotlinc", "bin", name),
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("%s not found in PATH or %s (run 'tamk setup' to download it)", name, m.toolsDir)
}

// javaTool resolves a jar-based tool to a "<java> -jar <jar>" reference.
func (m *systemToolManager) javaTool(jarName string) (string, error) {
	jar, err := m.resolveTool(jarName)
	if err != nil {
		return "", err
	}
	java, err := ResolveJava(m.toolsDir)
	if err != nil {
		return "", fmt.Errorf("%s found but java is not available: %w", jarName, err)
	}
	return fmt.Sprintf("%s -jar %s", java, jar), nil
}

func (m *systemToolManager) IsSetup() bool {
	ver := readVersion(m.toolsDir)
	return ver == config.DisplayVersion()
}

func (m *systemToolManager) ToolsDir() string {
	return m.toolsDir
}

func (m *systemToolManager) Bundletool(_ context.Context) (string, error) {
	if p, ok := m.cache.Get("bundletool"); ok {
		return p, nil
	}

	p, err := m.resolveTool("bundletool")
	if err == nil && !strings.HasSuffix(p, ".jar") {
		m.cache.Set("bundletool", p)
		return p, nil
	}

	p, err = m.javaTool("bundletool.jar")
	if err != nil {
		return "", fmt.Errorf("bundletool not available: %w", err)
	}
	m.cache.Set("bundletool", p)
	return p, nil
}

func (m *systemToolManager) AAPT2(_ context.Context) (string, error) {
	if p, ok := m.cache.Get("aapt2"); ok {
		return p, nil
	}

	p, err := m.resolveTool("aapt2")
	if err != nil {
		return "", fmt.Errorf("aapt2 not available: %w", err)
	}

	m.cache.Set("aapt2", p)
	return p, nil
}

func (m *systemToolManager) ApkSigner(_ context.Context) (string, error) {
	if p, ok := m.cache.Get("apksigner"); ok {
		return p, nil
	}

	p, err := m.resolveTool("apksigner")
	if err != nil {
		p, err = m.javaTool("apksigner.jar")
		if err != nil {
			return "", fmt.Errorf("apksigner not available: %w", err)
		}
	}

	m.cache.Set("apksigner", p)
	return p, nil
}

func (m *systemToolManager) Zipalign(_ context.Context) (string, error) {
	if p, ok := m.cache.Get("zipalign"); ok {
		return p, nil
	}

	p, err := m.resolveTool("zipalign")
	if err != nil {
		return "", fmt.Errorf("zipalign not available: %w", err)
	}

	m.cache.Set("zipalign", p)
	return p, nil
}

func (m *systemToolManager) D8(_ context.Context) (string, error) {
	if p, ok := m.cache.Get("d8"); ok {
		return p, nil
	}

	p, err := m.resolveTool("d8")
	if err != nil {
		p, err = m.javaTool("d8.jar")
		if err != nil {
			return "", fmt.Errorf("d8 not available: %w", err)
		}
	}

	m.cache.Set("d8", p)
	return p, nil
}

func (m *systemToolManager) R8(_ context.Context) (string, error) {
	if p, ok := m.cache.Get("r8"); ok {
		return p, nil
	}

	p, err := m.resolveTool("r8")
	if err != nil {
		p, err = m.javaTool("r8.jar")
	}
	if err != nil {
		// R8 ships inside d8.jar; its manifest main class is D8, so R8
		// is launched by class name through -cp.
		jar, jarErr := m.resolveTool("d8.jar")
		if jarErr != nil {
			if d8, d8Err := m.resolveTool("d8"); d8Err == nil {
				sibling := filepath.Join(filepath.Dir(d8), "lib", "d8.jar")
				if _, statErr := os.Stat(sibling); statErr == nil {
					jar, jarErr = sibling, nil
				}
			}
		}
		if jarErr != nil {
			return "", fmt.Errorf("r8 not available: %w", err)
		}
		java, javaErr := ResolveJava(m.toolsDir)
		if javaErr != nil {
			return "", fmt.Errorf("d8.jar found but java is not available: %w", javaErr)
		}
		p = fmt.Sprintf("%s -cp %s com.android.tools.r8.R8", java, jar)
	}

	m.cache.Set("r8", p)
	return p, nil
}

func (m *systemToolManager) KotlinCompiler(_ context.Context) (string, error) {
	if p, ok := m.cache.Get("kotlinc"); ok {
		return p, nil
	}

	p, err := m.resolveTool("kotlinc")
	if err != nil {
		return "", fmt.Errorf("kotlinc not available: %w", err)
	}

	m.cache.Set("kotlinc", p)
	return p, nil
}

// Keytool resolves the JDK keytool. It is deliberately not cached: a
// wizard may install the JDK mid-session and re-resolve in the same
// process.
func (m *systemToolManager) Keytool(_ context.Context) (string, error) {
	return ResolveKeytool(m.toolsDir)
}

// Java resolves the JDK java binary; see Keytool.
func (m *systemToolManager) Java(_ context.Context) (string, error) {
	return ResolveJava(m.toolsDir)
}

func (m *systemToolManager) SDKJar() (string, error) {
	if p, ok := m.cache.Get("sdk_jar"); ok {
		return p, nil
	}

	// Check configured SDK path first
	if m.cfg.SDKPath != "" {
		if _, err := os.Stat(m.cfg.SDKPath); err == nil {
			m.cache.Set("sdk_jar", m.cfg.SDKPath)
			return m.cfg.SDKPath, nil
		}
	}

	// Use extracted android.jar
	if m.IsSetup() {
		jarPath := filepath.Join(m.toolsDir, "android.jar")
		if _, err := os.Stat(jarPath); err == nil {
			m.cache.Set("sdk_jar", jarPath)
			return jarPath, nil
		}
	}

	if err := m.ensureAndroidJar(); err != nil {
		return "", err
	}

	jarPath := filepath.Join(m.toolsDir, "android.jar")
	if _, err := os.Stat(jarPath); err != nil {
		return "", fmt.Errorf("android.jar not found after setup")
	}

	m.cache.Set("sdk_jar", jarPath)
	return jarPath, nil
}

func (m *systemToolManager) Cleanup() error {
	return os.RemoveAll(m.toolsDir)
}
