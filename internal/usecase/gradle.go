package usecase

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/TheKingDevs/tamk/internal/bundled"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/repository/filesystem"
)

// Pinned Gradle bridge versions. Gradle is an escape route, not the
// core: tamk projects build without it, and the export exists so a
// project can move to Android Studio when it outgrows tamk.
const (
	gradleVersion    = "8.9"
	gradleDistSHA256 = "d725d707bfabd4dfdc958c624003b3c80accc03f7037b5122c4b1d0ef15cecab"
	agpVersion       = "8.7.3"
	kotlinGradleVer  = "2.0.21"
)

// ExportGradle writes a standard Gradle/Android Studio project for a
// tamk project. The signing key and passwords are never copied; a
// keystore.properties.example shows the shape instead.
func ExportGradle(projectPath, outDir string, force bool) (string, error) {
	repo := filesystem.NewProjectRepository()
	project, err := repo.Load(context.Background(), projectPath)
	if err != nil {
		return "", err
	}
	if project.Type == entity.ProjectTypeConsole {
		return "", fmt.Errorf("console projects have no Android Gradle form; they already build with 'tamk run'")
	}
	if outDir == "" {
		outDir = projectPath + "-gradle"
	}
	if entries, err := os.ReadDir(outDir); err == nil && len(entries) > 0 && !force {
		return "", fmt.Errorf("%s already exists and is not empty; pass --force to overwrite the export", outDir)
	}
	compose := project.UIFramework == entity.UIFrameworkCompose
	sources := discoverProjectSources(projectPath,
		filepath.Join(projectPath, "src", "main", "kotlin"))
	usesKotlin := sources.usesKotlin() || compose ||
		project.Type == entity.ProjectTypeWebApp
	hasTests := len(collectSourcesByExt(filepath.Join(projectPath, "src", "test", "java"), ".java"))+
		len(collectSourcesByExt(filepath.Join(projectPath, "src", "test", "kotlin"), ".kt"))+
		len(collectSourcesByExt(filepath.Join(projectPath, "src", "test", "java"), ".kt"))+
		len(collectSourcesByExt(filepath.Join(projectPath, "src", "test", "kotlin"), ".java")) > 0
	dependencies := project.Dependencies
	if len(dependencies) == 0 {
		if compose {
			dependencies = ComposeRootCoordinates()
		} else if project.Type == entity.ProjectTypeWebApp {
			dependencies = []string{webBrowserCoordinate}
		}
	}
	write := func(rel, content string) error {
		path := filepath.Join(outDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(content), 0o644)
	}
	writeBytes := func(rel string, data []byte, mode os.FileMode) error {
		path := filepath.Join(outDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, data, mode)
	}

	if err := write("settings.gradle.kts", `pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}
dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
    }
}
rootProject.name = "`+project.Name+`"
include(":app")
`); err != nil {
		return "", err
	}
	plugins := `plugins {
    id("com.android.application") version "` + agpVersion + `" apply false
`
	if usesKotlin {
		plugins += `    id("org.jetbrains.kotlin.android") version "` + kotlinGradleVer + `" apply false
`
	}
	if compose {
		plugins += `    id("org.jetbrains.kotlin.plugin.compose") version "` + kotlinGradleVer + `" apply false
`
	}
	plugins += "}\n"
	if err := write("build.gradle.kts", plugins); err != nil {
		return "", err
	}
	gradleProperties := "org.gradle.jvmargs=-Xmx2g\nandroid.useAndroidX=true\n"
	if usesKotlin {
		gradleProperties += "kotlin.code.style=official\n"
	}
	if err := write("gradle.properties", gradleProperties); err != nil {
		return "", err
	}
	if err := write("gradle/wrapper/gradle-wrapper.properties", `distributionBase=GRADLE_USER_HOME
distributionPath=wrapper/dists
distributionUrl=https\://services.gradle.org/distributions/gradle-`+gradleVersion+`-bin.zip
distributionSha256Sum=`+gradleDistSHA256+`
networkTimeout=10000
validateDistributionUrl=true
zipStoreBase=GRADLE_USER_HOME
zipStorePath=wrapper/dists
`); err != nil {
		return "", err
	}
	if err := writeBytes("gradle/wrapper/gradle-wrapper.jar", bundled.GradleWrapperJar(), 0o644); err != nil {
		return "", err
	}
	if err := writeBytes("gradlew", []byte(gradlewScript), 0o755); err != nil {
		return "", err
	}
	if err := writeBytes("gradlew.bat", []byte(gradlewBatScript), 0o644); err != nil {
		return "", err
	}
	if err := write("app/build.gradle.kts", gradleAppBuildFor(project, compose, usesKotlin, hasTests, dependencies)); err != nil {
		return "", err
	}
	if err := write("keystore.properties.example", `# Copy to keystore.properties and fill in your signing key.
# keystore.properties is gitignored; never commit it or the key.
storeFile=../secret/project.keystore
storePassword=
keyAlias=`+project.Name+`
keyPassword=
`); err != nil {
		return "", err
	}
	if err := write(".gitignore", ".gradle/\nbuild/\napp/build/\nlocal.properties\nkeystore.properties\n*.keystore\n"); err != nil {
		return "", err
	}
	if err := write("README-GRADLE.md", "# "+project.Name+" (Gradle export)\n\nExported from a tamk project. Build with `./gradlew assembleDebug` or open the folder in Android Studio. Release signing reads `keystore.properties` (see the example); the tamk keystore itself was not copied. The tamk project remains the source of truth unless you move development here.\n"); err != nil {
		return "", err
	}

	manifestData, err := os.ReadFile(filepath.Join(projectPath, "AndroidManifest.xml"))
	if err != nil {
		return "", err
	}
	manifest, err := gradleManifest(manifestData)
	if err != nil {
		return "", err
	}
	if err := write("app/src/main/AndroidManifest.xml", manifest); err != nil {
		return "", err
	}
	if err := copyTree(filepath.Join(projectPath, "res"), filepath.Join(outDir, "app", "src", "main", "res")); err != nil {
		return "", err
	}
	if err := copyTree(filepath.Join(projectPath, "src", "main", "assets"), filepath.Join(outDir, "app", "src", "main", "assets")); err != nil {
		return "", err
	}
	packageDir := filepath.FromSlash(strings.ReplaceAll(project.PackageName, ".", "/"))
	// Both language roots land in the Gradle java root, the
	// standard layout Android Studio expects for Kotlin and Java.
	for _, root := range []string{sourceRootKotlin, sourceRootJava} {
		if err := copyTree(filepath.Join(projectPath, "src", "main", root),
			filepath.Join(outDir, "app", "src", "main", "java")); err != nil {
			return "", err
		}
	}
	for _, root := range []string{sourceRootKotlin, sourceRootJava} {
		if err := copyTree(filepath.Join(projectPath, "src", "test", root),
			filepath.Join(outDir, "app", "src", "test", "java")); err != nil {
			return "", err
		}
	}
	// Generated sources the tamk build normally injects, written out
	// so the Gradle project is self-contained.
	profile, _ := project.ResolveBuildProfile("", false)
	generatedDir := filepath.Join(outDir, "app", "src", "main", "java", packageDir)
	if err := os.MkdirAll(generatedDir, 0o755); err != nil {
		return "", err
	}
	if usesKotlin {
		if err := os.WriteFile(filepath.Join(generatedDir, "TamkLog.kt"),
			[]byte(appLogSource(project.PackageName)), 0o644); err != nil {
			return "", err
		}
		profileSource := "package " + project.PackageName + "\n\nobject TamkBuildProfile {\n" +
			"    const val NAME: String = \"production\"\n" +
			"    const val API_URL: String = " + kotlinStringLiteral(profile.APIURL) + "\n" +
			"    const val APPLICATION_ID: String = " + kotlinStringLiteral(project.PackageName) + "\n" +
			"    const val VERSION_NAME: String = " + kotlinStringLiteral(project.Version) + "\n" +
			"    const val DEBUG: Boolean = false\n}\n"
		if err := os.WriteFile(filepath.Join(generatedDir, "TamkBuildProfile.kt"), []byte(profileSource), 0o644); err != nil {
			return "", err
		}
	} else {
		if err := os.WriteFile(filepath.Join(generatedDir, "TamkLog.java"),
			[]byte(strings.ReplaceAll(appLogJava, "__PACKAGE__", project.PackageName)), 0o644); err != nil {
			return "", err
		}
		profileSource := "package " + project.PackageName + ";\n\n" +
			"/** Build profile constants generated by tamk. */\n" +
			"public final class TamkBuildProfile {\n" +
			"    public static final String NAME = \"production\";\n" +
			"    public static final String API_URL = " + javaStringLiteral(profile.APIURL) + ";\n" +
			"    public static final String APPLICATION_ID = " + javaStringLiteral(project.PackageName) + ";\n" +
			"    public static final String VERSION_NAME = " + javaStringLiteral(project.Version) + ";\n" +
			"    public static final boolean DEBUG = false;\n\n" +
			"    private TamkBuildProfile() {\n    }\n}\n"
		if err := os.WriteFile(filepath.Join(generatedDir, "TamkBuildProfile.java"), []byte(profileSource), 0o644); err != nil {
			return "", err
		}
	}
	if project.Type == entity.ProjectTypeWebApp {
		webURL, err := effectiveWebURL(project)
		if err != nil {
			return "", err
		}
		runtime := webRuntimeSourceForProject(project, webURL, project.AuthReturnURL, false, nil, profile)
		if err := os.WriteFile(filepath.Join(generatedDir, "TamkWebRuntime.kt"), []byte(runtime), 0o644); err != nil {
			return "", err
		}
	}
	return outDir, nil
}

