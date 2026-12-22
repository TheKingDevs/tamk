package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Distribution hardening.
//
// A release build is the default and is always obfuscated with R8 in
// full mode (no ProGuard compatibility mode): code and resource
// shrinking, aggressive renaming with an illegible dictionary, debug
// metadata stripped, a hardened manifest, and a runtime signature
// check generated into the app. A debug build exists only when the
// user asks for it explicitly (--debug) and is never the silent
// default.
//
// Honest limits: none of this makes decompilation impossible. Anyone
// with the APK can still analyze it; obfuscation removes the readable
// names and structure that make that analysis cheap, and the runtime
// check detects re-signing with a different key. It is a much higher
// bar, not DRM and not a proof against a determined attacker who
// patches the check out. See documentation/SECURITY_HARDENING.md.

// hardeningVersion is part of the build cache key: bumping it forces a
// rebuild when the generated rules, manifest or guard change, so an
// APK built by an older, weaker pipeline is never reused silently.
const hardeningVersion = "10"

const (
	attrTrue  = "true"
	attrFalse = "false"
)

// The signature check runs in layers, earliest first, because the
// Android startup order gives injected code several chances to run
// before a ContentProvider:
//
//  1. AppComponentFactory (API 28+): Android instantiates the
//     factory before the Application class is even loaded, and every
//     component (activity, service, receiver, provider) is created
//     through it, in every process. The generated factory verifies
//     the signing certificate from the APK signing block before
//     instantiating anything; on mismatch it substitutes a guard
//     Application that stops the process in attachBaseContext, so no
//     app or library code runs first. A factory the project or a
//     library declared is wrapped, never dropped: the generated
//     factory extends it, so its constructor and static initializers
//     are the one piece of library code that still runs before the
//     check, by platform design.
//  2. Application.attachBaseContext: when the project declares no
//     custom Application, the generated guard Application verifies
//     with a real Context before providers, Application.onCreate and
//     any component. A custom Application class is kept (declared
//     under its illegible renamed name; replacing it would break
//     casts to it, and Kotlin classes are
//     final by default, so it cannot be subclassed either); on
//     API 28+ the factory layer still runs before its constructor,
//     and below that its constructor, static initializers and
//     attachBaseContext run before the provider layer. That residual
//     window on old Android with a custom Application is a platform
//     limit, documented in documentation/SECURITY_HARDENING.md.
//  3. ContentProvider with the maximum initOrder, declared in the
//     main process and in every other process the manifest uses:
//     providers are installed before Application.onCreate and before
//     the activity/service/receiver that started the process, so this
//     layer covers every entry point even if the layers above are
//     removed from a tampered manifest. Other providers are clamped
//     below the guard so none can tie or outrank it.
//
// None of this is DRM: whoever edits the APK can also delete these
// declarations. The layers make sure that code merely added to a
// re-signed copy does not get to run before the check notices.
// The generated guard classes ship with illegible names in the same
// flat package R8 repackages everything else into, drawn from the
// same look-alike alphabet as the obfuscation dictionary. A readable
// name in the manifest or the DEX (the old TamkGuardFactory and
// friends, next to a package full of dictionary names) is a signpost
// straight to the signature check: it tells whoever decompiles the
// APK exactly which three classes to delete. Illegible names remove
// the signpost; they do not make the check unfindable for someone
// who reads the obfuscated code and follows the startup path.
//
// Names are derived deterministically from the application package,
// one per role, so builds are reproducible, every app gets different
// names, and the manifest, the generated source and the keep rules
// always agree without a shared state file.
const guardPackage = "o"

type guardNames struct {
	verifier    string // simple name of the verification object
	factory     string // fully qualified
	application string // fully qualified
	provider    string // fully qualified
	authority   string // provider authority suffix token
	metaData    string // meta-data name recording the wrapped factory
}

func guardNamesFor(packageName string) guardNames {
	// Roles derive independently, so resolve the rare hash
	// collision deterministically instead of generating two
	// classes with the same name for an unlucky package.
	used := map[string]bool{}
	unique := func(role string) string {
		for attempt := 0; ; attempt++ {
			candidate := role
			if attempt > 0 {
				candidate += ":" + strconv.Itoa(attempt)
			}
			name := illegibleName(packageName, candidate)
			if !used[name] {
				used[name] = true
				return name
			}
		}
	}
	authority := illegibleToken(packageName, "authority")
	metaToken := illegibleToken(packageName, "metadata")
	for attempt := 1; metaToken == authority; attempt++ {
		metaToken = illegibleToken(packageName, "metadata:"+strconv.Itoa(attempt))
	}
	return guardNames{
		verifier:    unique("verifier"),
		factory:     guardPackage + "." + unique("factory"),
		application: guardPackage + "." + unique("application"),
		provider:    guardPackage + "." + unique("provider"),
		authority:   authority,
		metaData:    packageName + "." + metaToken,
	}
}

// illegibleName is a six-character class name over the dictionary
// alphabet (l, I, 1, O, 0), never starting with a digit.
func illegibleName(packageName, role string) string {
	sum := sha256.Sum256([]byte("guard-name\x00" + packageName + "\x00" + role))
	const first = "lIO"
	const rest = "lI1O0"
	name := make([]byte, 6)
	name[0] = first[int(sum[0])%len(first)]
	for i := 1; i < len(name); i++ {
		name[i] = rest[int(sum[i])%len(rest)]
	}
	return string(name)
}

// illegibleToken is the lowercase form for names that must stay
// lowercase by platform convention (provider authorities, meta-data
// names): ten characters over l, i, 1, o, 0.
func illegibleToken(packageName, role string) string {
	sum := sha256.Sum256([]byte("guard-token\x00" + packageName + "\x00" + role))
	const alphabet = "li1o0"
	token := make([]byte, 10)
	token[0] = 'l'
	for i := 1; i < len(token); i++ {
		token[i] = alphabet[int(sum[i])%len(alphabet)]
	}
	return string(token)
}

func guardProviderClass(packageName string) string {
	return guardNamesFor(packageName).provider
}

func guardApplicationClass(packageName string) string {
	return guardNamesFor(packageName).application
}

func guardFactoryClass(packageName string) string {
	return guardNamesFor(packageName).factory
}

func guardAuthorities(packageName string) string {
	return packageName + "." + guardNamesFor(packageName).authority
}

// Readable guard names from before the illegible rename. A manifest
// staged by an older build can still carry them; hardening must
// recognize and replace them instead of treating them as a custom
// Application/factory/provider the project declared.
func legacyGuardProviderClass(packageName string) string {
	return packageName + ".TamkGuardProvider"
}

func legacyGuardApplicationClass(packageName string) string {
	return packageName + ".TamkGuardApplication"
}

func legacyGuardFactoryClass(packageName string) string {
	return packageName + ".TamkGuardFactory"
}

func isGuardClass(packageName, className string) bool {
	names := guardNamesFor(packageName)
	return className == names.provider || className == names.application ||
		className == names.factory || className == legacyGuardProviderClass(packageName) ||
		className == legacyGuardApplicationClass(packageName) ||
		className == legacyGuardFactoryClass(packageName)
}

// guardPlan is what hardenManifest decided the generated guard source
// must look like for this manifest: the factory it wraps (empty when
// the platform factory is the base) and whether the project declares
// its own Application class.
type guardPlan struct {
	declaredFactory   string
	customApplication bool
	// componentRenames maps every application-package class the
	// manifest names to the illegible name the shipped manifest
	// declares it under. R8 is forced to the same names with
	// -applymapping, so manifest and DEX agree.
	componentRenames map[string]string
}

