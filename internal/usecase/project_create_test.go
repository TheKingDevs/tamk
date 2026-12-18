package usecase

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
)

func TestCreateProjectUseCase_ConsoleProject(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	projRepo := repoFS.NewProjectRepository()
	tmplRepo := repoFS.NewTemplateRepository(cfg)
	uc := NewCreateProjectUseCase(cfg, projRepo, tmplRepo)

	output, err := uc.Execute(context.Background(), CreateProjectInput{
		Name:    "TestConsole",
		Type:    entity.ProjectTypeConsole,
		Version: "1.0.0",
		Company: "TestCompany",
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if output.Project == nil {
		t.Fatal("expected non-nil project")
	}
	if output.Project.Name != "TestConsole" {
		t.Errorf("Name = %q, want %q", output.Project.Name, "TestConsole")
	}
	if output.Project.Type != entity.ProjectTypeConsole {
		t.Errorf("Type = %q, want %q", output.Project.Type, entity.ProjectTypeConsole)
	}

	mainKt := filepath.Join(output.ProjectPath, "src", "Main.kt")
	if _, err := os.Stat(mainKt); os.IsNotExist(err) {
		t.Errorf("Main.kt not created at %s", mainKt)
	}

	tamkConfig := filepath.Join(output.ProjectPath, "tamk.config")
	if _, err := os.Stat(tamkConfig); os.IsNotExist(err) {
		t.Errorf("tamk.config not created at %s", tamkConfig)
	}
}

func TestCreateProjectUseCase_WebAppInternal(t *testing.T) {
	if _, err := tools.ResolveKeytool(""); err != nil {
		t.Skip("keytool not in PATH: keystore generation cannot run in this environment")
	}
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	projRepo := repoFS.NewProjectRepository()
	tmplRepo := repoFS.NewTemplateRepository(cfg)
	uc := NewCreateProjectUseCase(cfg, projRepo, tmplRepo)

	output, err := uc.Execute(context.Background(), CreateProjectInput{
		Name:     "TestWebApp",
		Type:     entity.ProjectTypeWebApp,
		Version:  "0.1.0",
		Company:  "Dev",
		Password: "test123",
		WebMode:  entity.WebContentInternal,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if output.Project.Type != entity.ProjectTypeWebApp {
		t.Errorf("Type = %q, want %q", output.Project.Type, entity.ProjectTypeWebApp)
	}

	androidManifest := filepath.Join(output.ProjectPath, "AndroidManifest.xml")
	if _, err := os.Stat(androidManifest); err != nil {
		t.Fatalf("AndroidManifest.xml not created from embedded templates: %v", err)
	}
}

func TestCreateProjectUseCase_Duplicate(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	projRepo := repoFS.NewProjectRepository()
	tmplRepo := repoFS.NewTemplateRepository(cfg)
	uc := NewCreateProjectUseCase(cfg, projRepo, tmplRepo)

	_, err := uc.Execute(context.Background(), CreateProjectInput{
		Name:    "DupTest",
		Type:    entity.ProjectTypeConsole,
		Version: "1.0.0",
		Company: "Company",
	})
	if err != nil {
		t.Fatalf("first create failed: %v", err)
	}

	_, err = uc.Execute(context.Background(), CreateProjectInput{
		Name:    "DupTest",
		Type:    entity.ProjectTypeConsole,
		Version: "1.0.0",
		Company: "Company",
	})
	if err == nil {
		t.Error("expected error for duplicate project")
	}
}

func TestCreateProjectUseCase_RejectsTraversalName(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	for _, name := range []string{"../../victim", "..", "a/b", "a b", ".hidden"} {
		if _, err := uc.Execute(context.Background(), CreateProjectInput{
			Name: name, Type: entity.ProjectTypeConsole, Version: "1.0.0", Company: "Test",
		}); err == nil {
			t.Errorf("Execute(%q) succeeded, want validation error", name)
		}
	}
}

func TestCreateProjectUseCase_RefusesNonEmptyDestination(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	existing := filepath.Join(cfg.ProjectDir, "Existing")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existing, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	if _, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "Existing", Type: entity.ProjectTypeConsole, Version: "1.0.0", Company: "Test",
	}); err == nil {
		t.Fatal("Execute into non-empty directory succeeded, want error")
	}
	data, err := os.ReadFile(filepath.Join(existing, "keep.txt"))
	if err != nil || string(data) != "keep" {
		t.Errorf("existing file modified: %q, %v", data, err)
	}
}

func TestCreateProjectUseCase_RejectsInvalidVersionAndURL(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	if _, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "GoodName", Type: entity.ProjectTypeConsole, Version: `1" android:debuggable="true`, Company: "Test",
	}); err == nil {
		t.Error("invalid version accepted")
	}
	if _, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "GoodName", Type: entity.ProjectTypeWebApp, Version: "1.0.0", Company: "Test",
		WebURL: "javascript:alert(1)", WebMode: entity.WebContentExternal,
	}); err == nil {
		t.Error("javascript: URL accepted")
	}
}

