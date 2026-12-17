package usecase

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
)

// Library jars must be dexer program inputs, not --lib references:
// --lib classes are not written into the DEX.
func TestBuildDexArgsLibrariesAreProgramInputs(t *testing.T) {
	for _, optimize := range []bool{false, true} {
		args := buildDexArgs(optimize, "/sdk/android.jar", "/proj", "21", "/obj/rules.pro",
			[]string{"/obj/Main.class"},
			[]string{"/libs/kotlin-stdlib.jar", "/libs/gson.jar"})
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "--lib /sdk/android.jar") {
			t.Errorf("optimize=%v: android.jar must stay --lib: %v", optimize, args)
		}
		for _, jar := range []string{"/libs/kotlin-stdlib.jar", "/libs/gson.jar"} {
			if strings.Contains(joined, "--lib "+jar) {
				t.Errorf("optimize=%v: %s passed as --lib, would be missing from DEX: %v", optimize, jar, args)
			}
			found := false
			for _, a := range args {
				if a == jar {
					found = true
				}
			}
			if !found {
				t.Errorf("optimize=%v: %s missing from dexer inputs: %v", optimize, jar, args)
			}
		}
	}
}

func TestDexInputJarsAddsKotlinStdlib(t *testing.T) {
	home := t.TempDir()
	cfg := &config.Config{TAMKHome: home}
	libMgr := NewLibraryManager(cfg)

	// Fake Kotlin distribution: <dist>/bin/kotlinc, <dist>/lib/kotlin-stdlib.jar
	dist := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dist, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dist, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	kotlinc := filepath.Join(dist, "bin", "kotlinc")
	stdlib := filepath.Join(dist, "lib", "kotlin-stdlib.jar")
	if err := os.WriteFile(stdlib, []byte("stdlib"), 0o644); err != nil {
		t.Fatal(err)
	}

	jars := dexInputJars(libMgr, kotlinc)
	if len(jars) != 1 || jars[0] != stdlib {
		t.Fatalf("dexInputJars() = %v, want [%s]", jars, stdlib)
	}

	// An explicitly installed stdlib wins; no duplicate classes.
	installed := filepath.Join(home, "libs", "kotlin", "kotlin-stdlib")
	if err := os.MkdirAll(installed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installed, "kotlin-stdlib-1.9.24.jar"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	jars = dexInputJars(libMgr, kotlinc)
	if len(jars) != 1 || !strings.Contains(jars[0], "kotlin-stdlib-1.9.24.jar") {
		t.Fatalf("dexInputJars() with installed stdlib = %v, want only the installed jar", jars)
	}
}

// Installing a library must change the build cache key.
func TestJarsFingerprintChangesWithLibraries(t *testing.T) {
	dir := t.TempDir()
	jar := filepath.Join(dir, "lib.jar")
	if err := os.WriteFile(jar, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := jarsFingerprint(nil)
	withLib := jarsFingerprint([]string{jar})
	if before == withLib {
		t.Fatal("fingerprint did not change after installing a library")
	}
	if err := os.WriteFile(jar, []byte("v2-different"), 0o644); err != nil {
		t.Fatal(err)
	}
	if jarsFingerprint([]string{jar}) == withLib {
		t.Fatal("fingerprint did not change after replacing a library")
	}
}

func TestCheckBuildableConsoleAndCompose(t *testing.T) {
	dir := t.TempDir()
	console := &entity.Project{Type: entity.ProjectTypeConsole}
	if err := checkBuildable(console, dir); err == nil || !strings.Contains(err.Error(), "tamk run") {
		t.Errorf("console build error = %v, want hint to use tamk run", err)
	}

	compose := &entity.Project{Type: entity.ProjectTypeUIAPK, UIFramework: entity.UIFrameworkCompose}
	if err := checkBuildable(compose, dir); err == nil || !strings.Contains(err.Error(), "not supported yet") {
		t.Errorf("compose build error = %v, want clear unsupported message", err)
	}

	// Legacy compose project: framework not recorded, sources give it away.
	legacy := &entity.Project{Type: entity.ProjectTypeUIAPK}
	srcDir := filepath.Join(dir, "src", "main", "kotlin", "com", "example")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "MainActivity.kt"),
		[]byte("import androidx.compose.runtime.Composable\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkBuildable(legacy, dir); err == nil {
		t.Error("legacy compose project accepted for build, want unsupported error")
	}
}

// FullBuild on a console project fails early with the run hint, without
// demanding a keystore password first.
func TestFullBuildConsoleProject(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	projRepo := repoFS.NewProjectRepository()
	projPath := t.TempDir()
	project := &entity.Project{
		Name: "ConsoleApp", Type: entity.ProjectTypeConsole,
		Version: "1.0.0", Author: "Dev", PackageName: "com.dev.consoleapp",
	}
	if err := projRepo.Save(context.Background(), project, projPath); err != nil {
		t.Fatal(err)
	}
	uc := NewBuildProjectUseCase(cfg, repoFS.NewBuildRepository(), projRepo)
	_, err := uc.FullBuild(context.Background(), BuildInput{ProjectPath: projPath})
	if err == nil || !strings.Contains(err.Error(), "tamk run") {
		t.Fatalf("FullBuild(console) error = %v, want hint to use tamk run", err)
	}
}
