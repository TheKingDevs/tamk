package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// buildEnvironment is everything a build needs beyond the project
// sources: resolved/downloaded artifacts, extracted AAR libraries,
// plain jars, and the compile SDK level the libraries require.
//
// Sources, in priority order:
//   - Compose projects: the pinned Compose graph (compose.go),
//     resolved and downloaded on first build, cached afterwards.
//   - Libraries installed with 'tamk libs install': jars and AARs
//     under TAMK_HOME/libs, for every project type. An installed AAR
//     whose file name matches a Compose graph artifact is skipped so
//     classes never duplicate.
type buildEnvironment struct {
	compose   bool
	webapp    bool
	artifacts []resolvedArtifact
	aarLibs   []*aarLibrary // shallow (direct) libraries first
	jarFiles  []string      // plain jars: installed + graph jars
	allFiles  []string      // every artifact file, for cache fingerprint
	sdk       compileSDK    // required compile SDK (major.minor)
}

func isComposeProject(project *entity.Project, projectPath string) bool {
	return project.UIFramework == entity.UIFrameworkCompose || projectUsesCompose(projectPath)
}

// requiredCompileSDK is the android.jar level a build must compile
// against: at least the project's targetSdk (manifest attributes such
// as dataExtractionRules only exist in platform jars at or above the
// level that introduced them), and higher when libraries require it.
func requiredCompileSDK(project *entity.Project, compose bool) compileSDK {
	sdk := compileSDK{Major: project.TargetSDK}
	if compose {
		sdk = maxCompileSDK(sdk, composeCompileSDK)
	}
	return sdk
}

func (uc *BuildProjectUseCase) prepareBuildEnvironment(ctx context.Context, project *entity.Project, projectPath string) (*buildEnvironment, error) {
	compose := isComposeProject(project, projectPath)
	env := &buildEnvironment{
		compose: compose,
		webapp:  project.Type == entity.ProjectTypeWebApp,
		sdk:     requiredCompileSDK(project, compose),
	}
	libMgr := NewLibraryManager(uc.cfg)

	graphFiles := map[string]bool{}
	// Pinned graphs, resolved only for the project kinds that need
	// them: Compose for Compose projects, androidx.browser (Custom
	// Tabs sign-in) for WebApps. Other kinds download nothing and
	// keep building fully offline.
	var roots []mavenCoordinate
	rootsLabel := ""
	if env.compose {
		roots, rootsLabel = composeRoots(), "Compose"
	} else if env.webapp {
		roots, rootsLabel = webAppRoots(), "WebApp (Custom Tabs)"
	}
	// Per-project dependencies are additional pinned roots. The
	// built-in roots stay first so an older project without the
	// field builds exactly as before, and a declared duplicate of a
	// built-in root is not resolved twice.
	seenRoots := map[string]bool{}
	for _, root := range roots {
		seenRoots[root.String()] = true
	}
	for _, declared := range project.Dependencies {
		coordinate, err := parseMavenCoordinate(declared)
		if err != nil {
			return nil, err
		}
		if !seenRoots[coordinate.String()] {
			roots = append(roots, coordinate)
			seenRoots[coordinate.String()] = true
		}
	}
	if len(project.Dependencies) > 0 && rootsLabel == "" {
		rootsLabel = "project"
	}
	if len(roots) > 0 {
		artifacts, err := ensureArtifacts(ctx, uc.cfg, roots)
		if err != nil {
			return nil, fmt.Errorf("prepare %s libraries (first build of this kind downloads them once, later builds reuse the cache): %w", rootsLabel, err)
		}
		env.artifacts = artifacts
		// Extraction is independent per artifact (atomic rename
		// into its cache dir), so it runs on the io pool; assembly
		// below stays in artifact order.
		extracted := make([]*aarLibrary, len(artifacts))
		if err := parallelFor(len(artifacts), currentBuildLimits().io, func(i int) error {
			artifact := artifacts[i]
			if !artifact.isAAR() {
				return nil
			}
			lib, err := extractAAR(artifactCachePath(uc.cfg, artifact),
				aarExtractDir(uc.cfg, artifact), artifact.Coordinate.String())
			if err != nil {
				return err
			}
			lib.Depth = artifact.Depth
			extracted[i] = lib
			return nil
		}); err != nil {
			return nil, err
		}
		for i, artifact := range artifacts {
			path := artifactCachePath(uc.cfg, artifact)
			env.allFiles = append(env.allFiles, path)
			graphFiles[artifact.File] = true
			if extracted[i] != nil {
				env.aarLibs = append(env.aarLibs, extracted[i])
			} else {
				env.jarFiles = append(env.jarFiles, path)
			}
		}
	}

	// Installed libraries (tamk libs install).
	for _, jar := range libMgr.JarPaths() {
		if graphFiles[filepath.Base(jar)] {
			continue
		}
		env.jarFiles = append(env.jarFiles, jar)
		env.allFiles = append(env.allFiles, jar)
	}
	var installedAARs []string
	for _, aarPath := range libMgr.AARPaths() {
		if !graphFiles[filepath.Base(aarPath)] {
			installedAARs = append(installedAARs, aarPath)
		}
	}
	installedLibs := make([]*aarLibrary, len(installedAARs))
	if err := parallelFor(len(installedAARs), currentBuildLimits().io, func(i int) error {
		aarPath := installedAARs[i]
		// Extraction cache keyed by content so replacing the installed
		// AAR cannot serve a stale extraction.
		sum, err := fileSHA256(aarPath)
		if err != nil {
			return err
		}
		dest := filepath.Join(cacheDir(uc.cfg), "aar-installed", sum[:16])
		lib, err := extractAAR(aarPath, dest, filepath.Base(aarPath))
		if err != nil {
			return err
		}
		lib.Depth = 1
		installedLibs[i] = lib
		return nil
	}); err != nil {
		return nil, err
	}
	for i, aarPath := range installedAARs {
		env.aarLibs = append(env.aarLibs, installedLibs[i])
		env.allFiles = append(env.allFiles, aarPath)
	}

	sort.SliceStable(env.aarLibs, func(i, j int) bool {
		return env.aarLibs[i].Depth < env.aarLibs[j].Depth
	})
	sort.Strings(env.jarFiles)
	sort.Strings(env.allFiles)
	for _, lib := range env.aarLibs {
		env.sdk = maxCompileSDK(env.sdk, lib.MinCompileSDK)
	}
	return env, nil
}

