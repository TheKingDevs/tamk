//go:build !windows

package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// systemToolManager uses system-installed tools with embedded fallback.
type systemToolManager struct {
	cfg      Config
	cache    *cachedTool
	toolsDir string
	// warnedFallback remembers the managed copies already
	// reported as not running, so the plain-language fallback
	// warning is said once per tool, not once per resolution.
	warnMu         sync.Mutex
	warnedFallback map[string]bool
	// probeCache holds version probe results for setup's two
	// probe rounds; see probeToolCached.
	probeMu    sync.Mutex
	probeCache map[string]toolProbe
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
//
// Setup is also the repair path for an installation that is present
// but broken: a managed script Termux cannot exec is fixed in
// place before anything is probed or downloaded, so re-running
// setup heals it without deleting the tools directory or fetching
// the archive again. And setup is only complete when every tool
// actually runs: after provisioning, each downloadable tool is
// probed with the environment a build would give it, and a copy
// that reports no version (or a managed copy reporting a version
// other than the pin) makes setup incomplete with guidance,
// instead of ending in a false "ready" that the next build
// contradicts. On Termux the native tools come from pkg, so a
// setup that downloaded the jars but still lacks aapt2/zipalign
// must say exactly that too.
func (m *systemToolManager) Setup() error {
	if err := m.ensureAndroidJar(); err != nil {
		return err
	}
	ctx := context.Background()
	if err := m.repairManagedTools(); err != nil {
		return err
	}
	if err := m.downloadMissingTools(ctx, nil); err != nil {
		return err
	}
	// Extraction already repairs what it writes; a second pass
	// covers anything provisioning merged in beside it.
	if err := m.repairManagedTools(); err != nil {
		return err
	}
	if missing := CheckMissing(ctx, m, allDownloadableTools); len(missing) > 0 {
		return fmt.Errorf("%s", MissingGuidance(missing))
	}
	return m.validateDownloadableTools(ctx)
}

// repairManagedTools fixes managed scripts this device cannot exec
// (see script_repair.go). The plain-language notice is said once
// by the repair itself, whichever path repaired first.
func (m *systemToolManager) repairManagedTools() error {
	repaired, err := repairManagedScripts(m.toolsDir)
	if len(repaired) > 0 {
		logger.Debug("Repaired managed scripts: " + strings.Join(repaired, ", "))
		m.cache.Clear()
		m.clearProbeCache()
	}
	return err
}

// validateDownloadableTools probes every downloadable tool the way
// a build would run it and reports the ones that do not run: no
// version at all, below the supported minimum, or a managed copy
// reporting a version other than the pin. A PATH zipalign's unknown
// version is benign (no version flag, no source.properties in the
// Termux package), but its 16 KB capability is probed directly: a
// copy without "-P" cannot approve an APK with native libraries,
// so setup does not call it ready. Resolution alone
// never proves a tool runs — a script pointing at an interpreter
// this device does not have resolves fine and fails every build —
// so this probe is what setup's "ready" stands on.
func (m *systemToolManager) validateDownloadableTools(ctx context.Context) error {
	probes := m.probeAllTools(ctx, allDownloadableTools)
	var broken, brokenNames []string
	for i, name := range allDownloadableTools {
		if !probes[i].resolved {
			continue // CheckMissing already reported it
		}
		version, managed := probes[i].version, probes[i].managed
		switch {
		case name == toolZipalign && !m.zipalignSupports16K(ctx):
			broken = append(broken, name+" (cannot align or verify 16 KB native libraries; Android SDK Build-Tools 35 or newer is required)")
			brokenNames = append(brokenNames, name)
		case version == unknownVersion && name == toolZipalign && !managed:
			// Benign: see the version policy in versions.go.
		case version == unknownVersion:
			broken = append(broken, name+" (does not run)")
			brokenNames = append(brokenNames, name)
		case BelowMinimum(name, version):
			broken = append(broken, fmt.Sprintf("%s %s (older than supported)", name, version))
			brokenNames = append(brokenNames, name)
		case managed && pinMismatch(name, version):
			pin, _ := pinnedToolVersion(name)
			broken = append(broken, fmt.Sprintf("%s %s (expected %s)", name, version, pin))
			brokenNames = append(brokenNames, name)
		}
		logger.Debug(fmt.Sprintf("Setup probe: %s %s (%s)", name, version, originLabel(managed)))
	}
	if len(broken) == 0 {
		return nil
	}
	var guidance strings.Builder
	fmt.Fprintf(&guidance, "some build tools do not run on this device: %s", strings.Join(broken, ", "))
	guidance.WriteString("\n  run 'tamk setup' again to repair or re-download them")
	if config.IsTermuxEnv() {
		var native []MissingTool
		for _, name := range brokenNames {
			if tool, ok := CatalogTool(name); ok && tool.TermuxPackage != "" {
				native = append(native, MissingTool{BuildTool: tool})
			}
		}
		if packages := TermuxPackages(native); len(packages) > 0 {
			fmt.Fprintf(&guidance, "\n  reinstall the native tools with: pkg install -y %s", strings.Join(packages, " "))
		}
	}
	// The jar and script tools run on the JDK; a missing or old
	// JDK is the usual reason they report no version at all.
	fmt.Fprintf(&guidance, "\n  if it persists, %s", JDKInstallGuidance())
	return fmt.Errorf("%s", guidance.String())
}

func originLabel(managed bool) string {
	if managed {
		return "managed"
	}
	return "PATH"
}

// pinMismatch reports whether a managed copy's version differs
// from the exact pin, for the tools whose version scheme is the
// pin (see pinnedToolVersion).
func pinMismatch(name, version string) bool {
	pin, ok := pinnedToolVersion(name)
	if !ok {
		return false
	}
	cmp, known := CompareVersions(version, pin)
	return known && cmp != 0
}

// isManagedReference reports whether a resolved tool reference (a
// plain path, or the "<java> -jar <jar>" / "<java> -cp <jar>
// <class>" forms) points inside the managed tools directory.
func (m *systemToolManager) isManagedReference(tool string) bool {
	path := tool
	if argv := toolReferenceArgv(tool); len(argv) > 1 {
		path = argv[2]
	}
	rel, err := filepath.Rel(m.toolsDir, path)
	return err == nil && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// resolveNamedTool resolves one catalog tool by name through the
// same entry points the build uses.
func (m *systemToolManager) resolveNamedTool(ctx context.Context, name string) (string, error) {
	switch name {
	case toolAAPT2:
		return m.AAPT2(ctx)
	case toolZipalign:
		return m.Zipalign(ctx)
	case toolKotlinc:
		return m.KotlinCompiler(ctx)
	case toolApkSigner:
		return m.ApkSigner(ctx)
	case toolD8:
		return m.D8(ctx)
	case toolR8:
		return m.R8(ctx)
	case toolBundletool:
		return m.Bundletool(ctx)
	}
	return "", fmt.Errorf("unknown tool %s", name)
}

// ensureAndroidJar extracts the embedded android.jar to its one
// managed home when the version marker is stale or the file is
// missing, and migrates the duplicate copy setup used to download
// into development/sdk/. It never downloads: lazy callers (SDKJar
// during a build) must not trigger a large tool download mid-build.
func (m *systemToolManager) ensureAndroidJar() error {
	migrateLegacyAndroidJar(m.cfg, m.toolsDir)
	if userSDKJarExists(m.cfg, m.toolsDir) {
		return nil
	}
	return ensureCanonicalAndroidJar(m.toolsDir)
}

// managedTool returns the pinned copy of a tool inside the managed
// tools directory (build-tools/, kotlinc/bin/, or the directory
// root for jars), or "". Native tools on Termux are the exception:
// the managed archive there holds jars only, and a native binary
// left in the directory could not run under bionic, so it must
// never shadow the pkg copy.
//
// A managed script this device cannot exec is repaired in place
// here, at resolution time, not only in setup: a build must not be
// held hostage by an installation downloaded before the repair
// existed, and the repair is a first-line rewrite, not a download.
// The sibling layout resolution depends on (the standard library
// and plugins next to the launcher) is untouched.
func (m *systemToolManager) managedTool(name string) string {
	if (name == toolAAPT2 || name == toolZipalign) && config.IsTermuxEnv() {
		return ""
	}
	candidates := []string{
		filepath.Join(m.toolsDir, name),
		filepath.Join(m.toolsDir, "bin", name),
		filepath.Join(m.toolsDir, "build-tools", name),
		filepath.Join(m.toolsDir, "build-tools", "lib", name),
		filepath.Join(m.toolsDir, toolKotlinc, "bin", name),
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			if _, err := repairManagedScript(c); err != nil {
				logger.Debug(fmt.Sprintf("Could not repair managed %s at %s: %v", name, c, err))
			}
			return c
		}
	}
	return ""
}

// resolveTool finds a tool in the managed tools directory first —
// the pinned copy `tamk setup` downloaded is the tested combination
// and wins over whatever version the PATH or a Termux package
// happens to carry — then on the PATH/common locations, then in
// the Termux package locations. It never probes versions and never
// downloads: a machine with only PATH tools keeps building offline
// (see versions.go for the policy and the minimum versions).
//
// The one exception to managed-first: a managed script that still
// cannot exec after the in-place repair (see managedTool) must not
// shadow a working copy installed on the device. Resolution then
// falls back to the system copy with a plain-language warning; with
// no system copy the managed path is returned anyway, so the build
// stage fails with the real cause instead of a misleading
// "not found".
func (m *systemToolManager) resolveTool(name string) (string, error) {
	if IsJDKTool(name) {
		return ResolveJDKTool(name, m.toolsDir)
	}
	managed := m.managedTool(name)
	if managed != "" && scriptRuns(managed) {
		return managed, nil
	}
	if p, err := findTool(name); err == nil && p != managed {
		if managed != "" {
			m.warnManagedFallback(name, managed, p)
		}
		return p, nil
	}
	// Termux package locations, for a scrubbed PATH: kotlin under
	// opt/kotlin, apksigner/d8 jars in share/java, wrappers and
	// native binaries in bin (findTool already checks bin, but a
	// jar name only matches here).
	if prefix := config.TermuxPrefix(); prefix != "" {
		for _, c := range []string{
			filepath.Join(prefix, "opt", "kotlin", "bin", name),
			filepath.Join(prefix, "share", "java", name),
			filepath.Join(prefix, "bin", name),
		} {
			if info, err := os.Stat(c); err == nil && !info.IsDir() && c != managed {
				if managed != "" {
					m.warnManagedFallback(name, managed, c)
				}
				return c, nil
			}
		}
	}
	if managed != "" {
		return managed, nil
	}
	return "", fmt.Errorf("%s not found (run 'tamk setup' to download it)", name)
}

// warnManagedFallback says once, in plain language, that the
// downloaded copy of a tool could not run and the copy installed
// on the device is being used instead; the paths are verbose-only
// detail.
func (m *systemToolManager) warnManagedFallback(name, managed, system string) {
	m.warnMu.Lock()
	if m.warnedFallback == nil {
		m.warnedFallback = make(map[string]bool)
	}
	already := m.warnedFallback[name]
	m.warnedFallback[name] = true
	m.warnMu.Unlock()
	logger.Debug(fmt.Sprintf("Managed %s at %s does not run; using %s instead", name, managed, system))
	if !already {
		logger.Warn("A build tool copy downloaded by tamk could not run on this device, so the copy installed on the device will be used instead. Run 'tamk setup' to repair the downloaded copy.")
	}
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

// managedOrTermuxJar returns the managed pinned jar when present,
// else the Termux package jar, else "".
func (m *systemToolManager) managedOrTermuxJar(jarName string) string {
	if jar := m.managedTool(jarName); jar != "" {
		return jar
	}
	return m.termuxJar(jarName)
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

// javaTool resolves a jar-based tool to a "<java> -jar <jar>"
// reference: the managed pinned jar first, then the Termux package
// jar, then generic resolution.
func (m *systemToolManager) javaTool(jarName string) (string, error) {
	jar := m.managedTool(jarName)
	if jar == "" {
		jar = m.termuxJar(jarName)
	}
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
	if p, ok := m.cache.Get(toolBundletool); ok {
		return p, nil
	}

	// The managed pinned jar wins over a PATH bundletool, like
	// every other downloadable tool.
	if m.managedTool("bundletool.jar") != "" {
		p, err := m.javaTool("bundletool.jar")
		if err != nil {
			return "", fmt.Errorf("bundletool not available: %w", err)
		}
		m.cache.Set(toolBundletool, p)
		return p, nil
	}
	p, err := m.resolveTool(toolBundletool)
	if err == nil && !strings.HasSuffix(p, ".jar") {
		m.cache.Set(toolBundletool, p)
		return p, nil
	}

	p, err = m.javaTool("bundletool.jar")
	if err != nil {
		return "", fmt.Errorf("bundletool not available: %w", err)
	}
	m.cache.Set(toolBundletool, p)
	return p, nil
}

func (m *systemToolManager) AAPT2(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolAAPT2); ok {
		return p, nil
	}

	p, err := m.resolveTool(toolAAPT2)
	if err != nil {
		return "", fmt.Errorf("aapt2 not available: %w", err)
	}

	m.cache.Set(toolAAPT2, p)
	return p, nil
}

func (m *systemToolManager) ApkSigner(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolApkSigner); ok {
		return p, nil
	}

	if m.managedTool("apksigner.jar") != "" || m.termuxJar("apksigner.jar") != "" {
		p, err := m.javaTool("apksigner.jar")
		if err != nil {
			return "", fmt.Errorf("apksigner not available: %w", err)
		}
		m.cache.Set(toolApkSigner, p)
		return p, nil
	}
	p, err := m.resolveTool(toolApkSigner)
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

	m.cache.Set(toolApkSigner, p)
	return p, nil
}

func (m *systemToolManager) Zipalign(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolZipalign); ok {
		return p, nil
	}

	p, err := m.resolveTool(toolZipalign)
	if err != nil {
		return "", fmt.Errorf("zipalign not available: %w", err)
	}

	m.cache.Set(toolZipalign, p)
	return p, nil
}