// mappingDir is where R8 mapping/seeds/usage land: inside the project,
// outside the APK/AAB, at a predictable path the user can archive per
// release. The mapping file is the only way back from an obfuscated
// stack trace, so it must be kept with the release it belongs to and
// must never ship inside the package.
func mappingDir(projectPath string) string {
	return filepath.Join(projectPath, "build", "outputs", "mapping", "release")
}

// releaseKeepRules is the base rule set for every release build.
// Entry points Android instantiates by name from the manifest keep
// their constructor but not their name. R8 alone never renames a
// class the manifest names (its resource shrinker pins it), so
// hardenManifest rewrites the manifest to illegible derived names
// first and the caller forces R8 to the same names with
// -applymapping; explicit intents and class references in code are
// rewritten by R8 to match, and the mapping is verified after the
// pass. Code that looks a component up by its original name string
// (Class.forName("...MainActivity")) breaks under this renaming,
// and a keep rule pinning the name fails the build instead of
// shipping a manifest/DEX mismatch. Everything else (methods,
// fields, library and app classes) is renamed too. Layout onClick
// handlers and custom views get their keep rules from aapt2
// (--proguard), whose manifest-component rules the caller
// neutralizes; library consumer rules (proguard.txt in AARs) are
// appended by the caller, followed by the project's own
// proguard-rules.pro when present.
func releaseKeepRules(packageName, dictionaryPath, seedsPath, usagePath string) string {
	var b strings.Builder
	b.WriteString(`# Generated by tamk for the distribution (release) build.
# R8 full mode: shrinking, optimization and obfuscation are all on.

# Components Android instantiates by name from the manifest: keep
# the class and its constructor from shrinking, but let R8 rename
# them. The manifest already declares application-package
# components under illegible names and -applymapping forces the
# same names here, so no readable component name ships.
-keep,allowobfuscation class * extends android.app.Activity { <init>(); }
-keep,allowobfuscation class * extends android.app.Application { <init>(); }
-keep,allowobfuscation class * extends android.app.Service { <init>(); }
-keep,allowobfuscation class * extends android.content.BroadcastReceiver { <init>(); }
-keep,allowobfuscation class * extends android.content.ContentProvider { <init>(); }
-keep,allowobfuscation class * extends android.app.backup.BackupAgent { <init>(); }

# WebView JavaScript bridges are looked up by name at runtime.
-keepclassmembers class * {
    @android.webkit.JavascriptInterface <methods>;
}

# Enums and Parcelable CREATORs are accessed reflectively by the
# framework and by serialization code.
-keepclassmembers enum * {
    public static **[] values();
    public static ** valueOf(java.lang.String);
}
-keepclassmembers class * implements android.os.Parcelable {
    public static final ** CREATOR;
}

# Attributes kept: generic signatures and runtime annotations are
# load-bearing (Compose, lifecycle, SavedState and @JavascriptInterface
# read them reflectively; R8 rewrites Kotlin metadata to the obfuscated
# names). SourceFile and LineNumberTable are deliberately NOT kept:
# release stack traces carry obfuscated names only and are deobfuscated
# with mapping.txt, which never ships in the package.
-keepattributes Signature,InnerClasses,EnclosingMethod,AnnotationDefault,RuntimeVisibleAnnotations,RuntimeVisibleParameterAnnotations,RuntimeVisibleTypeAnnotations
-keepattributes !SourceFile,!LineNumberTable,!LocalVariableTable,!LocalVariableTypeTable

# Verbose/debug logging is compiled out of distribution builds.
# Info and above stay: 'tamk logs' reads them from the installed
# app, and genuine failures must remain diagnosable in the field.
# Never log secrets or user data at info level or above.
-assumenosideeffects class android.util.Log {
    public static *** v(...);
    public static *** d(...);
}

# Aggressive renaming: one flat package, access widening and overload
# reuse, names drawn from an illegible dictionary.
-repackageclasses o
-allowaccessmodification
-overloadaggressively
`)
	fmt.Fprintf(&b, "-obfuscationdictionary %s\n", dictionaryPath)
	fmt.Fprintf(&b, "-classobfuscationdictionary %s\n", dictionaryPath)
	fmt.Fprintf(&b, "-packageobfuscationdictionary %s\n", dictionaryPath)
	fmt.Fprintf(&b, "-printseeds %s\n", seedsPath)
	fmt.Fprintf(&b, "-printusage %s\n", usagePath)
	b.WriteString(`
-dontwarn org.jetbrains.annotations.**
-dontwarn kotlin.**
-dontwarn androidx.**
-dontwarn org.jspecify.**
`)
	// The guard classes are named in the manifest under illegible
	// names derived from the package; keep those exact names (the
	// manifest is written before R8 runs, so renaming them here
	// would desynchronize it) and the framework entry points Android
	// calls by reflection. Private members still rename.
	for _, class := range []string{
		guardProviderClass(packageName),
		guardApplicationClass(packageName),
		guardFactoryClass(packageName),
	} {
		fmt.Fprintf(&b, "-keep class %s { <init>(); public *; protected *; }\n", class)
	}
	return b.String()
}

// aaptManifestKeepRe matches one aapt2-generated keep rule for a
// class the manifest names: "-keep class com.example.MainActivity
// { <init>(); }". aapt2 precedes each rule with a "# Referenced at
// <file>:<line>" comment naming where the class was referenced.
var aaptManifestKeepRe = regexp.MustCompile(`^-keep class (\S+) \{ <init>\(\); \}$`)

// neutralizeAaptKeepRules rewrites the aapt2 keep rules for classes
// referenced from the manifest so R8 may rename them (rewriting the
// manifest references to match) instead of shipping readable
// component names. Rules referenced from layouts (custom views,
// whose constructors the layout inflater calls by the class name
// written in the layout) and android:onClick member keeps are left
// exactly as aapt2 wrote them: the layout is not rewritten for
// those, so renaming would break inflation and click handling.
// The generated guard classes keep their exact illegible names,
// and keeps for components the manifest already declares under an
// illegible renamed name are dropped (see below).
func neutralizeAaptKeepRules(rules, packageName string, renamedTargets map[string]bool) string {
	lines := strings.Split(rules, "\n")
	manifestRef := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# Referenced at ") {
			manifestRef = strings.Contains(trimmed, "AndroidManifest.xml")
			continue
		}
		if !manifestRef {
			continue
		}
		if m := aaptManifestKeepRe.FindStringSubmatch(trimmed); m != nil &&
			!isGuardClass(packageName, m[1]) {
			if renamedTargets[m[1]] {
				// The manifest already declares this component
				// under its illegible name; a keep rule for that
				// name matches no original class. The base
				// supertype rules keep the class and constructor,
				// and -applymapping forces the name.
				lines[i] = ""
			} else {
				lines[i] = "-keep,allowobfuscation class " + m[1] + " { <init>(); }"
			}
		}
		manifestRef = false
	}
	return strings.Join(lines, "\n")
}

// readableGeneratedNames are the readable names generated code used
// to ship under. None of them may appear in a distribution package:
// the guard, the logger and the WebApp runtime are generated by the
// build, so a readable name for any of them in the DEX or the
// manifest is either a regression in the pipeline or a keep rule
// that pinned it, and the build fails instead of shipping the
// signpost. Patterns are class-descriptor shaped ("/TamkLog;") so a
// user string literal that merely mentions a name does not trip it.
var readableGeneratedNames = []string{
	"/TamkGuard", ".TamkGuard", "tamk.guard",
	"/TamkLog;", "/TamkLog$",
	"/TamkWebRuntime;", "/TamkWebRuntime$",
}