func TestCreateProjectUseCase_ComposeProject(t *testing.T) {
	if _, err := tools.ResolveKeytool(""); err != nil {
		t.Skip("keytool not in PATH: keystore generation cannot run in this environment")
	}
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	output, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "ComposeApp", Type: entity.ProjectTypeUIAPK, Version: "1.0.0",
		Company: "Dev", Password: "secret123", UIFramework: entity.UIFrameworkCompose,
	})
	if err != nil {
		t.Fatalf("compose create failed: %v", err)
	}
	if output.Project.UIFramework != entity.UIFrameworkCompose {
		t.Errorf("UIFramework = %q, want compose", output.Project.UIFramework)
	}
	if output.Project.MinSDK != composeMinSDK || output.Project.TargetSDK != composeTargetSDK {
		t.Errorf("SDK levels = %d/%d, want %d/%d",
			output.Project.MinSDK, output.Project.TargetSDK, composeMinSDK, composeTargetSDK)
	}
	mainActivity := filepath.Join(output.ProjectPath, "src", "main", "kotlin", "com", "dev", "composeapp", "MainActivity.kt")
	data, err := os.ReadFile(mainActivity)
	if err != nil {
		t.Fatalf("MainActivity.kt not created: %v", err)
	}
	for _, want := range []string{"ComponentActivity", "setContent", "MaterialTheme", "mutableIntStateOf"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("generated MainActivity.kt missing %q", want)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(output.ProjectPath, "AndroidManifest.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), `android:minSdkVersion="24"`) ||
		!strings.Contains(string(manifest), `android:targetSdkVersion="36"`) {
		t.Errorf("compose manifest SDK levels wrong:\n%s", manifest)
	}
	// No XML layout in a Compose project.
	if _, err := os.Stat(filepath.Join(output.ProjectPath, "res", "layout", "activity_main.xml")); !os.IsNotExist(err) {
		t.Error("compose project got an XML layout it does not use")
	}
}

func TestCreateProjectUseCase_ComposeWrongTypeAndFramework(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	if _, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "WebCompose", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "Dev", UIFramework: entity.UIFrameworkCompose,
	}); err == nil {
		t.Error("compose webapp accepted, want clear error")
	}
	if _, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "BadFramework", Type: entity.ProjectTypeUIAPK, Version: "1.0.0",
		Company: "Dev", UIFramework: "flutter",
	}); err == nil {
		t.Error("unknown framework accepted, want clear error")
	}
}

func TestCreateProjectUseCase_ConsoleGetsNoKeystore(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	output, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "ConsoleNoKey", Type: entity.ProjectTypeConsole, Version: "1.0.0",
		Company: "Dev", Password: "secret123",
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(output.ProjectPath, "secret", "project.keystore")); !os.IsNotExist(err) {
		t.Error("console project got a keystore it can never use")
	}
}

// The generated manifest must carry the project's configured SDK levels,
// not a hardcoded template value.
func TestCreateProjectUseCase_UIAPKManifestSDK(t *testing.T) {
	if _, err := tools.ResolveKeytool(""); err != nil {
		t.Skip("keytool not in PATH: keystore generation cannot run in this environment")
	}
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	output, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "SdkApp", Type: entity.ProjectTypeUIAPK, Version: "1.0.0",
		Company: "Dev", Password: "secret123",
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output.Project.TargetSDK != config.DefaultTargetSDK {
		t.Errorf("TargetSDK = %d, want %d", output.Project.TargetSDK, config.DefaultTargetSDK)
	}
	manifest, err := os.ReadFile(filepath.Join(output.ProjectPath, "AndroidManifest.xml"))
	if err != nil {
		t.Fatalf("manifest not created: %v", err)
	}
	want := `android:targetSdkVersion="` + strconv.Itoa(config.DefaultTargetSDK) + `"`
	if !strings.Contains(string(manifest), want) {
		t.Errorf("manifest does not contain %s:\n%s", want, manifest)
	}
}