func gradleAppBuildFor(project *entity.Project, compose, usesKotlin, hasTests bool, dependencies []string) string {
	var b strings.Builder
	b.WriteString("plugins {\n    id(\"com.android.application\")\n")
	if usesKotlin {
		b.WriteString("    id(\"org.jetbrains.kotlin.android\")\n")
	}
	if compose {
		b.WriteString("    id(\"org.jetbrains.kotlin.plugin.compose\")\n")
	}
	b.WriteString("}\n\n")
	b.WriteString("val keystoreProperties = java.util.Properties()\n")
	b.WriteString("val keystorePropertiesFile = rootProject.file(\"keystore.properties\")\n")
	b.WriteString("if (keystorePropertiesFile.exists()) {\n    keystoreProperties.load(keystorePropertiesFile.inputStream())\n}\n\n")
	b.WriteString("android {\n")
	b.WriteString("    namespace = \"" + project.PackageName + "\"\n")
	b.WriteString("    compileSdk = " + strconv.Itoa(project.TargetSDK) + "\n\n")
	b.WriteString("    defaultConfig {\n")
	b.WriteString("        applicationId = \"" + project.PackageName + "\"\n")
	b.WriteString("        minSdk = " + strconv.Itoa(project.MinSDK) + "\n")
	b.WriteString("        targetSdk = " + strconv.Itoa(project.TargetSDK) + "\n")
	versionCode := project.VersionCode
	if versionCode < 1 {
		versionCode = 1
	}
	b.WriteString("        versionCode = " + strconv.Itoa(versionCode) + "\n")
	b.WriteString("        versionName = \"" + project.Version + "\"\n    }\n\n")
	b.WriteString("    signingConfigs {\n        create(\"release\") {\n")
	b.WriteString("            if (keystorePropertiesFile.exists()) {\n")
	b.WriteString("                storeFile = file(keystoreProperties.getProperty(\"storeFile\"))\n")
	b.WriteString("                storePassword = keystoreProperties.getProperty(\"storePassword\")\n")
	b.WriteString("                keyAlias = keystoreProperties.getProperty(\"keyAlias\")\n")
	b.WriteString("                keyPassword = keystoreProperties.getProperty(\"keyPassword\")\n            }\n        }\n    }\n\n")
	b.WriteString("    buildTypes {\n        release {\n            isMinifyEnabled = true\n            isShrinkResources = true\n")
	b.WriteString("            proguardFiles(getDefaultProguardFile(\"proguard-android-optimize.txt\"), \"proguard-rules.pro\")\n")
	b.WriteString("            if (keystorePropertiesFile.exists()) {\n                signingConfig = signingConfigs.getByName(\"release\")\n            }\n        }\n    }\n")
	b.WriteString("    compileOptions {\n        sourceCompatibility = JavaVersion.VERSION_17\n        targetCompatibility = JavaVersion.VERSION_17\n    }\n")
	if usesKotlin {
		b.WriteString("    kotlinOptions {\n        jvmTarget = \"17\"\n    }\n")
	}
	if compose {
		b.WriteString("    buildFeatures {\n        compose = true\n    }\n")
	}
	b.WriteString("}\n\ndependencies {\n")
	sorted := append([]string(nil), dependencies...)
	sort.Strings(sorted)
	for _, dependency := range sorted {
		b.WriteString("    implementation(\"" + dependency + "\")\n")
	}
	if hasTests {
		b.WriteString("    testImplementation(\"org.junit.jupiter:junit-jupiter:5.11.4\")\n")
		b.WriteString("    testRuntimeOnly(\"org.junit.platform:junit-platform-launcher\")\n")
	}
	b.WriteString("}\n")
	if hasTests {
		b.WriteString("\ntasks.withType<Test> {\n    useJUnitPlatform()\n}\n")
	}
	return b.String()
}