func (m *systemToolManager) D8(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolD8); ok {
		return p, nil
	}

	if jar := m.managedOrTermuxJar("d8.jar"); jar != "" {
		// The d8 package wrapper execs bare `java`; run the jar
		// through the resolved java instead. D8's entry point is a
		// class in the jar, not the jar manifest.
		java, err := ResolveJava(m.toolsDir)
		if err != nil {
			return "", fmt.Errorf("d8 not available: d8.jar found but java is not available: %w", err)
		}
		p := fmt.Sprintf("%s -cp %s com.android.tools.r8.D8", java, jar)
		m.cache.Set(toolD8, p)
		return p, nil
	}
	p, err := m.resolveTool(toolD8)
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

	m.cache.Set(toolD8, p)
	return p, nil
}

func (m *systemToolManager) R8(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolR8); ok {
		return p, nil
	}

	// R8 ships inside d8.jar: prefer the managed pinned jar, then
	// the Termux package jar (both run with the resolved java) over
	// the bin/r8 wrapper, which execs a bare `java` from the PATH.
	if jar := m.managedOrTermuxJar("d8.jar"); jar != "" {
		java, err := ResolveJava(m.toolsDir)
		if err != nil {
			return "", fmt.Errorf("r8 not available: d8.jar found but java is not available: %w", err)
		}
		p := fmt.Sprintf("%s -cp %s com.android.tools.r8.R8", java, jar)
		m.cache.Set(toolR8, p)
		return p, nil
	}
	p, err := m.resolveTool(toolR8)
	if err != nil {
		p, err = m.javaTool("r8.jar")
	}
	if err != nil {
		// R8 ships inside d8.jar; its manifest main class is D8, so R8
		// is launched by class name through -cp.
		jar, jarErr := m.resolveTool("d8.jar")
		if jarErr != nil {
			if d8, d8Err := m.resolveTool(toolD8); d8Err == nil {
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

	m.cache.Set(toolR8, p)
	return p, nil
}

func (m *systemToolManager) KotlinCompiler(_ context.Context) (string, error) {
	if p, ok := m.cache.Get(toolKotlinc); ok {
		return p, nil
	}

	p, err := m.resolveTool(toolKotlinc)
	if err != nil {
		return "", fmt.Errorf("kotlinc not available: %w", err)
	}

	m.cache.Set(toolKotlinc, p)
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
	p, err := resolveSDKJar(m.cfg, m.toolsDir, m.ensureAndroidJar)
	if err != nil {
		return "", err
	}
	m.cache.Set("sdk_jar", p)
	return p, nil
}

// Inspect is the read-only twin of the resolvers above: same
// precedence (managed pinned copy, then PATH/Termux locations), but
// it never repairs a managed script, never downloads and never
// writes. A managed script that cannot exec is reported as present
// at its path; the version probe in doctor is what says it does not
// run, and `tamk setup` is the repair path.
func (m *systemToolManager) Inspect(name string) ToolInspection {
	inspection := ToolInspection{Name: name}
	finish := func(path, reference string) ToolInspection {
		inspection.Present = path != ""
		inspection.Path = path
		inspection.Reference = reference
		if inspection.Reference == "" {
			inspection.Reference = path
		}
		inspection.Managed = path != "" && m.isManagedReference(path)
		return inspection
	}
	if IsJDKTool(name) || name == toolJavac {
		path, err := ResolveJDKTool(name, m.toolsDir)
		if err != nil {
			return inspection
		}
		return finish(path, path)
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
	switch name {
	case toolBundletool:
		if jar := m.managedToolInspect("bundletool.jar"); jar != "" {
			return finish(jar, jarReference(jar, ""))
		}
		if p := m.resolveToolInspect(toolBundletool); p != "" && !strings.HasSuffix(p, ".jar") {
			return finish(p, p)
		}
		if jar := m.javaToolInspect("bundletool.jar"); jar != "" {
			return finish(jar, jarReference(jar, ""))
		}
	case toolApkSigner:
		if jar := m.managedOrTermuxJarInspect("apksigner.jar"); jar != "" {
			return finish(jar, jarReference(jar, ""))
		}
		if p := m.resolveToolInspect(toolApkSigner); p != "" {
			if jar := m.managedSiblingJar(p, "apksigner.jar"); jar != "" {
				return finish(jar, jarReference(jar, ""))
			}
			return finish(p, p)
		}
		if jar := m.javaToolInspect("apksigner.jar"); jar != "" {
			return finish(jar, jarReference(jar, ""))
		}
	case toolD8, toolR8:
		class := "com.android.tools.r8.D8"
		if name == toolR8 {
			class = "com.android.tools.r8.R8"
		}
		if jar := m.managedOrTermuxJarInspect("d8.jar"); jar != "" {
			return finish(jar, jarReference(jar, class))
		}
		if p := m.resolveToolInspect(name); p != "" {
			if jar := m.managedSiblingJar(p, "d8.jar"); jar != "" {
				return finish(jar, jarReference(jar, class))
			}
			return finish(p, p)
		}
		jarName := "d8.jar"
		if name == toolR8 {
			jarName = "r8.jar"
		}
		if jar := m.javaToolInspect(jarName); jar != "" {
			return finish(jar, jarReference(jar, class))
		}
		if name == toolR8 {
			if jar := m.resolveToolInspect("d8.jar"); jar != "" {
				return finish(jar, jarReference(jar, class))
			}
		}
	default:
		if p := m.resolveToolInspect(name); p != "" {
			return finish(p, p)
		}
	}
	return inspection
}

// managedToolInspect is managedTool without the in-place script
// repair: inspection must not write.
func (m *systemToolManager) managedToolInspect(name string) string {
	if (name == toolAAPT2 || name == toolZipalign) && config.IsTermuxEnv() {
		return ""
	}
	candidates := []string{
		filepath.Join(m.toolsDir, name),
		filepath.Join(m.toolsDir, "bin", name),
		filepath.Join(m.toolsDir, "build-tools", name),
		filepath.Join(m.toolsDir, "build-tools", "lib", name),
		filepath.Join(m.toolsDir, toolKotlinc, "bin", name),
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

func (m *systemToolManager) managedOrTermuxJarInspect(jarName string) string {
	if jar := m.managedToolInspect(jarName); jar != "" {
		return jar
	}
	return m.termuxJar(jarName)
}

func (m *systemToolManager) javaToolInspect(jarName string) string {
	if jar := m.managedToolInspect(jarName); jar != "" {
		return jar
	}
	if jar := m.termuxJar(jarName); jar != "" {
		return jar
	}
	return m.resolveToolInspect(jarName)
}

// resolveToolInspect mirrors resolveTool precedence without the
// fallback warning and without repairing the managed copy.
func (m *systemToolManager) resolveToolInspect(name string) string {
	if IsJDKTool(name) {
		path, err := ResolveJDKTool(name, m.toolsDir)
		if err != nil {
			return ""
		}
		return path
	}
	managed := m.managedToolInspect(name)
	if managed != "" && scriptRuns(managed) {
		return managed
	}
	if p, err := findTool(name); err == nil && p != managed {
		return p
	}
	if prefix := config.TermuxPrefix(); prefix != "" {
		for _, c := range []string{
			filepath.Join(prefix, "opt", "kotlin", "bin", name),
			filepath.Join(prefix, "share", "java", name),
			filepath.Join(prefix, "bin", name),
		} {
			if info, err := os.Stat(c); err == nil && !info.IsDir() && c != managed {
				return c
			}
		}
	}
	return managed
}

// zipalignSupports16K probes the resolved zipalign copy for the
// "-P" capability (see ZipalignSupports16K). An unresolvable copy
// does not support it.
func (m *systemToolManager) zipalignSupports16K(ctx context.Context) bool {
	path, err := m.Zipalign(ctx)
	if err != nil {
		return false
	}
	return ZipalignSupports16K(ctx, path)
}
