package usecase

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseKeepRules(t *testing.T) {
	rules := releaseKeepRules("com.example.app", "/scratch/dict.txt", "/map/seeds.txt", "/map/usage.txt")
	for _, want := range []string{
		"-keep,allowobfuscation class * extends android.app.Activity { <init>(); }",
		"-keep,allowobfuscation class * extends android.content.ContentProvider { <init>(); }",
		"@android.webkit.JavascriptInterface",
		"-repackageclasses o",
		"-allowaccessmodification",
		"-overloadaggressively",
		"-obfuscationdictionary /scratch/dict.txt",
		"-classobfuscationdictionary /scratch/dict.txt",
		"-printseeds /map/seeds.txt",
		"-printusage /map/usage.txt",
		"-keep class " + guardProviderClass("com.example.app") + " { <init>(); public *; protected *; }",
		"-keep class " + guardApplicationClass("com.example.app") + " { <init>(); public *; protected *; }",
		"-keep class " + guardFactoryClass("com.example.app") + " { <init>(); public *; protected *; }",
		"android.util.Log",
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("release rules missing %q", want)
		}
	}
	// Debug metadata must not be kept, and entry points must not keep
	// all members (that would leave readable method names everywhere).
	for _, banned := range []string{
		"SourceFile,LineNumberTable",
		"-keepattributes SourceFile",
		"extends android.app.Activity { *; }",
		"GuardianBridge",
		"TamkGuard",
		"tamk.guard",
	} {
		if strings.Contains(rules, banned) {
			t.Errorf("release rules must not contain %q", banned)
		}
	}
}

func TestObfuscationDictionary(t *testing.T) {
	dict := obfuscationDictionary()
	names := strings.Fields(dict)
	if len(names) < 10000 {
		t.Fatalf("dictionary too small: %d names", len(names))
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			t.Fatalf("duplicate dictionary name %q", name)
		}
		seen[name] = true
		if name[0] >= '0' && name[0] <= '9' {
			t.Fatalf("dictionary name %q starts with a digit", name)
		}
		for _, r := range name {
			if !strings.ContainsRune("lI1O0", r) {
				t.Fatalf("dictionary name %q has readable character %q", name, r)
			}
		}
	}
	if dict != obfuscationDictionary() {
		t.Error("dictionary must be deterministic")
	}
}