// assertNoReadableGeneratedNames scans the DEX files and the shrunk
// proto manifest for readable generated names after R8.
func assertNoReadableGeneratedNames(dexDir, protoPackagePath string) error {
	scan := func(name string, data []byte) error {
		for _, banned := range readableGeneratedNames {
			if bytes.Contains(data, []byte(banned)) {
				return fmt.Errorf("refusing to ship a distribution build with the readable generated name %q in %s: generated classes must stay illegible (a keep rule in proguard-rules.pro may be pinning the name)", strings.Trim(banned, "/;$"), name)
			}
		}
		return nil
	}
	entries, err := os.ReadDir(dexDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".dex") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dexDir, entry.Name())) // #nosec G304 -- build scratch output of this build
		if err != nil {
			return err
		}
		if err := scan(entry.Name(), data); err != nil {
			return err
		}
	}
	if protoPackagePath == "" {
		return nil
	}
	reader, err := zip.OpenReader(protoPackagePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, f := range reader.File {
		if f.Name != "AndroidManifest.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close() // read-only zip entry, nothing to flush
		if err != nil {
			return err
		}
		return scan("AndroidManifest.xml", data)
	}
	return nil
}

// verifyComponentRenames checks the R8 mapping against the renames
// the shipped manifest already declares. If a keep rule (the
// project's own proguard-rules.pro) pinned a component's readable
// name, the manifest and the DEX would disagree and the app would
// not start; failing the build here, naming the component, is the
// honest outcome. Pinning a manifest component name is incompatible
// with renaming it: reflection by original name must move to the
// mapping file or to a keepclassmembers rule that allows renaming.
func verifyComponentRenames(mappingPath string, renames map[string]string) error {
	if len(renames) == 0 {
		return nil
	}
	data, err := os.ReadFile(mappingPath) // #nosec G304 -- mapping path generated by this build
	if err != nil {
		return err
	}
	mapped := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || line[0] == ' ' || line[0] == '#' {
			continue
		}
		if orig, obfuscated, found := strings.Cut(strings.TrimSuffix(line, ":"), " -> "); found {
			mapped[orig] = obfuscated
		}
	}
	var originals []string
	for orig := range renames {
		originals = append(originals, orig)
	}
	sort.Strings(originals)
	for _, orig := range originals {
		if got := mapped[orig]; got != renames[orig] {
			return fmt.Errorf("refusing to ship: %s was renamed to %s in the manifest but the code kept the name %q (a keep rule in proguard-rules.pro is pinning it); remove that keep so the component can be renamed, or keep only the members reflection needs with -keepclassmembers,allowobfuscation", orig, renames[orig], got)
		}
	}
	return nil
}

// applyMappingRules renders the -applymapping file forcing R8 to
// the illegible component names the manifest declares.
func applyMappingRules(renames map[string]string) string {
	var originals []string
	for orig := range renames {
		originals = append(originals, orig)
	}
	sort.Strings(originals)
	var b strings.Builder
	for _, orig := range originals {
		fmt.Fprintf(&b, "%s -> %s:\n", orig, renames[orig])
	}
	return b.String()
}

// obfuscationDictionary generates the renaming dictionary: short
// names over an alphabet of look-alike characters (l, I, 1, O, 0), so
// decompiled code reads as noise instead of words. Deterministic, so
// builds are reproducible for the same inputs.
func obfuscationDictionary() string {
	alphabet := []byte{'l', 'I', '1', 'O', '0'}
	var names []string
	for length := 3; length <= 6; length++ {
		var gen func(prefix []byte, depth int)
		gen = func(prefix []byte, depth int) {
			if depth == length {
				// Identifiers cannot start with a digit.
				if prefix[0] == '1' || prefix[0] == '0' {
					return
				}
				names = append(names, string(prefix))
				return
			}
			for _, c := range alphabet {
				gen(append(prefix, c), depth+1)
			}
		}
		gen(nil, 0)
	}
	rng := rand.New(rand.NewSource(1)) // #nosec G404 -- deterministic shuffle for reproducible builds, not security randomness
	rng.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	return strings.Join(names, "\n") + "\n"
}

// Injected hardening resources. Names are opaque so the shipped
// resource table (an AAB carries resource names in proto form) does
// not label which resource is the network/backup policy, and long
// enough not to collide with project resources; the overlay is
// linked at the lowest priority, so a project resource with the
// same name still wins.
const (
	networkSecurityConfigName = "o1l0i1o0l1i0"
	backupRulesName           = "o1l0i1o0l1i1"
	dataExtractionRulesName   = "o1l0i1o0l1i2"
)

var injectedResources = map[string]string{
	"xml/" + networkSecurityConfigName + ".xml": `<?xml version="1.0" encoding="utf-8"?>
<network-security-config>
    <base-config cleartextTrafficPermitted="false">
        <trust-anchors>
            <certificates src="system" />
        </trust-anchors>
    </base-config>
</network-security-config>
`,
	"xml/" + backupRulesName + ".xml": `<?xml version="1.0" encoding="utf-8"?>
<full-backup-content>
    <exclude domain="root" path="." />
    <exclude domain="file" path="." />
    <exclude domain="database" path="." />
    <exclude domain="sharedpref" path="." />
    <exclude domain="external" path="." />
</full-backup-content>
`,
	"xml/" + dataExtractionRulesName + ".xml": `<?xml version="1.0" encoding="utf-8"?>
<data-extraction-rules>
    <cloud-backup>
        <exclude domain="root" path="." />
        <exclude domain="file" path="." />
        <exclude domain="database" path="." />
        <exclude domain="sharedpref" path="." />
        <exclude domain="external" path="." />
    </cloud-backup>
    <device-transfer>
        <exclude domain="root" path="." />
        <exclude domain="file" path="." />
        <exclude domain="database" path="." />
        <exclude domain="sharedpref" path="." />
        <exclude domain="external" path="." />
    </device-transfer>
</data-extraction-rules>
`,
}

// hardenManifest applies the distribution (or debug) manifest policy
// to the merged manifest and returns the resources that must be
// injected for the references it adds.
//
// Release policy:
//   - debuggable is forced to false (a distribution APK is never
//     debuggable, even if the project manifest says otherwise);
//   - allowBackup is forced to false and backup/extraction rules that
//     exclude everything are referenced when the project has none;
//   - cleartext traffic defaults to false with a network security
//     config that trusts only system CAs. A project that explicitly
//     sets usesCleartextTraffic="true" keeps it (that is the explicit
//     exception), with a loud warning;
//   - extractNativeLibs=false: native libraries are stored
//     uncompressed and page-aligned, so they are mapped directly
//     instead of being extracted to disk;
//   - the signature guard is declared at every startup layer the
//     platform offers (component factory, Application when the
//     project declares none, provider in every process used), and
//     android:zygotePreloadName is removed: preload code runs in the
//     app-zygote before any verification is possible, and it is a
//     performance hint, never a correctness requirement.
//
// Debug policy: debuggable=true, no guard, everything else left as the
// project declared it. A debug APK is for the developer's own device
// and must never be distributed.
func hardenManifest(root *manifestNode, packageName string, debug bool) (inject map[string]string, warnings []string, plan guardPlan) {
	return hardenManifestForApplication(root, packageName, packageName, debug)
}

