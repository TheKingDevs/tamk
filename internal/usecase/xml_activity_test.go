package usecase

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/bundled"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// Regression: the XML template read window.insetsController before
// setContentView. Window.getInsetsController() dereferences the
// decor view, which does not exist until setContentView (or
// decorView itself) installs it, so the app crash-looped on launch
// on API 30+ (Android 15/16 devices) while API 28, which never took
// that branch, opened fine. The template must keep setContentView
// ahead of the insetsController read.
func TestXMLTemplateInsetsControllerAfterSetContentView(t *testing.T) {
	data, err := bundled.Template("ui_apk", "kotlin/MainActivity.kt.tmpl")
	if err != nil {
		t.Fatalf("load XML MainActivity template: %v", err)
	}
	src := string(data)
	insets := strings.Index(src, "window.insetsController")
	content := strings.Index(src, "setContentView(")
	if insets < 0 {
		t.Fatal("template no longer sets bar appearance via insetsController")
	}
	if content < 0 || content > insets {
		t.Errorf("setContentView at %d, insetsController at %d: insetsController must come after setContentView or the app crashes on API 30+", content, insets)
	}
}

// The generated WebApp runtime reads insetsController from
// wrapWithInsets, before setContentView, so it must install the
// decor view first.
func TestWebRuntimeDecorViewBeforeInsetsController(t *testing.T) {
	src := webRuntimeSource("com.acme.myapp", "https://example.com", "", true, false, nil)
	insets := strings.Index(src, "window.insetsController")
	decor := strings.Index(src, "window.decorView")
	if insets < 0 || decor < 0 || decor > insets {
		t.Errorf("decorView at %d, insetsController at %d: decorView must be touched first", decor, insets)
	}
}

const buggyMainActivity = `package com.thekingdevs.teste01

class MainActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (Build.VERSION.SDK_INT >= 30) {
            window.setDecorFitsSystemWindows(false)
        }
        if (Build.VERSION.SDK_INT >= 30) {
            window.insetsController?.setSystemBarsAppearance(0, 24)
        }
        setContentView(R.layout.activity_main)
    }
}
`

func TestFixInsetsControllerOrder(t *testing.T) {
	fixed, changed := fixInsetsControllerOrder(buggyMainActivity)
	if !changed {
		t.Fatal("buggy template shape was not fixed")
	}
	decor := strings.Index(fixed, "window.decorView")
	insets := strings.Index(fixed, "window.insetsController")
	if decor < 0 || decor > insets {
		t.Errorf("fixed source: decorView at %d, insetsController at %d", decor, insets)
	}
	// Idempotent: the fixed source needs no second patch.
	if _, again := fixInsetsControllerOrder(fixed); again {
		t.Error("fix is not idempotent")
	}

	// The exact shipped template shape: decorView is touched only
	// in the SDK < 30 else-branch, before the insetsController read
	// in source order, and must not count as safe.
	elseBranch := "if (SDK >= 30) {\n    window.setDecorFitsSystemWindows(false)\n} else {\n    window.decorView.systemUiVisibility = 1792\n}\n" +
		"window.insetsController?.setSystemBarsAppearance(0, 24)\nsetContentView(root)\n"
	if _, changed := fixInsetsControllerOrder(elseBranch); !changed {
		t.Error("else-branch decorView was mistaken for a decor install")
	}

	safe := map[string]string{
		"after setContentView": "setContentView(root)\nwindow.insetsController?.setSystemBarsAppearance(0, 24)\n",
		"no insetsController":  "setContentView(root)\n",
	}
	for name, src := range safe {
		if out, changed := fixInsetsControllerOrder(src); changed || out != src {
			t.Errorf("%s: safe source was modified", name)
		}
	}
}

// Existing XML projects keep their buggy MainActivity.kt; the build
// stages a fixed copy and never edits the project.
func TestStageXMLKotlinSourcesFixesExistingProject(t *testing.T) {
	proj := t.TempDir()
	scratch := t.TempDir()
	srcDir := filepath.Join(proj, "src", "main", "kotlin", "com", "thekingdevs", "teste01")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(srcDir, "MainActivity.kt")
	if err := os.WriteFile(mainPath, []byte(buggyMainActivity), 0o644); err != nil {
		t.Fatal(err)
	}
	project := &entity.Project{
		Type: entity.ProjectTypeUIAPK, UIFramework: entity.UIFrameworkXML,
		PackageName: "com.thekingdevs.teste01",
	}
	staged, err := stageXMLKotlinSources(project, proj, scratch)
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if staged == "" {
		t.Fatal("buggy XML project was not staged")
	}
	data, err := os.ReadFile(filepath.Join(staged, "com", "thekingdevs", "teste01", "MainActivity.kt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "window.decorView") {
		t.Error("staged MainActivity has no decorView install before insetsController")
	}
	original, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(original) != buggyMainActivity {
		t.Error("project MainActivity.kt was edited; staging must not touch project files")
	}

	// Compose projects never stage through this path.
	compose := &entity.Project{Type: entity.ProjectTypeUIAPK, UIFramework: entity.UIFrameworkCompose}
	if staged, err := stageXMLKotlinSources(compose, proj, scratch); err != nil || staged != "" {
		t.Errorf("compose staging = %q, %v; want none", staged, err)
	}
}
