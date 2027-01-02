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
	"strconv"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/bundled"
	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/repository"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/errors"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

func artifactFilename(project *entity.Project, env, ext string) string {
	// Defense in depth (config Load already validates): the artifact name
	// must always be a plain file name, never a path.
	slug := strings.ToLower(strings.ReplaceAll(project.Name, " ", "-"))
	slug = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, slug)
	version := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			return r
		}
		return '-'
	}, project.Version)
	return filepath.Base(fmt.Sprintf("%s-%s-%s.%s", slug, version, env, ext))
}

func apkFilename(project *entity.Project, env string) string {
	return artifactFilename(project, env, "apk")
}

func aabFilename(project *entity.Project, env string) string {
	return artifactFilename(project, env, "aab")
}

// toolArgv turns a tool reference into argv. Tool managers return either a
// plain executable path, "<java> -jar <jar>", or "<java> -cp <jar> <class>"
// (R8 shares the d8.jar artifact, whose manifest main class is D8, so R8 is
// launched by class name). Splitting on the separators (instead of
// whitespace) keeps paths containing spaces intact.
func toolArgv(tool string) []string {
	if java, rest, ok := strings.Cut(tool, " -classpath "); ok {
		if i := strings.LastIndex(rest, " "); i >= 0 {
			return []string{java, javaHeapArg(), "-classpath", rest[:i], rest[i+1:]}
		}
	}
	if java, rest, ok := strings.Cut(tool, " -cp "); ok {
		// The class name is the final token and never contains spaces;
		// the jar path before it may.
		if i := strings.LastIndex(rest, " "); i >= 0 {
			return []string{java, javaHeapArg(), "-cp", rest[:i], rest[i+1:]}
		}
	}
	if java, jar, ok := strings.Cut(tool, " -jar "); ok {
		return []string{java, javaHeapArg(), "-jar", jar}
	}
	return []string{tool}
}

// javaHeapArg sizes the heap for jar-based build tools (R8/D8 above
// all). The JVM default is 25% of RAM: on a 4 GB phone that is a
// 1 GiB heap for an R8 Compose run measured at ~1.3 GB RSS, which
// means GC thrashing or an OOM/LMKD kill minutes into the build.
// Half the RAM, capped at 2 GiB so a weak device is not pushed into
// the low-memory killer, floored at 512 MiB.
func javaHeapArg() string {
	return fmt.Sprintf("-Xmx%dm", javaHeapMB(totalRAMMB()))
}

func javaHeapMB(totalMB int) int {
	if totalMB <= 0 {
		return 2048
	}
	heap := totalMB / 2
	if heap > 2048 {
		heap = 2048
	}
	if heap < 512 {
		heap = 512
	}
	return heap
}

// totalRAMMB reads MemTotal from /proc/meminfo (Linux and Android).
// It returns 0 where that is unavailable; callers then use the cap.
func totalRAMMB() int {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, err := strconv.Atoi(fields[1])
				if err == nil {
					return kb / 1024
				}
			}
		}
	}
	return 0
}

// buildDexArgs assembles D8/R8 arguments. Library jars are program inputs,
// not --lib references: --lib only tells the dexer the classes exist, it
// does not put them in the DEX, which produced APKs that referenced the
// Kotlin runtime without shipping it. Only android.jar (provided by the
// platform at runtime) stays a --lib.
//
// Release (the default) is R8 in full mode: --release with the generated
// keep rules, mapping written outside the package, and resource
// shrinking over the aapt2-linked package. Debug is D8 with debug info
// and no shrinking or renaming, only when explicitly requested.
func buildDexArgs(debug bool, sdkPath, outputDir, minAPI, pgConf, mapOutput, metadataOutput, resourceIn, resourceOut string, classFiles, libJars []string) []string {
	args := []string{"--lib", sdkPath, "--output", outputDir, "--min-api", minAPI}
	if debug {
		args = append(args, "--debug")
	} else {
		// Generic SourceFile instead of the default r8-map-id string;
		// debug info is stripped from the DEX after R8 (dex_strip.go).
		args = append(args, "--release", "--source-file-template", "SourceFile")
		if pgConf != "" {
			args = append(args, "--pg-conf", pgConf)
		}
		if mapOutput != "" {
			args = append(args, "--pg-map-output", mapOutput)
		}
		if metadataOutput != "" {
			// R8 build metadata (r8.json): the optimization stats
			// Play reads from the bundle. Only requested when the
			// resolved R8 supports the option (probed with the
			// version log) and an AAB target will carry it.
			args = append(args, "--build-metadata-output", metadataOutput)
		}
		if resourceIn != "" && resourceOut != "" {
			args = append(args, "--android-resources", resourceIn, resourceOut)
		}
	}
	args = append(args, classFiles...)
	args = append(args, libJars...)
	return args
}

// kotlinStdlibJar locates kotlin-stdlib.jar in the Kotlin distribution that
// provides kotlinc (<dist>/bin/kotlinc, <dist>/lib/kotlin-stdlib.jar).
// Package layouts link the compiler into a shared bin directory (the
// Termux kotlin package links $PREFIX/bin/kotlinc into
// $PREFIX/opt/kotlin/bin), so the link must be resolved first: relative
// to the unresolved link the candidate is $PREFIX/lib/kotlin-stdlib.jar,
// which does not exist, and the stdlib silently stayed out of the DEX —
// the APK built, installed, and crashed on launch with
// NoClassDefFoundError for kotlin/jvm/internal/Intrinsics.
func kotlinStdlibJar(kotlincPath string) string {
	if resolved, err := filepath.EvalSymlinks(kotlincPath); err == nil {
		kotlincPath = resolved
	}
	binDir := filepath.Dir(kotlincPath)
	candidates := []string{
		filepath.Join(filepath.Dir(binDir), "lib", "kotlin-stdlib.jar"),
		filepath.Join(binDir, "..", "share", "kotlin", "lib", "kotlin-stdlib.jar"),
		filepath.Join(binDir, "..", "lib", "kotlin", "lib", "kotlin-stdlib.jar"),
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return filepath.Clean(candidate)
		}
	}
	return ""
}

// dexInputJars returns the jars that must be dexed into the APK: every
// library jar, plus the Kotlin standard library from the compiler
// distribution when the user has not installed one explicitly. Kotlin code
// always references the runtime (Intrinsics, Metadata), so an APK without
// it crashes on launch; a missing stdlib is a build error, never a silent
// omission.
func dexInputJars(installed []string, kotlincPath string) ([]string, error) {
	return dexInputJarsFor(installed, kotlincPath, true)
}

// dexInputJarsFor is dexInputJars with the language decision: a
// Java-only build ships no Kotlin runtime unless the project
// installed one as an explicit dependency.
func dexInputJarsFor(installed []string, kotlincPath string, needsKotlin bool) ([]string, error) {
	jars := append([]string(nil), installed...)
	if !needsKotlin {
		return jars, nil
	}
	for _, jar := range jars {
		if strings.HasPrefix(filepath.Base(jar), "kotlin-stdlib") {
			return jars, nil
		}
	}
	stdlib := kotlinStdlibJar(kotlincPath)
	if stdlib == "" {
		return nil, fmt.Errorf("the Kotlin standard library was not found next to the compiler (%s); the app would crash on launch without it — run 'tamk setup' to repair the build tools", kotlincPath)
	}
	return append(jars, stdlib), nil
}

// jarsFingerprint hashes jar paths and contents so installing, removing or
// replacing a library invalidates the incremental build cache. The project
// hash alone only covers project sources, so a new library used to report
// "Nothing changed" and keep the old APK.
func jarsFingerprint(jars []string) string {
	sorted := append([]string(nil), jars...)
	sort.Strings(sorted)
	// Hash each jar on the io pool (a Compose graph is ~60 jars),
	// then combine in sorted order: same input, same fingerprint,
	// regardless of completion order.
	sums := make([]string, len(sorted))
	_ = parallelFor(len(sorted), currentBuildLimits().io, func(i int) error {
		f, err := os.Open(sorted[i]) // #nosec G304 -- jar paths come from the installed-libs directory listing
		if err != nil {
			sums[i] = "missing"
			return nil
		}
		defer f.Close()
		hasher := sha256.New()
		_, _ = io.Copy(hasher, f)
		sums[i] = hex.EncodeToString(hasher.Sum(nil))
		return nil
	})
	hasher := sha256.New()
	for i, jar := range sorted {
		hasher.Write([]byte(filepath.Base(jar)))
		hasher.Write([]byte{0})
		hasher.Write([]byte(sums[i]))
		hasher.Write([]byte{0})
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// dexFiles lists the DEX outputs in a directory (classes.dex,
// classes2.dex, ... when the method count forces multidex).
func dexFiles(dir string) []string {
	matches, _ := filepath.Glob(filepath.Join(dir, "classes*.dex"))
	sort.Strings(matches)
	return matches
}

// serviceEntries maps META-INF/services registrations from the dexer
// output directory to package entry names. Only services are
// packaged: licenses, version files, proguard rules and Kotlin
// builtins the dexer copies out of library jars stay out.
func serviceEntries(dexDir string) map[string]string {
	entries := map[string]string{}
	servicesDir := filepath.Join(dexDir, "META-INF", "services")
	files, err := os.ReadDir(servicesDir)
	if err != nil {
		return entries
	}
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		entries["META-INF/services/"+f.Name()] = filepath.Join(servicesDir, f.Name())
	}
	return entries
}

// resolveKeystorePath finds the keystore: project-local first, then fallback to config.
// extractMinSdkVersion reads the minSdkVersion from AndroidManifest.xml.
func extractMinSdkVersion(manifestPath string) string {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return "21"
	}
	content := string(data)

	idx := strings.Index(content, "minSdkVersion")
	if idx == -1 {
		return "21"
	}
	rest := content[idx:]
	start := strings.IndexAny(rest, "\"")
	if start == -1 {
		return "21"
	}
	rest = rest[start+1:]
	end := strings.IndexAny(rest, "\"")
	if end == -1 {
		return "21"
	}
	value := rest[:end]
	// The value is passed to aapt2/d8 as an argument; only digits pass.
	for _, r := range value {
		if r < '0' || r > '9' {
			return "21"
		}
	}
	if value == "" {
		return "21"
	}
	return value
}

