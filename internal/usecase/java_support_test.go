package usecase

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// The tasker template creates a pure-Java XML project: Java
// sources under src/main/java, a Java JUnit test, no Kotlin
// source anywhere, and the language recorded in tamk.config.
func TestCreateTemplateTasker(t *testing.T) {
	uc, _ := newTemplateCreateUC(t)
	out, err := uc.Execute(context.Background(), CreateProjectInput{
		Template: "TAKER", Version: "1.0.0", Company: "Developer",
	})
	if err != nil {
		t.Fatalf("Execute(tasker): %v", err)
	}
	if out.Project.Name != "Tasker" || out.Project.Language != entity.LanguageJava ||
		out.Project.Template != "tasker" || out.Project.UIFramework != entity.UIFrameworkXML {
		t.Errorf("project = %+v, want Tasker/java/tasker/xml", out.Project)
	}
	for _, rel := range []string{
		"src/main/java/com/developer/tasker/MainActivity.java",
		"src/main/java/com/developer/tasker/Task.java",
		"src/main/java/com/developer/tasker/TaskStore.java",
		"src/main/java/com/developer/tasker/TaskAdapter.java",
		"src/test/java/com/developer/tasker/TaskStoreTest.java",
		"res/layout/activity_main.xml",
		"res/layout/item_task.xml",
	} {
		if _, err := os.Stat(filepath.Join(out.ProjectPath, filepath.FromSlash(rel))); err != nil {
			t.Errorf("tasker file %s missing: %v", rel, err)
		}
	}
	activity := readProjectFile(t, out.ProjectPath,
		"src/main/java/com/developer/tasker/MainActivity.java")
	for _, want := range []string{
		"package com.developer.tasker;", "extends Activity",
		"TamkLog.init(this)", "setContentView(R.layout.activity_main)",
		"TaskStore", "MODE_NIGHT_YES",
	} {
		if !strings.Contains(activity, want) {
			t.Errorf("MainActivity.java missing %q", want)
		}
	}
	if cfg := readProjectFile(t, out.ProjectPath, "tamk.config"); !strings.Contains(cfg, `"language": "java"`) {
		t.Errorf("tamk.config does not record the language:\n%s", cfg)
	}
	// No Kotlin source sneaks into a pure-Java template, and the
	// manifest asks for no permission the app does not use.
	err = filepath.Walk(out.ProjectPath, func(path string, info os.FileInfo, err error) error {
		if err == nil && strings.HasSuffix(path, ".kt") {
			t.Errorf("tasker carries a Kotlin source: %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	manifest := readProjectFile(t, out.ProjectPath, "AndroidManifest.xml")
	if strings.Contains(manifest, "android.permission.INTERNET") {
		t.Errorf("tasker manifest requests INTERNET it never uses:\n%s", manifest)
	}
	// The theme selector height must stay bounded: its sliding
	// indicator is match_parent, so a wrap_content selector frame
	// stretches to the full screen height on a real device and
	// hides the task list (seen on device, 2026-12-31).
	layout := readProjectFile(t, out.ProjectPath, "res/layout/activity_main.xml")
	selector := layout[strings.Index(layout, "@+id/theme_selector"):]
	if end := strings.Index(selector, ">"); end >= 0 {
		selector = selector[:end]
	}
	if strings.Contains(selector, `android:layout_height="wrap_content"`) ||
		strings.Contains(selector, `android:layout_height="match_parent"`) {
		t.Errorf("theme selector height is unbounded, indicator will stretch it:\n%s", selector)
	}
}

// Starters by type and language: plain Java UI, mixed UI (Kotlin
// activity + Java helper), Java console and mixed console.
func TestCreateStartersByLanguage(t *testing.T) {
	cases := []struct {
		name     string
		input    CreateProjectInput
		language entity.Language
		files    []string
	}{
		{"PlainJava", CreateProjectInput{Name: "PlainJava", Type: entity.ProjectTypeUIAPK, Language: entity.LanguageJava},
			entity.LanguageJava,
			[]string{"src/main/java/com/developer/plainjava/MainActivity.java"}},
		{"MixedApp", CreateProjectInput{Name: "MixedApp", Type: entity.ProjectTypeUIAPK, Language: entity.LanguageMixed},
			entity.LanguageMixed,
			[]string{
				"src/main/kotlin/com/developer/mixedapp/MainActivity.kt",
				"src/main/java/com/developer/mixedapp/AppInfo.java",
			}},
		{"ConsoleJava", CreateProjectInput{Name: "ConsoleJava", Type: entity.ProjectTypeConsole, Language: entity.LanguageJava},
			entity.LanguageJava, []string{"src/Main.java"}},
		{"ConsoleMixed", CreateProjectInput{Name: "ConsoleMixed", Type: entity.ProjectTypeConsole, Language: entity.LanguageMixed},
			entity.LanguageMixed, []string{"src/Main.kt", "src/Helper.java"}},
		{"ComposeJava", CreateProjectInput{Name: "ComposeJava", Type: entity.ProjectTypeUIAPK, UIFramework: entity.UIFrameworkCompose, Language: entity.LanguageJava},
			entity.LanguageMixed,
			[]string{"src/main/kotlin/com/developer/composejava/MainActivity.kt"}},
	}
	for _, tc := range cases {
		uc, _ := newTemplateCreateUC(t)
		tc.input.Version = "1.0.0"
		tc.input.Company = "Developer"
		out, err := uc.Execute(context.Background(), tc.input)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if out.Project.Language != tc.language {
			t.Errorf("%s language = %q, want %q", tc.name, out.Project.Language, tc.language)
		}
		for _, rel := range tc.files {
			if _, err := os.Stat(filepath.Join(out.ProjectPath, filepath.FromSlash(rel))); err != nil {
				t.Errorf("%s file %s missing: %v", tc.name, rel, err)
			}
		}
	}
}

// A template/language conflict and an unknown language are errors
// before anything is created.
func TestCreateLanguageErrors(t *testing.T) {
	uc, cfg := newTemplateCreateUC(t)
	if _, err := uc.Execute(context.Background(), CreateProjectInput{
		Template: "tasker", Language: entity.LanguageKotlin, Version: "1.0.0", Company: "Developer",
	}); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Errorf("template/language conflict error = %v", err)
	}
	if _, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "Nope", Type: entity.ProjectTypeUIAPK, Language: entity.Language("rust"), Version: "1.0.0", Company: "Developer",
	}); err == nil || !strings.Contains(err.Error(), "kotlin, java or mixed") {
		t.Errorf("invalid language error = %v", err)
	}
	if entries, _ := os.ReadDir(cfg.ProjectDir); len(entries) > 0 {
		t.Errorf("failed creations left projects behind: %v", entries)
	}
}

// Source discovery is by real files in both roots, and the Kotlin
// compiler is needed exactly when Kotlin (or a Kotlin runtime:
// Compose, WebApp, Guardian) participates.
func TestJavaSourceDiscoveryAndNeedsKotlin(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("src/main/java/com/acme/app/MainActivity.java", "package com.acme.app;\n")
	write("src/main/kotlin/com/acme/app/Helper.java", "package com.acme.app;\n")
	sources := discoverProjectSources(dir, filepath.Join(dir, "src", "main", "kotlin"))
	if len(sources.kotlin) != 0 || len(sources.java) != 2 {
		t.Errorf("discovery kotlin=%v java=%v, want 0/2", sources.kotlin, sources.java)
	}
	project := &entity.Project{Type: entity.ProjectTypeUIAPK, UIFramework: entity.UIFrameworkXML, Language: entity.LanguageJava}
	if projectNeedsKotlin(project, dir, false) {
		t.Error("pure Java XML project reported as needing Kotlin")
	}
	if !projectNeedsKotlin(project, dir, true) {
		t.Error("Guardian build must need Kotlin (the Guardian module is Kotlin)")
	}
	write("src/main/java/com/acme/app/Extra.kt", "package com.acme.app\n")
	sources = discoverProjectSources(dir, filepath.Join(dir, "src", "main", "kotlin"))
	if len(sources.kotlin) != 1 || len(sources.java) != 2 {
		t.Errorf("mixed discovery kotlin=%v java=%v, want 1/2", sources.kotlin, sources.java)
	}
	if !projectNeedsKotlin(project, dir, false) {
		t.Error("a .kt source added to a Java project must pull in Kotlin")
	}
	compose := &entity.Project{Type: entity.ProjectTypeUIAPK, UIFramework: entity.UIFrameworkCompose, Language: entity.LanguageMixed}
	if !projectNeedsKotlin(compose, dir, false) {
		t.Error("Compose must need Kotlin")
	}
}

// Generated Java support sources carry the same contract as the
// Kotlin ones: log tag/API, build profile fields, guard names.
func TestGeneratedJavaSupportSources(t *testing.T) {
	scratch := t.TempDir()
	logPath, err := writeAppLogJavaSource(scratch, "com.acme.app")
	if err != nil {
		t.Fatal(err)
	}
	log := readExtFile(t, filepath.Join(logPath, "com", "acme", "app", "TamkLog.java"))
	for _, want := range []string{
		"package com.acme.app;", "public final class TamkLog",
		"public static void init(Context context)",
		"public static void i(String category, String message)",
		"public static void console(int level, String message, String source, int line)",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("TamkLog.java missing %q", want)
		}
	}
	project := &entity.Project{PackageName: "com.acme.app", Version: "1.2.3"}
	profilePath, err := writeBuildProfileJavaSource(scratch, project,
		entity.ResolvedBuildProfile{Name: "debug", Debug: true})
	if err != nil {
		t.Fatal(err)
	}
	profile := readExtFile(t, filepath.Join(profilePath, "com", "acme", "app", "TamkBuildProfile.java"))
	for _, want := range []string{
		"public final class TamkBuildProfile",
		"public static final boolean DEBUG = true;",
		`public static final String VERSION_NAME = "1.2.3";`,
	} {
		if !strings.Contains(profile, want) {
			t.Errorf("TamkBuildProfile.java missing %q", want)
		}
	}
}

