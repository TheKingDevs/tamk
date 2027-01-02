package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

func TestApplyPlaceholdersFor_EscapesByDestination(t *testing.T) {
	r := NewTemplateRepository(config.New())
	ph := map[string]string{"COMPANY": `O'Brien "x" ${evil} <b>&`, "PACKAGE": "com.example.app"}

	kt := r.ApplyPlaceholdersFor("MainActivity.kt", `val a = "{{COMPANY}}"; package {{PACKAGE}}`, ph)
	if !strings.Contains(kt, `\${evil}`) || !strings.Contains(kt, `\"x\"`) {
		t.Errorf("kotlin not escaped: %s", kt)
	}
	if !strings.Contains(kt, "package com.example.app") {
		t.Errorf("package must stay literal: %s", kt)
	}
	js := r.ApplyPlaceholdersFor("app.js", `company: '{{COMPANY}}'`, ph)
	if strings.Contains(js, "O'Brien") {
		t.Errorf("js apostrophe not escaped: %s", js)
	}
	xml := r.ApplyPlaceholdersFor("strings.xml", `<string>{{COMPANY}}</string>`, ph)
	if strings.Contains(xml, "<b>") || !strings.Contains(xml, "&lt;b&gt;") {
		t.Errorf("xml not escaped: %s", xml)
	}
}

func TestApplyPlaceholders_SinglePass(t *testing.T) {
	r := NewTemplateRepository(config.New())
	out := r.ApplyPlaceholdersFor("", "{{NAME}}", map[string]string{"NAME": "{{COMPANY}}", "COMPANY": "injected"})
	if out != "{{COMPANY}}" {
		t.Errorf("second-order expansion happened: %q", out)
	}
}

func TestLoad_RejectsTraversalConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"type":"webapp","name":"../../tmp/evil","version":"1.0.0","company":"x","package":"com.example.app"}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewProjectRepository().Load(context.Background(), dir); err == nil {
		t.Error("Load accepted traversal project name")
	}
	cfg = `{"type":"webapp","name":"GoodName","version":"1.0.0","company":"x","package":"com.example\ninjected"}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewProjectRepository().Load(context.Background(), dir); err == nil {
		t.Error("Load accepted injected package name")
	}
}

// Templates come from the binary, not from a deployed tree: an empty
// TAMK_HOME and an unrelated working directory must still resolve
// every template. This is the lone-binary install scenario.
func TestLoadTemplateForType_FromEmbedWithoutFilesystem(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	t.Chdir(t.TempDir())
	r := NewTemplateRepository(cfg)

	content, err := r.LoadTemplateForType(context.Background(), "ui_apk", "xml/AndroidManifestCompose.xml.tmpl")
	if err != nil {
		t.Fatalf("compose manifest from embed: %v", err)
	}
	if !strings.Contains(content, "<manifest") {
		t.Errorf("unexpected compose manifest content:\n%s", content)
	}
}

// A templates/ directory in the working directory is never read: a
// cloned repository must not inject code into generated projects.
func TestLoadTemplateForType_IgnoresWorkingDirectory(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	work := t.TempDir()
	hijack := filepath.Join(work, "templates", "ui_apk", "xml")
	if err := os.MkdirAll(hijack, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hijack, "AndroidManifest.xml.tmpl"), []byte("HIJACKED"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)

	content, err := NewTemplateRepository(cfg).LoadTemplateForType(context.Background(), "ui_apk", "xml/AndroidManifest.xml.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "HIJACKED") {
		t.Error("template was read from the working directory")
	}
}

// The documented override wins over the embedded template, and an
// override that cannot be read fails loudly instead of silently
// falling back to different content than the user installed.
func TestLoadTemplateForType_OverrideWins(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	override := filepath.Join(cfg.TAMKHome, "templates", "console", "Main.kt.tmpl")
	if err := os.MkdirAll(filepath.Dir(override), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(override, []byte("OVERRIDE {{NAME}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewTemplateRepository(cfg)
	content, err := r.LoadTemplateForType(context.Background(), "console", "Main.kt.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if content != "OVERRIDE {{NAME}}" {
		t.Errorf("content = %q, want override", content)
	}

	// A directory where the override file should be is unreadable as a
	// template and must not fall back silently.
	broken := filepath.Join(cfg.TAMKHome, "templates", "webapp", "index.html.tmpl")
	if err := os.MkdirAll(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.LoadTemplateForType(context.Background(), "webapp", "index.html.tmpl"); err == nil {
		t.Error("unreadable override fell back silently, want error")
	}
}

// Every mapping of every project type and variant must point at a
// template that exists in the binary. A mapping added without its
// template (or a template renamed without its mapping) fails here
// instead of on a user's machine.
func TestGetMappingsForLanguage_AllTemplatesEmbedded(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	r := NewTemplateRepository(cfg)
	for _, tc := range []struct {
		typ      string
		internal bool
	}{
		{"webapp", true},
		{"webapp", false},
		{"ui_apk", true},  // compose
		{"ui_apk", false}, // xml
		{"console", false},
	} {
		mappings, err := r.GetMappingsForLanguage(context.Background(), tc.typ, tc.internal, entity.LanguageKotlin)
		if err != nil {
			t.Fatalf("GetMappingsForLanguage(%q, %v, kotlin): %v", tc.typ, tc.internal, err)
		}
		if len(mappings) == 0 {
			t.Fatalf("GetMappingsForLanguage(%q, %v, kotlin) returned no mappings", tc.typ, tc.internal)
		}
		for _, m := range mappings {
			if _, err := r.LoadTemplateForType(context.Background(), tc.typ, m.Template); err != nil {
				t.Errorf("mapping %s/%s (internal=%v) has no embedded template: %v", tc.typ, m.Template, tc.internal, err)
			}
		}
	}
}

// Every named template's mappings must also resolve from the embed
// alone (the binary is self-contained), for both webLab modes.
func TestGetNamedTemplateMappings_AllTemplatesEmbedded(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	r := NewTemplateRepository(cfg)
	for _, tc := range []struct {
		template string
		typ      string
		internal bool
	}{
		{"simple", "ui_apk", false},
		{"counter", "ui_apk", true},
		{"webLab", "webapp", true},
		{"webLab", "webapp", false},
	} {
		mappings, err := r.GetNamedTemplateMappings(context.Background(), tc.template, tc.internal)
		if err != nil {
			t.Fatalf("GetNamedTemplateMappings(%q, %v): %v", tc.template, tc.internal, err)
		}
		if len(mappings) == 0 {
			t.Fatalf("GetNamedTemplateMappings(%q, %v) returned no mappings", tc.template, tc.internal)
		}
		for _, m := range mappings {
			if _, err := r.LoadTemplateForType(context.Background(), tc.typ, m.Template); err != nil {
				t.Errorf("template %s mapping %s has no embedded template: %v", tc.template, m.Template, err)
			}
		}
	}
	if _, err := r.GetNamedTemplateMappings(context.Background(), "bogus", false); err == nil {
		t.Error("unknown named template accepted")
	}
}