func resolveKeystorePath(projectPath, cfgKeystore string) string {
	keystorePath := filepath.Join(projectPath, "secret", "project.keystore")
	if _, err := os.Stat(keystorePath); os.IsNotExist(err) {
		return cfgKeystore
	}
	return keystorePath
}

// validateKeystorePassword verifies the keystore password before build starts.
// Returns nil if valid, error if invalid or keystore not found.
func validateKeystorePassword(ctx context.Context, toolsDir, keystorePath, password string) error {
	if _, err := os.Stat(keystorePath); os.IsNotExist(err) {
		return fmt.Errorf("keystore not found at %s: %w", keystorePath, errors.ErrKeystoreNotFound)
	}

	if password == "" {
		return fmt.Errorf("keystore password required: enter it at the prompt, or pass --password")
	}

	// Resolve keytool through the JDK resolver: a missing JDK is not
	// a wrong password and must not be reported as one.
	keytoolPath, err := tools.ResolveKeytool(toolsDir)
	if err != nil {
		return err
	}
	// Use keytool to verify password by listing keystore contents.
	// Bounded so a hung keytool cannot stall the build forever.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, keytoolPath, "-list", // #nosec G204 -- keytool resolved by the JDK resolver, fixed argv, password via env
		"-keystore", keystorePath,
		"-storepass:env", "TAMK_KS_PASS",
		"-noprompt",
	)
	cmd.Env = append(os.Environ(), "TAMK_KS_PASS="+password)
	output, err := cmd.CombinedOutput()
	if err != nil {
		logger.Debug(fmt.Sprintf("Keystore validation failed: %s", stageCause(output, err)))
		return errors.ErrKeystoreInvalidPass
	}

	// Verify we actually got a valid response
	if !strings.Contains(string(output), "Keystore type") && !strings.Contains(string(output), "Entry count") {
		logger.Debug(fmt.Sprintf("Keystore validation failed: unexpected output: %s", string(output)))
		return errors.ErrKeystoreInvalidPass
	}

	return nil
}

// validateProjectPassword checks a password against the project's
// keystore without building anything, so a dev session can settle
// its password once at start instead of failing on the first edit.
func (uc *BuildProjectUseCase) validateProjectPassword(ctx context.Context, projectPath, password string) error {
	keystorePath := resolveKeystorePath(projectPath, uc.cfg.Keystore)
	return validateKeystorePassword(ctx, uc.cfg.ToolsDir, keystorePath, password)
}

type BuildProjectUseCase struct {
	cfg       *config.Config
	buildRepo repository.BuildRepository
	projRepo  repository.ProjectRepository
	tools     tools.ToolManager
	// siteIconFetcher overrides the site icon fetcher in tests
	// (local fixtures); nil means the production fetcher with the
	// SSRF guard on.
	siteIconFetcher *siteIconFetcher
}

func NewBuildProjectUseCase(
	cfg *config.Config,
	buildRepo repository.BuildRepository,
	projRepo repository.ProjectRepository,
) *BuildProjectUseCase {
	toolMgr := tools.New(tools.ConfigFor(cfg))

	return &BuildProjectUseCase{
		cfg:       cfg,
		buildRepo: buildRepo,
		projRepo:  projRepo,
		tools:     toolMgr,
	}
}

// checkBuildable rejects project kinds the APK pipeline cannot build, with
// the command that does work, before keystore or tool checks run.
func checkBuildable(project *entity.Project, projectPath string) error {
	if project.Type == entity.ProjectTypeConsole {
		return fmt.Errorf("console projects do not produce an APK: run it with 'tamk run' instead of 'tamk build'")
	}
	return nil
}

// buildToolNames lists the external tools a build needs: the JDK,
// the native packaging tools, the Kotlin compiler and the dexer/
// signer jars. Release builds dex with R8, debug builds with D8;
// AAB targets additionally need bundletool. zipalign is part of
// every APK build, so it is preflighted too instead of being
// discovered after signing.
// buildToolNamesFor lists the tools for a concrete project: the
// Kotlin compiler is only required when Kotlin sources (or the
// Compose/WebApp runtime, or Guardian) participate; javac is always
// required (generated R classes, and Java sources when present).
// An empty projectPath keeps the historical full list.
func buildToolNamesFor(projPath string, project *entity.Project, guardian, debug bool, targets []entity.BuildTarget) []string {
	names := []string{toolKeytool, toolJava, toolJavac, toolAAPT2, toolZipalign, toolApkSigner}
	if projPath == "" || project == nil || projectNeedsKotlin(project, projPath, guardian) {
		names = append(names, toolKotlinc)
	}
	if debug {
		names = append(names, toolD8)
	} else {
		names = append(names, toolD8, toolR8)
	}
	for _, target := range targets {
		if target == entity.BuildTargetAAB {
			names = append(names, toolBundletool)
		}
	}
	return names
}

// MissingBuildToolsFor lists the build tools this build needs that
// are not usable on this device, in catalog order, so the CLI can
// offer to install them before asking for the keystore password.
// It only resolves paths — no downloads, no installs. Scoped to a
// concrete project folder, so a Java-only project is not told to
// install the Kotlin compiler it will never run.
func (uc *BuildProjectUseCase) MissingBuildToolsFor(ctx context.Context, projPath string, guardian, debug bool, targets []entity.BuildTarget) []tools.MissingTool {
	var project *entity.Project
	if projPath != "" {
		project, _ = uc.projRepo.Load(ctx, projPath)
	}
	return tools.CheckMissing(ctx, uc.tools, buildToolNamesFor(projPath, project, guardian, debug, targets))
}

// DownloadMissingBuildTools downloads the named tools tamk can fetch
// into the managed tools directory (see tools.DownloadMissingTools).
func (uc *BuildProjectUseCase) DownloadMissingBuildTools(ctx context.Context, names []string) error {
	return uc.tools.DownloadMissingTools(ctx, names)
}

// PreflightBuildToolsFor fails with one short, actionable block
// when build tools are missing, for explicit targets.
func (uc *BuildProjectUseCase) PreflightBuildToolsFor(ctx context.Context, debug bool, targets []entity.BuildTarget) error {
	return uc.PreflightBuildToolsForProject(ctx, "", false, debug, targets)
}

// PreflightBuildToolsForProject is PreflightBuildToolsFor scoped to
// one project folder (see MissingBuildToolsFor).
func (uc *BuildProjectUseCase) PreflightBuildToolsForProject(ctx context.Context, projPath string, guardian, debug bool, targets []entity.BuildTarget) error {
	if missing := uc.MissingBuildToolsFor(ctx, projPath, guardian, debug, targets); len(missing) > 0 {
		return fmt.Errorf("%s", tools.MissingGuidance(missing))
	}
	return nil
}