func hardenManifestForApplication(root *manifestNode, packageName, applicationPackage string, debug bool) (inject map[string]string, warnings []string, plan guardPlan) {
	app := root.child(componentApplication)
	if app == nil {
		app = &manifestNode{Name: componentApplication}
		root.Children = append(root.Children, app)
	}
	if debug {
		app.setAttr("android:debuggable", attrTrue)
		return nil, nil, plan
	}

	if app.attr("android:debuggable") == attrTrue {
		warnings = append(warnings, "AndroidManifest.xml sets android:debuggable=\"true\"; forcing it to false for the distribution build (use --debug for a debuggable APK)")
	}
	app.setAttr("android:debuggable", attrFalse)

	if app.attr("android:allowBackup") == attrTrue {
		warnings = append(warnings, "AndroidManifest.xml sets android:allowBackup=\"true\"; forcing it to false for the distribution build so app data cannot be extracted through backup")
	}
	app.setAttr("android:allowBackup", attrFalse)

	inject = map[string]string{}
	if app.attr("android:fullBackupContent") == "" {
		app.setAttr("android:fullBackupContent", "@xml/"+backupRulesName)
		inject["xml/"+backupRulesName+".xml"] = injectedResources["xml/"+backupRulesName+".xml"]
	}
	// android:dataExtractionRules exists only from API 31; linking it
	// against an older platform jar fails, and allowBackup=false
	// already covers older targets.
	targetSDK := 0
	if sdk := root.child("uses-sdk"); sdk != nil {
		targetSDK, _ = strconv.Atoi(sdk.attr("android:targetSdkVersion"))
	}
	if targetSDK >= 31 && app.attr("android:dataExtractionRules") == "" {
		app.setAttr("android:dataExtractionRules", "@xml/"+dataExtractionRulesName)
		inject["xml/"+dataExtractionRulesName+".xml"] = injectedResources["xml/"+dataExtractionRulesName+".xml"]
	}

	switch app.attr("android:usesCleartextTraffic") {
	case attrTrue:
		warnings = append(warnings, "AndroidManifest.xml explicitly enables cleartext traffic (android:usesCleartextTraffic=\"true\"); keeping it for this build — prefer HTTPS and remove the exception if the server supports it")
	case "":
		app.setAttr("android:usesCleartextTraffic", attrFalse)
	}
	if app.attr("android:networkSecurityConfig") == "" && app.attr("android:usesCleartextTraffic") != attrTrue {
		app.setAttr("android:networkSecurityConfig", "@xml/"+networkSecurityConfigName)
		inject["xml/"+networkSecurityConfigName+".xml"] = injectedResources["xml/"+networkSecurityConfigName+".xml"]
	}

	app.setAttr("android:extractNativeLibs", attrFalse)

	if app.attr("android:zygotePreloadName") != "" {
		removeAttr(app, "android:zygotePreloadName")
		warnings = append(warnings, "AndroidManifest.xml sets android:zygotePreloadName; removing it for the distribution build because preload code runs before the signature check can run (it is a startup performance hint, not a correctness requirement)")
	}

	// Layer 1: component factory. Wrap a declared factory (the
	// project or a library may set one) instead of replacing it, so
	// component instantiation keeps its behavior and gains the
	// check in front of it. The wrapped class is recorded in
	// meta-data so hardening an already hardened manifest (tests,
	// rebuilds of a staged tree) keeps the same plan.
	plan.declaredFactory = guardMetaData(app, packageName)
	declaredFactory := expandClassName(packageName, app.attr("android:appComponentFactory"))
	switch {
	case declaredFactory == "":
		// No factory declared: the generated one extends the
		// platform factory.
	case declaredFactory == guardFactoryClass(packageName) ||
		declaredFactory == legacyGuardFactoryClass(packageName):
		// Already hardened; plan.declaredFactory came from meta-data.
	default:
		plan.declaredFactory = declaredFactory
	}
	app.setAttr("android:appComponentFactory", guardFactoryClass(packageName))
	if plan.declaredFactory != "" {
		setGuardMetaData(app, packageName, plan.declaredFactory)
	}

	// Layer 2: Application. Only when the project declares none:
	// replacing a custom Application would break code that casts
	// to it, and a Kotlin Application class is final unless marked
	// open, so it cannot be subclassed safely either.
	switch appName := expandClassName(packageName, app.attr("android:name")); {
	case appName == "":
		app.setAttr("android:name", guardApplicationClass(packageName))
	case appName == guardApplicationClass(packageName) ||
		appName == legacyGuardApplicationClass(packageName):
		// Already hardened; refresh a legacy readable name.
		app.setAttr("android:name", guardApplicationClass(packageName))
	default:
		plan.customApplication = true
		warnings = append(warnings, "AndroidManifest.xml declares a custom Application class ("+appName+"); it is kept as declared, so on Android below API 28 its constructor and attachBaseContext run before the signature check (the component factory covers API 28 and newer, and the guard provider still runs before onCreate and every component)")
	}

	// Layer 3: guard providers. Clamp every other provider below
	// the guard first: initOrder ties at the maximum would let a
	// library (or injected) provider run first depending on sort
	// stability, which is exactly the window this closes.
	isGuard := func(child *manifestNode) bool {
		if child.Name != componentProvider {
			return false
		}
		name := expandClassName(packageName, child.attr("android:name"))
		return name == guardProviderClass(packageName) ||
			name == legacyGuardProviderClass(packageName)
	}
	for _, child := range app.Children {
		if child.Name != componentProvider || isGuard(child) {
			continue
		}
		if order, err := strconv.Atoi(child.attr("android:initOrder")); err == nil && order >= guardInitOrder {
			child.setAttr("android:initOrder", strconv.Itoa(guardInitOrder-1))
		}
	}
	// One guard provider per process the manifest uses: a component
	// in a secondary process starts that process without the main
	// process providers, so the check must be declared there too.
	// A guard declared by an earlier hardening pass is refreshed
	// to the current attributes instead of being left stale.
	processes := manifestProcesses(app, packageName)
	existing := map[string]bool{}
	for _, child := range app.Children {
		if isGuard(child) {
			process := child.attr("android:process")
			existing[process] = true
			child.setAttr("android:name", guardProviderClass(packageName))
			child.setAttr("android:authorities", guardAuthoritiesFor(applicationPackage, process))
			child.setAttr("android:exported", attrFalse)
			child.setAttr("android:initOrder", strconv.Itoa(guardInitOrder))
			child.setAttr("android:directBootAware", attrTrue)
		}
	}
	var guards []*manifestNode
	for _, process := range processes {
		if existing[process] {
			continue
		}
		provider := &manifestNode{Name: componentProvider}
		provider.setAttr("android:name", guardProviderClass(packageName))
		provider.setAttr("android:authorities", guardAuthoritiesFor(applicationPackage, process))
		provider.setAttr("android:exported", attrFalse)
		provider.setAttr("android:initOrder", strconv.Itoa(guardInitOrder))
		// Direct-boot aware so the check also runs when a
		// direct-boot component starts the process before unlock.
		provider.setAttr("android:directBootAware", attrTrue)
		if process != "" {
			provider.setAttr("android:process", process)
		}
		guards = append(guards, provider)
	}
	if len(guards) > 0 {
		app.Children = append(guards, app.Children...)
	}

	// No readable component names ship. R8 does not rename classes
	// the manifest names (its resource shrinker pins them), so the
	// manifest is rewritten here to illegible derived names and R8
	// is forced to the same names with -applymapping; explicit
	// intents and class references in code are rewritten by R8 to
	// match. Only application-package classes are renamed: library
	// components keep the names their consumer rules choose.
	plan.componentRenames = renameManifestComponents(app, packageName)
	return inject, warnings, plan
}