func gradleManifest(data []byte) (string, error) {
	root, err := parseManifest(data)
	if err != nil {
		return "", fmt.Errorf("AndroidManifest.xml is not well-formed: %w", err)
	}
	removeManifestAttr(root, "package")
	removeManifestAttr(root, "android:versionCode")
	removeManifestAttr(root, "android:versionName")
	kept := root.Children[:0]
	for _, child := range root.Children {
		if child.Name != "uses-sdk" {
			kept = append(kept, child)
		}
	}
	root.Children = kept
	var b bytes.Buffer
	b.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	root.writeXML(&b, "")
	return b.String(), nil
}

func removeManifestAttr(node *manifestNode, name string) {
	kept := node.Attrs[:0]
	for _, attr := range node.Attrs {
		if attr.Name != name {
			kept = append(kept, attr)
		}
	}
	node.Attrs = kept
}

func copyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to copy symlink %s", path)
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path) // #nosec G304,G122 -- copying the project's own tree; symlinks are refused earlier in this walk
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// copySourcesByLanguage copies one Gradle source root into a tamk
// source base (src/main or src/test), routing .java files to java/
// and .kt files to kotlin/, preserving the package path. Generated
// tamk classes are skipped (the build regenerates them).
func copySourcesByLanguage(src, dstBase string) error {
	info, err := os.Stat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to copy symlink %s", path)
		}
		if info.IsDir() {
			return nil
		}
		switch filepath.Base(path) {
		case "TamkLog.kt", "TamkLog.java", "TamkBuildProfile.kt",
			"TamkBuildProfile.java", "TamkWebRuntime.kt":
			return nil
		}
		root := sourceRootJava
		if strings.HasSuffix(path, ".kt") {
			root = sourceRootKotlin
		}
		target := filepath.Join(dstBase, root, rel)
		data, err := os.ReadFile(path) // #nosec G304,G122 -- copying the imported project's own sources; symlinks refused above
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// ImportReport lists what an import would do or refuse.
type ImportReport struct {
	Project     *entity.Project
	Unsupported []string
}