// projectUsesCompose detects Compose sources in projects created before the
// framework was recorded in tamk.config.
func projectUsesCompose(projectPath string) bool {
	found := false
	kotlinDir := filepath.Join(projectPath, "src", "main", "kotlin")
	_ = filepath.Walk(kotlinDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".kt") {
			return nil
		}
		data, err := os.ReadFile(path) // #nosec G304,G122 -- path comes from walking the project's own kotlin sources
		if err == nil && strings.Contains(string(data), "androidx.compose") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

type BuildInput struct {
	ProjectPath string
	Password    string
	Targets     []entity.BuildTarget
	Guardian    bool // Enable Guardian security protection (security templates; never rewrites project assets)
	// Debug builds a debuggable, unobfuscated APK for the developer's
	// own device. It is never the default: without it, every build is
	// a hardened distribution (release) build.
	Debug bool
	// Optimize is kept for CLI compatibility. Release builds are
	// always optimized and obfuscated now, so the flag is a no-op.
	Optimize bool
	// Parallel skips the build governor: this build runs even when
	// other builds are already running on the device. The default
	// queues heavy builds so several at once do not freeze it.
	Parallel bool
	// Profile names a build profile from tamk.config (development,
	// staging, production, debug, release, or a custom profile).
	Profile string
	// Locked refuses the build when tamk.lock.json is missing or
	// the resolved dependencies differ from it, instead of
	// updating the lock. This is the CI mode: inputs either match
	// the checked-in lock byte for byte or the build stops.
	Locked bool
	// resolved is filled by FullBuild from Profile; unexported so a
	// caller cannot forge a profile the config did not declare.
	resolved         entity.ResolvedBuildProfile
	keystoreOverride string
	startedAt        time.Time
	cacheHit         bool
}

// buildEnvName is the artifact suffix for the build mode.
func buildEnvName(debug bool) string {
	if debug {
		return "debug"
	}
	return "release"
}

func (input BuildInput) artifactEnvName() string {
	if input.resolved.Name != "" && input.resolved.Name != "debug" && input.resolved.Name != "release" {
		return input.resolved.Name
	}
	return buildEnvName(input.Debug)
}

func (input BuildInput) applicationPackage(project *entity.Project) string {
	return project.PackageName + input.resolved.PackageSuffix
}

func (input BuildInput) versionName(project *entity.Project) string {
	return project.Version + input.resolved.VersionNameSuffix
}

func parseProfileTarget(target string) []entity.BuildTarget {
	switch target {
	case "aab":
		return []entity.BuildTarget{entity.BuildTargetAAB}
	case "apk,aab":
		return []entity.BuildTarget{entity.BuildTargetAPK, entity.BuildTargetAAB}
	default:
		return []entity.BuildTarget{entity.BuildTargetAPK}
	}
}

func (uc *BuildProjectUseCase) FullBuild(ctx context.Context, input BuildInput) (*entity.BuildResult, error) {
	// R8 full mode over a large library graph (Compose) takes
	// minutes, and APK+AAB share one compile (see buildPlan).
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	input.startedAt = time.Now()

	if !uc.projRepo.Exists(ctx, input.ProjectPath) {
		return nil, fmt.Errorf("no project found at %s", input.ProjectPath)
	}

	project, err := uc.projRepo.Load(ctx, input.ProjectPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load project: %w", err)
	}

	if err := checkBuildable(project, input.ProjectPath); err != nil {
		return nil, err
	}
	profile, err := project.ResolveBuildProfile(input.Profile, input.Debug)
	if err != nil {
		return nil, err
	}
	input.resolved = profile
	input.Debug = profile.Debug
	if profile.Guardian {
		input.Guardian = true
	}
	if len(input.Targets) == 0 && profile.Target != "" {
		input.Targets = parseProfileTarget(profile.Target)
	}
	if profile.Keystore != "" {
		input.keystoreOverride = filepath.Join(input.ProjectPath, filepath.FromSlash(profile.Keystore))
	}

	if input.Password != "" && len(input.Password) < 6 {
		return nil, fmt.Errorf("keystore password too short (minimum 6 characters)")
	}

	// Tool preflight before password validation, hashing and library
	// downloads: a missing JDK/aapt2/kotlinc must fail in seconds
	// with the install command, not after minutes of preparation.
	if err := uc.PreflightBuildToolsForProject(ctx, input.ProjectPath, input.Guardian, input.Debug, input.Targets); err != nil {
		return nil, err
	}

	// A site icon follows web_url: editing the URL in tamk.config
	// and rebuilding fetches the new site's icon before hashing, so
	// the new artwork is what gets packaged (and cached). Local,
	// default and unrecorded icons are never touched.
	uc.refreshSiteIconIfURLChanged(ctx, project, input.ProjectPath)

	// Validate keystore password before starting build
	keystorePath := resolveKeystorePath(input.ProjectPath, uc.cfg.Keystore)
	if input.keystoreOverride != "" {
		keystorePath = input.keystoreOverride
	}
	if err := validateKeystorePassword(ctx, uc.cfg.ToolsDir, keystorePath, input.Password); err != nil {
		return nil, err
	}

	projectHash, err := uc.buildRepo.CalculateProjectHash(ctx, input.ProjectPath)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate hash: %w", err)
	}
	// Resolve/download libraries before hashing: the cache key must
	// cover everything that changes the artifact, not just project
	// sources. First Compose build downloads the pinned graph here;
	// later builds reuse the cache and stay offline.
	env, err := uc.prepareBuildEnvironment(ctx, project, input.ProjectPath)
	if err != nil {
		return nil, err
	}
	// 16 KB page alignment is decided here, on the libraries that
	// will actually be packaged, before the cache can approve a
	// previous artifact and before the heavy stages run.
	if err := uc.preflightPageAlignmentInput(ctx, project, input, env); err != nil {
		return nil, err
	}
	if input.Locked {
		lock, err := buildProjectLock(uc.cfg, env)
		if err != nil {
			return nil, err
		}
		if err := verifyExistingLock(input.ProjectPath, lock); err != nil {
			return nil, err
		}
	}
	// The expected signer is embedded in release builds, so it is part
	// of the cache key: swapping the keystore must rebuild.
	var fingerprints []string
	if !input.Debug {
		fingerprints, err = keystoreCertFingerprints(ctx, uc.cfg.ToolsDir, keystorePath, input.Password)
		if err != nil {
			return nil, err
		}
	}
	envName := input.artifactEnvName()
	// The cache key covers the config fields that change the
	// package (web_url above all: editing it in tamk.config and
	// rebuilding must not report "Nothing changed" with the old
	// site inside) and, for WebApps, the asset key identity.
	currentHash := projectHash + ":" + env.fingerprint() +
		fmt.Sprintf(":mode=%s:guardian=%v:hardening=%s:pagealign=1:java=1:signer=%s:config=%s",
			envName, input.Guardian, hardeningVersion, fingerprintKey(fingerprints),
			configFingerprint(project)+":"+profileFingerprint(input.resolved))
	if project.Type == entity.ProjectTypeWebApp && !input.Debug {
		// Create the asset key before hashing when local assets
		// will be encrypted, so the first build's cache key already
		// names the key it used instead of forcing one extra
		// rebuild on the second invocation.
		if dirHasFiles(filepath.Join(input.ProjectPath, "src", "main", "assets")) {
			if _, err := loadOrCreateWebAssetKey(input.ProjectPath); err != nil {
				return nil, err
			}
		}
		currentHash += ":webkey=" + webAssetKeyFingerprint(input.ProjectPath)
	}

	mustRecompile, err := uc.buildRepo.MustRecompile(ctx, input.ProjectPath, currentHash)
	if err == nil && !mustRecompile {
		allExist := true
		targets := input.Targets
		if len(targets) == 0 {
			targets = []entity.BuildTarget{entity.BuildTargetAPK}
		}
		for _, t := range targets {
			switch t {
			case entity.BuildTargetAPK:
				p := filepath.Join(input.ProjectPath, apkFilename(project, envName))
				if _, err := os.Stat(p); err != nil {
					allExist = false
					logger.Warn(fmt.Sprintf("The previous APK (%s) is missing, building it again", config.DisplayPath(p)))
				}
			case entity.BuildTargetAAB:
				p := filepath.Join(input.ProjectPath, aabFilename(project, envName))
				if _, err := os.Stat(p); err != nil {
					allExist = false
					logger.Warn(fmt.Sprintf("The previous app bundle (%s) is missing, building it again", config.DisplayPath(p)))
				}
			}
		}
		if allExist {
			logger.Info("Nothing changed: your app is already up to date")
			result := &entity.BuildResult{Success: true}
			for _, t := range targets {
				switch t {
				case entity.BuildTargetAPK:
					result.APKPath = filepath.Join(input.ProjectPath, apkFilename(project, envName))
				case entity.BuildTargetAAB:
					result.AABPath = filepath.Join(input.ProjectPath, aabFilename(project, envName))
				}
			}
			input.cacheHit = true
			uc.writeBuildArtifacts(project, input, env, result)
			return result, nil
		}
	}

	// Apply Guardian security if enabled
	if input.Guardian {
		applyGuardian(project, input.ProjectPath)
	}

	// Governor: the heavy stage (kotlinc/R8/aapt2) is what freezes
	// a device when several builds run at once, so it is admitted
	// by slot and queued fairly; hashing, downloads and cache hits
	// above never wait. --parallel / TAMK_FORCE_PARALLEL=1 opts out.
	if !input.Parallel && !forceParallelBuilds() {
		governor := newBuildGovernor(uc.cfg.TAMKHome, currentBuildLimits())
		lease, err := governor.acquire(ctx, project.Name)
		if err != nil {
			return nil, err
		}
		defer lease.release()
	}
	result := uc.executeBuild(ctx, project, input, env, fingerprints)
	if result.Success {
		uc.writeBuildArtifacts(project, input, env, result)
		if err := uc.buildRepo.SaveCache(ctx, input.ProjectPath, &entity.BuildCache{Hash: currentHash}); err != nil {
			logger.Debug(fmt.Sprintf("Failed to save build cache: %v", err))
		}
	}

	return result, nil
}

// applyGuardian turns on the Guardian security configuration for
// one build. It never writes to the project tree.
func applyGuardian(project *entity.Project, projectPath string) {
	logger.Step("Applying extra protection...")

	// Guardian does not encrypt project assets. The previous
	// implementation overwrote src/main/assets/** in place
	// with ciphertext and nothing in the shipped app could
	// decrypt it back: the user's sources were destroyed and
	// the packaged assets were unreadable. Encrypting only a
	// staging copy would fix the source loss but still ship
	// assets no runtime can read, so asset encryption stays
	// off until a runtime decryptor exists for these project
	// types. WebApp local assets are the exception: the
	// release pipeline encrypts a staged copy and the WebApp
	// runtime decrypts it (see webapp_runtime.go); project
	// sources are never written either way.
	if project.Type == entity.ProjectTypeWebApp {
		logger.Debug("WebApp local assets are encrypted by the distribution build from a staged copy; project sources are never modified")
	} else if dirHasFiles(filepath.Join(projectPath, "src", "main", "assets")) {
		logger.Warn("Guardian: app files are packaged as-is; asset encryption is not applied to this project type because the app has no runtime decryption for them yet")
	}

	// Guardian is a library the app must start itself: tamk
	// compiles the security modules in, but never inserts the
	// call that turns them on. Say so plainly when no project
	// source makes that call, instead of letting a --guardian
	// build look protected when nothing runs at runtime.
	if !guardianWired(projectPath) {
		logger.Warn("Guardian: the security modules are compiled into the app but are not started by any project source, so they provide no runtime protection yet; call RASPSecurityModule.start(this) or GuardianBridge.initialize(this) from MainActivity.onCreate to enable them")
	}
}

// guardianWired reports whether the project's own Kotlin/Java
// sources start Guardian. The injected security templates never
// count: they reference each other (RASPSecurityModule.start calls
// GuardianBridge.initialize internally, and its doc comment shows
// the start call), so counting them would report every --guardian
// build as wired even when the app never turns protection on.
func guardianWired(projectPath string) bool {
	injected := make(map[string]bool, len(securityTemplates))
	for _, tmpl := range securityTemplates {
		injected[strings.TrimSuffix(tmpl, ".tmpl")] = true
	}
	wired := false
	for _, root := range []string{"kotlin", "java"} {
		if wired {
			break
		}
		dir := filepath.Join(projectPath, "src", "main", root)
		srcRoot, err := os.OpenRoot(dir)
		if err != nil {
			continue
		}
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			switch strings.ToLower(filepath.Ext(path)) {
			case ".kt", ".java":
			default:
				return nil
			}
			if injected[filepath.Base(path)] {
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return nil
			}
			data, err := srcRoot.ReadFile(rel)
			if err != nil {
				return nil
			}
			if strings.Contains(string(data), "RASPSecurityModule.start") ||
				strings.Contains(string(data), "GuardianBridge.initialize") {
				wired = true
				return filepath.SkipAll
			}
			return nil
		})
		_ = srcRoot.Close()
	}
	return wired
}

