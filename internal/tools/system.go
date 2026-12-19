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
	if err := m.downloadMissingTools(context.Background(), nil); err != nil {
		return err
	}
	// Setup is only complete when every tool actually resolves.
	// On Termux the native tools come from pkg, so a setup that
	// downloaded the jars but still lacks aapt2/zipalign must say
	// exactly that instead of ending in a false "ready".
	if missing := CheckMissing(context.Background(), m, allDownloadableTools); len(missing) > 0 {
		return fmt.Errorf("%s", MissingGuidance(missing))
	}
	return nil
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
	// Termux package locations, for a scrubbed PATH: kotlin under
	// opt/kotlin, apksigner/d8 jars in share/java, wrappers and
	// native binaries in bin (findTool already checks bin, but a
	// jar name only matches here).
	if prefix := config.TermuxPrefix(); prefix != "" {
		candidates = append(candidates,
			filepath.Join(prefix, "opt", "kotlin", "bin", name),
			filepath.Join(prefix, "share", "java", name),
			filepath.Join(prefix, "bin", name),
		)
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("%s not found (run 'tamk setup' to download it)", name)
}

// termuxJar returns the jar a Termux package installed in
// $PREFIX/share/java (apksigner.jar, d8.jar), or "". The bin/
// wrappers those packages also install exec a bare `java` from the
// PATH, which breaks when the PATH was scrubbed and the JDK only
// exists in the JVM tree; running the jar through the resolved java
// does not have that failure mode, and it is the same jar/version.
func (m *systemToolManager) termuxJar(jarName string) string {
	prefix := config.TermuxPrefix()
	if prefix == "" {
		return ""
	}
	jar := filepath.Join(prefix, "share", "java", jarName)
	if info, err := os.Stat(jar); err == nil && !info.IsDir() {
		return jar
	}
	return ""
}

// managedSiblingJar returns lib/<jarName> next to a tool script that
// resolved inside the managed tools directory, or "" for PATH tools
// (whose wrappers are the platform's own and stay untouched).
func (m *systemToolManager) managedSiblingJar(toolPath, jarName string) string {
	rel, err := filepath.Rel(m.toolsDir, toolPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return ""
	}
	jar := filepath.Join(filepath.Dir(toolPath), "lib", jarName)
	if info, err := os.Stat(jar); err == nil && !info.IsDir() {
		return jar
	}
	return ""
}

// javaTool resolves a jar-based tool to a "<java> -jar <jar>" reference.
func (m *systemToolManager) javaTool(jarName string) (string, error) {
	jar := m.termuxJar(jarName)
	if jar == "" {
		var err error
		jar, err = m.resolveTool(jarName)
		if err != nil {
			return "", err
		}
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

	if m.termuxJar("apksigner.jar") != "" {
		p, err := m.javaTool("apksigner.jar")
		if err != nil {
			return "", fmt.Errorf("apksigner not available: %w", err)
		}
		m.cache.Set("apksigner", p)
		return p, nil
	}
	p, err := m.resolveTool("apksigner")
	if err != nil {
		p, err = m.javaTool("apksigner.jar")
		if err != nil {
			return "", fmt.Errorf("apksigner not available: %w", err)
		}
	} else if jar := m.managedSiblingJar(p, "apksigner.jar"); jar != "" {
		// The managed build-tools apksigner script execs a bare
		// `java` from the PATH; with a scrubbed PATH (JDK only in
		// JAVA_HOME) signing died after minutes of build. Run the
		// sibling jar through the resolved java instead — same
		// jar, same version.
		java, javaErr := ResolveJava(m.toolsDir)
		if javaErr != nil {
			return "", fmt.Errorf("apksigner not available: apksigner.jar found but java is not available: %w", javaErr)
		}
		p = fmt.Sprintf("%s -jar %s", java, jar)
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

	if jar := m.termuxJar("d8.jar"); jar != "" {
		// The d8 package wrapper execs bare `java`; run the same
		// jar through the resolved java instead. D8's entry point
		// is a class in the jar, not the jar manifest.
		java, err := ResolveJava(m.toolsDir)
		if err != nil {
			return "", fmt.Errorf("d8 not available: d8.jar found but java is not available: %w", err)
		}
		p := fmt.Sprintf("%s -cp %s com.android.tools.r8.D8", java, jar)
		m.cache.Set("d8", p)
		return p, nil
	}
	p, err := m.resolveTool("d8")
	if err != nil {
		p, err = m.javaTool("d8.jar")
		if err != nil {
			return "", fmt.Errorf("d8 not available: %w", err)
		}
	} else if jar := m.managedSiblingJar(p, "d8.jar"); jar != "" {
		// Same bare-`java` script problem as apksigner.
		java, javaErr := ResolveJava(m.toolsDir)
		if javaErr != nil {
			return "", fmt.Errorf("d8 not available: d8.jar found but java is not available: %w", javaErr)
		}
		p = fmt.Sprintf("%s -cp %s com.android.tools.r8.D8", java, jar)
	}

	m.cache.Set("d8", p)
	return p, nil
}

func (m *systemToolManager) R8(_ context.Context) (string, error) {
	if p, ok := m.cache.Get("r8"); ok {
		return p, nil
	}

	// The Termux d8 package provides r8 through its d8.jar; prefer
	// that jar (run with the resolved java) over the bin/r8 wrapper,
	// which execs a bare `java` from the PATH.
	if jar := m.termuxJar("d8.jar"); jar != "" {
		java, err := ResolveJava(m.toolsDir)
		if err != nil {
			return "", fmt.Errorf("r8 not available: d8.jar found but java is not available: %w", err)
		}
		p := fmt.Sprintf("%s -cp %s com.android.tools.r8.R8", java, jar)
		m.cache.Set("r8", p)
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
