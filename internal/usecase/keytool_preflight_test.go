package usecase

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
	pkgerrors "github.com/TheKingDevs/tamk/pkg/errors"
)

// scrubJDKEnv simulates the Termux tree from the field failure: no
// keytool/java on the PATH, no JAVA_HOME, a $PREFIX with no JVM.
func scrubJDKEnv(t *testing.T) (prefix string) {
	t.Helper()
	root := t.TempDir()
	prefix = filepath.Join(root, "usr")
	home := filepath.Join(root, "home")
	for _, dir := range []string{prefix, home} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("JAVA_HOME", "")
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "test")
	t.Setenv("HOME", home)
	t.Setenv("TAMK_HOME", filepath.Join(home, ".tamk"))
	return prefix
}

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.DevDir = filepath.Join(cfg.TAMKHome, "development")
	cfg.DevDirExplicit = false
	cfg.ToolsDir = filepath.Join(cfg.TAMKHome, "tools", "android")
	cfg.SDKPath = filepath.Join(cfg.ToolsDir, "android.jar")
	cfg.SDKPathExplicit = false
	cfg.Keystore = filepath.Join(cfg.DevDir, "secret", "debug.keystore")
	cfg.ProjectDir = t.TempDir()
	return cfg
}

// Creation must fail at the preflight — typed error, exact Termux
// command, and no partial project directory.
func TestCreateProjectPreflightMissingKeytool(t *testing.T) {
	scrubJDKEnv(t)
	cfg := testConfig(t)
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))

	_, err := uc.Execute(context.Background(), CreateProjectInput{
		Name:        "ComposeApp",
		Type:        entity.ProjectTypeUIAPK,
		Version:     "1.0.0",
		Company:     "Dev",
		Password:    "secret123",
		UIFramework: entity.UIFrameworkCompose,
	})
	if err == nil {
		t.Fatal("expected preflight error")
	}
	if !errors.Is(err, tools.ErrJDKToolNotFound) {
		t.Errorf("error %v does not match ErrJDKToolNotFound", err)
	}
	if !strings.Contains(err.Error(), "pkg install -y openjdk-21") {
		t.Errorf("error %q lacks the exact Termux install command", err)
	}
	if _, statErr := os.Stat(filepath.Join(cfg.ProjectDir, "ComposeApp")); !os.IsNotExist(statErr) {
		t.Error("partial project directory was created")
	}
}

// Console projects never sign an APK: no keytool, no preflight.
func TestCreateConsoleProjectNeedsNoKeytool(t *testing.T) {
	scrubJDKEnv(t)
	cfg := testConfig(t)
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	if _, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "ConsoleApp", Type: entity.ProjectTypeConsole, Version: "1.0.0", Company: "Dev",
	}); err != nil {
		t.Errorf("console create without keytool: %v", err)
	}
}

// keytool only inside $PREFIX/lib/jvm/java-21-openjdk/bin (off the
// PATH, no JAVA_HOME) must generate a complete Compose project.
func TestCreateComposeProjectKeytoolOnlyInTermuxJVM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Termux JVM layout: the keytool symlink has no .exe suffix and cannot execute on Windows, which has no Termux")
	}
	realKeytool, err := tools.ResolveKeytool("")
	if err != nil {
		t.Skipf("no real keytool to place in the simulated tree: %v", err)
	}
	prefix := scrubJDKEnv(t)
	binDir := filepath.Join(prefix, "lib", "jvm", "java-21-openjdk", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realKeytool, filepath.Join(binDir, "keytool")); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig(t)
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	output, err := uc.Execute(context.Background(), CreateProjectInput{
		Name:        "ComposeApp",
		Type:        entity.ProjectTypeUIAPK,
		Version:     "1.0.0",
		Company:     "Dev",
		Password:    "secret123",
		UIFramework: entity.UIFrameworkCompose,
	})
	if err != nil {
		t.Fatalf("create with keytool only in Termux JVM: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output.ProjectPath, "secret", "project.keystore")); err != nil {
		t.Errorf("keystore not generated: %v", err)
	}
}

// A failing keytool reports "failed to generate keystore" exactly
// once and leaves no partial project.
func TestGenerateKeystoreErrorNotDuplicatedAndCleansUp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake keytool is a POSIX shell script without a .exe suffix and cannot execute on Windows")
	}
	scrubJDKEnv(t)
	fakeBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeBin, "keytool"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin)

	cfg := testConfig(t)
	uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	_, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "FailApp", Type: entity.ProjectTypeUIAPK, Version: "1.0.0",
		Company: "Dev", Password: "secret123",
	})
	if err == nil {
		t.Fatal("expected keytool failure")
	}
	if n := strings.Count(err.Error(), "failed to generate keystore"); n != 1 {
		t.Errorf("error %q mentions 'failed to generate keystore' %d times, want 1", err, n)
	}
	if _, statErr := os.Stat(filepath.Join(cfg.ProjectDir, "FailApp")); !os.IsNotExist(statErr) {
		t.Error("partial project directory was left behind")
	}
}

// A missing keytool during password validation is not a wrong
// password.
func TestValidateKeystorePasswordMissingKeytool(t *testing.T) {
	scrubJDKEnv(t)
	keystore := filepath.Join(t.TempDir(), "project.keystore")
	if err := os.WriteFile(keystore, []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := validateKeystorePassword(context.Background(), "", keystore, "secret123")
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, pkgerrors.ErrKeystoreInvalidPass) {
		t.Errorf("missing keytool misreported as wrong password: %v", err)
	}
	if !errors.Is(err, tools.ErrJDKToolNotFound) ||
		!strings.Contains(err.Error(), "pkg install -y openjdk-21") {
		t.Errorf("error = %v, want typed missing-keytool guidance", err)
	}
}

// Build preflight reports every missing tool at once, up front.
func TestPreflightBuildToolsReportsAllMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Termux: the embedded manager resolves kotlinc/apksigner/d8 itself, so the all-missing Termux guidance block does not exist there")
	}
	scrubJDKEnv(t)
	cfg := testConfig(t)
	uc := NewBuildProjectUseCase(cfg, repoFS.NewBuildRepository(), repoFS.NewProjectRepository())
	err := uc.PreflightBuildToolsFor(context.Background(), false, nil)
	if err == nil {
		t.Fatal("expected preflight error")
	}
	for _, want := range []string{"keytool", "java", "aapt2", "kotlinc", "pkg install -y openjdk-21"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("preflight error %q lacks %q", err, want)
		}
	}
}

// Setup fails at the keytool preflight before downloading anything.
func TestSetupPreflightMissingKeytool(t *testing.T) {
	scrubJDKEnv(t)
	cfg := testConfig(t)
	uc := NewSetupEnvironmentUseCase(cfg)
	err := uc.Execute(context.Background())
	if err == nil || !strings.Contains(err.Error(), "pkg install -y openjdk-21") {
		t.Fatalf("setup error = %v, want keytool guidance", err)
	}
	if _, statErr := os.Stat(cfg.ToolsDir); !os.IsNotExist(statErr) {
		t.Error("setup created/downloaded state before the keytool preflight")
	}
	if _, statErr := os.Stat(filepath.Join(cfg.DevDir, "sdk")); !os.IsNotExist(statErr) {
		t.Error("setup recreated the legacy development/sdk directory")
	}
}