// AssetsOnlyBuild repackages the current local web assets into a
// dev APK based on the last full build, without recompiling code.
// Only an internal WebApp has local assets to swap: external
// WebApps and other kinds fail with the command that does work.
// When the base APK is a distribution build, its assets are
// encrypted, so the swapped-in assets are re-encrypted with the
// project key (secret/web-assets.key) the installed runtime
// carries; a debug base gets plain assets, matching its runtime.
func (uc *BuildProjectUseCase) AssetsOnlyBuild(ctx context.Context, input BuildInput) (*entity.BuildResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	project, err := uc.projRepo.Load(ctx, input.ProjectPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load project: %w", err)
	}
	if project.Type != entity.ProjectTypeWebApp {
		return nil, fmt.Errorf("assets-only rebuild is for internal WebApp projects; run 'tamk build' for a %s project", project.Type)
	}
	if project.WebMode == entity.WebContentExternal {
		return nil, fmt.Errorf("external WebApp has no local assets to rebuild: edit web_url in tamk.config and run 'tamk build' to update the app")
	}
	assetsDir := filepath.Join(input.ProjectPath, "src", "main", "assets")
	if _, err := os.Stat(filepath.Join(assetsDir, "index.html")); err != nil {
		return nil, fmt.Errorf("internal WebApp has no src/main/assets/index.html: create it, then run 'tamk build' once before dev rebuilds")
	}

	if _, err := uc.tools.Keytool(ctx); err != nil {
		return nil, err
	}
	apksignerPath, err := uc.tools.ApkSigner(ctx)
	if err != nil {
		return nil, fmt.Errorf("the signing tool is not available, run 'tamk setup': %w", err)
	}

	keystorePath := resolveKeystorePath(input.ProjectPath, uc.cfg.Keystore)
	if err := validateKeystorePassword(ctx, uc.cfg.ToolsDir, keystorePath, input.Password); err != nil {
		return nil, err
	}

	devAPKName := apkFilename(project, "dev")
	baseAPK := ""
	for _, candidate := range []string{
		apkFilename(project, "release"),
		apkFilename(project, "debug"),
		devAPKName,
	} {
		path := filepath.Join(input.ProjectPath, candidate)
		if _, err := os.Stat(path); err == nil {
			baseAPK = path
			break
		}
	}
	if baseAPK == "" {
		return nil, fmt.Errorf("no built APK to base the dev rebuild on: run 'tamk build' once first: %w", errors.ErrAPKBaseNotFound)
	}

	devAPK := filepath.Join(input.ProjectPath, devAPKName)
	extractDir := filepath.Join(input.ProjectPath, "assets", "cache", "extract")
	os.RemoveAll(extractDir)
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create extract dir: %w", err)
	}
	defer os.RemoveAll(extractDir)

	if err := extractZipFile(baseAPK, extractDir); err != nil {
		return nil, fmt.Errorf("failed to extract APK: %w", err)
	}

	encrypted := apkHasEncryptedWebAssets(baseAPK)
	oldAssets := filepath.Join(extractDir, "assets")
	os.RemoveAll(oldAssets)
	if err := stageDevAssets(input.ProjectPath, assetsDir, oldAssets, encrypted); err != nil {
		return nil, err
	}
	// The old signature must not ride along into the repackaged APK.
	os.RemoveAll(filepath.Join(extractDir, "META-INF"))

	unsignedDevAPK := devAPK + ".unsigned"
	os.Remove(unsignedDevAPK)
	if err := zipDir(extractDir, unsignedDevAPK); err != nil {
		return nil, fmt.Errorf("failed to repackage APK: %w", err)
	}
	defer os.Remove(unsignedDevAPK)

	// Align before signing, like the full pipeline. An alignment
	// failure is a failed rebuild, never a silently unaligned APK:
	// with native libraries the 16 KB alignment is verified on the
	// repackaged artifact exactly as in a full build.
	zipalignPath, err := uc.tools.Zipalign(ctx)
	if err != nil {
		return nil, err
	}
	hasNative := apkHasNativeLibraries(unsignedDevAPK)
	required := pageAlignmentRequired(project, input.Debug)
	aligned := devAPK + ".aligned"
	os.Remove(aligned)
	defer os.Remove(aligned)
	if err := uc.alignAPKPackage(ctx, zipalignPath, unsignedDevAPK, aligned, hasNative, required); err != nil {
		return nil, err
	}
	if hasNative {
		if err := gateAPKPageAlignment(aligned, required); err != nil {
			return nil, err
		}
	}
	signInput := aligned

	signArgs := apksignerArgv(apksignerPath)
	signArgs = append(signArgs, "sign",
		"--ks", keystorePath,
		"--ks-pass", "env:TAMK_KS_PASS",
		"--out", devAPK+".signed",
		signInput,
	)
	signCmd := exec.CommandContext(ctx, signArgs[0], signArgs[1:]...)
	signCmd.Env = append(os.Environ(), "TAMK_KS_PASS="+input.Password)
	if err := uc.execute(signCmd); err != nil {
		return nil, fmt.Errorf("failed to sign APK: %w", err)
	}
	if hasNative {
		if err := gateAPKPageAlignment(devAPK+".signed", required); err != nil {
			os.Remove(devAPK + ".signed")
			return nil, err
		}
	}

	if err := os.Rename(devAPK+".signed", devAPK); err != nil {
		return nil, fmt.Errorf("failed to finalize signed APK: %w", err)
	}

	logger.Debug("Incremental assets build complete")
	return &entity.BuildResult{Success: true, APKPath: devAPK}, nil
}

// apkHasEncryptedWebAssets reports whether a packaged APK carries
// the encrypted web asset manifest, i.e. it is a distribution build
// whose runtime decrypts local pages.
func apkHasEncryptedWebAssets(apkPath string) bool {
	reader, err := zip.OpenReader(apkPath)
	if err != nil {
		return false
	}
	defer reader.Close()
	for _, f := range reader.File {
		// The legacy directory name is still recognized so a base
		// APK built before the neutral rename is detected as a
		// distribution build (its runtime expects the old path, so
		// dev mode needs one full build to move it over).
		if f.Name == "assets/"+encryptedAssetDir+"/manifest.bin" ||
			f.Name == "assets/tamk-web/manifest.bin" {
			return true
		}
	}
	return false
}

// stageDevAssets writes the current local assets into the extracted
// APK tree in the form its runtime expects.
func stageDevAssets(projectPath, assetsDir, destAssets string, encrypted bool) error {
	if !encrypted {
		if err := copyDirTree(assetsDir, destAssets); err != nil {
			return fmt.Errorf("failed to copy assets: %w", err)
		}
		return nil
	}
	keyPath := webAssetKeyPath(projectPath)
	key, err := os.ReadFile(keyPath) // #nosec G304 -- fixed path inside the project secret dir
	if err != nil || len(key) != 32 {
		return fmt.Errorf("the base APK has encrypted web assets but %s is missing or corrupt: run 'tamk build' once to regenerate the key and the APK", keyPath)
	}
	if err := encryptWebAssets(assetsDir, destAssets, key); err != nil {
		return fmt.Errorf("failed to encrypt assets for the dev APK: %w", err)
	}
	return nil
}

// buildTools holds resolved tool paths for one build.
type buildTools struct {
	aapt2      string
	kotlinc    string
	javac      string
	usesKotlin bool
	d8         string
	r8         string
	apksigner  string
	zipalign   string
	sdk        string
}

// buildPlan carries the per-build hardening state shared by the APK
// and AAB targets: mode, scratch directory, hardened manifest,
// injected resources, guard sources and expected signer.
type buildPlan struct {
	debug   bool
	scratch string
	dexDir  string
	// compiled/shrunkProto let APK and AAB targets share one
	// compile+R8 pass: both link the same proto resources, so the
	// DEX and the shrunk resources are identical for both.
	compiled       bool
	shrunkProto    string
	manifestPath   string
	injectedResZip string
	guardSrcDir    string
	logSrcDir      string
	profileSrcDir  string
	fingerprints   []string
	// componentRenames maps application-package manifest classes
	// to the illegible names the shipped manifest declares; R8 is
	// forced to them with -applymapping and the mapping is checked
	// after the release pass.
	componentRenames map[string]string
	// r8MetadataPath is where R8 writes its build metadata
	// (r8.json) when the resolved R8 supports it and an AAB target
	// will embed it; empty otherwise.
	r8MetadataPath string
}