// The library catalog says which languages each entry serves:
// plain Java libraries from Java and Kotlin, Kotlin/Compose
// libraries only from Kotlin (or mixed) projects.
func TestLibraryLanguages(t *testing.T) {
	cases := map[string][]string{
		"gson":                  {"java", "kotlin"},
		"okhttp3":               {"java", "kotlin"},
		"kotlin-stdlib":         {"kotlin"},
		"compose-material3":     {"kotlin"},
		"lifecycle-runtime-ktx": {"kotlin"},
	}
	registry, err := defaultLibraryRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range cases {
		lib, ok := registry.Libraries[key]
		if !ok {
			t.Errorf("catalog lost %s", key)
			continue
		}
		got := libraryLanguages(key, lib)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s languages = %v, want %v", key, got, want)
		}
	}
}

// A package segment that merely contains ".java" (tasker) is not
// DEX source metadata; a real source file name is.
func TestScanSourceMetadataPattern(t *testing.T) {
	if dexSourceNamePattern.MatchString("com.developer.tasker") {
		t.Error("tasker package matched as source metadata")
	}
	if !dexSourceNamePattern.MatchString("MainActivity.java") {
		t.Error("MainActivity.java not matched as source metadata")
	}
	if !dexSourceNamePattern.MatchString("MainActivity.kt\x00") {
		t.Error("MainActivity.kt not matched as source metadata")
	}
}