// renameManifestComponents rewrites every application-package class
// the manifest names (components, a custom Application, backup
// agent, manage-space activity, alias targets) to an illegible
// derived name in the flat obfuscated package, and returns the
// original -> illegible map for -applymapping. The guard classes
// are already illegible and library classes are left alone.
func renameManifestComponents(app *manifestNode, packageName string) map[string]string {
	renames := map[string]string{}
	names := guardNamesFor(packageName)
	used := map[string]bool{
		names.factory: true, names.application: true,
		names.provider: true, guardPackage + "." + names.verifier: true,
	}
	rename := func(node *manifestNode, attr string) {
		expanded := expandClassName(packageName, node.attr(attr))
		if expanded == "" || !strings.HasPrefix(expanded, packageName+".") ||
			isGuardClass(packageName, expanded) {
			return
		}
		target, ok := renames[expanded]
		if !ok {
			for attempt := 0; ; attempt++ {
				role := "component:" + expanded
				if attempt > 0 {
					role += ":" + strconv.Itoa(attempt)
				}
				target = guardPackage + "." + illegibleName(packageName, role)
				if !used[target] {
					break
				}
			}
			used[target] = true
			renames[expanded] = target
		}
		node.setAttr(attr, target)
	}
	rename(app, "android:name")
	rename(app, "android:backupAgent")
	rename(app, "android:manageSpaceActivity")
	for _, child := range app.Children {
		switch child.Name {
		case componentActivity, componentService, componentReceiver, componentProvider:
			rename(child, "android:name")
		case componentActivityAlias:
			rename(child, "android:targetActivity")
		}
	}
	return renames
}

// guardInitOrder is the maximum provider initOrder: Android installs
// providers from the highest initOrder down, so the guard runs before
// every other provider in the process.
const guardInitOrder = 2147483647

// The meta-data entry recording the factory the generated guard
// factory wraps (so re-hardening a manifest keeps the same plan)
// ships under an illegible derived name with an encoded value: the
// shipped manifest must not label the entry or name the wrapped
// class in plain text. The legacy readable name/value from older
// builds is still recognized on read and rewritten.
const legacyGuardFactoryMetaData = "tamk.guard.declaredFactory"

// expandClassName resolves a manifest class name the way Android
// does: ".Foo" and "Foo" are relative to the package, a fully
// qualified name is kept as written.
func expandClassName(packageName, name string) string {
	switch {
	case name == "":
		return ""
	case strings.HasPrefix(name, "."):
		return packageName + name
	case !strings.Contains(name, "."):
		return packageName + "." + name
	default:
		return name
	}
}

// manifestProcesses returns the distinct processes components run
// in: the main process first (empty string, meaning the application
// process), then each android:process a component declares, in
// manifest order. A process equal to the application process needs
// no second guard provider.
func manifestProcesses(app *manifestNode, packageName string) []string {
	mainProcess := app.attr("android:process")
	if mainProcess == "" {
		mainProcess = packageName
	}
	processes := []string{""}
	seen := map[string]bool{"": true, mainProcess: true}
	for _, child := range app.Children {
		switch child.Name {
		case componentActivity, componentActivityAlias, componentService, componentReceiver, componentProvider:
		default:
			continue
		}
		process := child.attr("android:process")
		if process == "" || seen[process] {
			continue
		}
		seen[process] = true
		processes = append(processes, process)
	}
	return processes
}

// guardAuthoritiesFor is the provider authority for one process:
// the main process keeps the original authority, secondary
// processes get a sanitized suffix so authorities stay unique.
func guardAuthoritiesFor(packageName, process string) string {
	if process == "" {
		return guardAuthorities(packageName)
	}
	// Injective encoding: a plain "replace with _" would give
	// ":sync" and "_sync" the same authority, and Android
	// refuses to install an APK with a duplicate authority.
	var b strings.Builder
	for _, r := range process {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '_':
			b.WriteString("__")
		default:
			fmt.Fprintf(&b, "_%02x", r)
		}
	}
	return guardAuthorities(packageName) + "." + b.String()
}

func removeAttr(n *manifestNode, name string) {
	attrs := n.Attrs[:0]
	for _, a := range n.Attrs {
		if a.Name != name {
			attrs = append(attrs, a)
		}
	}
	n.Attrs = attrs
}

func guardMetaData(app *manifestNode, packageName string) string {
	name := guardNamesFor(packageName).metaData
	for _, child := range app.Children {
		if child.Name != "meta-data" {
			continue
		}
		switch child.attr("android:name") {
		case name:
			return decodeMetaDataValue(child.attr("android:value"))
		case legacyGuardFactoryMetaData:
			return child.attr("android:value")
		}
	}
	return ""
}

func setGuardMetaData(app *manifestNode, packageName, value string) {
	name := guardNamesFor(packageName).metaData
	encoded := encodeMetaDataValue(value)
	for _, child := range app.Children {
		if child.Name == "meta-data" &&
			(child.attr("android:name") == name ||
				child.attr("android:name") == legacyGuardFactoryMetaData) {
			child.setAttr("android:name", name)
			child.setAttr("android:value", encoded)
			return
		}
	}
	meta := &manifestNode{Name: "meta-data"}
	meta.setAttr("android:name", name)
	meta.setAttr("android:value", encoded)
	app.Children = append(app.Children, meta)
}

// encodeMetaDataValue is plain base64url: enough that the wrapped
// factory class name is not readable in the shipped manifest, not a
// secret (the class is right there in the DEX, renamed).
func encodeMetaDataValue(value string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

func decodeMetaDataValue(value string) string {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return ""
	}
	return string(decoded)
}

// writeInjectedResources materializes the hardening resources into a
// scratch res/ directory for aapt2 compile.
func writeInjectedResources(scratch string, inject map[string]string) (string, error) {
	if len(inject) == 0 {
		return "", nil
	}
	resDir := filepath.Join(scratch, "tamk-res")
	for rel, content := range inject {
		dest := filepath.Join(resDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return "", err
		}
		if err := os.WriteFile(dest, []byte(content), 0o600); err != nil {
			return "", err
		}
	}
	return resDir, nil
}

// keytool prints "SHA256: AA:BB:..."; apksigner prints
// "SHA-256 digest: aabb...". Both forms are accepted.
var certFingerprintRe = regexp.MustCompile(`(?i)SHA-?256(?::|\s+digest:)\s*([0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){31}|[0-9A-Fa-f]{64})`)

// parseCertFingerprints extracts SHA-256 certificate fingerprints from
// keytool -list -v / apksigner verify --print-certs output, normalized
// to lowercase hex without separators, deduplicated and sorted.
func parseCertFingerprints(output string) []string {
	seen := map[string]bool{}
	var prints []string
	for _, m := range certFingerprintRe.FindAllStringSubmatch(output, -1) {
		fp := strings.ToLower(strings.ReplaceAll(m[1], ":", ""))
		if !seen[fp] {
			seen[fp] = true
			prints = append(prints, fp)
		}
	}
	sort.Strings(prints)
	return prints
}

// keystoreCertFingerprints reads the signing certificate fingerprint(s)
// from the keystore that will sign the build, so the expected hash
// embedded in the guard always tracks the key actually used: swapping
// the keystore changes the embedded expectation automatically.
func keystoreCertFingerprints(ctx context.Context, toolsDir, keystorePath, password string) ([]string, error) {
	keytoolPath, err := tools.ResolveKeytool(toolsDir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, keytoolPath, "-list", "-v", // #nosec G204 -- keytool resolved by the JDK resolver, fixed argv, password via env
		"-keystore", keystorePath,
		"-storepass:env", "TAMK_KS_PASS",
		"-noprompt",
	)
	cmd.Env = append(os.Environ(), "TAMK_KS_PASS="+password)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("read signing certificate from keystore: %s", stageCause(output, err))
	}
	prints := parseCertFingerprints(string(output))
	if len(prints) == 0 {
		return nil, fmt.Errorf("no SHA-256 certificate fingerprint found in keystore %s; cannot embed the signature check", keystorePath)
	}
	return prints, nil
}