// AnalyzeGradleImport reads a Gradle project without executing any
// of it: build files are code, and only literal values in the
// supported subset are read. Anything else is named as unsupported.
func AnalyzeGradleImport(dir string) (ImportReport, error) {
	report := ImportReport{Project: &entity.Project{VersionCode: 1, MinSDK: 24, TargetSDK: 36}}
	settings := readFileString(filepath.Join(dir, "settings.gradle.kts"))
	if settings == "" {
		if fileExists(filepath.Join(dir, "settings.gradle")) {
			report.Unsupported = append(report.Unsupported, "Groovy build files (settings.gradle); only Kotlin DSL is imported")
		} else {
			return report, fmt.Errorf("no settings.gradle.kts in %s: not a Gradle project tamk can import", dir)
		}
	}
	includes := regexp.MustCompile(`include\(([^)]*)\)`).FindAllStringSubmatch(settings, -1)
	modules := []string{}
	for _, include := range includes {
		for _, part := range strings.Split(include[1], ",") {
			modules = append(modules, strings.Trim(strings.TrimSpace(part), `"`))
		}
	}
	if len(modules) != 1 || modules[0] != ":app" {
		report.Unsupported = append(report.Unsupported, fmt.Sprintf("modules %v; only a single :app module is imported", modules))
	}
	appBuild := readFileString(filepath.Join(dir, "app", "build.gradle.kts"))
	if appBuild == "" {
		return report, fmt.Errorf("no app/build.gradle.kts in %s", dir)
	}
	catalog := parseVersionCatalog(readFileString(filepath.Join(dir, "gradle", "libs.versions.toml")))
	project := report.Project
	project.PackageName = literalString(appBuild, "namespace")
	if applicationID := literalString(appBuild, "applicationId"); applicationID != "" {
		project.PackageName = applicationID
	}
	project.MinSDK = literalInt(appBuild, "minSdk", project.MinSDK)
	project.TargetSDK = literalInt(appBuild, "targetSdk", project.TargetSDK)
	project.VersionCode = literalInt(appBuild, "versionCode", 1)
	project.Version = literalString(appBuild, "versionName")
	if project.Version == "" {
		project.Version = "1.0.0"
	}
	if strings.Contains(appBuild, "org.jetbrains.kotlin.plugin.compose") || strings.Contains(appBuild, "compose = true") {
		project.Type = entity.ProjectTypeUIAPK
		project.UIFramework = entity.UIFrameworkCompose
	} else if dirHasFiles(filepath.Join(dir, "app", "src", "main", "assets")) &&
		strings.Contains(readFileString(filepath.Join(dir, "app", "src", "main", "AndroidManifest.xml")), "WebView") {
		project.Type = entity.ProjectTypeWebApp
		project.WebMode = entity.WebContentInternal
	} else {
		project.Type = entity.ProjectTypeUIAPK
		project.UIFramework = entity.UIFrameworkXML
	}
	// Language from the actual sources under java/ and kotlin/.
	var kotlinCount, javaCount int
	for _, root := range []string{sourceRootJava, sourceRootKotlin} {
		base := filepath.Join(dir, "app", "src", "main", root)
		kotlinCount += len(collectSourcesByExt(base, ".kt"))
		javaCount += len(collectSourcesByExt(base, ".java"))
	}
	switch {
	case kotlinCount > 0 && javaCount > 0:
		project.Language = entity.LanguageMixed
	case javaCount > 0:
		project.Language = entity.LanguageJava
	default:
		project.Language = entity.LanguageKotlin
	}
	if project.Type == entity.ProjectTypeWebApp || project.UIFramework == entity.UIFrameworkCompose {
		if project.Language == entity.LanguageJava {
			project.Language = entity.LanguageMixed
		}
	}
	for _, match := range regexp.MustCompile(`implementation\("([^"]+)"\)`).FindAllStringSubmatch(appBuild, -1) {
		project.Dependencies = append(project.Dependencies, match[1])
	}
	for _, match := range regexp.MustCompile(`implementation\(libs\.([A-Za-z0-9_.]+)\)`).FindAllStringSubmatch(appBuild, -1) {
		key := strings.ReplaceAll(match[1], ".", "-")
		if coordinate, ok := catalog[key]; ok {
			project.Dependencies = append(project.Dependencies, coordinate)
		} else {
			report.Unsupported = append(report.Unsupported, "catalog dependency libs."+match[1]+" could not be resolved from gradle/libs.versions.toml")
		}
	}
	for marker, label := range map[string]string{
		"productFlavors":      "product flavors",
		"flavorDimensions":    "flavor dimensions",
		"kapt":                "kapt annotation processing",
		"ksp":                 "KSP annotation processing",
		"project(":            "project dependencies",
		"files(":              "local file dependencies",
		"buildConfigField":    "generated BuildConfig fields",
		"externalNativeBuild": "native CMake/NDK build",
		"signingConfigs":      "custom signing configuration (a new tamk keystore is created instead)",
	} {
		if strings.Contains(appBuild, marker) && marker != "signingConfigs" {
			report.Unsupported = append(report.Unsupported, label)
		}
	}
	if project.PackageName == "" {
		report.Unsupported = append(report.Unsupported, "no literal namespace/applicationId in app/build.gradle.kts")
	}
	sort.Strings(report.Unsupported)
	return report, nil
}