func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- installed library path from the libs directory listing
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// fingerprint covers everything outside the project that changes the
// artifact: library contents, the Compose root set and compile SDK.
func (env *buildEnvironment) fingerprint() string {
	parts := []string{jarsFingerprint(env.allFiles), fmt.Sprintf("sdk=%s", env.sdk)}
	if env.compose {
		parts = append(parts, "compose="+composeBOMVersion)
	}
	if env.webapp {
		parts = append(parts, "browser="+browserVersion, "webruntime="+webRuntimeVersion)
	}
	return strings.Join(parts, ":")
}

// classesJars returns every jar that must be on the compile classpath
// and in the DEX: plain jars plus each AAR's classes.jar/libs.
func (env *buildEnvironment) classesJars() []string {
	jars := append([]string(nil), env.jarFiles...)
	for _, lib := range env.aarLibs {
		jars = append(jars, lib.ClassesJars...)
	}
	return jars
}

// mergedManifestTree returns the app manifest merged with library
// manifests as a node tree, ready for the hardening policy in
// hardening.go. The caller serializes it into the scratch directory.
func (env *buildEnvironment) mergedManifestTree(projectPath string) (*manifestNode, error) {
	return env.mergedManifestTreeFor(projectPath, "")
}

func (env *buildEnvironment) mergedManifestTreeFor(projectPath, applicationPackage string) (*manifestNode, error) {
	manifestPath := filepath.Join(projectPath, "AndroidManifest.xml")
	appData, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read AndroidManifest.xml: %w", err)
	}
	merged, err := mergeManifestTreeForApplication(appData, env.aarLibs, applicationPackage)
	if err != nil {
		return nil, fmt.Errorf("merge library manifests: %w", err)
	}
	return merged, nil
}

