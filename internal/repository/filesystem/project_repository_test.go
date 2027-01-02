package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// A config carries only its own engine's fields: saving a ui_apk or
// console project never writes web_url/web_mode, a webapp never
// writes ui_framework, and a legacy config that leaked those fields
// loads cleaned instead of breaking the build.
func TestProjectConfigFieldsPerType(t *testing.T) {
	repo := NewProjectRepository()
	cases := []struct {
		name    string
		project *entity.Project
		absent  []string
		present []string
	}{
		{"ui_apk", &entity.Project{
			Type: entity.ProjectTypeUIAPK, Name: "MyApp", Version: "1.0.0",
			Company: "Dev", PackageName: "com.dev.myapp",
			WebURL: "file:///android_asset/index.html", WebMode: entity.WebContentInternal,
			UIFramework: entity.UIFrameworkCompose, MinSDK: 24, TargetSDK: 36,
		}, []string{`"web_url"`, `"web_mode"`}, []string{`"ui_framework": "compose"`, `"min_sdk": 24`, `"target_sdk": 36`}},
		{"webapp", &entity.Project{
			Type: entity.ProjectTypeWebApp, Name: "MyWeb", Version: "1.0.0",
			Company: "Dev", PackageName: "com.dev.myweb",
			WebURL: "https://example.com", WebMode: entity.WebContentExternal,
			IconSource: entity.IconSourceSite, LegacyIconSourceURL: "https://example.com",
			UIFramework: entity.UIFrameworkXML, MinSDK: 24, TargetSDK: 36,
		}, []string{`"ui_framework"`, `"icon_source_url"`}, []string{`"web_url": "https://example.com"`, `"web_mode": "external"`, `"icon_source": "site"`}},
		{"console", &entity.Project{
			Type: entity.ProjectTypeConsole, Name: "MyCli", Version: "1.0.0",
			Company: "Dev", PackageName: "com.dev.mycli",
			WebURL: "file:///android_asset/index.html", WebMode: entity.WebContentInternal,
			UIFramework: entity.UIFrameworkXML, MinSDK: 24, TargetSDK: 36,
		}, []string{`"web_url"`, `"web_mode"`, `"ui_framework"`, `"min_sdk"`, `"target_sdk"`}, nil},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		if err := repo.Save(context.Background(), tc.project, dir); err != nil {
			t.Fatalf("%s save: %v", tc.name, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "tamk.config"))
		if err != nil {
			t.Fatal(err)
		}
		for _, absent := range tc.absent {
			if strings.Contains(string(data), absent) {
				t.Errorf("%s config contains %s:\n%s", tc.name, absent, data)
			}
		}
		for _, present := range tc.present {
			if !strings.Contains(string(data), present) {
				t.Errorf("%s config missing %s:\n%s", tc.name, present, data)
			}
		}
		loaded, err := repo.Load(context.Background(), dir)
		if err != nil {
			t.Fatalf("%s load: %v", tc.name, err)
		}
		if tc.name != "webapp" && (loaded.WebURL != "" || loaded.WebMode != "") {
			t.Errorf("%s loaded web fields %q/%q, want empty", tc.name, loaded.WebURL, loaded.WebMode)
		}
	}

	// An internal WebApp never carries the icon origin: only an
	// external one's icon can follow a site.
	dirInternal := t.TempDir()
	internal := &entity.Project{
		Type: entity.ProjectTypeWebApp, Name: "MyWeb", Version: "1.0.0",
		Company: "Dev", PackageName: "com.dev.myweb",
		WebMode:    entity.WebContentInternal,
		IconSource: entity.IconSourceSite, LegacyIconSourceURL: "https://example.com",
		MinSDK: 24, TargetSDK: 36,
	}
	if err := repo.Save(context.Background(), internal, dirInternal); err != nil {
		t.Fatal(err)
	}
	dataInternal, err := os.ReadFile(filepath.Join(dirInternal, "tamk.config"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dataInternal), `"icon_source"`) {
		t.Errorf("internal webapp config carries icon origin:\n%s", dataInternal)
	}

	// Legacy config with the leaked field loads cleaned.
	dir := t.TempDir()
	legacy := `{"type":"ui_apk","name":"MyApp","version":"1.0.0","company":"thekingdevs","package":"com.thekingdevs.myapp","web_url":"file:///android_asset/index.html","ui_framework":"compose","min_sdk":24,"target_sdk":36}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := repo.Load(context.Background(), dir)
	if err != nil {
		t.Fatalf("legacy load: %v", err)
	}
	if loaded.WebURL != "" || loaded.WebMode != "" || loaded.UIFramework != entity.UIFrameworkCompose {
		t.Errorf("legacy config not cleaned: %+v", loaded)
	}
}

// Configs written before the rename carry "author" instead of
// "company": they load with the company intact, and the next save
// migrates the file to "company" without the legacy field.
func TestLegacyAuthorConfigLoadsAndMigrates(t *testing.T) {
	repo := NewProjectRepository()
	dir := t.TempDir()
	legacy := `{"type":"webapp","name":"MyWeb","version":"1.0.0","author":"acme","package":"com.acme.myweb","web_url":"https://example.com","web_mode":"external","min_sdk":24,"target_sdk":36}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := repo.Load(context.Background(), dir)
	if err != nil {
		t.Fatalf("legacy author load: %v", err)
	}
	if loaded.Company != "acme" || loaded.PackageName != "com.acme.myweb" {
		t.Fatalf("legacy author loaded as %+v", loaded)
	}
	if err := repo.Save(context.Background(), loaded, dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "tamk.config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"company": "acme"`) {
		t.Errorf("migrated config missing company:\n%s", data)
	}
	if strings.Contains(string(data), `"author"`) {
		t.Errorf("migrated config still carries author:\n%s", data)
	}
	// When both fields exist, company wins.
	both := `{"type":"webapp","name":"MyWeb","version":"1.0.0","author":"old","company":"new","package":"com.new.myweb","web_url":"https://example.com","web_mode":"external"}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(both), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err = repo.Load(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Company != "new" {
		t.Errorf("company = %q, want new", loaded.Company)
	}
}

// Configs written before the icon origin moved to local state
// carry "icon_source_url" duplicating web_url: they load with the
// origin available for migration, and the next save drops the
// field while keeping icon_source (the user's choice) intact.
func TestLegacyIconSourceURLConfigLoadsAndMigrates(t *testing.T) {
	repo := NewProjectRepository()
	dir := t.TempDir()
	legacy := `{"type":"webapp","name":"MyWeb","version":"1.0.0","company":"acme","package":"com.acme.myweb","web_url":"https://example.com","web_mode":"external","icon_source":"site","icon_source_url":"https://example.com","min_sdk":24,"target_sdk":36}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := repo.Load(context.Background(), dir)
	if err != nil {
		t.Fatalf("legacy icon origin load: %v", err)
	}
	if loaded.IconSource != entity.IconSourceSite || loaded.LegacyIconSourceURL != "https://example.com" {
		t.Fatalf("legacy icon origin loaded as %+v", loaded)
	}
	if err := repo.Save(context.Background(), loaded, dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "tamk.config"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"icon_source_url"`) {
		t.Errorf("migrated config still carries icon_source_url:\n%s", data)
	}
	if !strings.Contains(string(data), `"icon_source": "site"`) ||
		!strings.Contains(string(data), `"web_url": "https://example.com"`) {
		t.Errorf("migrated config lost icon_source or web_url:\n%s", data)
	}
}

// Fields no consumer ever read (the documented "security" block and
// stray keys such as "debug_password" from old samples) must not
// break loading an old config, and the next save drops them: the
// config on disk only carries fields with a real consumer.
func TestDeadConfigFieldsLoadAndDropOnSave(t *testing.T) {
	dir := t.TempDir()
	legacy := `{
  "type": "ui_apk",
  "name": "MyApp",
  "version": "1.0.0",
  "company": "Dev",
  "package": "com.dev.myapp",
  "ui_framework": "xml",
  "min_sdk": 24,
  "target_sdk": 36,
  "debug_password": "not-a-real-secret",
  "security": {"enabled": true, "level": "maximum", "guardian": {"anti_debug": true}}
}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := NewProjectRepository()
	project, err := repo.Load(context.Background(), dir)
	if err != nil {
		t.Fatalf("legacy config must load: %v", err)
	}
	if err := repo.Save(context.Background(), project, dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "tamk.config"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dead := range []string{`"debug_password"`, `"security"`, `"anti_debug"`} {
		if strings.Contains(string(data), dead) {
			t.Errorf("saved config still carries dead field %s:\n%s", dead, data)
		}
	}
}

// An unknown top-level field is refused by name instead of being
// silently ignored while the user believes it took effect. With
// several unknown fields the first in alphabetical order is named,
// so the error is deterministic.
func TestUnknownConfigFieldRefusedByName(t *testing.T) {
	dir := t.TempDir()
	config := `{"type":"ui_apk","name":"MyApp","version":"1.0.0","company":"Dev","package":"com.dev.myapp","zzz_unknown":true,"aaa_unknown":true}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := NewProjectRepository().Load(context.Background(), dir)
	if err == nil {
		t.Fatal("config with unknown fields loaded")
	}
	if !strings.Contains(err.Error(), `"aaa_unknown"`) {
		t.Errorf("error = %v, want it to name aaa_unknown (first alphabetically)", err)
	}
	if strings.Contains(err.Error(), "zzz_unknown") {
		t.Errorf("error = %v, want only the first unknown field named", err)
	}
}

// The legacy fields author, icon_source_url, security and
// debug_password still load, and the next save drops every one of
// them: only fields with a real consumer stay on disk.
func TestLegacyConfigFieldsLoadAndDropOnSave(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"type":"webapp","name":"MyWeb","version":"1.0.0","author":"acme","package":"com.acme.myweb","web_url":"https://example.com","web_mode":"external","icon_source":"site","icon_source_url":"https://example.com","security":{"enabled":true},"debug_password":"not-a-real-secret"}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := NewProjectRepository()
	project, err := repo.Load(context.Background(), dir)
	if err != nil {
		t.Fatalf("legacy config must load: %v", err)
	}
	if project.Company != "acme" {
		t.Errorf("company = %q, want acme from legacy author", project.Company)
	}
	if err := repo.Save(context.Background(), project, dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "tamk.config"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dead := range []string{`"author"`, `"icon_source_url"`, `"security"`, `"debug_password"`} {
		if strings.Contains(string(data), dead) {
			t.Errorf("saved config still carries legacy field %s:\n%s", dead, data)
		}
	}
}
