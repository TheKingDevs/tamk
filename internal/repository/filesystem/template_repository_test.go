package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
)

func TestApplyPlaceholdersFor_EscapesByDestination(t *testing.T) {
	r := NewTemplateRepository(config.New())
	ph := map[string]string{"AUTHOR": `O'Brien "x" ${evil} <b>&`, "PACKAGE": "com.example.app"}

	kt := r.ApplyPlaceholdersFor("MainActivity.kt", `val a = "{{AUTHOR}}"; package {{PACKAGE}}`, ph)
	if !strings.Contains(kt, `\${evil}`) || !strings.Contains(kt, `\"x\"`) {
		t.Errorf("kotlin not escaped: %s", kt)
	}
	if !strings.Contains(kt, "package com.example.app") {
		t.Errorf("package must stay literal: %s", kt)
	}
	js := r.ApplyPlaceholdersFor("app.js", `author: '{{AUTHOR}}'`, ph)
	if strings.Contains(js, "O'Brien") {
		t.Errorf("js apostrophe not escaped: %s", js)
	}
	xml := r.ApplyPlaceholdersFor("strings.xml", `<string>{{AUTHOR}}</string>`, ph)
	if strings.Contains(xml, "<b>") || !strings.Contains(xml, "&lt;b&gt;") {
		t.Errorf("xml not escaped: %s", xml)
	}
}

func TestApplyPlaceholders_SinglePass(t *testing.T) {
	r := NewTemplateRepository(config.New())
	out := r.ApplyPlaceholders("{{NAME}}", map[string]string{"NAME": "{{AUTHOR}}", "AUTHOR": "injected"})
	if out != "{{AUTHOR}}" {
		t.Errorf("second-order expansion happened: %q", out)
	}
}

func TestLoad_RejectsTraversalConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"type":"webapp","name":"../../tmp/evil","version":"1.0.0","author":"x","package":"com.example.app"}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewProjectRepository().Load(context.Background(), dir); err == nil {
		t.Error("Load accepted traversal project name")
	}
	cfg = `{"type":"webapp","name":"GoodName","version":"1.0.0","author":"x","package":"com.example\ninjected"}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewProjectRepository().Load(context.Background(), dir); err == nil {
		t.Error("Load accepted injected package name")
	}
}
