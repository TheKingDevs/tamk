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
		"-keep class * extends android.app.Activity { <init>(); }",
		"-keep class * extends android.content.ContentProvider { <init>(); }",
		"@android.webkit.JavascriptInterface",
		"-repackageclasses o",
		"-allowaccessmodification",
		"-overloadaggressively",
		"-obfuscationdictionary /scratch/dict.txt",
		"-classobfuscationdictionary /scratch/dict.txt",
		"-printseeds /map/seeds.txt",
		"-printusage /map/usage.txt",
		"-keep class com.example.app.TamkGuardProvider { <init>(); *; }",
		"-keep class com.example.app.TamkGuardApplication { <init>(); *; }",
		"-keep class com.example.app.TamkGuardFactory { <init>(); *; }",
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
	if provider.Name != "provider" || provider.attr("android:name") != "com.example.app.TamkGuardProvider" {
		t.Fatalf("first application child = %s %s, want guard provider", provider.Name, provider.attr("android:name"))
	}
	if provider.attr("android:exported") != "false" || provider.attr("android:authorities") != "com.example.app.tamk.guard" {
		t.Errorf("guard provider attrs wrong: %v", provider.Attrs)
	}
	if provider.attr("android:initOrder") != "2147483647" || provider.attr("android:directBootAware") != "true" {
		t.Errorf("guard provider must run first and in direct boot: %v", provider.Attrs)
	}
	// Earliest layers: generated Application and component factory.
	if got := app.attr("android:name"); got != "com.example.app.TamkGuardApplication" {
		t.Errorf("application name = %q, want guard Application", got)
	}
	if got := app.attr("android:appComponentFactory"); got != "com.example.app.TamkGuardFactory" {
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
	if got := app.attr("android:name"); got != ".MyApp" {
		t.Errorf("custom Application renamed to %q; it must be kept", got)
	}
	if got := app.attr("android:appComponentFactory"); got != "com.example.app.TamkGuardFactory" {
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
		if child.attr("android:name") == "com.example.app.TamkGuardProvider" {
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
		"":                       "com.example.app.tamk.guard",
		":sync":                  "com.example.app.tamk.guard._3async",
		"com.example.app.remote": "com.example.app.tamk.guard.com_2eexample_2eapp_2eremote",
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
		if child.Name == "provider" && child.attr("android:name") == "com.example.app.TamkGuardProvider" {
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
	for _, want := range []string{
		"package com.example.app",
		"class TamkGuardProvider : ContentProvider()",
		"class TamkGuardApplication : Application()",
		"class TamkGuardFactory : android.app.AppComponentFactory()",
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
	if !strings.Contains(wrapped, "class TamkGuardFactory : androidx.core.app.CoreComponentFactory()") {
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
