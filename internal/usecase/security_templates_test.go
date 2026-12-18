package usecase

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
)

func guardianUseCase(t *testing.T) (*BuildProjectUseCase, *config.Config) {
	t.Helper()
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ToolsDir = filepath.Join(cfg.TAMKHome, "tools")
	return NewBuildProjectUseCase(cfg, repoFS.NewBuildRepository(), repoFS.NewProjectRepository()), cfg
}

// Guardian templates ship inside the binary: with an empty state
// directory every template is injected. The old implementation read
// them from TAMK_HOME/templates, skipped the missing ones at debug
// level, and still reported all of them injected.
func TestInjectSecurityTemplates_FromEmbed(t *testing.T) {
	uc, _ := guardianUseCase(t)
	proj := t.TempDir()
	project := &entity.Project{Name: "App", PackageName: "com.example.app"}

	if err := uc.injectSecurityTemplates(project, proj); err != nil {
		t.Fatalf("injectSecurityTemplates: %v", err)
	}
	securityDir := filepath.Join(proj, "src", "main", "kotlin", "com", "example", "app", "security")
	for _, tmpl := range securityTemplates {
		out := filepath.Join(securityDir, strings.TrimSuffix(tmpl, ".tmpl"))
		data, err := os.ReadFile(out)
		if err != nil {
			t.Errorf("security template %s not injected: %v", tmpl, err)
			continue
		}
		if strings.Contains(string(data), "{{PACKAGE}}") {
			t.Errorf("%s still contains the package placeholder", out)
		}
	}
}

// A user override wins, and a broken override fails the injection
// instead of silently shipping without the requested protection.
func TestInjectSecurityTemplates_OverrideAndBrokenOverride(t *testing.T) {
	uc, cfg := guardianUseCase(t)
	project := &entity.Project{Name: "App", PackageName: "com.example.app"}

	override := filepath.Join(cfg.TAMKHome, "templates", "security", "kotlin", "GuardianBridge.kt.tmpl")
	if err := os.MkdirAll(filepath.Dir(override), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(override, []byte("package {{PACKAGE}}.security // OVERRIDE"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	if err := uc.injectSecurityTemplates(project, proj); err != nil {
		t.Fatalf("injectSecurityTemplates with override: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(proj, "src", "main", "kotlin", "com", "example", "app", "security", "GuardianBridge.kt"))
	if err != nil || !strings.Contains(string(data), "OVERRIDE") || !strings.Contains(string(data), "com.example.app.security") {
		t.Errorf("override not used: %q, %v", data, err)
	}

	broken := filepath.Join(cfg.TAMKHome, "templates", "security", "kotlin", "StringObfuscator.kt.tmpl")
	if err := os.MkdirAll(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := uc.injectSecurityTemplates(project, t.TempDir()); err == nil {
		t.Error("broken security override was skipped silently, want error")
	}
}