// compileLibraryResources runs aapt2 compile over each AAR's res/
// directory. Results are cached inside the extraction directory: AAR
// contents are immutable per version, so the compiled form is too.
func (env *buildEnvironment) compileLibraryResources(ctx context.Context, aapt2Path string, run func(*exec.Cmd) ([]byte, error)) ([]string, error) {
	// Deepest libraries first: aapt2 overlay semantics give the last
	// conflicting resource precedence, and the app overlay is appended
	// after all libraries by the caller, so app > direct > transitive.
	// The compiles themselves are independent (one aapt2 per library,
	// cached in its extraction dir), so they run on the bounded
	// heavy pool; the returned order is the overlay order above,
	// never completion order.
	type job struct {
		lib      *aarLibrary
		compiled string
	}
	var jobs []job
	for i := len(env.aarLibs) - 1; i >= 0; i-- {
		lib := env.aarLibs[i]
		if lib.ResDir == "" || !dirHasFiles(lib.ResDir) {
			continue
		}
		jobs = append(jobs, job{lib, filepath.Join(lib.Dir, "compiled-res.zip")})
	}
	err := parallelFor(len(jobs), currentBuildLimits().heavy, func(i int) error {
		j := jobs[i]
		if fileExists(j.compiled) {
			return nil
		}
		// Unique tmp per process+job: another build compiling the
		// same cached library must not share the staging file.
		tmp := fmt.Sprintf("%s.tmp-%d-%d", j.compiled, os.Getpid(), i)
		defer os.Remove(tmp)
		cmd := exec.CommandContext(ctx, aapt2Path, "compile", "--dir", j.lib.ResDir, "-o", tmp)
		if out, err := run(cmd); err != nil {
			return fmt.Errorf("compile resources of %s: %s", j.lib.Label, stageCause(out, err))
		}
		if err := os.Rename(tmp, j.compiled); err != nil && !fileExists(j.compiled) {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	zips := make([]string, len(jobs))
	for i, j := range jobs {
		zips[i] = j.compiled
	}
	return zips, nil
}

func dirHasFiles(dir string) bool {
	found := false
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// linkArgs assembles the aapt2 link command shared by APK and AAB.
// Library resource zips and the app zip are overlays (-R) in
// increasing priority order so app resources win conflicts.
func (env *buildEnvironment) linkArgs(proto bool, sdkPath, manifestPath, outputPath, genDir, appResZip string, libResZips []string, assetsDirs []string, proguardOut, injectedResZip string, nonFinalIDs bool) []string {
	return env.linkArgsForPackage(proto, sdkPath, manifestPath, outputPath, genDir, appResZip, libResZips, assetsDirs, proguardOut, injectedResZip, nonFinalIDs, "", "")
}

func (env *buildEnvironment) linkArgsForPackage(proto bool, sdkPath, manifestPath, outputPath, genDir, appResZip string, libResZips []string, assetsDirs []string, proguardOut, injectedResZip string, nonFinalIDs bool, applicationPackage, sourcePackage string) []string {
	args := []string{"link"}
	if proto {
		args = append(args, "--proto-format")
	}
	args = append(args,
		"-I", sdkPath,
		"--manifest", manifestPath,
		"-o", outputPath,
		"--java", genDir,
	)
	if applicationPackage != "" && sourcePackage != "" && applicationPackage != sourcePackage {
		// The manifest keeps the source package, so R.java and
		// relative component names stay in the source package;
		// only the installed application id changes.
		args = append(args, "--rename-manifest-package", applicationPackage)
	}
	if nonFinalIDs {
		// Non-final R IDs: with final constants the compiler inlines
		// resource IDs as literals and the R8 resource shrinker cannot
		// see that e.g. a layout is referenced, so it removes it.
		args = append(args, "--non-final-ids")
	}
	if proguardOut != "" {
		// Keep rules for everything resources reference by name
		// (manifest components, custom views, layout onClick handlers).
		args = append(args, "--proguard", proguardOut)
	}
	if injectedResZip != "" {
		// Hardening resources at the lowest overlay priority: a project
		// resource with the same name wins.
		args = append(args, "-R", injectedResZip)
	}
	for _, assets := range assetsDirs {
		args = append(args, "-A", assets)
	}
	for _, zipPath := range libResZips {
		args = append(args, "-R", zipPath)
	}
	args = append(args, "-R", appResZip, "--auto-add-overlay")
	return args
}

// assetsDirs lists asset directories to package: the app's first, then
// each library's.
func (env *buildEnvironment) assetsDirs(appAssetsDir string) []string {
	var dirs []string
	if info, err := os.Stat(appAssetsDir); err == nil && info.IsDir() {
		dirs = append(dirs, appAssetsDir)
	}
	for _, lib := range env.aarLibs {
		if lib.AssetsDir != "" && dirHasFiles(lib.AssetsDir) {
			dirs = append(dirs, lib.AssetsDir)
		}
	}
	return dirs
}

// generateLibraryRClasses writes an R.java per library package into
// genDir, filtered to the symbols in the library's R.txt with final
// IDs from the app link. Must run after aapt2 link produced the app
// R.java.
func (env *buildEnvironment) generateLibraryRClasses(project *entity.Project, genDir string) error {
	if len(env.aarLibs) == 0 {
		return nil
	}
	appRPath := filepath.Join(genDir, filepath.FromSlash(strings.ReplaceAll(project.PackageName, ".", "/")), "R.java")
	appRData, err := os.ReadFile(appRPath)
	if err != nil {
		return fmt.Errorf("read generated app R.java: %w", err)
	}
	symbols := parseAppRJava(appRData)
	generated := map[string]bool{project.PackageName: true}
	for _, lib := range env.aarLibs {
		if lib.Package == "" || len(lib.RTxtData) == 0 || generated[lib.Package] {
			continue
		}
		generated[lib.Package] = true
		source, missing := generateLibraryRJava(lib.Package, lib.RTxtData, symbols)
		// R.txt includes transitive symbols the library may never
		// reference (renamed/removed in newer dependencies). Only
		// warn when the library bytecode actually names the field,
		// which would crash at runtime with NoSuchFieldError.
		for _, symbol := range missing {
			name := symbol[strings.LastIndex(symbol, "/")+1:]
			if libReferencesField(lib, name) {
				logger.Warn(fmt.Sprintf("The library %s uses the resource %s, which is not in the app; it may crash if that code runs", lib.Label, symbol))
			} else {
				logger.Debug(fmt.Sprintf("%s: R symbol %s not in final resources (unreferenced)", lib.Label, symbol))
			}
		}
		dest := filepath.Join(genDir, filepath.FromSlash(strings.ReplaceAll(lib.Package, ".", "/")), "R.java")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dest, []byte(source), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// jniEntries maps APK entry names (lib/<abi>/<name>.so) to library
// native libraries. Shallower libraries win name conflicts.
func (env *buildEnvironment) jniEntries() map[string]string {
	entries := map[string]string{}
	for _, lib := range env.aarLibs {
		if lib.JNIDir == "" {
			continue
		}
		_ = filepath.Walk(lib.JNIDir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".so") {
				return nil
			}
			rel, err := filepath.Rel(lib.JNIDir, path)
			if err != nil {
				return nil
			}
			entry := "lib/" + filepath.ToSlash(rel)
			if _, exists := entries[entry]; !exists {
				entries[entry] = path
			}
			return nil
		})
	}
	return entries
}

// consumerKeepRules concatenates AAR proguard.txt consumer rules for R8.
func (env *buildEnvironment) consumerKeepRules() string {
	var buf strings.Builder
	for _, lib := range env.aarLibs {
		if len(lib.ProguardData) > 0 {
			buf.WriteString("\n# consumer rules from " + lib.Label + "\n")
			buf.Write(lib.ProguardData)
			buf.WriteString("\n")
		}
	}
	return buf.String()
}

// withJDKEnv returns cmd with JAVA_HOME set from the resolved JDK
// when the environment does not already provide one. The kotlinc
// script locates Java through JAVA_HOME or a bare `java` on the
// PATH; inside Termux with a scrubbed PATH the JDK only exists in
// the JVM tree, so without this the compiler dies even though tamk
// resolved java fine.
func withJDKEnv(cmd *exec.Cmd, toolsDir string) *exec.Cmd {
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	if os.Getenv("JAVA_HOME") == "" {
		if home := tools.JDKHome(toolsDir); home != "" {
			env = append(env, "JAVA_HOME="+home)
		}
	}
	// The kotlinc script defaults to a 512 MB heap, which leaves no
	// headroom for a Compose compile on a phone. Give it the same
	// RAM-sized heap as the jar tools, capped at 1 GiB, unless the
	// user already configured JAVA_OPTS.
	if os.Getenv("JAVA_OPTS") == "" {
		heap := javaHeapMB(totalRAMMB())
		if heap > 1024 {
			heap = 1024
		}
		env = append(env, fmt.Sprintf("JAVA_OPTS=-Xmx%dm", heap))
	}
	cmd.Env = env
	return cmd
}

// kotlincArgv turns the resolved compiler into argv. On Windows the
// launcher is kotlinc.bat, and cmd.exe mangles arguments carrying
// the classpath separator, so the compiler runs through java and
// its own jar instead — same compiler, no shell in between.
func kotlincArgv(kotlincPath, toolsDir string) []string {
	if !strings.HasSuffix(strings.ToLower(kotlincPath), ".bat") {
		return []string{kotlincPath}
	}
	jar := filepath.Join(filepath.Dir(filepath.Dir(kotlincPath)), "lib", "kotlin-compiler.jar")
	java, err := tools.ResolveJava(toolsDir)
	if err != nil || !fileExists(jar) {
		return []string{kotlincPath}
	}
	return []string{java, javaHeapArg(), "-cp", jar, "org.jetbrains.kotlin.cli.jvm.K2JVMCompiler"}
}

// findJavac locates javac (needed to compile generated R.java files;
// kotlinc reads Java sources for symbols but emits no bytecode for
// them, so library R classes would be missing from the DEX). It goes
// through the same JDK resolver as keytool/java so a JDK that only
// exists under JAVA_HOME or the Termux JVM directory is still found.
func findJavac() string {
	path, err := tools.ResolveJavac("")
	if err != nil {
		return ""
	}
	return path
}

// compileRClasses compiles every R.java under genDir into objDir.
// Returns false when there is nothing to compile or no javac is
// available (the caller decides whether that is fatal).
func compileRClasses(ctx context.Context, genDir, objDir, sdkPath string, run func(*exec.Cmd) ([]byte, error)) (bool, error) {
	var sources []string
	_ = filepath.Walk(genDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && filepath.Base(path) == "R.java" {
			sources = append(sources, path)
		}
		return nil
	})
	if len(sources) == 0 {
		return false, nil
	}
	javac := findJavac()
	logger.Debug(fmt.Sprintf("R classes: %d source(s) under %s, javac %q", len(sources), genDir, javac))
	if javac == "" {
		return false, nil
	}
	sort.Strings(sources)
	args := []string{"-cp", sdkPath, "-d", objDir, "-source", "17", "-target", "17", "-nowarn"}
	args = append(args, sources...)
	if out, err := run(exec.CommandContext(ctx, javac, args...)); err != nil {
		return false, fmt.Errorf("compile generated R classes: %s", stageCause(out, err))
	}
	return true, nil
}

// libReferencesField reports whether any class in the library's jars
// names the given field (constant-pool UTF8 entries are plain bytes).
func libReferencesField(lib *aarLibrary, field string) bool {
	needle := []byte(field)
	for _, jar := range lib.ClassesJars {
		reader, err := zip.OpenReader(jar)
		if err != nil {
			continue
		}
		for _, f := range reader.File {
			if !strings.HasSuffix(f.Name, ".class") {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(rc, 16<<20))
			rc.Close()
			if err == nil && bytes.Contains(data, needle) {
				reader.Close()
				return true
			}
		}
		reader.Close()
	}
	return false
}