func (uc *BuildProjectUseCase) executeBuild(ctx context.Context, project *entity.Project, input BuildInput, env *buildEnvironment, fingerprints []string) *entity.BuildResult {
	projPath := input.ProjectPath
	resZip := filepath.Join(projPath, "res.zip")

	if input.Debug {
		logger.Warn("Debug build: for your own device only — never distribute it")
	} else {
		logger.Step("Building the release version of your app...")
		logger.Debug("Distribution build: R8 full-mode obfuscation, resource shrinking and signature check")
	}

	// Determine targets
	targets := input.Targets
	if len(targets) == 0 {
		targets = []entity.BuildTarget{entity.BuildTargetAPK}
	}

	wantAPK := false
	wantAAB := false
	for _, t := range targets {
		switch t {
		case entity.BuildTargetAPK:
			wantAPK = true
		case entity.BuildTargetAAB:
			wantAAB = true
		}
	}

	// Resolve tool paths via ToolManager
	aapt2Path, err := uc.tools.AAPT2(ctx)
	if err != nil {
		return failedResult(entity.BuildPhaseAAPT2Compile, err.Error())
	}

	usesKotlin := projectNeedsKotlin(project, projPath, input.Guardian)
	kotlincPath := ""
	if usesKotlin {
		kotlincPath, err = uc.tools.KotlinCompiler(ctx)
		if err != nil {
			return failedResult(entity.BuildPhaseKotlinCompile, err.Error())
		}
	}
	javacPath, err := tools.ResolveJavac(uc.cfg.ToolsDir)
	if err != nil {
		return failedResult(entity.BuildPhaseJavaCompile, err.Error())
	}

	d8Path, err := uc.tools.D8(ctx)
	if err != nil {
		return failedResult(entity.BuildPhaseD8, err.Error())
	}

	// Release builds always run R8; debug builds use D8.
	var r8Path string
	if !input.Debug {
		r8Path, err = uc.tools.R8(ctx)
		if err != nil {
			return failedResult(entity.BuildPhaseR8, err.Error())
		}
	}

	apksignerPath, err := uc.tools.ApkSigner(ctx)
	if err != nil {
		return failedResult(entity.BuildPhaseApkSign, err.Error())
	}

	// Libraries declare the compile SDK they need in AAR metadata
	// (Compose: 37.1); the embedded android.jar is API 30, so a
	// newer platform jar is downloaded and cached when required.
	sdkPath, err := uc.tools.SDKJar()
	if err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}
	if env.sdk.after(compileSDK{Major: 30}) {
		sdkPath, err = ensurePlatformJar(ctx, uc.cfg, env.sdk)
		if err != nil {
			return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
		}
	}
	zipalignPath := ""
	if wantAPK {
		zipalignPath, err = uc.tools.Zipalign(ctx)
		if err != nil {
			return failedResult(entity.BuildPhaseZipalign, err.Error())
		}
	}
	tools := buildTools{aapt2: aapt2Path, kotlinc: kotlincPath, javac: javacPath, usesKotlin: usesKotlin, d8: d8Path, r8: r8Path, apksigner: apksignerPath, zipalign: zipalignPath, sdk: sdkPath}

	// Neutral scratch name: proto-format resources (the AAB) carry
	// source paths, so the scratch directory name ships in the
	// bundle and must not label the tool.
	scratch := filepath.Join(projPath, ".build-scratch")
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}

	// Probe the resolved tool versions and origins: the same
	// sources produce different DEX under different R8 versions.
	// The detail is debug-only; the normal log stays clean, with
	// one plain warning when a tool is older than supported.
	r8MetadataSupported := uc.logToolVersions(ctx, tools, input.Debug,
		filepath.Join(scratch, "r8-metadata-probe.json"))

	// Resources are staged so the app name follows tamk.config on
	// every build; the project tree is only read.
	stagedRes, err := stageResources(project, projPath, scratch)
	if err != nil {
		return failedResult(entity.BuildPhaseAAPT2Compile, err.Error())
	}

	assetsDir := filepath.Join(projPath, "src", "main", "assets")
	kotlinDir := filepath.Join(projPath, "src", "main", "kotlin")

	// Three independent preparations run together: app resources
	// (aapt2), library resources (aapt2 pool) and, for WebApps,
	// staging sources/assets with the runtime generated from the
	// current tamk.config (start URL, insets, Custom Tab sign-in,
	// encrypted local assets in release). None reads another's
	// output; linking below is the first join point. Errors keep
	// the serial precedence: app resources, staging, libraries.
	logger.Step("Preparing resources...")
	var staged *stagedWebApp
	var libResZips []string
	stageErrs := make([]error, 3)
	_ = parallelFor(3, 3, func(i int) error {
		switch i {
		case 0:
			if out, err := uc.executeOutput(exec.CommandContext(ctx, aapt2Path, "compile", "--dir",
				stagedRes, "-o", resZip)); err != nil {
				stageErrs[0] = fmt.Errorf("%s", stageCause(out, err))
			}
		case 1:
			if project.Type == entity.ProjectTypeWebApp {
				staged, stageErrs[1] = stageWebAppForProfile(project, projPath, scratch, input.Debug, input.resolved)
			}
		case 2:
			libResZips, stageErrs[2] = env.compileLibraryResources(ctx, aapt2Path, uc.executeOutput)
		}
		return nil
	})
	if stageErrs[0] != nil {
		return failedResult(entity.BuildPhaseAAPT2Compile, stageErrs[0].Error())
	}
	if stageErrs[1] != nil {
		return failedResult(entity.BuildPhaseKotlinCompile, stageErrs[1].Error())
	}
	if staged != nil {
		kotlinDir = staged.kotlinDir
		assetsDir = staged.assetsDir
		if staged.encrypted {
			logger.Debug("Local web assets encrypted (AES-256-GCM, opaque names); --debug keeps them readable")
		}
	}

	// XML projects created before the insetsController ordering fix
	// carry a MainActivity that crashes on API 30+; stage a fixed
	// copy instead of editing the project (see xml_activity.go).
	if stagedDir, err := stageXMLKotlinSources(project, projPath, scratch); err != nil {
		return failedResult(entity.BuildPhaseKotlinCompile, err.Error())
	} else if stagedDir != "" {
		kotlinDir = stagedDir
	}

	// Library resources and the merged, hardened manifest are shared
	// by APK/AAB. The manifest the user wrote is never edited: the
	// hardened copy lives in the scratch directory.
	if stageErrs[2] != nil {
		return failedResult(entity.BuildPhaseAAPT2Compile, stageErrs[2].Error())
	}
	plan := &buildPlan{debug: input.Debug, scratch: scratch, dexDir: filepath.Join(scratch, "dex"), fingerprints: fingerprints}
	if wantAAB && !input.Debug {
		if r8MetadataSupported {
			plan.r8MetadataPath = filepath.Join(scratch, "r8.json")
		} else {
			logger.Warn("The app bundle will not include the optimization report the store reads; run 'tamk setup' to update the build tools")
		}
	}
	manifestTree, err := env.mergedManifestTreeFor(projPath, input.applicationPackage(project))
	if err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}
	// Version, SDK levels, label and Custom Tab queries follow
	// tamk.config, not the values baked in at creation time.
	if err := syncManifestConfigForProfile(manifestTree, project, input.resolved); err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}
	inject, warnings, guard := hardenManifestForApplication(manifestTree, project.PackageName, input.applicationPackage(project), input.Debug)
	plan.componentRenames = guard.componentRenames
	for _, warning := range warnings {
		logger.Warn(warning)
	}
	plan.manifestPath = filepath.Join(scratch, "AndroidManifest.xml")
	var manifestBuf bytes.Buffer
	manifestBuf.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	manifestTree.writeXML(&manifestBuf, "")
	if err := os.WriteFile(plan.manifestPath, manifestBuf.Bytes(), 0o644); err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}
	if len(inject) > 0 {
		resDir, err := writeInjectedResources(scratch, inject)
		if err != nil {
			return failedResult(entity.BuildPhaseAAPT2Compile, err.Error())
		}
		plan.injectedResZip = filepath.Join(scratch, "tamk-res.zip")
		if out, err := uc.executeOutput(exec.CommandContext(ctx, aapt2Path, "compile", "--dir",
			resDir, "-o", plan.injectedResZip)); err != nil {
			return stageFailure(entity.BuildPhaseAAPT2Compile, out, err)
		}
	}
	if !input.Debug {
		writeGuard := writeGuardSource
		if !usesKotlin {
			writeGuard = writeGuardJavaSource
		}
		guardSrcDir, err := writeGuard(scratch, project.PackageName, fingerprints, guard)
		if err != nil {
			return failedResult(entity.BuildPhaseR8, err.Error())
		}
		plan.guardSrcDir = guardSrcDir
	}
	// Structured logging is generated into debug and release alike:
	// 'tamk logs' reads the same tag and file either way.
	writeLog := writeAppLogSource
	if !usesKotlin {
		writeLog = writeAppLogJavaSource
	}
	logSrcDir, err := writeLog(scratch, project.PackageName)
	if err != nil {
		return failedResult(entity.BuildPhaseKotlinCompile, err.Error())
	}
	plan.logSrcDir = logSrcDir
	writeProfile := writeBuildProfileSource
	if !usesKotlin {
		writeProfile = writeBuildProfileJavaSource
	}
	profileSrcDir, err := writeProfile(scratch, project, input.resolved)
	if err != nil {
		return failedResult(entity.BuildPhaseKotlinCompile, err.Error())
	}
	plan.profileSrcDir = profileSrcDir

	// If Guardian is enabled, copy security templates to project. A
	// missing or unreadable template fails the build: shipping an APK
	// the user believes is Guardian-protected, without the protection,
	// is worse than not shipping it.
	if input.Guardian {
		if !discoverProjectSources(projPath, kotlinDir).usesKotlin() &&
			project.Type != entity.ProjectTypeWebApp &&
			project.UIFramework != entity.UIFrameworkCompose {
			logger.Warn("Guardian security module is Kotlin; this build compiles it alongside your Java sources")
		}
		if err := uc.injectSecurityTemplates(project, projPath); err != nil {
			return failedResult(entity.BuildPhaseKotlinCompile, err.Error())
		}
	}

	result := &entity.BuildResult{Success: true}

	// Build APK target
	if wantAPK {
		r := uc.buildAPK(ctx, project, input, env, tools, plan, resZip, libResZips, assetsDir, kotlinDir)
		if !r.Success {
			return r
		}
		result.APKPath = r.APKPath
	}

	// Build AAB target
	if wantAAB {
		r := uc.buildAAB(ctx, project, input, env, tools, plan, resZip, libResZips, assetsDir, kotlinDir)
		if !r.Success {
			return r
		}
		result.AABPath = r.AABPath
	}

	// Cleanup shared temp files
	os.Remove(resZip)
	os.RemoveAll(scratch)

	if !input.Debug {
		logger.Info(fmt.Sprintf("Keep the mapping files with this release and never put them in the app: %s", config.DisplayPath(mappingDir(projPath))))
	}
	if result.APKPath != "" {
		logger.Success(fmt.Sprintf("APK ready: %s", config.DisplayPath(result.APKPath)))
	}
	if result.AABPath != "" {
		logger.Success(fmt.Sprintf("AAB ready: %s", config.DisplayPath(result.AABPath)))
	}
	return result
}

// optimizeResources shortens resource paths inside the package
// (res/layout/activity_main.xml becomes a short opaque path) and
// collapses resource entry names in the table to a single opaque
// value. Code that looks resources up by name with getIdentifier()
// must exempt them in a resources.cfg in the project root
// (type/name#no_collapse). Works on binary APK and proto (AAB)
// packages alike.
func (uc *BuildProjectUseCase) optimizeResources(ctx context.Context, tools buildTools, projPath, inPath, outPath string) error {
	logger.Debug("Optimizing resources (AAPT2)...")
	if err := os.MkdirAll(mappingDir(projPath), 0o755); err != nil {
		return err
	}
	args := []string{"optimize",
		"--shorten-resource-paths",
		"--collapse-resource-names",
		"--deduplicate-entry-values",
		"--save-obfuscation-map", filepath.Join(mappingDir(projPath), "resources-obfuscation-map.txt")}
	if cfg := filepath.Join(projPath, "resources.cfg"); fileExists(cfg) {
		args = append(args, "--resources-config-path", cfg)
	}
	args = append(args, "-o", outPath, inPath)
	if out, err := uc.executeOutput(exec.CommandContext(ctx, tools.aapt2, args...)); err != nil {
		return fmt.Errorf("%s", stageCause(out, err))
	}
	return nil
}