// encodeGuardHash XOR-encodes a certificate hash for embedding in the
// generated guard source, so the expected value is not a plain hex
// string sitting in the DEX waiting to be swapped. This raises the
// cost of patching; it does not make patching impossible.
func encodeGuardHash(hashHex string) ([]int, error) {
	raw, err := hex.DecodeString(hashHex)
	if err != nil {
		return nil, err
	}
	encoded := make([]int, len(raw))
	for i, b := range raw {
		encoded[i] = int(b) ^ 0x5a ^ (i * 31 & 0xff)
	}
	return encoded, nil
}

// decodeGuardHash is the Go mirror of the runtime decode, used by
// tests to prove the generated encoding round-trips.
func decodeGuardHash(encoded []int) string {
	raw := make([]byte, len(encoded))
	for i, v := range encoded {
		raw[i] = byte((v ^ 0x5a ^ (i * 31 & 0xff)) & 0xff) // #nosec G115 -- masked to one byte by construction
	}
	return hex.EncodeToString(raw)
}

// signatureMatches is the Go mirror of the runtime comparison: the
// app is intact only when one of its actual signing certificates is
// exactly an expected one.
func signatureMatches(expected, actual []string) bool {
	for _, a := range actual {
		for _, e := range expected {
			ea, err1 := hex.DecodeString(e)
			aa, err2 := hex.DecodeString(a)
			if err1 == nil && err2 == nil && len(ea) == len(aa) {
				diff := 0
				for i := range ea {
					diff |= int(ea[i] ^ aa[i])
				}
				if diff == 0 {
					return true
				}
			}
		}
	}
	return false
}

// guardSource generates the Kotlin signature guard compiled into
// release builds: the verification object plus the three entry
// points Android instantiates by name (component factory,
// Application, provider). The expected certificate hash(es) come
// from the keystore used for this build. On mismatch (re-signed
// with another key, debuggable flag flipped, wrong package) the
// process stops with a generic message and no detail about what
// failed, before app or library code runs.
func guardSource(packageName string, fingerprints []string, plan guardPlan) (string, error) {
	var arrays []string
	for _, fp := range fingerprints {
		encoded, err := encodeGuardHash(fp)
		if err != nil {
			return "", fmt.Errorf("encode certificate fingerprint: %w", err)
		}
		parts := make([]string, len(encoded))
		for i, v := range encoded {
			parts[i] = strconv.Itoa(v)
		}
		arrays = append(arrays, "intArrayOf("+strings.Join(parts, ",")+")")
	}
	baseFactory := plan.declaredFactory
	if baseFactory == "" {
		baseFactory = "android.app.AppComponentFactory"
	}
	names := guardNamesFor(packageName)
	replacer := strings.NewReplacer(
		"__PACKAGE__", packageName,
		"__VERIFIER__", names.verifier,
		"__FACTORY__", strings.TrimPrefix(names.factory, guardPackage+"."),
		"__APPLICATION__", strings.TrimPrefix(names.application, guardPackage+"."),
		"__PROVIDER__", strings.TrimPrefix(names.provider, guardPackage+"."),
		"__BASE_FACTORY__", baseFactory,
		"__EXPECTED__", strings.Join(arrays, ", "),
	)
	return replacer.Replace(guardKotlin), nil
}

