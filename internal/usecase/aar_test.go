package usecase

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeAAR(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, content := range entries {
		entry, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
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

func TestExtractAAR(t *testing.T) {
	dir := t.TempDir()
	aarPath := filepath.Join(dir, "lib-1.0.aar")
	writeAAR(t, aarPath, map[string]string{
		"AndroidManifest.xml":   `<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.lib"><uses-sdk android:minSdkVersion="24"/></manifest>`,
		"classes.jar":           "fake-jar",
		"libs/inner.jar":        "inner",
		"res/values/values.xml": `<resources><string name="lib_name">Lib</string></resources>`,
		"assets/data.txt":       "asset",
		"jni/arm64-v8a/libx.so": "so",
		"R.txt":                 "int string lib_name 0x0\n",
		"proguard.txt":          "-keep class com.example.lib.** { *; }\n",
		"lint.jar":              "must-not-extract",
		"META-INF/com/android/build/gradle/aar-metadata.properties": "minCompileSdk=37\nminCompileMinorSdk=1\n",
	})
	lib, err := extractAAR(aarPath, filepath.Join(dir, "extracted"), "com.example:lib:1.0")
	if err != nil {
		t.Fatal(err)
	}
	if lib.Package != "com.example.lib" {
		t.Errorf("Package = %q", lib.Package)
	}
	if lib.MinCompileSDK != (compileSDK{Major: 37, Minor: 1}) {
		t.Errorf("MinCompileSDK = %s, want 37.1 (minor must not be dropped)", lib.MinCompileSDK)
	}
	if len(lib.ClassesJars) != 2 {
		t.Errorf("ClassesJars = %v, want classes.jar + libs/inner.jar", lib.ClassesJars)
	}
	if lib.ResDir == "" || lib.AssetsDir == "" || lib.JNIDir == "" {
		t.Errorf("ResDir/AssetsDir/JNIDir = %q/%q/%q", lib.ResDir, lib.AssetsDir, lib.JNIDir)
	}
	if _, err := os.Stat(filepath.Join(dir, "extracted", "lint.jar")); !os.IsNotExist(err) {
		t.Error("lint.jar was extracted; it must never reach the APK")
	}
	// Second extraction reuses the cache.
	lib2, err := extractAAR(aarPath, filepath.Join(dir, "extracted"), "com.example:lib:1.0")
	if err != nil || lib2.Package != lib.Package {
		t.Errorf("cached extraction = %+v, %v", lib2, err)
	}
}

func TestExtractAARRejectsZipSlip(t *testing.T) {
	dir := t.TempDir()
	aarPath := filepath.Join(dir, "evil.aar")
	writeAAR(t, aarPath, map[string]string{
		"res/../../evil.txt": "evil",
		"classes.jar":        "x",
	})
	if _, err := extractAAR(aarPath, filepath.Join(dir, "out"), "evil"); err == nil {
		t.Fatal("zip-slip AAR extracted without error")
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); !os.IsNotExist(err) {
		t.Error("zip-slip entry escaped the extraction directory")
	}
}

const appManifest = `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android"
    package="com.example.app" android:versionCode="1" android:versionName="1.0">
    <uses-sdk android:minSdkVersion="21" android:targetSdkVersion="36" />
    <uses-permission android:name="android.permission.INTERNET" />
    <application android:label="App" android:theme="@style/AppTheme">
        <activity android:name=".MainActivity" android:exported="true">
            <intent-filter>
                <action android:name="android.intent.action.MAIN" />
                <category android:name="android.intent.category.LAUNCHER" />
            </intent-filter>
        </activity>
        <meta-data android:name="app.key" android:value="app" />
    </application>
</manifest>`

func TestMergeManifests(t *testing.T) {
	lib := &aarLibrary{
		Label:   "androidx.core:core:1.20.0",
		Package: "androidx.core",
		ManifestData: []byte(`<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="androidx.core">
    <uses-sdk android:minSdkVersion="24" />
    <permission android:name="${applicationId}.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION" android:protectionLevel="signature" />
    <uses-permission android:name="${applicationId}.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION" />
    <uses-permission android:name="android.permission.INTERNET" />
    <application android:appComponentFactory="androidx.core.app.CoreComponentFactory" android:label="LibLabel">
        <provider android:name=".content.FileProvider" android:authorities="${applicationId}.fileprovider" android:exported="false" />
        <activity android:name=".LibActivity">
            <intent-filter><action android:name="com.example.LIB" /></intent-filter>
        </activity>
        <meta-data android:name="app.key" android:value="lib" />
        <meta-data android:name="lib.key" android:value="lib" />
    </application>
</manifest>`),
	}
	merged, err := mergeManifests([]byte(appManifest), []*aarLibrary{lib})
	if err != nil {
		t.Fatal(err)
	}
	out := string(merged)
	checks := []string{
		`package="com.example.app"`,     // app package wins
		`android:minSdkVersion="24"`,    // raised to library minimum
		`android:targetSdkVersion="36"`, // app target kept
		`android:label="App"`,           // app label wins
		`android:appComponentFactory="androidx.core.app.CoreComponentFactory"`, // lib fills gap
		`com.example.app.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION`,             // placeholder expanded
		`android:name="androidx.core.content.FileProvider"`,                    // relative name expanded
		`android:authorities="com.example.app.fileprovider"`,
		`android:name="androidx.core.LibActivity"`,
		`android:exported="false"`, // default for intent-filter activity
		`android:name="lib.key"`,
	}
	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Errorf("merged manifest missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "LibLabel") {
		t.Error("library label overrode app label")
	}
	if strings.Count(out, "android.permission.INTERNET") != 1 {
		t.Error("duplicate uses-permission after merge")
	}
	if strings.Count(out, `android:name="app.key"`) != 1 || !strings.Contains(out, `android:value="app"`) {
		t.Error("app meta-data must win over library meta-data")
	}
	if strings.Contains(out, "${applicationId}") {
		t.Error("unexpanded placeholder in merged manifest")
	}
}

func TestMergeManifestsToolsRemove(t *testing.T) {
	app := strings.Replace(appManifest, `<meta-data android:name="app.key" android:value="app" />`,
		`<meta-data android:name="app.key" android:value="app" />
        <provider android:name="com.example.lib.Provider" tools:node="remove" />`, 1)
	app = strings.Replace(app, `xmlns:android="http://schemas.android.com/apk/res/android"`,
		`xmlns:android="http://schemas.android.com/apk/res/android" xmlns:tools="http://schemas.android.com/tools"`, 1)
	lib := &aarLibrary{
		Label:   "lib",
		Package: "com.example.lib",
		ManifestData: []byte(`<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.lib">
    <application><provider android:name=".Provider" android:authorities="com.example.lib.p" /></application>
</manifest>`),
	}
	merged, err := mergeManifests([]byte(app), []*aarLibrary{lib})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(merged), "com.example.lib.Provider") {
		t.Errorf("tools:node=remove did not drop library provider\n%s", merged)
	}
	if strings.Contains(string(merged), "tools:") {
		t.Errorf("tools attributes leaked into merged manifest\n%s", merged)
	}
}

// Several libraries declare the same provider, each carrying its own
// meta-data children. Dropping the later provider whole loses those
// children and breaks the app at startup, so same-key elements must
// merge their children instead.
func TestMergeManifestsSharedProviderMetaData(t *testing.T) {
	provider := func(meta string) []byte {
		return []byte(`<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="lib">
    <application>
        <provider android:name="androidx.startup.InitializationProvider"
            android:authorities="${applicationId}.androidx-startup" android:exported="false">
            ` + meta + `
        </provider>
    </application>
</manifest>`)
	}
	libs := []*aarLibrary{
		{Label: "lib-a", Package: "lib", ManifestData: provider(
			`<meta-data android:name="androidx.emoji2.text.EmojiCompatInitializer" android:value="androidx.startup" />`)},
		{Label: "lib-b", Package: "lib", ManifestData: provider(
			`<meta-data android:name="androidx.lifecycle.ProcessLifecycleInitializer" android:value="androidx.startup" />
            <meta-data android:name="androidx.emoji2.text.EmojiCompatInitializer" android:value="duplicate" />`)},
	}
	merged, err := mergeManifests([]byte(appManifest), libs)
	if err != nil {
		t.Fatal(err)
	}
	out := string(merged)
	if strings.Count(out, "androidx.startup.InitializationProvider") != 1 {
		t.Errorf("shared provider must appear once\n%s", out)
	}
	for _, want := range []string{
		"androidx.emoji2.text.EmojiCompatInitializer",
		"androidx.lifecycle.ProcessLifecycleInitializer",
	} {
		if strings.Count(out, want) != 1 {
			t.Errorf("merged manifest must carry %q exactly once\n%s", want, out)
		}
	}
	if strings.Contains(out, `android:value="duplicate"`) {
		t.Errorf("first meta-data must win over later duplicate\n%s", out)
	}
}

// Release links use --non-final-ids (so the resource shrinker can
// track R references); the parser must accept non-final fields too.
func TestParseAppRJavaNonFinalIDs(t *testing.T) {
	appR := []byte("package com.example.app;\npublic final class R {\n" +
		"  public static final class layout {\n" +
		"    public static int activity_main=0x7f020000;\n  }\n}\n")
	symbols := parseAppRJava(appR)
	sym, ok := symbols["layout/activity_main"]
	if !ok || sym.Value != "0x7f020000" {
		t.Fatalf("symbols = %v, want layout/activity_main=0x7f020000", symbols)
	}
}

func TestGenerateLibraryRJava(t *testing.T) {
	appR := []byte(`package com.example.app;
public final class R {
  public static final class string {
    public static final int app_name=0x7f010000;
    public static final int lib_name=0x7f010001;
  }
  public static final class styleable {
    public static final int[] LibStyle={
      0x7f020000, 0x7f020001
    };
    public static final int LibStyle_libAttr=0;
  }
}
`)
	symbols := parseAppRJava(appR)
	if len(symbols) != 4 {
		t.Fatalf("parseAppRJava found %d symbols: %v", len(symbols), symbols)
	}
	rTxt := []byte("int string lib_name 0x0\nint[] styleable LibStyle { 0x0, 0x0 }\nint styleable LibStyle_libAttr 0\nint string missing_name 0x0\n")
	source, missing := generateLibraryRJava("com.example.lib", rTxt, symbols)
	if len(missing) != 1 || missing[0] != "string/missing_name" {
		t.Errorf("missing = %v, want [string/missing_name]", missing)
	}
	for _, want := range []string{
		"package com.example.lib;",
		"public static int lib_name = 0x7f010001;",
		"public static int[] LibStyle = { 0x7f020000, 0x7f020001 };",
		"public static int LibStyle_libAttr = 0;",
	} {
		if !strings.Contains(source, want) {
			t.Errorf("generated R.java missing %q\n%s", want, source)
		}
	}
	if strings.Contains(source, "app_name") {
		t.Error("library R.java contains app-only symbol")
	}
}

func TestLinkArgsOverlayOrder(t *testing.T) {
	env := &buildEnvironment{}
	args := env.linkArgs(false, "/sdk/android.jar", "/proj/AndroidManifest.xml", "/proj/app.apk",
		"/proj/gen", "/proj/res.zip", []string{"/lib/deep.zip", "/lib/direct.zip"}, []string{"/proj/assets", "/lib/assets"}, "/proj/aapt2-rules.pro", "/proj/tamk-res.zip", true)
	joined := strings.Join(args, " ")
	// App overlay last (wins), direct library before app, transitive first.
	deep := strings.Index(joined, "-R /lib/deep.zip")
	direct := strings.Index(joined, "-R /lib/direct.zip")
	app := strings.Index(joined, "-R /proj/res.zip")
	if deep < 0 || deep >= direct || direct >= app {
		t.Errorf("overlay order wrong: %s", joined)
	}
	if !strings.Contains(joined, "-A /proj/assets") || !strings.Contains(joined, "-A /lib/assets") {
		t.Errorf("assets dirs missing: %s", joined)
	}
	proto := env.linkArgs(true, "/sdk", "/m", "/o", "/g", "/r.zip", nil, nil, "", "", true)
	if proto[1] != "--proto-format" {
		t.Errorf("proto link args = %v", proto)
	}
}