func (uc *BuildProjectUseCase) buildAPK(
	ctx context.Context, project *entity.Project, input BuildInput,
	env *buildEnvironment, tools buildTools, plan *buildPlan,
	resZip string, libResZips []string, assetsDir, kotlinDir string,
) *entity.BuildResult {
	projPath := input.ProjectPath
	apkPath := filepath.Join(projPath, "app.apk")
	unsignedPath := filepath.Join(projPath, "app-unsigned.apk")
	finalPath := filepath.Join(projPath, apkFilename(project, input.artifactEnvName()))
	objDir := filepath.Join(projPath, "obj")

	zipalignPath := tools.zipalign

	logger.Debug("Linking resources (AAPT2)...")
	genDir := filepath.Join(projPath, "gen")
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}
	aaptRules := filepath.Join(plan.scratch, "aapt2-rules.pro")
	// The R8 resource shrinker consumes proto-format resources, so a
	// release APK links in proto format, shrinks, then converts back
	// to the binary format Android installs. Debug links binary
	// directly and skips shrinking.
	linkOutput := apkPath
	if !input.Debug {
		linkOutput = filepath.Join(plan.scratch, "linked-proto.apk")
	}
	linkArgs := env.linkArgsForPackage(!input.Debug, tools.sdk, plan.manifestPath, linkOutput, genDir, resZip, libResZips, env.assetsDirs(assetsDir), aaptRules, plan.injectedResZip, !input.Debug, input.applicationPackage(project), project.PackageName)
	if out, err := uc.executeOutput(exec.CommandContext(ctx, tools.aapt2, linkArgs...)); err != nil {
		return stageFailure(entity.BuildPhaseAAPT2Link, out, err)
	}
	if err := env.generateLibraryRClasses(project, genDir); err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}

	shrunkPath := filepath.Join(plan.scratch, "shrunk-proto.apk")
	r := uc.compileAndDex(ctx, project, input, env, tools, plan, objDir, genDir, kotlinDir, aaptRules, linkOutput, shrunkPath)
	if !r.Success {
		return r
	}
	logger.Step("Packaging the app...")
	if !input.Debug {
		logger.Debug("Converting shrunk resources to binary format (AAPT2)...")
		if out, err := uc.executeOutput(exec.CommandContext(ctx, tools.aapt2, "convert",
			"--output-format", "binary", "-o", apkPath, shrunkPath)); err != nil {
			return stageFailure(entity.BuildPhaseAAPT2Link, out, err)
		}
	}

	logger.Debug("Packaging DEX into APK...")
	entries := env.jniEntries()
	hasNative := len(sortedNativeEntries(entries)) > 0
	required := pageAlignmentRequired(project, input.Debug)
	for _, dex := range dexFiles(plan.dexDir) {
		entries[filepath.Base(dex)] = dex
	}
	// ServiceLoader registrations R8 rewrote to the obfuscated names
	// (e.g. the coroutines Main dispatcher factory). Without them the
	// renamed implementations are undiscoverable at runtime.
	for entry, src := range serviceEntries(plan.dexDir) {
		entries[entry] = src
	}
	if err := addEntriesToZip(apkPath, entries); err != nil {
		return failedResult(entity.BuildPhasePackageDEX, err.Error())
	}

	if !input.Debug {
		optimizedPath := filepath.Join(plan.scratch, "optimized.apk")
		if err := uc.optimizeResources(ctx, tools, projPath, apkPath, optimizedPath); err != nil {
			return failedResult(entity.BuildPhasePackageDEX, err.Error())
		}
		if err := os.Rename(optimizedPath, apkPath); err != nil {
			return failedResult(entity.BuildPhasePackageDEX, err.Error())
		}
	}

	logger.Debug("Aligning (zipalign)...")
	// Native libraries align to 16 KB pages ("-P 16", Build-Tools
	// 35+); the legacy "-p" is 4 KB alignment and is only kept for
	// apps without native libraries, or below the target where the
	// 16 KB requirement does not apply and the tool is too old. The
	// aligned artifact is then verified on its own bytes: running
	// the tool is not the approval.
	if err := uc.alignAPKPackage(ctx, zipalignPath, apkPath, unsignedPath, hasNative, required); err != nil {
		return failedResult(entity.BuildPhaseZipalign, err.Error())
	}
	if hasNative {
		if err := gateAPKPageAlignment(unsignedPath, required); err != nil {
			return failedResult(entity.BuildPhaseZipalign, err.Error())
		}
	}

	keystorePath := resolveKeystorePath(projPath, uc.cfg.Keystore)
	if input.keystoreOverride != "" {
		keystorePath = input.keystoreOverride
	}

	logger.Step("Signing the app...")
	signArgs := apksignerArgv(tools.apksigner)
	signArgs = append(signArgs, "sign",
		"--ks", keystorePath,
		"--ks-pass", "env:TAMK_KS_PASS",
		"--out", finalPath,
		unsignedPath,
	)
	signCmd := exec.CommandContext(ctx, signArgs[0], signArgs[1:]...)
	signCmd.Env = append(os.Environ(), "TAMK_KS_PASS="+input.Password)
	if out, err := uc.executeOutput(signCmd); err != nil {
		return stageFailure(entity.BuildPhaseApkSign, out, err)
	}
	if err := assertNoMappingInPackage(finalPath); err != nil {
		return failedResult(entity.BuildPhaseApkSign, err.Error())
	}
	if hasNative {
		// The signed artifact is the one that ships: prove the
		// alignment survived signing, and do not leave a rejected
		// APK behind to be distributed by mistake.
		if err := gateAPKPageAlignment(finalPath, required); err != nil {
			os.Remove(finalPath)
			return failedResult(entity.BuildPhaseZipalign, err.Error())
		}
	}
	if !input.Debug {
		if err := uc.verifySignedCertificate(ctx, tools.apksigner, finalPath, plan.fingerprints); err != nil {
			return failedResult(entity.BuildPhaseApkSign, err.Error())
		}
	}

	os.RemoveAll(objDir)
	os.Remove(apkPath)
	os.Remove(unsignedPath)
	if _, err := os.Stat(genDir); err == nil {
		os.RemoveAll(genDir)
	}

	return &entity.BuildResult{Success: true, APKPath: finalPath}
}

func (uc *BuildProjectUseCase) buildAAB(
	ctx context.Context, project *entity.Project, input BuildInput,
	env *buildEnvironment, tools buildTools, plan *buildPlan,
	resZip string, libResZips []string, assetsDir, kotlinDir string,
) *entity.BuildResult {
	projPath := input.ProjectPath
	protoAPK := filepath.Join(projPath, "base.apk")
	moduleDir := filepath.Join(projPath, "assets", "cache", "aab-module")
	moduleZip := filepath.Join(projPath, "module.zip")
	aabPath := filepath.Join(projPath, "bundle.aab")
	finalPath := filepath.Join(projPath, aabFilename(project, input.artifactEnvName()))
	objDir := filepath.Join(projPath, "obj")

	logger.Debug("Linking resources in proto format (AAPT2)...")
	genDir := filepath.Join(projPath, "gen")
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}
	aaptRules := filepath.Join(plan.scratch, "aapt2-rules.pro")
	linkArgs := env.linkArgsForPackage(true, tools.sdk, plan.manifestPath, protoAPK, genDir, resZip, libResZips, env.assetsDirs(assetsDir), aaptRules, plan.injectedResZip, !input.Debug, input.applicationPackage(project), project.PackageName)
	if out, err := uc.executeOutput(exec.CommandContext(ctx, tools.aapt2, linkArgs...)); err != nil {
		return stageFailure(entity.BuildPhaseAAPT2Link, out, err)
	}
	if err := env.generateLibraryRClasses(project, genDir); err != nil {
		return failedResult(entity.BuildPhaseAAPT2Link, err.Error())
	}

	shrunkPath := filepath.Join(plan.scratch, "shrunk-proto.apk")
	r := uc.compileAndDex(ctx, project, input, env, tools, plan, objDir, genDir, kotlinDir, aaptRules, protoAPK, shrunkPath)
	if !r.Success {
		return r
	}
	if !input.Debug {
		optimizedPath := filepath.Join(plan.scratch, "optimized-proto.apk")
		if err := uc.optimizeResources(ctx, tools, projPath, shrunkPath, optimizedPath); err != nil {
			return failedResult(entity.BuildPhasePackageDEX, err.Error())
		}
		if err := os.Rename(optimizedPath, protoAPK); err != nil {
			return failedResult(entity.BuildPhaseR8, err.Error())
		}
	}

	// Build AAB module structure manually and sign directly,
	// avoiding bundletool which requires complex proto-APK restructuring.
	// An AAB is a ZIP with internal structure:
	//   base/manifest/AndroidManifest.xml
	//   base/dex/classes.dex
	//   base/resources.pb
	//   base/res/...
	//   base/assets/...

	logger.Step("Packaging the app bundle...")
	os.RemoveAll(moduleDir)
	baseDir := filepath.Join(moduleDir, "base")
	if err := os.MkdirAll(filepath.Join(baseDir, "manifest"), 0o755); err != nil {
		return failedResult(entity.BuildPhaseAABBuild, err.Error())
	}
	if err := os.MkdirAll(filepath.Join(baseDir, "dex"), 0o755); err != nil {
		return failedResult(entity.BuildPhaseAABBuild, err.Error())
	}

	// Extract proto APK into module dir
	if err := extractZipFile(protoAPK, baseDir); err != nil {
		return failedResult(entity.BuildPhaseAABBuild, err.Error())
	}

	// Rearrange AndroidManifest into manifest/
	manifestSrc := filepath.Join(baseDir, "AndroidManifest.xml")
	manifestDst := filepath.Join(baseDir, "manifest", "AndroidManifest.xml")
	if _, err := os.Stat(manifestSrc); err == nil {
		if err := os.Rename(manifestSrc, manifestDst); err != nil {
			return failedResult(entity.BuildPhaseAABBuild, err.Error())
		}
	}

	// Move every DEX (multidex included) into dex/
	for _, dexSrc := range dexFiles(plan.dexDir) {
		dexDst := filepath.Join(baseDir, "dex", filepath.Base(dexSrc))
		if err := copyFileAtomic(dexSrc, dexDst); err != nil {
			return failedResult(entity.BuildPhaseAABBuild, err.Error())
		}
	}
	// ServiceLoader registrations go to base/root/, the AAB location
	// for files that land at the generated APK root.
	for entry, src := range serviceEntries(plan.dexDir) {
		dest := filepath.Join(baseDir, "root", filepath.FromSlash(entry))
		if err := copyFileAtomic(src, dest); err != nil {
			return failedResult(entity.BuildPhaseAABBuild, err.Error())
		}
	}

	// Native libraries from AARs go to base/lib/<abi>/.
	hasNative := len(sortedNativeEntries(env.jniEntries())) > 0
	required := pageAlignmentRequired(project, input.Debug)
	for entry, src := range env.jniEntries() {
		dest := filepath.Join(baseDir, filepath.FromSlash(entry))
		if err := copyFileAtomic(src, dest); err != nil {
			return failedResult(entity.BuildPhaseAABBuild, err.Error())
		}
	}

	// Zip module content (baseDir) into module.zip for bundletool
	os.Remove(moduleZip)
	if err := zipDir(baseDir, moduleZip); err != nil {
		return failedResult(entity.BuildPhaseAABBuild, err.Error())
	}

	// Build AAB via bundletool
	logger.Debug("Building Android App Bundle...")
	os.Remove(aabPath)
	bundletoolPath, err := uc.tools.Bundletool(ctx)
	if err != nil {
		return failedResult(entity.BuildPhaseAABBuild, err.Error())
	}
	// The bundle configuration is explicit: native libraries stay
	// uncompressed and Play is asked for 16 KB alignment in the APKs
	// it generates (PAGE_ALIGNMENT_16K). The bundletool default is
	// the legacy 4 KB request, which no ELF alignment can rescue.
	bundleConfigPath := filepath.Join(plan.scratch, "bundle-config.json")
	if err := os.WriteFile(bundleConfigPath, []byte(bundleConfig16K), 0o644); err != nil {
		return failedResult(entity.BuildPhaseAABBuild, err.Error())
	}
	btArgs := toolArgv(bundletoolPath)
	btArgs = append(btArgs, "build-bundle",
		"--modules", moduleZip,
		"--config", bundleConfigPath,
		"--output", aabPath,
	)
	btCmd := exec.CommandContext(ctx, btArgs[0], btArgs[1:]...)
	if out, err := uc.executeOutput(btCmd); err != nil {
		return stageFailure(entity.BuildPhaseAABBuild, out, err)
	}

	// Embed only the R8 stats (r8.json: percentages, no names) where
	// Play reads them. mapping.txt stays outside the package.
	if plan.r8MetadataPath != "" && fileExists(plan.r8MetadataPath) {
		if err := addEntriesToZip(aabPath, map[string]string{r8MetadataEntry: plan.r8MetadataPath}); err != nil {
			return failedResult(entity.BuildPhaseAABBuild, fmt.Sprintf("embed the optimization report in the app bundle: %v", err))
		}
	}
	if hasNative {
		if err := uc.gateAABPageAlignment(ctx, bundletoolPath, aabPath, required); err != nil {
			return failedResult(entity.BuildPhaseAABBuild, err.Error())
		}
	}

	keystorePath := resolveKeystorePath(projPath, uc.cfg.Keystore)
	if input.keystoreOverride != "" {
		keystorePath = input.keystoreOverride
	}

	logger.Step("Signing the app bundle...")
	minSdk := extractMinSdkVersion(plan.manifestPath)
	signArgs := apksignerArgv(tools.apksigner)
	signArgs = append(signArgs, "sign",
		"--ks", keystorePath,
		"--ks-pass", "env:TAMK_KS_PASS",
		"--min-sdk-version", minSdk,
		"--out", finalPath,
		aabPath,
	)
	signCmd := exec.CommandContext(ctx, signArgs[0], signArgs[1:]...)
	signCmd.Env = append(os.Environ(), "TAMK_KS_PASS="+input.Password)
	if out, err := uc.executeOutput(signCmd); err != nil {
		return stageFailure(entity.BuildPhaseApkSign, out, err)
	}
	if err := assertNoMappingInPackage(finalPath); err != nil {
		return failedResult(entity.BuildPhaseApkSign, err.Error())
	}
	if hasNative {
		if err := uc.gateAABPageAlignment(ctx, bundletoolPath, finalPath, required); err != nil {
			os.Remove(finalPath)
			return failedResult(entity.BuildPhaseAABBuild, err.Error())
		}
	}

	os.RemoveAll(objDir)
	os.Remove(protoAPK)
	os.Remove(aabPath)
	os.Remove(moduleZip)
	os.RemoveAll(moduleDir)
	if _, err := os.Stat(genDir); err == nil {
		os.RemoveAll(genDir)
	}

	return &entity.BuildResult{Success: true, AABPath: finalPath}
}