// The generated guard. Plain loops and java.util collections only:
// it runs before any app code and must not depend on Kotlin stdlib
// helpers (Intrinsics, CollectionsKt) being present in the DEX.
// Keep it compiling against the platform jar from minSdk 24: the
// factory class references AppComponentFactory (API 28), which is
// only loaded when the manifest attribute is honored, API 28+.
const guardKotlin = `package o

import __PACKAGE__.TamkLog

import android.app.Activity
import android.app.ActivityManager
import android.app.Application
import android.app.Service
import android.content.BroadcastReceiver
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.database.Cursor
import android.net.Uri
import android.os.Build
import android.os.Process
import android.widget.Toast
import java.io.BufferedReader
import java.io.FileReader
import java.io.RandomAccessFile
import java.security.MessageDigest
import java.util.ArrayList
import java.util.Arrays

// Generated at build time. Verifies that this APK is still signed
// with the certificate it was built with, at the earliest point
// each Android version allows: the component factory (API 28+,
// before the Application class loads), Application.attachBaseContext
// (before providers and onCreate), and a maximum-initOrder provider
// in every process (before onCreate and every component). A
// modified copy re-signed with another key fails the check and the
// process stops with a generic message, without running app code.
object __VERIFIER__ {

    const val UNKNOWN: Int = 0
    const val OK: Int = 1
    const val MISMATCH: Int = 2

    private const val EXPECTED_PACKAGE: String = "__PACKAGE__"
    private val EXPECTED: Array<IntArray> = arrayOf(__EXPECTED__)

    @Volatile
    private var apkVerdict: Int = -1

    // Verdict from the APK signing block alone, for the factory
    // layer where no Context exists yet. UNKNOWN means the APK
    // could not be located or read; the Application/provider
    // layers then decide with a real Context and fail closed.
    // A readable APK with no v2/v3 signer, or a signer that is not
    // the expected certificate, is a MISMATCH.
    fun verifyOwnApk(): Int {
        val cached = apkVerdict
        if (cached >= 0) return cached
        val verdict = try {
            val path = ownApkPath()
            if (path == null) {
                UNKNOWN
            } else {
                val hashes = signingBlockHashes(path)
                when {
                    hashes == null -> UNKNOWN
                    hashes.isEmpty() -> MISMATCH
                    else -> {
                        var found = false
                        for (hash in hashes) {
                            if (matchesExpected(hash)) found = true
                        }
                        if (found) OK else MISMATCH
                    }
                }
            }
        } catch (_: Throwable) {
            UNKNOWN
        }
        apkVerdict = verdict
        return verdict
    }

    // Fail closed on any Throwable, not just Exception: a linkage
    // error inside the check must stop the app with the generic
    // message instead of crashing startup, which surfaces as a
    // relaunch loop with no explanation.
    fun verifyContext(ctx: Context): Boolean {
        return try {
            if (verifyOwnApk() == MISMATCH) return false
            if (!EXPECTED_PACKAGE.equals(ctx.packageName)) return false
            val info = ctx.applicationInfo
            if (info.flags and ApplicationInfo.FLAG_DEBUGGABLE != 0) return false
            val actual = signingHashes(ctx)
            if (actual.isEmpty()) return false
            for (hash in actual) {
                if (matchesExpected(hash)) return true
            }
            false
        } catch (_: Throwable) {
            false
        }
    }

    // Stop the process without showing a window. Removing the task
    // first matters: killing the process alone makes ActivityManager
    // relaunch the activity, and the guard would kill it again in a
    // loop.
    fun stop(ctx: Context?) {
        if (ctx != null) {
            try {
                Toast.makeText(ctx, "Este aplicativo nao pode ser iniciado.", Toast.LENGTH_LONG).show()
            } catch (_: Throwable) {
            }
            try {
                val am = ctx.getSystemService(Context.ACTIVITY_SERVICE) as ActivityManager
                for (task in am.appTasks) {
                    task.finishAndRemoveTask()
                }
            } catch (_: Throwable) {
            }
        }
        try {
            Process.killProcess(Process.myPid())
        } catch (_: Throwable) {
        }
        Runtime.getRuntime().halt(0)
    }

    private fun matchesExpected(hash: ByteArray): Boolean {
        for (encoded in EXPECTED) {
            if (MessageDigest.isEqual(decode(encoded), hash)) return true
        }
        return false
    }

    private fun decode(encoded: IntArray): ByteArray {
        val raw = ByteArray(encoded.size)
        for (i in encoded.indices) {
            raw[i] = (encoded[i] xor 0x5a xor (i * 31 and 0xff)).toByte()
        }
        return raw
    }

    private fun signingHashes(ctx: Context): List<ByteArray> {
        val pm = ctx.packageManager
        val certs = ArrayList<ByteArray>()
        if (Build.VERSION.SDK_INT >= 28) {
            val info = pm.getPackageInfo(ctx.packageName, PackageManager.GET_SIGNING_CERTIFICATES)
            val signing = info.signingInfo ?: return certs
            val signers = if (signing.hasMultipleSigners()) {
                signing.apkContentsSigners
            } else {
                signing.signingCertificateHistory
            }
            if (signers != null) {
                for (signer in signers) {
                    certs.add(signer.toByteArray())
                }
            }
        } else {
            @Suppress("DEPRECATION")
            val info = pm.getPackageInfo(ctx.packageName, PackageManager.GET_SIGNATURES)
            @Suppress("DEPRECATION")
            val signatures = info.signatures
            if (signatures != null) {
                for (signature in signatures) {
                    certs.add(signature.toByteArray())
                }
            }
        }
        val hashes = ArrayList<ByteArray>()
        for (cert in certs) {
            hashes.add(MessageDigest.getInstance("SHA-256").digest(cert))
        }
        return hashes
    }

    // The APK this process was loaded from. At factory time there
    // is no Context, but the dex is already mapped, so the APK path
    // is in /proc/self/maps. Prefer the entry carrying this package
    // name (split APKs share the signer, so any of them proves the
    // same certificate); fall back to the class loader description.
    private fun ownApkPath(): String? {
        val candidates = ArrayList<String>()
        try {
            val reader = BufferedReader(FileReader("/proc/self/maps"))
            try {
                while (true) {
                    val line = reader.readLine() ?: break
                    val slash = line.indexOf('/')
                    if (slash < 0) continue
                    var path = line.substring(slash).trim()
                    if (path.endsWith(" (deleted)")) {
                        path = path.substring(0, path.length - 10)
                    }
                    if (path.endsWith(".apk") && !candidates.contains(path)) {
                        candidates.add(path)
                    }
                }
            } finally {
                try {
                    reader.close()
                } catch (_: Throwable) {
                }
            }
        } catch (_: Throwable) {
        }
        for (path in candidates) {
            if (path.contains("/" + EXPECTED_PACKAGE + "-") ||
                path.contains("/" + EXPECTED_PACKAGE + "/")
            ) {
                return path
            }
        }
        for (path in candidates) {
            if (path.contains("/data/app/")) return path
        }
        if (!candidates.isEmpty()) return candidates[0]
        try {
            val description = __VERIFIER__.javaClass.classLoader?.toString() ?: ""
            val marker = "zip file \""
            var from = description.indexOf(marker)
            while (from >= 0) {
                val start = from + marker.length
                val end = description.indexOf('"', start)
                if (end < 0) break
                val path = description.substring(start, end)
                if (path.endsWith(".apk")) return path
                from = description.indexOf(marker, end)
            }
        } catch (_: Throwable) {
        }
        return null
    }

    // SHA-256 of every signer certificate in the APK signing block
    // (v2, v3 and v3.1), or null when the file cannot be read or
    // is not a zip at all. An empty list means a readable APK with
    // no usable signing block: unsigned, v1-only, or malformed.
    private fun signingBlockHashes(path: String): List<ByteArray>? {
        var file: RandomAccessFile? = null
        try {
            file = RandomAccessFile(path, "r")
            val length = file.length()
            if (length < 22) return null
            val tailSize = Math.min(length, 65557L).toInt()
            val tail = ByteArray(tailSize)
            file.seek(length - tailSize)
            file.readFully(tail)
            var eocd = -1
            var i = tailSize - 22
            while (i >= 0) {
                if (le32(tail, i) == 0x06054b50 &&
                    i + 22 + le16(tail, i + 20) == tailSize
                ) {
                    eocd = i
                    break
                }
                i--
            }
            if (eocd < 0) return null
            val cdOffset = le32u(tail, eocd + 16)
            if (cdOffset < 32 || cdOffset > length) return null
            val footer = ByteArray(24)
            file.seek(cdOffset - 24)
            file.readFully(footer)
            val magic = "APK Sig Block 42"
            for (j in magic.indices) {
                if (footer[8 + j] != magic[j].code.toByte()) {
                    return ArrayList()
                }
            }
            val blockSize = le64(footer, 0)
            if (blockSize < 24 || blockSize > 67108864L ||
                cdOffset - blockSize - 8 < 0
            ) {
                return ArrayList()
            }
            val block = ByteArray(blockSize.toInt() + 8)
            file.seek(cdOffset - blockSize - 8)
            file.readFully(block)
            if (le64(block, 0) != blockSize) return ArrayList()
            val hashes = ArrayList<ByteArray>()
            var pos = 8
            val end = block.size - 24
            while (pos + 12 <= end) {
                val pairLength = le64(block, pos)
                if (pairLength < 4 || pairLength > end.toLong() ||
                    pos + 8 + pairLength > end
                ) {
                    return ArrayList()
                }
                val id = le32(block, pos + 8)
                // v2, v3, v3.1 signing block ids.
                if (id == 0x7109871a || id == -0x0fac9740 || id == 0x1b93ad61) {
                    val valueEnd = pos + 8 + pairLength.toInt()
                    if (!parseSigners(block, pos + 12, valueEnd, hashes)) {
                        return ArrayList()
                    }
                }
                pos += 8 + pairLength.toInt()
            }
            return hashes
        } catch (_: Throwable) {
            return null
        } finally {
            try {
                file?.close()
            } catch (_: Throwable) {
            }
        }
    }

    // One signer sequence: length-prefixed signers, each signer
    // itself length-prefixed again, holding length-prefixed
    // signed data whose second field is the certificate sequence.
    // The first certificate is the signer.
    private fun parseSigners(
        block: ByteArray,
        start: Int,
        end: Int,
        hashes: ArrayList<ByteArray>
    ): Boolean {
        var pos = start
        while (pos < end) {
            if (pos + 4 > end) return false
            val signerLength = le32u(block, pos)
            val signerStart = pos + 4
            if (signerLength <= 0 || signerStart + signerLength > end) return false
            val signerEnd = signerStart + signerLength.toInt()
            if (signerStart + 4 > signerEnd) return false
            val innerLength = le32u(block, signerStart)
            if (innerLength <= 0 || signerStart + 4 + innerLength > signerEnd) return false
            val contentStart = signerStart + 4
            val contentEnd = contentStart + innerLength.toInt()
            if (contentStart + 4 > contentEnd) return false
            val signedDataLength = le32u(block, contentStart)
            val signedDataStart = contentStart + 4
            if (signedDataLength <= 0 ||
                signedDataStart + signedDataLength > contentEnd
            ) {
                return false
            }
            val signedDataEnd = signedDataStart + signedDataLength.toInt()
            if (signedDataStart + 4 > signedDataEnd) return false
            val digestsLength = le32u(block, signedDataStart)
            val certsField = signedDataStart + 4 + digestsLength
            if (digestsLength < 0 || certsField + 4 > signedDataEnd) return false
            val certsLength = le32u(block, certsField.toInt())
            val certsStart = certsField.toInt() + 4
            if (certsLength <= 0 || certsStart + certsLength > signedDataEnd) {
                return false
            }
            val certLength = le32u(block, certsStart)
            if (certLength <= 0 || certLength > 1048576L ||
                certsStart + 4 + certLength > certsStart + certsLength
            ) {
                return false
            }
            val cert = Arrays.copyOfRange(
                block, certsStart + 4, certsStart + 4 + certLength.toInt()
            )
            hashes.add(MessageDigest.getInstance("SHA-256").digest(cert))
            pos = signerEnd
        }
        return pos == end
    }

    private fun le16(data: ByteArray, offset: Int): Int {
        return (data[offset].toInt() and 0xff) or
            ((data[offset + 1].toInt() and 0xff) shl 8)
    }

    private fun le32(data: ByteArray, offset: Int): Int {
        return (data[offset].toInt() and 0xff) or
            ((data[offset + 1].toInt() and 0xff) shl 8) or
            ((data[offset + 2].toInt() and 0xff) shl 16) or
            ((data[offset + 3].toInt() and 0xff) shl 24)
    }

    private fun le32u(data: ByteArray, offset: Int): Long {
        return le32(data, offset).toLong() and 0xffffffffL
    }

    private fun le64(data: ByteArray, offset: Int): Long {
        var value = 0L
        for (i in 7 downTo 0) {
            value = (value shl 8) or (data[offset + i].toLong() and 0xffL)
        }
        return value
    }
}

// Earliest layer (API 28+): Android creates the factory before the
// Application class loads and creates every component through it,
// in every process. The verdict is computed in the constructor;
// on mismatch the real Application is never instantiated, so its
// constructor, static initializers and attachBaseContext never
// run, and the substitute guard Application stops the process
// with a Context in attachBaseContext. Component instantiation
// after a mismatch is a backstop stop: attachBaseContext has
// already stopped the process by then.
class __FACTORY__ : __BASE_FACTORY__() {

    private val verdict: Int = __VERIFIER__.verifyOwnApk()

    override fun instantiateApplication(cl: ClassLoader, className: String): Application {
        if (verdict == __VERIFIER__.MISMATCH) return __APPLICATION__()
        return super.instantiateApplication(cl, className)
    }

    override fun instantiateActivity(cl: ClassLoader, className: String, intent: Intent?): Activity {
        if (verdict == __VERIFIER__.MISMATCH) __VERIFIER__.stop(null)
        return super.instantiateActivity(cl, className, intent)
    }

    override fun instantiateService(cl: ClassLoader, className: String, intent: Intent?): Service {
        if (verdict == __VERIFIER__.MISMATCH) __VERIFIER__.stop(null)
        return super.instantiateService(cl, className, intent)
    }

    override fun instantiateReceiver(cl: ClassLoader, className: String, intent: Intent?): BroadcastReceiver {
        if (verdict == __VERIFIER__.MISMATCH) __VERIFIER__.stop(null)
        return super.instantiateReceiver(cl, className, intent)
    }

    override fun instantiateProvider(cl: ClassLoader, className: String): ContentProvider {
        if (verdict == __VERIFIER__.MISMATCH) __VERIFIER__.stop(null)
        return super.instantiateProvider(cl, className)
    }
}

// Application layer, declared when the project has no custom
// Application (and substituted by the factory on mismatch).
// attachBaseContext is the first point with a Context, before
// providers, Application.onCreate and any component.
class __APPLICATION__ : Application() {

    override fun attachBaseContext(base: Context) {
        if (!__VERIFIER__.verifyContext(base)) {
            __VERIFIER__.stop(base)
        }
        super.attachBaseContext(base)
        TamkLog.init(this)
    }
}

// Provider layer, declared in every process the manifest uses at
// the maximum initOrder: installed before Application.onCreate and
// before the component that started the process.
class __PROVIDER__ : ContentProvider() {

    override fun onCreate(): Boolean {
        val ctx = context ?: return true
        if (!__VERIFIER__.verifyContext(ctx)) {
            __VERIFIER__.stop(ctx)
        }
        TamkLog.init(ctx)
        return true
    }

    override fun query(uri: Uri, projection: Array<String>?, selection: String?,
                       selectionArgs: Array<String>?, sortOrder: String?): Cursor? = null
    override fun getType(uri: Uri): String? = null
    override fun insert(uri: Uri, values: ContentValues?): Uri? = null
    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<String>?): Int = 0
    override fun update(uri: Uri, values: ContentValues?, selection: String?,
                        selectionArgs: Array<String>?): Int = 0
}
`

