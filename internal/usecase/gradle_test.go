package usecase

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const extManifestXML = `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android"
    package="com.acme.myapp"
    android:versionCode="7"
    android:versionName="1.2.3">
    <uses-sdk android:minSdkVersion="24" android:targetSdkVersion="36" />
    <application android:label="MyApp">
        <activity android:name=".MainActivity" android:exported="true" />
    </application>
</manifest>
`

// writeExportableProject builds a ui_apk project with the files the
// Gradle export reads, including a keystore that must never be copied.
func writeExportableProject(t *testing.T, configJSON string) string {
	t.Helper()
	dir := writeExtProject(t, configJSON)
	writeExtFile(t, dir, "AndroidManifest.xml", extManifestXML)
	writeExtFile(t, dir, "res/values/strings.xml", "<resources><string name=\"app_name\">MyApp</string></resources>\n")
	writeExtFile(t, dir, "src/main/kotlin/com/acme/myapp/MainActivity.kt", "package com.acme.myapp\n")
	writeExtFile(t, dir, "secret/project.keystore", "KEYSTORE-MARKER-DO-NOT-COPY")
	return dir
}

func TestGradleExportWritesProject(t *testing.T) {
	configJSON := strings.Replace(extUIConfig, `"target_sdk": 36`,
		`"target_sdk": 36, "dependencies": ["com.google.code.gson:gson:2.11.0", "androidx.core:core-ktx:1.13.1"]`, 1)
	dir := writeExportableProject(t, configJSON)
	out := filepath.Join(t.TempDir(), "exported")
	got, err := ExportGradle(dir, out, false)
	if err != nil {
		t.Fatal(err)
	}
	if got != out {
		t.Errorf("ExportGradle returned %q, want %q", got, out)
	}

	settings := readExtFile(t, filepath.Join(out, "settings.gradle.kts"))
	for _, want := range []string{`rootProject.name = "MyApp"`, `include(":app")`, "google()", "mavenCentral()"} {
		if !strings.Contains(settings, want) {
			t.Errorf("settings.gradle.kts missing %q:\n%s", want, settings)
		}
	}
	rootBuild := readExtFile(t, filepath.Join(out, "build.gradle.kts"))
	for _, want := range []string{
		`id("com.android.application") version "` + agpVersion + `"`,
		`id("org.jetbrains.kotlin.android") version "` + kotlinGradleVer + `"`,
	} {
		if !strings.Contains(rootBuild, want) {
			t.Errorf("build.gradle.kts missing %q:\n%s", want, rootBuild)
		}
	}
	wrapperProps := readExtFile(t, filepath.Join(out, "gradle", "wrapper", "gradle-wrapper.properties"))
	if !strings.Contains(wrapperProps, "gradle-"+gradleVersion+"-bin.zip") ||
		!strings.Contains(wrapperProps, "distributionSha256Sum="+gradleDistSHA256) {
		t.Errorf("wrapper properties not pinned:\n%s", wrapperProps)
	}
	if info, err := os.Stat(filepath.Join(out, "gradle", "wrapper", "gradle-wrapper.jar")); err != nil || info.Size() == 0 {
		t.Errorf("gradle-wrapper.jar missing or empty: %v", err)
	}
	if info, err := os.Stat(filepath.Join(out, "gradlew")); err != nil {
		t.Errorf("gradlew missing: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		// Windows has no executable bit; gradlew.bat, asserted
		// below, is the launcher there.
		t.Errorf("gradlew not executable")
	}
	if _, err := os.Stat(filepath.Join(out, "gradlew.bat")); err != nil {
		t.Errorf("gradlew.bat missing: %v", err)
	}

	appBuild := readExtFile(t, filepath.Join(out, "app", "build.gradle.kts"))
	for _, want := range []string{
		`namespace = "com.acme.myapp"`,
		`applicationId = "com.acme.myapp"`,
		"minSdk = 24",
		"targetSdk = 36",
		"compileSdk = 36",
		"versionCode = 7",
		`versionName = "1.2.3"`,
		`implementation("androidx.core:core-ktx:1.13.1")`,
		`implementation("com.google.code.gson:gson:2.11.0")`,
	} {
		if !strings.Contains(appBuild, want) {
			t.Errorf("app/build.gradle.kts missing %q:\n%s", want, appBuild)
		}
	}
	if strings.Index(appBuild, "androidx.core") > strings.Index(appBuild, "com.google.code.gson") {
		t.Errorf("dependencies not sorted:\n%s", appBuild)
	}

	manifest := readExtFile(t, filepath.Join(out, "app", "src", "main", "AndroidManifest.xml"))
	if strings.Contains(manifest, `package=`) || strings.Contains(manifest, "uses-sdk") ||
		strings.Contains(manifest, "versionCode") || strings.Contains(manifest, "versionName") {
		t.Errorf("exported manifest still carries Gradle-owned attributes:\n%s", manifest)
	}
	if !strings.Contains(manifest, "MainActivity") {
		t.Errorf("exported manifest lost the activity:\n%s", manifest)
	}
	if got := readExtFile(t, filepath.Join(out, "app", "src", "main", "res", "values", "strings.xml")); !strings.Contains(got, "MyApp") {
		t.Errorf("res not copied: %q", got)
	}
	if got := readExtFile(t, filepath.Join(out, "app", "src", "main", "java", "com", "acme", "myapp", "MainActivity.kt")); !strings.Contains(got, "package com.acme.myapp") {
		t.Errorf("kotlin sources not copied: %q", got)
	}
	profile := readExtFile(t, filepath.Join(out, "app", "src", "main", "java", "com", "acme", "myapp", "TamkBuildProfile.kt"))
	if !strings.Contains(profile, `const val NAME: String = "production"`) ||
		!strings.Contains(profile, `const val APPLICATION_ID: String = "com.acme.myapp"`) {
		t.Errorf("generated build profile:\n%s", profile)
	}
	if _, err := os.Stat(filepath.Join(out, "app", "src", "main", "java", "com", "acme", "myapp", "TamkLog.kt")); err != nil {
		t.Errorf("generated TamkLog.kt missing: %v", err)
	}
}

func TestGradleExportNeverCopiesKeystoreOrPassword(t *testing.T) {
	dir := writeExportableProject(t, extUIConfig)
	out := filepath.Join(t.TempDir(), "exported")
	if _, err := ExportGradle(dir, out, false); err != nil {
		t.Fatal(err)
	}
	err := filepath.Walk(out, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		if strings.HasSuffix(path, ".keystore") {
			t.Errorf("keystore copied into the export: %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "KEYSTORE-MARKER-DO-NOT-COPY") {
			t.Errorf("keystore bytes found in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	example := readExtFile(t, filepath.Join(out, "keystore.properties.example"))
	if !strings.Contains(example, "storePassword=\n") || !strings.Contains(example, "keyPassword=\n") {
		t.Errorf("keystore.properties.example carries a password:\n%s", example)
	}
	gitignore := readExtFile(t, filepath.Join(out, ".gitignore"))
	if !strings.Contains(gitignore, "keystore.properties") || !strings.Contains(gitignore, "*.keystore") {
		t.Errorf("export .gitignore does not cover signing material:\n%s", gitignore)
	}
}

func TestGradleExportRefusals(t *testing.T) {
	consoleConfig := `{"type":"console","name":"MyCli","version":"1.0.0","company":"acme","package":"com.acme.mycli"}`
	consoleDir := writeExtProject(t, consoleConfig)
	if _, err := ExportGradle(consoleDir, filepath.Join(t.TempDir(), "out"), false); err == nil || !strings.Contains(err.Error(), "console") {
		t.Errorf("export console error = %v", err)
	}

	dir := writeExportableProject(t, extUIConfig)
	out := t.TempDir()
	writeExtFile(t, out, "keep.txt", "mine\n")
	if _, err := ExportGradle(dir, out, false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("export into non-empty dir error = %v, want --force refusal", err)
	}
	if got := readExtFile(t, filepath.Join(out, "keep.txt")); got != "mine\n" {
		t.Errorf("existing file changed without force: %q", got)
	}
	if _, err := ExportGradle(dir, out, true); err != nil {
		t.Errorf("export with force: %v", err)
	}

	noManifest := writeExtProject(t, extUIConfig)
	if _, err := ExportGradle(noManifest, filepath.Join(t.TempDir(), "out"), false); err == nil {
		t.Errorf("export without AndroidManifest.xml succeeded")
	}
}

func TestGradleExportWebAppAndCompose(t *testing.T) {
	webDir := writeExtProject(t, extWebConfig)
	writeExtFile(t, webDir, "AndroidManifest.xml", strings.ReplaceAll(extManifestXML, "com.acme.myapp", "com.acme.myweb"))
	writeExtFile(t, webDir, "src/main/assets/index.html", "<html/>\n")
	writeExtFile(t, webDir, "src/main/kotlin/com/acme/myweb/MainActivity.kt", "package com.acme.myweb\n")
	webOut := filepath.Join(t.TempDir(), "web-export")
	if _, err := ExportGradle(webDir, webOut, false); err != nil {
		t.Fatal(err)
	}
	appBuild := readExtFile(t, filepath.Join(webOut, "app", "build.gradle.kts"))
	if !strings.Contains(appBuild, `implementation("`+webBrowserCoordinate+`")`) {
		t.Errorf("webapp export missing the browser dependency:\n%s", appBuild)
	}
	if _, err := os.Stat(filepath.Join(webOut, "app", "src", "main", "java", "com", "acme", "myweb", "TamkWebRuntime.kt")); err != nil {
		t.Errorf("webapp export missing generated runtime: %v", err)
	}
	if got := readExtFile(t, filepath.Join(webOut, "app", "src", "main", "assets", "index.html")); got != "<html/>\n" {
		t.Errorf("webapp assets not copied: %q", got)
	}

	composeConfig := strings.Replace(extUIConfig, `"ui_framework": "xml"`, `"ui_framework": "compose"`, 1)
	composeDir := writeExportableProject(t, composeConfig)
	composeOut := filepath.Join(t.TempDir(), "compose-export")
	if _, err := ExportGradle(composeDir, composeOut, false); err != nil {
		t.Fatal(err)
	}
	rootBuild := readExtFile(t, filepath.Join(composeOut, "build.gradle.kts"))
	if !strings.Contains(rootBuild, "org.jetbrains.kotlin.plugin.compose") {
		t.Errorf("compose export missing the compose plugin:\n%s", rootBuild)
	}
	appBuild = readExtFile(t, filepath.Join(composeOut, "app", "build.gradle.kts"))
	if !strings.Contains(appBuild, "compose = true") {
		t.Errorf("compose export does not enable compose:\n%s", appBuild)
	}
	for _, coordinate := range ComposeRootCoordinates() {
		if !strings.Contains(appBuild, `implementation("`+coordinate+`")`) {
			t.Errorf("compose export missing default dependency %s:\n%s", coordinate, appBuild)
		}
	}
}

// writeGradleProject builds the supported-subset Gradle fixture.
func writeGradleProject(t *testing.T, settings, appBuild string) string {
	t.Helper()
	dir := t.TempDir()
	if settings != "" {
		writeExtFile(t, dir, "settings.gradle.kts", settings)
	}
	if appBuild != "" {
		writeExtFile(t, dir, "app/build.gradle.kts", appBuild)
	}
	writeExtFile(t, dir, "app/src/main/AndroidManifest.xml", `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android">
    <application android:label="MyApp">
        <activity android:name=".MainActivity" android:exported="true" />
    </application>
</manifest>
`)
	writeExtFile(t, dir, "app/src/main/res/values/strings.xml", "<resources/>\n")
	writeExtFile(t, dir, "app/src/main/java/com/acme/myapp/MainActivity.kt", "package com.acme.myapp\n")
	return dir
}

const extGradleSettings = "rootProject.name = \"MyApp\"\ninclude(\":app\")\n"

const extGradleAppBuild = `plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "com.acme.myapp"
    compileSdk = 36
    defaultConfig {
        applicationId = "com.acme.myapp"
        minSdk = 26
        targetSdk = 35
        versionCode = 11
        versionName = "3.1.0"
    }
}

dependencies {
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation(libs.androidx.core)
    implementation(libs.gson)
}
`

func TestGradleAnalyzeImportLiteralsAndCatalog(t *testing.T) {
	dir := writeGradleProject(t, extGradleSettings, extGradleAppBuild)
	writeExtFile(t, dir, "gradle/libs.versions.toml", `[versions]
core = "1.13.1"

[libraries]
androidx-core = { module = "androidx.core:core-ktx", version.ref = "core" }
gson = "com.google.code.gson:gson:2.11.0"
`)
	report, err := AnalyzeGradleImport(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Unsupported) != 0 {
		t.Fatalf("unsupported = %v, want none", report.Unsupported)
	}
	project := report.Project
	if project.PackageName != "com.acme.myapp" || project.MinSDK != 26 || project.TargetSDK != 35 ||
		project.VersionCode != 11 || project.Version != "3.1.0" {
		t.Errorf("project = %+v", project)
	}
	if project.Type != "ui_apk" || project.UIFramework != "xml" {
		t.Errorf("project type/framework = %s/%s, want ui_apk/xml", project.Type, project.UIFramework)
	}
	wantDeps := map[string]bool{
		"com.squareup.okhttp3:okhttp:4.12.0": false,
		"androidx.core:core-ktx:1.13.1":      false,
		"com.google.code.gson:gson:2.11.0":   false,
	}
	for _, dependency := range project.Dependencies {
		if _, ok := wantDeps[dependency]; !ok {
			t.Errorf("unexpected dependency %q", dependency)
		}
		wantDeps[dependency] = true
	}
	for dependency, seen := range wantDeps {
		if !seen {
			t.Errorf("dependency %q not resolved from literals/catalog", dependency)
		}
	}
}

func TestGradleAnalyzeImportTypeDetection(t *testing.T) {
	composeBuild := strings.Replace(extGradleAppBuild, `id("org.jetbrains.kotlin.android")`,
		"id(\"org.jetbrains.kotlin.android\")\n    id(\"org.jetbrains.kotlin.plugin.compose\")", 1)
	composeDir := writeGradleProject(t, extGradleSettings, composeBuild)
	report, err := AnalyzeGradleImport(composeDir)
	if err != nil {
		t.Fatal(err)
	}
	if report.Project.UIFramework != "compose" {
		t.Errorf("compose project framework = %q", report.Project.UIFramework)
	}

	webBuild := strings.Replace(extGradleAppBuild, "com.acme.myapp", "com.acme.myweb", -1)
	webDir := writeGradleProject(t, extGradleSettings, webBuild)
	writeExtFile(t, webDir, "app/src/main/assets/index.html", "<html/>\n")
	writeExtFile(t, webDir, "app/src/main/AndroidManifest.xml",
		"<manifest xmlns:android=\"http://schemas.android.com/apk/res/android\"><application><activity android:name=\".MainActivity\" /></application><!-- WebView --></manifest>\n")
	report, err = AnalyzeGradleImport(webDir)
	if err != nil {
		t.Fatal(err)
	}
	if report.Project.Type != "webapp" || report.Project.WebMode != "internal" {
		t.Errorf("web project type/mode = %s/%s, want webapp/internal", report.Project.Type, report.Project.WebMode)
	}
}

func TestGradleAnalyzeImportUnsupportedItemized(t *testing.T) {
	cases := []struct {
		name     string
		settings string
		appBuild string
		extra    func(t *testing.T, dir string)
		wantSub  string
	}{
		{"multi module", "include(\":app\", \":lib\")\n", extGradleAppBuild, nil, "only a single :app module"},
		{"other module", "include(\":feature\")\n", extGradleAppBuild, nil, "only a single :app module"},
		{"product flavors", extGradleSettings, extGradleAppBuild + "\nandroid { productFlavors { create(\"free\") } }\n", nil, "product flavors"},
		{"flavor dimensions", extGradleSettings, extGradleAppBuild + "\nandroid { flavorDimensions += \"tier\" }\n", nil, "flavor dimensions"},
		{"kapt", extGradleSettings, extGradleAppBuild + "\ndependencies { kapt(\"com.example:processor:1.0\") }\n", nil, "kapt annotation processing"},
		{"ksp", extGradleSettings, extGradleAppBuild + "\ndependencies { ksp(\"com.example:processor:1.0\") }\n", nil, "KSP annotation processing"},
		{"project dependency", extGradleSettings, extGradleAppBuild + "\ndependencies { implementation(project(\":lib\")) }\n", nil, "project dependencies"},
		{"file dependency", extGradleSettings, extGradleAppBuild + "\ndependencies { implementation(files(\"libs/a.jar\")) }\n", nil, "local file dependencies"},
		{"build config field", extGradleSettings, extGradleAppBuild + "\nandroid { defaultConfig { buildConfigField(\"String\", \"X\", \"\\\"y\\\"\") } }\n", nil, "generated BuildConfig fields"},
		{"native build", extGradleSettings, extGradleAppBuild + "\nandroid { externalNativeBuild { cmake { } } }\n", nil, "native CMake/NDK build"},
		{"unresolved catalog", extGradleSettings, extGradleAppBuild, nil, "could not be resolved"},
		{"no literal package", extGradleSettings, "android { defaultConfig { minSdk = 24 } }\n", nil, "no literal namespace/applicationId"},
		{"groovy settings", "", extGradleAppBuild, func(t *testing.T, dir string) {
			writeExtFile(t, dir, "settings.gradle", "include ':app'\n")
		}, "Groovy build files"},
	}
	for _, tc := range cases {
		dir := writeGradleProject(t, tc.settings, tc.appBuild)
		if tc.extra != nil {
			tc.extra(t, dir)
		}
		report, err := AnalyzeGradleImport(dir)
		if err != nil {
			t.Errorf("%s: analyze error %v", tc.name, err)
			continue
		}
		joined := strings.Join(report.Unsupported, "\n")
		if !strings.Contains(joined, tc.wantSub) {
			t.Errorf("%s: unsupported = %v, want substring %q", tc.name, report.Unsupported, tc.wantSub)
		}
		// Import must refuse with the itemized list, writing nothing.
		out := filepath.Join(t.TempDir(), "imported")
		if _, err := ImportGradle(dir, out, "MyApp"); err == nil || !strings.Contains(err.Error(), tc.wantSub) {
			t.Errorf("%s: import error = %v, want itemized refusal", tc.name, err)
		}
		if _, err := os.Stat(filepath.Join(out, "tamk.config")); !os.IsNotExist(err) {
			t.Errorf("%s: import wrote a project despite unsupported constructs", tc.name)
		}
	}
}

func TestGradleAnalyzeImportMissingFiles(t *testing.T) {
	if _, err := AnalyzeGradleImport(t.TempDir()); err == nil || !strings.Contains(err.Error(), "settings.gradle.kts") {
		t.Errorf("analyze empty dir error = %v", err)
	}
	dir := writeGradleProject(t, extGradleSettings, "")
	if _, err := AnalyzeGradleImport(dir); err == nil || !strings.Contains(err.Error(), "app/build.gradle.kts") {
		t.Errorf("analyze without app build error = %v", err)
	}
}

func TestGradleImportCreatesTamkProject(t *testing.T) {
	appBuild := strings.Replace(extGradleAppBuild, "    implementation(libs.androidx.core)\n    implementation(libs.gson)\n", "", 1)
	dir := writeGradleProject(t, extGradleSettings, appBuild)
	out := filepath.Join(t.TempDir(), "ImportedApp")
	got, err := ImportGradle(dir, out, "")
	if err != nil {
		t.Fatal(err)
	}
	if got != out {
		t.Errorf("ImportGradle returned %q, want %q", got, out)
	}
	configText := readExtFile(t, filepath.Join(out, "tamk.config"))
	for _, want := range []string{
		`"name": "ImportedApp"`,
		`"package": "com.acme.myapp"`,
		`"company": "acme"`,
		`"version": "3.1.0"`,
		`"version_code": 11`,
		`"min_sdk": 26`,
		"com.squareup.okhttp3:okhttp:4.12.0",
		`"profiles"`,
	} {
		if !strings.Contains(configText, want) {
			t.Errorf("imported tamk.config missing %q:\n%s", want, configText)
		}
	}
	manifest := readExtFile(t, filepath.Join(out, "AndroidManifest.xml"))
	for _, want := range []string{`package="com.acme.myapp"`, "uses-sdk", `android:minSdkVersion="26"`} {
		if !strings.Contains(manifest, want) {
			t.Errorf("imported manifest missing %q:\n%s", want, manifest)
		}
	}
	if got := readExtFile(t, filepath.Join(out, "src", "main", "kotlin", "com", "acme", "myapp", "MainActivity.kt")); !strings.Contains(got, "package com.acme.myapp") {
		t.Errorf("imported sources missing: %q", got)
	}
	if _, err := os.Stat(filepath.Join(out, "res", "values", "strings.xml")); err != nil {
		t.Errorf("imported res missing: %v", err)
	}
	if _, err := ImportGradle(dir, out, "Again"); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("import into non-empty dir error = %v", err)
	}
}

func TestGradleExportDefaultOutDir(t *testing.T) {
	dir := writeExportableProject(t, extUIConfig)
	out, err := ExportGradle(dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if out != dir+"-gradle" {
		t.Errorf("default export dir = %q, want %q", out, dir+"-gradle")
	}
	if _, err := os.Stat(filepath.Join(out, "settings.gradle.kts")); err != nil {
		t.Errorf("default export missing settings: %v", err)
	}
}

func TestGradleImportKotlinSourceRoot(t *testing.T) {
	appBuild := strings.Replace(extGradleAppBuild, "    implementation(libs.androidx.core)\n    implementation(libs.gson)\n", "", 1)
	dir := writeGradleProject(t, extGradleSettings, appBuild)
	if err := os.RemoveAll(filepath.Join(dir, "app", "src", "main", "java")); err != nil {
		t.Fatal(err)
	}
	writeExtFile(t, dir, "app/src/main/kotlin/com/acme/myapp/MainActivity.kt", "package com.acme.myapp\n")
	out := filepath.Join(t.TempDir(), "ImportedApp")
	if _, err := ImportGradle(dir, out, "ImportedApp"); err != nil {
		t.Fatal(err)
	}
	if got := readExtFile(t, filepath.Join(out, "src", "main", "kotlin", "com", "acme", "myapp", "MainActivity.kt")); !strings.Contains(got, "package com.acme.myapp") {
		t.Errorf("kotlin-root sources not imported: %q", got)
	}
}