func manifestTree(t *testing.T, xml string) *manifestNode {
	t.Helper()
	root, err := parseManifest([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

const testManifest = `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.app">
    <uses-sdk android:minSdkVersion="21" android:targetSdkVersion="34" />
    <application android:label="App" android:debuggable="true" android:allowBackup="true">
        <activity android:name=".MainActivity" android:exported="true" />
    </application>
</manifest>`

func TestHardenManifestRelease(t *testing.T) {
	root := manifestTree(t, testManifest)
	inject, warnings, _ := hardenManifest(root, "com.example.app", false)
	app := root.child("application")
	for attr, want := range map[string]string{
		"android:debuggable":            "false",
		"android:allowBackup":           "false",
		"android:usesCleartextTraffic":  "false",
		"android:extractNativeLibs":     "false",
		"android:networkSecurityConfig": "@xml/" + networkSecurityConfigName,
		"android:fullBackupContent":     "@xml/" + backupRulesName,
		"android:dataExtractionRules":   "@xml/" + dataExtractionRulesName,
	} {
		if got := app.attr(attr); got != want {
			t.Errorf("%s = %q, want %q", attr, got, want)
		}
	}
	if len(inject) != 3 {
		t.Errorf("injected resources = %v, want network+backup+extraction", inject)
	}
	if len(warnings) != 2 {
		t.Errorf("warnings = %v, want debuggable+allowBackup overrides", warnings)
	}
	// Guard provider declared first, not exported.
	provider := app.Children[0]
	if provider.Name != "provider" || provider.attr("android:name") != guardProviderClass("com.example.app") {
		t.Fatalf("first application child = %s %s, want guard provider", provider.Name, provider.attr("android:name"))
	}
	if provider.attr("android:exported") != "false" || provider.attr("android:authorities") != guardAuthorities("com.example.app") {
		t.Errorf("guard provider attrs wrong: %v", provider.Attrs)
	}
	if provider.attr("android:initOrder") != "2147483647" || provider.attr("android:directBootAware") != "true" {
		t.Errorf("guard provider must run first and in direct boot: %v", provider.Attrs)
	}
	// Earliest layers: generated Application and component factory.
	if got := app.attr("android:name"); got != guardApplicationClass("com.example.app") {
		t.Errorf("application name = %q, want guard Application", got)
	}
	if got := app.attr("android:appComponentFactory"); got != guardFactoryClass("com.example.app") {
		t.Errorf("appComponentFactory = %q, want guard factory", got)
	}
	// Idempotent: hardening twice must not duplicate the provider.
	_, _, plan := hardenManifest(root, "com.example.app", false)
	if plan.customApplication || plan.declaredFactory != "" {
		t.Errorf("re-harden plan = %+v, want no custom Application/factory", plan)
	}
	count := 0
	for _, child := range app.Children {
		if child.Name == "provider" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("guard provider count after re-harden = %d, want 1", count)
	}
}

// Startup order hardening: a provider tying the guard at the
// maximum initOrder is clamped below it, every process the
// manifest uses gets its own guard provider, a declared factory is
// wrapped (not dropped), a custom Application is kept with a
// warning, and zygote preload is removed.
func TestHardenManifestStartupLayers(t *testing.T) {
	root := manifestTree(t, `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.app">
    <uses-sdk android:minSdkVersion="24" android:targetSdkVersion="35" />
    <application android:label="App" android:name=".MyApp"
        android:appComponentFactory="androidx.core.app.CoreComponentFactory"
        android:zygotePreloadName=".Preload">
        <activity android:name=".MainActivity" android:exported="true" />
        <provider android:name="androidx.startup.InitializationProvider"
            android:authorities="com.example.app.androidx-startup"
            android:exported="false" android:initOrder="2147483647" />
        <service android:name=".SyncService" android:process=":sync" android:exported="false" />
        <receiver android:name=".BootReceiver" android:process="com.example.app.remote" android:exported="false" />
        <provider android:name=".DataProvider" android:authorities="com.example.app.data"
            android:process=":sync" android:exported="false" android:initOrder="100" />
    </application>
</manifest>`)
	_, warnings, plan := hardenManifest(root, "com.example.app", false)
	app := root.child("application")
	if !plan.customApplication {
		t.Error("custom Application must be reported in the plan")
	}
	if plan.declaredFactory != "androidx.core.app.CoreComponentFactory" {
		t.Errorf("declaredFactory = %q, want the wrapped library factory", plan.declaredFactory)
	}
	// The custom Application class is kept (not replaced by the
	// guard Application) but declared under its illegible name.
	if got := app.attr("android:name"); got != plan.componentRenames["com.example.app.MyApp"] {
		t.Errorf("custom Application name = %q, want its illegible rename %q",
			got, plan.componentRenames["com.example.app.MyApp"])
	}
	if got := app.attr("android:appComponentFactory"); got != guardFactoryClass("com.example.app") {
		t.Errorf("appComponentFactory = %q, want guard factory wrapping the declared one", got)
	}
	if got := app.attr("android:zygotePreloadName"); got != "" {
		t.Errorf("zygotePreloadName = %q, want removed", got)
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{"custom Application", "zygotePreloadName"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings missing %q: %v", want, warnings)
		}
	}
	guards := map[string]string{} // process -> authorities
	for _, child := range app.Children {
		if child.Name != "provider" {
			continue
		}
		if child.attr("android:name") == guardProviderClass("com.example.app") {
			guards[child.attr("android:process")] = child.attr("android:authorities")
			if child.attr("android:initOrder") != "2147483647" {
				t.Errorf("guard provider in process %q initOrder = %q", child.attr("android:process"), child.attr("android:initOrder"))
			}
			continue
		}
		if child.attr("android:name") == "androidx.startup.InitializationProvider" &&
			child.attr("android:initOrder") != "2147483646" {
			t.Errorf("tying provider initOrder = %q, want clamped below the guard", child.attr("android:initOrder"))
		}
		if child.attr("android:name") == ".DataProvider" && child.attr("android:initOrder") != "100" {
			t.Errorf("ordinary provider initOrder changed to %q", child.attr("android:initOrder"))
		}
	}
	wantGuards := map[string]string{
		"":                       guardAuthorities("com.example.app"),
		":sync":                  guardAuthorities("com.example.app") + "._3async",
		"com.example.app.remote": guardAuthorities("com.example.app") + ".com_2eexample_2eapp_2eremote",
	}
	if len(guards) != len(wantGuards) {
		t.Fatalf("guard providers = %v, want one per process %v", guards, wantGuards)
	}
	for process, authorities := range wantGuards {
		if guards[process] != authorities {
			t.Errorf("guard provider process %q authorities = %q, want %q", process, guards[process], authorities)
		}
	}
	// Re-hardening keeps the wrapped factory plan and adds nothing.
	_, _, plan2 := hardenManifest(root, "com.example.app", false)
	if plan2.declaredFactory != plan.declaredFactory {
		t.Errorf("re-harden declaredFactory = %q, want %q", plan2.declaredFactory, plan.declaredFactory)
	}
	count := 0
	for _, child := range app.Children {
		if child.Name == "provider" && child.attr("android:name") == guardProviderClass("com.example.app") {
			count++
		}
	}
	if count != 3 {
		t.Errorf("guard provider count after re-harden = %d, want 3", count)
	}
}

func TestHardenManifestCleartextExceptionAndOldTarget(t *testing.T) {
	root := manifestTree(t, `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.app">
    <uses-sdk android:minSdkVersion="21" android:targetSdkVersion="30" />
    <application android:label="App" android:usesCleartextTraffic="true">
        <activity android:name=".MainActivity" android:exported="true" />
    </application>
</manifest>`)
	inject, warnings, _ := hardenManifest(root, "com.example.app", false)
	app := root.child("application")
	if app.attr("android:usesCleartextTraffic") != "true" {
		t.Error("explicit cleartext exception must be kept")
	}
	if app.attr("android:networkSecurityConfig") != "" {
		t.Error("network config must not fight an explicit cleartext exception")
	}
	if app.attr("android:dataExtractionRules") != "" {
		t.Error("dataExtractionRules must not be added below targetSdk 31 (link would fail)")
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "cleartext") {
		t.Errorf("warnings = %v, want one cleartext warning", warnings)
	}
	if _, ok := inject["xml/"+networkSecurityConfigName+".xml"]; ok {
		t.Error("network config resource injected despite cleartext exception")
	}
}

func TestHardenManifestDebug(t *testing.T) {
	root := manifestTree(t, testManifest)
	inject, _, _ := hardenManifest(root, "com.example.app", true)
	app := root.child("application")
	if app.attr("android:debuggable") != "true" {
		t.Error("debug build must be debuggable")
	}
	if len(inject) != 0 {
		t.Errorf("debug build injected resources: %v", inject)
	}
	for _, child := range app.Children {
		if child.Name == "provider" {
			t.Error("debug build must not declare the signature guard")
		}
	}
	if app.attr("android:name") != "" || app.attr("android:appComponentFactory") != "" {
		t.Error("debug build must not declare the guard Application or factory")
	}
}

func TestParseCertFingerprints(t *testing.T) {
	output := `
Alias name: app
Certificate fingerprints:
\t SHA1: AA:BB
\t SHA256: 92:99:4D:1E:7F:D2:97:5A:41:32:86:A6:75:48:33:81:BB:59:D4:14:56:C3:A6:AB:E9:44:D0:F2:16:2E:FE:7D
Signer #1 certificate SHA-256 digest: 92994d1e7fd2975a413286a675483381bb59d41456c3a6abe944d0f2162efe7d
`
	// Both the keytool colon form and the apksigner plain form parse,
	// and duplicates collapse to one fingerprint.
	prints := parseCertFingerprints(output)
	if len(prints) != 1 || prints[0] != "92994d1e7fd2975a413286a675483381bb59d41456c3a6abe944d0f2162efe7d" {
		t.Fatalf("fingerprints = %v", prints)
	}
	if got := parseCertFingerprints("no certs here"); len(got) != 0 {
		t.Errorf("fingerprints from empty output = %v", got)
	}
}

func TestGuardHashRoundTripAndMatch(t *testing.T) {
	fp := "92994d1e7fd2975a413286a675483381bb59d41456c3a6abe944d0f2162efe7d"
	encoded, err := encodeGuardHash(fp)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeGuardHash(encoded); got != fp {
		t.Errorf("decode(encode(fp)) = %s, want %s", got, fp)
	}
	other := strings.Repeat("00", 32)
	if !signatureMatches([]string{fp}, []string{other, fp}) {
		t.Error("matching signer must pass")
	}
	if signatureMatches([]string{fp}, []string{other}) {
		t.Error("re-signed with another key must fail")
	}
	if signatureMatches([]string{fp}, nil) {
		t.Error("no signer must fail")
	}
}

func TestGuardSourceEmbedsEncodedHashOnly(t *testing.T) {
	fp := "92994d1e7fd2975a413286a675483381bb59d41456c3a6abe944d0f2162efe7d"
	src, err := guardSource("com.example.app", []string{fp}, guardPlan{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(src, fp) {
		t.Error("guard source must not contain the plain certificate hash")
	}
	if strings.Contains(src, "TamkGuard") {
		t.Error("guard source must not contain readable guard class names")
	}
	names := guardNamesFor("com.example.app")
	for _, want := range []string{
		"package o",
		"import com.example.app.TamkLog",
		"object " + names.verifier + " {",
		"class " + strings.TrimPrefix(names.provider, "o.") + " : ContentProvider()",
		"class " + strings.TrimPrefix(names.application, "o.") + " : Application()",
		"class " + strings.TrimPrefix(names.factory, "o.") + " : android.app.AppComponentFactory()",
		`EXPECTED_PACKAGE: String = "com.example.app"`,
		"override fun instantiateApplication",
		"override fun instantiateActivity",
		"override fun instantiateService",
		"override fun instantiateReceiver",
		"override fun instantiateProvider",
		"override fun attachBaseContext",
		"APK Sig Block 42",
		"/proc/self/maps",
		"GET_SIGNING_CERTIFICATES",
		"FLAG_DEBUGGABLE",
		"Process.killProcess",
		"finishAndRemoveTask",
		"intArrayOf(",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("guard source missing %q", want)
		}
	}
	// A declared factory is wrapped by extending it, so library
	// component instantiation keeps its behavior.
	wrapped, err := guardSource("com.example.app", []string{fp},
		guardPlan{declaredFactory: "androidx.core.app.CoreComponentFactory", customApplication: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wrapped, "class "+strings.TrimPrefix(names.factory, "o.")+" : androidx.core.app.CoreComponentFactory()") {
		t.Error("guard factory must extend the declared factory")
	}
}

func TestAssertNoMappingInPackage(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.apk")
	writeZip(t, good, []string{"AndroidManifest.xml", "classes.dex", "resources.arsc"})
	if err := assertNoMappingInPackage(good); err != nil {
		t.Errorf("clean package rejected: %v", err)
	}
	// r8.json at its exact bundle-metadata path is the one allowed
	// metadata entry; the same name anywhere else, and a
	// proguard.map under BUNDLE-METADATA, stay forbidden.
	aab := filepath.Join(dir, "good.aab")
	writeZip(t, aab, []string{"base/dex/classes.dex", r8MetadataEntry})
	if err := assertNoMappingInPackage(aab); err != nil {
		t.Errorf("AAB with r8.json rejected: %v", err)
	}
	for _, entry := range []string{"mapping.txt", "build/mapping.txt", "seeds.txt", "usage.txt", "r8-rules.pro",
		"BUNDLE-METADATA/com.android.tools.build.obfuscation/proguard.map"} {
		bad := filepath.Join(dir, "bad.apk")
		writeZip(t, bad, []string{"classes.dex", entry})
		if err := assertNoMappingInPackage(bad); err == nil {
			t.Errorf("package containing %s must be rejected", entry)
		}
	}
}

func writeZip(t *testing.T, path string, entries []string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, entry := range entries {
		entryWriter, err := w.Create(entry)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entryWriter.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestBuildDexArgsModes(t *testing.T) {
	release := strings.Join(buildDexArgs(false, "/sdk/android.jar", "/proj", "21",
		"/scratch/r8-rules.pro", "/proj/build/outputs/mapping/release/mapping.txt", "/scratch/r8.json",
		"/scratch/linked-proto.apk", "/scratch/shrunk-proto.apk",
		[]string{"/obj/Main.class"}, nil), " ")
	for _, want := range []string{
		"--release", "--pg-conf /scratch/r8-rules.pro",
		"--pg-map-output /proj/build/outputs/mapping/release/mapping.txt",
		"--android-resources /scratch/linked-proto.apk /scratch/shrunk-proto.apk",
		"--build-metadata-output /scratch/r8.json",
		"--source-file-template SourceFile",
	} {
		if !strings.Contains(release, want) {
			t.Errorf("release dex args missing %q: %s", want, release)
		}
	}
	if strings.Contains(release, "--debug") || strings.Contains(release, "--pg-compat") {
		t.Errorf("release must be R8 full mode, not debug/compat: %s", release)
	}
	debug := strings.Join(buildDexArgs(true, "/sdk/android.jar", "/proj", "21",
		"", "", "", "", "", []string{"/obj/Main.class"}, nil), " ")
	if !strings.Contains(debug, "--debug") || strings.Contains(debug, "--pg-conf") || strings.Contains(debug, "--build-metadata-output") {
		t.Errorf("debug dex args wrong: %s", debug)
	}
}

func TestMappingDirOutsidePackage(t *testing.T) {
	if got := mappingDir("/proj"); got != filepath.Join("/proj", "build", "outputs", "mapping", "release") {
		t.Errorf("mappingDir = %s", got)
	}
}

func TestServiceEntriesOnlyServices(t *testing.T) {
	dir := t.TempDir()
	services := filepath.Join(dir, "META-INF", "services")
	if err := os.MkdirAll(services, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(services, "kotlinx.coroutines.internal.MainDispatcherFactory"), []byte("o.abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "META-INF", "proguard"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "META-INF", "proguard", "lib.pro"), []byte("-keep class **\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries := serviceEntries(dir)
	if len(entries) != 1 {
		t.Fatalf("entries = %v, want only the services registration", entries)
	}
	if _, ok := entries["META-INF/services/kotlinx.coroutines.internal.MainDispatcherFactory"]; !ok {
		t.Errorf("entries = %v", entries)
	}
	if got := serviceEntries(filepath.Join(dir, "missing")); len(got) != 0 {
		t.Errorf("missing dex dir entries = %v", got)
	}
}

// Generated guard names must be illegible, in the flat obfuscated
// package, distinct per role and per application package, and
// deterministic so the manifest, source and keep rules agree.
func TestGuardNamesIllegible(t *testing.T) {
	for _, pkg := range []string{"com.example.app", "com.developer.notify", "org.other.thing"} {
		names := guardNamesFor(pkg)
		if names != guardNamesFor(pkg) {
			t.Fatalf("guard names for %s are not deterministic", pkg)
		}
		seen := map[string]bool{}
		for _, class := range []string{names.factory, names.application, names.provider, "o." + names.verifier} {
			if !strings.HasPrefix(class, "o.") {
				t.Errorf("guard class %q not in the flat obfuscated package", class)
			}
			simple := strings.TrimPrefix(class, "o.")
			if seen[simple] {
				t.Errorf("guard name %q reused for two roles in %s", simple, pkg)
			}
			seen[simple] = true
			if len(simple) != 6 {
				t.Errorf("guard name %q length = %d, want dictionary length 6", simple, len(simple))
			}
			for _, r := range simple {
				if !strings.ContainsRune("lI1O0", r) {
					t.Errorf("guard name %q has readable character %q", simple, r)
				}
			}
		}
		for _, shipped := range []string{names.factory, names.application, names.provider,
			guardAuthorities(pkg), names.metaData} {
			lower := strings.ToLower(shipped)
			if strings.Contains(lower, "tamk") || strings.Contains(lower, "guard") {
				t.Errorf("shipped guard name %q labels its function", shipped)
			}
		}
		if !strings.HasPrefix(guardAuthorities(pkg), pkg+".") {
			t.Errorf("authority %q must stay unique per application package", guardAuthorities(pkg))
		}
	}
	if guardNamesFor("com.example.app") == guardNamesFor("com.example.other") {
		t.Error("different application packages must get different guard names")
	}
}

// A manifest staged by an older build carries the readable guard
// names and meta-data; hardening replaces them with the illegible
// ones and keeps the wrapped-factory plan.
func TestHardenManifestLegacyGuardNames(t *testing.T) {
	root := manifestTree(t, `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.app">
    <uses-sdk android:minSdkVersion="24" android:targetSdkVersion="35" />
    <application android:label="App" android:name="com.example.app.TamkGuardApplication"
        android:appComponentFactory="com.example.app.TamkGuardFactory">
        <provider android:name="com.example.app.TamkGuardProvider"
            android:authorities="com.example.app.tamk.guard" android:exported="false"
            android:initOrder="2147483647" android:directBootAware="true" />
        <activity android:name=".MainActivity" android:exported="true" />
        <meta-data android:name="tamk.guard.declaredFactory"
            android:value="androidx.core.app.CoreComponentFactory" />
    </application>
</manifest>`)
	_, warnings, plan := hardenManifest(root, "com.example.app", false)
	app := root.child("application")
	if plan.customApplication {
		t.Error("legacy guard Application must not be mistaken for a custom Application")
	}
	if plan.declaredFactory != "androidx.core.app.CoreComponentFactory" {
		t.Errorf("declaredFactory = %q, want the legacy meta-data value", plan.declaredFactory)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v, want none for a legacy hardened manifest", warnings)
	}
	if got := app.attr("android:name"); got != guardApplicationClass("com.example.app") {
		t.Errorf("application name = %q, want illegible guard Application", got)
	}
	if got := app.attr("android:appComponentFactory"); got != guardFactoryClass("com.example.app") {
		t.Errorf("appComponentFactory = %q, want illegible guard factory", got)
	}
	providers := 0
	for _, child := range app.Children {
		if child.Name == "provider" {
			providers++
			if child.attr("android:name") != guardProviderClass("com.example.app") ||
				child.attr("android:authorities") != guardAuthorities("com.example.app") {
				t.Errorf("legacy guard provider not refreshed: %v", child.Attrs)
			}
		}
		if child.Name == "meta-data" {
			if child.attr("android:name") != guardNamesFor("com.example.app").metaData {
				t.Errorf("meta-data name = %q, want illegible derived name", child.attr("android:name"))
			}
			if strings.Contains(child.attr("android:value"), "CoreComponentFactory") {
				t.Errorf("meta-data value %q names the wrapped factory in plain text", child.attr("android:value"))
			}
		}
	}
	if providers != 1 {
		t.Errorf("guard providers = %d, want exactly 1 after legacy refresh", providers)
	}
	// And the refreshed manifest re-hardens to the same plan.
	_, _, plan2 := hardenManifest(root, "com.example.app", false)
	if plan2.declaredFactory != plan.declaredFactory {
		t.Errorf("re-harden declaredFactory = %q, want %q", plan2.declaredFactory, plan.declaredFactory)
	}
}

// aapt2 keep rules for manifest components become renameable;
// layout custom views and onClick member keeps stay exact, and the
// guard keeps its illegible name.
func TestNeutralizeAaptKeepRules(t *testing.T) {
	guard := guardProviderClass("com.example.app")
	rules := "# Referenced at /scratch/AndroidManifest.xml:7\n" +
		"-keep class com.example.app.MainActivity { <init>(); }\n" +
		"# Referenced at /scratch/AndroidManifest.xml:13\n" +
		"-keep class com.example.app.NotificationActionReceiver { <init>(); }\n" +
		"# Referenced at /scratch/AndroidManifest.xml:6\n" +
		"-keep class " + guard + " { <init>(); }\n" +
		"# Referenced at /scratch/AndroidManifest.xml:9\n" +
		"-keep class o.lI1O0l { <init>(); }\n" +
		"# Referenced at /res/layout/activity_main.xml:17\n" +
		"-keep class com.example.app.MyView { <init>(...); }\n" +
		"-keepclassmembers class * {\n    public void onButtonClick(android.view.View);\n}\n"
	got := neutralizeAaptKeepRules(rules, "com.example.app", map[string]bool{"o.lI1O0l": true})
	for _, want := range []string{
		"-keep,allowobfuscation class com.example.app.MainActivity { <init>(); }",
		"-keep,allowobfuscation class com.example.app.NotificationActionReceiver { <init>(); }",
		"-keep class " + guard + " { <init>(); }",
		"-keep class com.example.app.MyView { <init>(...); }",
		"public void onButtonClick(android.view.View);",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("neutralized rules missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "o.lI1O0l") {
		t.Errorf("keep for an already-renamed component must be dropped:\n%s", got)
	}
	if strings.Contains(got, "-keep class com.example.app.MainActivity") {
		t.Errorf("manifest component keep must allow renaming:\n%s", got)
	}
}

// The post-R8 scan fails the build if a readable generated name
// survives in the DEX or the shrunk manifest.
func TestAssertNoReadableGeneratedNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "classes.dex"),
		[]byte("Lo/lI1O0l; Lcom/example/app/MainActivity; tamk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := assertNoReadableGeneratedNames(dir, ""); err != nil {
		t.Errorf("clean DEX rejected: %v", err)
	}
	for _, leaked := range []string{
		"Lcom/example/app/TamkGuardFactory;",
		"Lcom/example/app/TamkLog;",
		"Lcom/example/app/TamkWebRuntime$refresh;",
		"com.example.app.tamk.guard",
	} {
		if err := os.WriteFile(filepath.Join(dir, "classes.dex"), []byte(leaked), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := assertNoReadableGeneratedNames(dir, ""); err == nil {
			t.Errorf("DEX containing %q must be rejected", leaked)
		}
	}
	// A user string literal merely mentioning the name is not a
	// class descriptor and must not fail the build.
	if err := os.WriteFile(filepath.Join(dir, "classes.dex"),
		[]byte("see TamkLog docs and TamkWebRuntime notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := assertNoReadableGeneratedNames(dir, ""); err != nil {
		t.Errorf("string literal mention rejected: %v", err)
	}
	// The shrunk proto manifest is scanned too.
	proto := filepath.Join(dir, "shrunk-proto.apk")
	f, err := os.Create(proto)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	entry, err := w.Create("AndroidManifest.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("com.example.app.TamkGuardProvider")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := assertNoReadableGeneratedNames(dir, proto); err == nil {
		t.Error("proto manifest with readable guard name must be rejected")
	}
}

func TestComponentRenamesAndVerify(t *testing.T) {
	root := manifestTree(t, testManifest)
	_, _, plan := hardenManifest(root, "com.example.app", false)
	renames := plan.componentRenames
	target, ok := renames["com.example.app.MainActivity"]
	if !ok || len(renames) != 1 {
		t.Fatalf("renames = %v, want only MainActivity renamed", renames)
	}
	if !strings.HasPrefix(target, "o.") {
		t.Errorf("rename target %q not in the flat obfuscated package", target)
	}
	// The shipped manifest declares the illegible name.
	app := root.child("application")
	for _, child := range app.Children {
		if child.Name == "activity" && child.attr("android:name") != target {
			t.Errorf("activity name = %q, want renamed %q", child.attr("android:name"), target)
		}
	}
	if got := applyMappingRules(renames); got != "com.example.app.MainActivity -> "+target+":\n" {
		t.Errorf("applymapping = %q", got)
	}
	dir := t.TempDir()
	mapping := filepath.Join(dir, "mapping.txt")
	if err := os.WriteFile(mapping, []byte(
		"com.example.app.MainActivity -> "+target+":\n"+
			"    void onCreate(android.os.Bundle) -> onCreate\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyComponentRenames(mapping, renames); err != nil {
		t.Errorf("matching mapping rejected: %v", err)
	}
	// A keep rule pinning the readable name must fail the build,
	// not ship a manifest/DEX mismatch.
	if err := os.WriteFile(mapping, []byte(
		"com.example.app.MainActivity -> com.example.app.MainActivity:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyComponentRenames(mapping, renames); err == nil {
		t.Error("pinned readable component name must be rejected")
	}
	if err := verifyComponentRenames(mapping, nil); err != nil {
		t.Errorf("no renames must verify clean: %v", err)
	}
}

// Custom Application, service, receiver, provider, backup agent and
// alias target in the application package are all renamed; library
// components keep their names.
func TestRenameManifestComponentsCoverage(t *testing.T) {
	root := manifestTree(t, `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.app">
    <uses-sdk android:minSdkVersion="24" android:targetSdkVersion="35" />
    <application android:label="App" android:name=".MyApp" android:backupAgent=".MyBackup">
        <activity android:name=".MainActivity" android:exported="true" />
        <activity-alias android:name=".MainAlias" android:targetActivity=".MainActivity" android:exported="true" />
        <service android:name=".SyncService" android:exported="false" />
        <receiver android:name=".BootReceiver" android:exported="false" />
        <provider android:name=".DataProvider" android:authorities="com.example.app.data" android:exported="false" />
        <provider android:name="androidx.startup.InitializationProvider"
            android:authorities="com.example.app.androidx-startup" android:exported="false" />
    </application>
</manifest>`)
	_, _, plan := hardenManifest(root, "com.example.app", false)
	for _, orig := range []string{
		"com.example.app.MyApp", "com.example.app.MyBackup",
		"com.example.app.MainActivity", "com.example.app.SyncService",
		"com.example.app.BootReceiver", "com.example.app.DataProvider",
	} {
		if target := plan.componentRenames[orig]; !strings.HasPrefix(target, "o.") {
			t.Errorf("%s renamed to %q, want illegible o.* name", orig, target)
		}
	}
	if _, renamed := plan.componentRenames["androidx.startup.InitializationProvider"]; renamed {
		t.Error("library component must not be renamed by the manifest rewrite")
	}
	// Same class declared twice (activity + alias target) gets one name.
	app := root.child("application")
	if got := app.attr("android:name"); got != plan.componentRenames["com.example.app.MyApp"] {
		t.Errorf("custom Application name = %q, want renamed", got)
	}
	for _, child := range app.Children {
		if child.Name == "activity-alias" &&
			child.attr("android:targetActivity") != plan.componentRenames["com.example.app.MainActivity"] {
			t.Errorf("alias target = %q, want renamed MainActivity", child.attr("android:targetActivity"))
		}
		if child.Name == "provider" && child.attr("android:authorities") == "com.example.app.data" &&
			child.attr("android:name") != plan.componentRenames["com.example.app.DataProvider"] {
			t.Errorf("provider name = %q, want renamed (authority unchanged)", child.attr("android:name"))
		}
	}
	// No two components share an illegible name, and none collides
	// with the guard classes.
	seen := map[string]bool{}
	for _, target := range plan.componentRenames {
		if seen[target] {
			t.Errorf("rename target %q reused", target)
		}
		seen[target] = true
	}
	for _, guardClass := range []string{guardFactoryClass("com.example.app"),
		guardApplicationClass("com.example.app"), guardProviderClass("com.example.app")} {
		if seen[guardClass] {
			t.Errorf("component renamed onto guard class %q", guardClass)
		}
	}
}

// Guard role names must never collide within one package, across
// many packages (the name space is small enough that independent
// derivation would eventually collide for some user).
func TestGuardNamesNeverCollide(t *testing.T) {
	for i := 0; i < 20000; i++ {
		pkg := "com.example.app" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) +
			string(rune('a'+(i/26)%26)) + string(rune('a'+(i/676)%26))
		names := guardNamesFor(pkg)
		seen := map[string]bool{}
		for _, name := range []string{names.verifier, names.factory, names.application, names.provider} {
			if seen[name] {
				t.Fatalf("package %s: guard name %q reused (%+v)", pkg, name, names)
			}
			seen[name] = true
		}
		if names.authority == strings.TrimPrefix(names.metaData, pkg+".") {
			t.Fatalf("package %s: authority and meta-data tokens collide", pkg)
		}
	}
}