// writeGuardSource writes the generated guard into the scratch source
// tree (never into the user's src/, so project sources stay clean and
// the guard always matches the keystore of the current build).
func writeGuardSource(scratch, packageName string, fingerprints []string, plan guardPlan) (string, error) {
	src, err := guardSource(packageName, fingerprints, plan)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(scratch, "guard-src", guardPackage)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	path := filepath.Join(dir, guardNamesFor(packageName).verifier+".kt")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		return "", err
	}
	return filepath.Join(scratch, "guard-src"), nil
}

// assertNoMappingInPackage fails the build if mapping/seeds/usage or
// rule files ever end up inside the shipped package: they are the
// deobfuscation key and belong next to the release, never in it.
func assertNoMappingInPackage(packagePath string) error {
	reader, err := zip.OpenReader(packagePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, f := range reader.File {
		// The one surgical exception: r8.json (optimization
		// percentages, no names) at its exact bundle-metadata path
		// in an AAB. Every other mapping-shaped entry, including a
		// proguard.map under BUNDLE-METADATA, stays forbidden.
		if f.Name == r8MetadataEntry {
			continue
		}
		base := strings.ToLower(filepath.Base(f.Name))
		if strings.Contains(base, "mapping") || strings.Contains(base, "seeds") ||
			strings.Contains(base, "usage") || strings.HasSuffix(base, ".pro") ||
			base == "proguard.map" {
			return fmt.Errorf("refusing to ship %s: it contains %s, which must stay outside the package", packagePath, f.Name)
		}
	}
	return nil
}

// verifySignedCertificate checks, after signing, that the certificate
// actually on the artifact is the one embedded in the guard. A
// mismatch means the artifact would refuse to start on a device, so
// the build fails here instead of shipping a broken APK.
func (uc *BuildProjectUseCase) verifySignedCertificate(ctx context.Context, apksignerPath, artifactPath string, expected []string) error {
	args := append(apksignerArgv(apksignerPath), "verify", "--print-certs", artifactPath)
	out, err := uc.executeOutput(exec.CommandContext(ctx, args[0], args[1:]...)) // #nosec G204 -- apksigner resolved by the tool manager, fixed verify argv
	if err != nil {
		return fmt.Errorf("verify signed artifact: %s", stageCause(out, err))
	}
	actual := parseCertFingerprints(string(out))
	if len(actual) == 0 {
		// apksigner output formats vary; do not fail a good build on a
		// parse miss, the keystore fingerprint is the source of truth.
		logger.Debug("could not parse signer certificate from apksigner output; skipping post-sign check")
		return nil
	}
	if !signatureMatches(expected, actual) {
		return fmt.Errorf("signed artifact certificate does not match the keystore certificate embedded in the signature check; refusing to ship an APK that would not start")
	}
	return nil
}

// projectCustomRules returns the project's own proguard-rules.pro
// content when present. It is appended last so a project that uses
// reflection or serialization can keep exactly what it needs.
func projectCustomRules(projectPath string) string {
	data, err := os.ReadFile(filepath.Join(projectPath, "proguard-rules.pro")) // #nosec G304 -- fixed file name inside the project being built
	if err != nil {
		return ""
	}
	return "\n# Project rules (proguard-rules.pro)\n" + string(data) + "\n"
}

// fingerprintKey is a short stable digest of the expected signer set,
// for the build cache key: swapping the keystore must rebuild so the
// embedded guard expectation follows the new key.
func fingerprintKey(fingerprints []string) string {
	sum := sha256.Sum256([]byte(strings.Join(fingerprints, ",")))
	return hex.EncodeToString(sum[:8])
}