// compileAndDex compiles Kotlin and/or Java sources and converts to DEX. Shared
// between APK and AAB builds. Release runs R8 in full mode over the
// classes and the linked resources (resourceIn -> resourceOut);
// debug runs D8 with debug information and no shrinking.
func (uc *BuildProjectUseCase) compileAndDex(
	ctx context.Context, project *entity.Project, input BuildInput,
	env *buildEnvironment, tools buildTools, plan *buildPlan,
	objDir, genDir, kotlinDir, aaptRules, resourceIn, resourceOut string,
) *entity.BuildResult {
	projPath := input.ProjectPath
	debug := input.Debug
	if plan.compiled {
		if !debug && plan.shrunkProto != "" && resourceOut != "" {
			data, err := os.ReadFile(plan.shrunkProto) // #nosec G304 -- scratch file written by this build
			if err != nil {
				return failedResult(entity.BuildPhaseR8, err.Error())
			}
			if err := os.WriteFile(resourceOut, data, 0o644); err != nil {
				return failedResult(entity.BuildPhaseR8, err.Error())
			}
		}
		return &entity.BuildResult{Success: true}
	}
	phase := entity.BuildPhaseR8
	if debug {
		phase = entity.BuildPhaseD8
	}
	// Start from a clean object dir and no stale DEX: classes from deleted
	// sources (or a previous multidex split) must not leak into the APK.
	_ = os.RemoveAll(objDir)
	_ = os.RemoveAll(plan.dexDir)
	if err := os.MkdirAll(plan.dexDir, 0o755); err != nil {
		return failedResult(phase, err.Error())
	}
	// Legacy builds wrote the DEX into the project root; never let a
	// stale one be packaged again.
	for _, stale := range dexFiles(projPath) {
		_ = os.Remove(stale)
	}
	if err := os.MkdirAll(objDir, 0o755); err != nil {
		return failedResult(entity.BuildPhaseKotlinCompile, err.Error())
	}

	// Discover the actual sources: Kotlin, Java or both. The
	// recorded language is intent; the files on disk decide, so
	// adding a .java file to a Kotlin project (or the reverse)
	// compiles without editing tamk.config.
	sources := discoverProjectSources(projPath, kotlinDir)
	generatedDirs := []string{plan.guardSrcDir, plan.logSrcDir, plan.profileSrcDir}
	var generatedKotlin, generatedJava []string
	for _, dir := range generatedDirs {
		if dir == "" {
			continue
		}
		generatedKotlin = append(generatedKotlin, collectSourcesByExt(dir, ".kt")...)
		generatedJava = append(generatedJava, collectSourcesByExt(dir, ".java")...)
	}
	needsKotlin := sources.usesKotlin() || len(generatedKotlin) > 0
	javaSources := append(append([]string(nil), sources.java...), generatedJava...)
	if len(sources.kotlin) == 0 && len(javaSources) == 0 {
		return failedResult(entity.BuildPhaseKotlinCompile,
			"no Kotlin or Java sources found under src/main/kotlin or src/main/java")
	}

	// Generated R.java files must become bytecode: kotlinc reads Java
	// sources for symbols but emits no .class for them, and library
	// bytecode references R fields by package at runtime.
	rCompiled, err := compileRClassesWith(ctx, tools.javac, genDir, objDir, tools.sdk, uc.executeOutput)
	if err != nil {
		return failedResult(entity.BuildPhaseJavaCompile, err.Error())
	}
	if !rCompiled && (len(env.aarLibs) > 0 || len(javaSources) > 0) {
		return failedResult(entity.BuildPhaseJavaCompile,
			"a JDK 21 is required to compile Java sources and library resources; install it and set JAVA_HOME or put it on the PATH (run 'tamk doctor' to check)")
	}

	classpathParts := []string{tools.sdk, objDir}
	classpathParts = append(classpathParts, env.classesJars()...)
	classpath := strings.Join(classpathParts, string(os.PathListSeparator))

	if needsKotlin {
		// Kotlin first, Java sources as symbol inputs: kotlinc
		// resolves Kotlin->Java references from them but emits no
		// Java bytecode; javac below then sees the Kotlin output
		// on its classpath for Java->Kotlin references.
		kotlinArgs := []string{kotlinDir}
		javaDir := filepath.Join(projPath, "src", "main", "java")
		if len(collectSourcesByExt(javaDir, ".kt")) > 0 {
			kotlinArgs = append(kotlinArgs, javaDir)
		}
		for _, dir := range generatedDirs {
			if dir != "" && len(collectSourcesByExt(dir, ".kt")) > 0 {
				kotlinArgs = append(kotlinArgs, dir)
			}
		}
		kotlinArgs = append(kotlinArgs, javaSources...)
		if !rCompiled {
			// No javac: kotlinc still needs R symbols; app R fields are
			// final constants and inline into the app bytecode.
			kotlinArgs = append(kotlinArgs, genDir)
		}
		kotlinArgs = append(kotlinArgs, "-cp", classpath, "-d", objDir)
		if env.compose {
			pluginJar := composeCompilerPluginJar(tools.kotlinc)
			if pluginJar == "" {
				return failedResult(entity.BuildPhaseKotlinCompile,
					"the Compose compiler support was not found next to the Kotlin compiler; run 'tamk setup' to repair the build tools")
			}
			kotlinArgs = append(kotlinArgs, "-Xplugin="+pluginJar)
		}
		// App bytecode always targets JVM 17, the level AndroidX
		// libraries and Java sources use; the dexer desugars for
		// the manifest minSdk. One level for every language keeps
		// mixed references valid in both directions.
		kotlinArgs = append(kotlinArgs, "-jvm-target", "17")
		if !debug {
			// No SMAP/source-debug extension (it embeds file names and line
			// mappings), no parameter-name assertions, assertions off.
			kotlinArgs = append(kotlinArgs,
				"-Xno-source-debug-extension",
				"-Xno-param-assertions",
				"-Xno-call-assertions",
				"-Xno-receiver-assertions",
				"-Xassertions=always-disable",
			)
		}
		kotlinArgv := kotlincArgv(tools.kotlinc, uc.cfg.ToolsDir)
		kotlinCmd := withJDKEnv(exec.CommandContext(ctx, kotlinArgv[0], append(kotlinArgv[1:], kotlinArgs...)...), uc.cfg.ToolsDir)
		if out, err := uc.executeWithLoading("Compiling code", kotlinCmd); err != nil {
			logger.Debug(fmt.Sprintf("Kotlin compile output: %s", stageCause(out, err)))
			return stageFailure(entity.BuildPhaseKotlinCompile, out, err)
		}
	}

	if len(javaSources) > 0 {
		// javac sees android.jar, the R/Kotlin output and the
		// library jars. Errors are the compiler's own, file and
		// line first, with no internal tool name in the stage.
		run := func(cmd *exec.Cmd) ([]byte, error) {
			return uc.executeWithLoading("Compiling code", cmd)
		}
		if err := compileJavaSources(ctx, tools.javac, classpath, objDir, javaSources, debug, run); err != nil {
			return failedResult(entity.BuildPhaseJavaCompile, err.Error())
		}
	}

	var classFiles []string
	filepath.Walk(objDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".class") {
			classFiles = append(classFiles, path)
		}
		return nil
	})
	if len(classFiles) == 0 {
		return failedResult(phase, "compiling produced no code to package")
	}

	libJars, err := dexInputJarsFor(env.classesJars(), tools.kotlinc, needsKotlin)
	if err != nil {
		return failedResult(phase, err.Error())
	}
	minSdk := extractMinSdkVersion(plan.manifestPath)
	pgConf, mapOutput := "", ""
	if !debug {
		mapDir := mappingDir(projPath)
		if err := os.MkdirAll(mapDir, 0o755); err != nil {
			return failedResult(entity.BuildPhaseR8, err.Error())
		}
		dictionaryPath := filepath.Join(plan.scratch, "obfuscation-dictionary.txt")
		if err := os.WriteFile(dictionaryPath, []byte(obfuscationDictionary()), 0o600); err != nil {
			return failedResult(entity.BuildPhaseR8, err.Error())
		}
		rules := releaseKeepRules(project.PackageName, dictionaryPath,
			filepath.Join(mapDir, "seeds.txt"), filepath.Join(mapDir, "usage.txt"))
		if aaptRules != "" {
			if data, err := os.ReadFile(aaptRules); err == nil && len(data) > 0 { // #nosec G304 -- path generated by this build in the scratch dir
				renamedTargets := map[string]bool{}
				for _, target := range plan.componentRenames {
					renamedTargets[target] = true
				}
				rules += "\n# Rules generated by aapt2 from the manifest and resources\n" +
					neutralizeAaptKeepRules(string(data), project.PackageName, renamedTargets) + "\n"
			}
		}
		rules += env.consumerKeepRules()
		rules += projectCustomRules(projPath)
		if len(plan.componentRenames) > 0 {
			// The manifest already declares these components under
			// illegible names; force R8 to rename the classes to
			// exactly those names so manifest and DEX agree.
			applyPath := filepath.Join(plan.scratch, "component-mapping.txt")
			if err := os.WriteFile(applyPath, []byte(applyMappingRules(plan.componentRenames)), 0o600); err != nil {
				return failedResult(entity.BuildPhaseR8, err.Error())
			}
			rules += "\n-applymapping " + applyPath + "\n"
		}
		pgConf = filepath.Join(plan.scratch, "r8-rules.pro")
		if err := os.WriteFile(pgConf, []byte(rules), 0o600); err != nil {
			return failedResult(entity.BuildPhaseR8, err.Error())
		}
		// Keep an auditable copy of the exact rules next to the mapping.
		_ = os.WriteFile(filepath.Join(mapDir, "r8-rules.pro"), []byte(rules), 0o644)
		mapOutput = filepath.Join(mapDir, "mapping.txt")
	}
	args := buildDexArgs(debug, tools.sdk, plan.dexDir, minSdk, pgConf, mapOutput, plan.r8MetadataPath,
		resourceIn, resourceOut, classFiles, libJars)

	if !debug {
		r8Args := append(toolArgv(tools.r8), args...)
		r8Cmd := exec.CommandContext(ctx, r8Args[0], r8Args[1:]...)
		if out, err := uc.executeWithLoading("Optimizing and protecting code", r8Cmd); err != nil {
			return stageFailure(entity.BuildPhaseR8, out, err)
		}
	} else {
		d8Args := append(toolArgv(tools.d8), args...)
		d8Cmd := exec.CommandContext(ctx, d8Args[0], d8Args[1:]...)
		if out, err := uc.executeWithLoading("Preparing code", d8Cmd); err != nil {
			return stageFailure(entity.BuildPhaseD8, out, err)
		}
	}

	if len(dexFiles(plan.dexDir)) == 0 {
		return failedResult(phase, "optimizing produced no code to package")
	}
	if !debug {
		for _, dex := range dexFiles(plan.dexDir) {
			if err := stripDexDebugInfo(dex); err != nil {
				return failedResult(entity.BuildPhaseR8, err.Error())
			}
		}
		if err := assertNoReadableGeneratedNames(plan.dexDir, resourceOut); err != nil {
			return failedResult(entity.BuildPhaseR8, err.Error())
		}
		if err := verifyComponentRenames(mapOutput, plan.componentRenames); err != nil {
			return failedResult(entity.BuildPhaseR8, err.Error())
		}
		plan.shrunkProto = resourceOut
		if plan.r8MetadataPath != "" {
			if err := finalizeR8Metadata(plan.r8MetadataPath, plan.dexDir); err != nil {
				// Never embed malformed or invented stats: drop
				// the metadata and say so.
				logger.Warn("The optimization report could not be included in the app bundle")
				logger.Debug(fmt.Sprintf("R8 build metadata unusable: %v", err))
				_ = os.Remove(plan.r8MetadataPath)
				plan.r8MetadataPath = ""
			}
		}
	}
	plan.compiled = true

	return &entity.BuildResult{Success: true}
}