func readFileString(path string) string {
	data, err := os.ReadFile(path) // #nosec G304 -- reading the Gradle project the user named
	if err != nil {
		return ""
	}
	return string(data)
}

func literalString(source, key string) string {
	match := regexp.MustCompile(key + `\s*=\s*"([^"]+)"`).FindStringSubmatch(source)
	if match == nil {
		return ""
	}
	return match[1]
}

func literalInt(source, key string, fallback int) int {
	match := regexp.MustCompile(key + `\s*=\s*(\d+)`).FindStringSubmatch(source)
	if match == nil {
		return fallback
	}
	value, err := strconv.Atoi(match[1])
	if err != nil {
		return fallback
	}
	return value
}

func parseVersionCatalog(source string) map[string]string {
	catalog := map[string]string{}
	versions := map[string]string{}
	section := ""
	for _, line := range strings.Split(source, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		if section == "versions" {
			versions[key] = strings.Trim(value, `"`)
			continue
		}
		if section != "libraries" {
			continue
		}
		if strings.HasPrefix(value, `"`) {
			catalog[key] = strings.Trim(value, `"`)
			continue
		}
		module := regexp.MustCompile(`module\s*=\s*"([^"]+)"`).FindStringSubmatch(value)
		version := regexp.MustCompile(`version\s*=\s*"([^"]+)"`).FindStringSubmatch(value)
		versionRef := regexp.MustCompile(`version\.ref\s*=\s*"([^"]+)"`).FindStringSubmatch(value)
		if module != nil {
			v := ""
			if version != nil {
				v = version[1]
			} else if versionRef != nil {
				v = versions[versionRef[1]]
			}
			if v != "" {
				catalog[key] = module[1] + ":" + v
			}
		}
	}
	return catalog
}