// A pure-Java project exports to Gradle without the Kotlin
// plugin and imports back as Java, tests included; generated
// support sources are not imported as user code.
func TestGradleExportImportJava(t *testing.T) {
	configJSON := strings.Replace(extUIConfig, `"ui_framework": "xml"`,
		`"ui_framework": "xml", "language": "java"`, 1)
	dir := writeExtProject(t, configJSON)
	writeExtFile(t, dir, "AndroidManifest.xml", extManifestXML)
	writeExtFile(t, dir, "res/values/strings.xml",
		"<resources><string name=\"app_name\">MyApp</string></resources>\n")
	writeExtFile(t, dir, "src/main/java/com/acme/myapp/MainActivity.java",
		"package com.acme.myapp;\npublic class MainActivity {}\n")
	writeExtFile(t, dir, "src/test/java/com/acme/myapp/MainActivityTest.java",
		"package com.acme.myapp;\nclass MainActivityTest {}\n")
	out := filepath.Join(t.TempDir(), "exported")
	if _, err := ExportGradle(dir, out, false); err != nil {
		t.Fatal(err)
	}
	rootBuild := readExtFile(t, filepath.Join(out, "build.gradle.kts"))
	if strings.Contains(rootBuild, "org.jetbrains.kotlin") {
		t.Errorf("Java export carries the Kotlin plugin:\n%s", rootBuild)
	}
	appBuild := readExtFile(t, filepath.Join(out, "app", "build.gradle.kts"))
	if strings.Contains(appBuild, "kotlin") {
		t.Errorf("Java export app build mentions Kotlin:\n%s", appBuild)
	}
	for _, rel := range []string{
		"app/src/main/java/com/acme/myapp/MainActivity.java",
		"app/src/main/java/com/acme/myapp/TamkLog.java",
		"app/src/test/java/com/acme/myapp/MainActivityTest.java",
	} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(rel))); err != nil {
			t.Errorf("exported %s missing: %v", rel, err)
		}
	}
	imported := filepath.Join(t.TempDir(), "ImportedJava")
	if _, err := ImportGradle(out, imported, "ImportedJava"); err != nil {
		t.Fatal(err)
	}
	if cfg := readExtFile(t, filepath.Join(imported, "tamk.config")); !strings.Contains(cfg, `"language": "java"`) {
		t.Errorf("imported config does not record java:\n%s", cfg)
	}
	if _, err := os.Stat(filepath.Join(imported, "src", "main", "java",
		"com", "acme", "myapp", "MainActivity.java")); err != nil {
		t.Errorf("imported MainActivity.java missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(imported, "src", "main", "java",
		"com", "acme", "myapp", "TamkLog.java")); !os.IsNotExist(err) {
		t.Errorf("generated TamkLog.java was imported as user code: %v", err)
	}
}

// Java lint rules fire on the Java-specific smells and stay quiet
// on clean Java.
func TestLintJavaSources(t *testing.T) {
	configJSON := strings.Replace(extUIConfig, `"ui_framework": "xml"`,
		`"ui_framework": "xml", "language": "java"`, 1)
	dir := writeExtProject(t, configJSON)
	writeExtFile(t, dir, "AndroidManifest.xml", extManifestXML)
	writeExtFile(t, dir, "src/main/java/com/acme/myapp/MainActivity.java",
		"package com.acme.myapp;\n"+
			"public class MainActivity {\n"+
			"    void go() { System.out.println(\"x\"); }\n"+
			"}\n")
	report, err := LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, finding := range report.Findings {
		if strings.Contains(finding.Message, "System.out") {
			found = true
		}
	}
	if !found {
		t.Errorf("lint missed System.out in Java source: %+v", report.Findings)
	}
}