// securityTemplates are the Guardian sources injected into a project
// when --guardian is requested. Every one of them must resolve
// through the same override-then-embedded path as project templates.
var securityTemplates = []string{
	"GuardianBridge.kt.tmpl",
	"RASPSecurityModule.kt.tmpl",
	"CertificatePinner.kt.tmpl",
	"IntegrityVerifier.kt.tmpl",
	"StringObfuscator.kt.tmpl",
}

// injectSecurityTemplates copies the Guardian security templates into
// the project sources. Any template that cannot be loaded or written
// is an error: the previous implementation skipped missing templates
// at debug level and still reported all of them injected, so a build
// could claim Guardian protection it did not contain.
func (uc *BuildProjectUseCase) injectSecurityTemplates(project *entity.Project, projPath string) error {
	securityDir := filepath.Join(projPath, "src", "main", "kotlin",
		strings.ReplaceAll(project.PackageName, ".", "/"), "security")
	if err := os.MkdirAll(securityDir, 0o755); err != nil {
		return fmt.Errorf("failed to create security directory %s: %w", securityDir, err)
	}

	injected := 0
	for _, tmpl := range securityTemplates {
		data, override, err := bundled.Load(uc.cfg.TAMKHome, "security/kotlin", tmpl)
		if err != nil {
			return fmt.Errorf("guardian security template %s: %w", tmpl, err)
		}
		if override != "" {
			logger.Debug(fmt.Sprintf("Using security template override %s", override))
		}
		content := strings.ReplaceAll(string(data), "{{PACKAGE}}", project.PackageName)
		outName := strings.TrimSuffix(tmpl, ".tmpl")
		if err := os.WriteFile(filepath.Join(securityDir, outName), []byte(content), 0o644); err != nil {
			return fmt.Errorf("failed to write security template %s: %w", outName, err)
		}
		injected++
	}

	logger.Debug(fmt.Sprintf("Guardian security templates injected to %s: %d templates", securityDir, injected))
	return nil
}

func (uc *BuildProjectUseCase) execute(cmd *exec.Cmd) error {
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (uc *BuildProjectUseCase) executeOutput(cmd *exec.Cmd) ([]byte, error) {
	return cmd.CombinedOutput()
}

// executeWithLoading runs a long, silent build stage (Kotlin
// compile, R8, D8) behind the loading spinner: the stage output is
// captured exactly as executeOutput does and only surfaces on
// failure, while the terminal shows the stage name and real elapsed
// time instead of a frozen screen. Fast stages keep their plain
// logger.Step lines; a spinner there would just flicker.
func (uc *BuildProjectUseCase) executeWithLoading(label string, cmd *exec.Cmd) ([]byte, error) {
	var out []byte
	err := progress.Run(os.Stderr, label, func() error {
		var runErr error
		out, runErr = cmd.CombinedOutput()
		return runErr
	})
	return out, err
}

// stageCause is the one cause every build stage reports: the
// tool's own output when it said something, and the exec error
// itself when it did not. A tool that cannot even start (an
// interpreter this device does not have, a missing executable
// bit) produces no output at all, and reporting only that empty
// output once turned every such failure into "build failed while
// compiling code: " with nothing after the colon — no cause, no
// path, no exit status, nothing to act on. The error carries all
// three, so it is the cause whenever the output is empty.
func stageCause(out []byte, err error) string {
	if cause := strings.TrimSpace(string(out)); cause != "" {
		return cause
	}
	if err != nil {
		return err.Error()
	}
	return "the tool produced no output and reported no error; run 'tamk setup' to repair the build tools"
}

// stageFailure is failedResult with stageCause, so no stage can
// report an empty cause by forgetting the error half.
func stageFailure(phase entity.BuildPhase, out []byte, err error) *entity.BuildResult {
	return failedResult(phase, stageCause(out, err))
}

func failedResult(phase entity.BuildPhase, msg string) *entity.BuildResult {
	// No logging here: the caller surfaces ErrorMsg once. Logging at every
	// layer printed the same failure three times (here, cobra, main).
	err := &errors.BuildError{Phase: string(phase), Err: fmt.Errorf("%s", msg)}
	return &entity.BuildResult{
		Success:  false,
		Phase:    phase,
		ErrorMsg: err.Error(),
	}
}