// ImportGradle creates a tamk project from the supported subset of a
// Gradle project. The caller creates the keystore through the normal
// creation flow afterwards; import itself writes sources and config.
func ImportGradle(dir, outDir, name string) (string, error) {
	report, err := AnalyzeGradleImport(dir)
	if err != nil {
		return "", err
	}
	if len(report.Unsupported) > 0 {
		return "", fmt.Errorf("this Gradle project uses constructs tamk does not import:\n  - %s", strings.Join(report.Unsupported, "\n  - "))
	}
	project := report.Project
	if name == "" {
		name = filepath.Base(outDir)
	}
	project.Name = name
	project.Company = "TAMK"
	if parts := strings.Split(project.PackageName, "."); len(parts) >= 2 {
		project.Company = parts[1]
	}
	project.Profiles = entity.DefaultBuildProfiles()
	if entries, err := os.ReadDir(outDir); err == nil && len(entries) > 0 {
		return "", fmt.Errorf("%s already exists and is not empty", outDir)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	manifestData, err := os.ReadFile(filepath.Join(dir, "app", "src", "main", "AndroidManifest.xml"))
	if err != nil {
		return "", err
	}
	root, err := parseManifest(manifestData)
	if err != nil {
		return "", err
	}
	root.setAttr("package", project.PackageName)
	root.setAttr("android:versionCode", strconv.Itoa(project.VersionCode))
	root.setAttr("android:versionName", project.Version)
	if root.child("uses-sdk") == nil {
		sdk := &manifestNode{Name: "uses-sdk"}
		sdk.setAttr("android:minSdkVersion", strconv.Itoa(project.MinSDK))
		sdk.setAttr("android:targetSdkVersion", strconv.Itoa(project.TargetSDK))
		root.Children = append([]*manifestNode{sdk}, root.Children...)
	}
	var manifest bytes.Buffer
	manifest.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	root.writeXML(&manifest, "")
	if err := os.WriteFile(filepath.Join(outDir, "AndroidManifest.xml"), manifest.Bytes(), 0o644); err != nil {
		return "", err
	}
	if err := copyTree(filepath.Join(dir, "app", "src", "main", "res"), filepath.Join(outDir, "res")); err != nil {
		return "", err
	}
	if err := copyTree(filepath.Join(dir, "app", "src", "main", "assets"), filepath.Join(outDir, "src", "main", "assets")); err != nil {
		return "", err
	}
	// Sources may live under java/ or kotlin/ in Gradle; they land
	// in the tamk root matching their language. Generated tamk
	// sources from an export are skipped: the build regenerates
	// them, and a copied copy would duplicate the class.
	for _, sourceRoot := range []string{sourceRootJava, sourceRootKotlin} {
		if err := copySourcesByLanguage(
			filepath.Join(dir, "app", "src", "main", sourceRoot),
			filepath.Join(outDir, "src", "main")); err != nil {
			return "", err
		}
		if err := copySourcesByLanguage(
			filepath.Join(dir, "app", "src", "test", sourceRoot),
			filepath.Join(outDir, "src", "test")); err != nil {
			return "", err
		}
	}
	// The imported project gets a fresh signing key under secret/;
	// make sure it can never be committed by accident.
	gitignorePath := filepath.Join(outDir, ".gitignore")
	if _, err := os.Stat(gitignorePath); os.IsNotExist(err) {
		content := "# Build outputs\n*.apk\n*.aab\nbuild/\n.tamk-build/\n.build-scratch/\n.build_cache\n\n# Signing keys and OTA keys: never commit\nsecret/\n*.keystore\n"
		if err := os.WriteFile(gitignorePath, []byte(content), 0o644); err != nil {
			return "", err
		}
	}
	repo := filesystem.NewProjectRepository()
	if err := repo.Save(context.Background(), project, outDir); err != nil {
		return "", err
	}
	return outDir, nil
}

const gradlewScript = `#!/bin/sh
# Gradle wrapper launcher (generated by tamk export).
APP_HOME=$(cd "$(dirname "$0")" && pwd)
exec java -jar "$APP_HOME/gradle/wrapper/gradle-wrapper.jar" "$@"
`

const gradlewBatScript = `@rem Gradle wrapper launcher (generated by tamk export).
@java -jar "%~dp0gradle\wrapper\gradle-wrapper.jar" %*
`
