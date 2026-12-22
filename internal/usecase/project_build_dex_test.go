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
	for _, debug := range []bool{false, true} {
		args := buildDexArgs(debug, "/sdk/android.jar", "/proj", "21", "/obj/rules.pro",
			"/proj/build/outputs/mapping/release/mapping.txt", "", "/proj/app.apk", "/proj/shrunk.apk",
			[]string{"/obj/Main.class"},
			[]string{"/libs/kotlin-stdlib.jar", "/libs/gson.jar"})
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "--lib /sdk/android.jar") {
			t.Errorf("debug=%v: android.jar must stay --lib: %v", debug, args)
		}
		for _, jar := range []string{"/libs/kotlin-stdlib.jar", "/libs/gson.jar"} {
			if strings.Contains(joined, "--lib "+jar) {
				t.Errorf("debug=%v: %s passed as --lib, would be missing from DEX: %v", debug, jar, args)
			}
			found := false
			for _, a := range args {
				if a == jar {
					found = true
				}
			}
			if !found {
				t.Errorf("debug=%v: %s missing from dexer inputs: %v", debug, jar, args)
			}
		}
	}
}

func TestDexInputJarsAddsKotlinStdlib(t *testing.T) {
	home := t.TempDir()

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

	jars, err := dexInputJars(nil, kotlinc)
	if err != nil {
		t.Fatalf("dexInputJars() error = %v", err)
	}
	if len(jars) != 1 || jars[0] != stdlib {
		t.Fatalf("dexInputJars() = %v, want [%s]", jars, stdlib)
	}

	// An explicitly installed stdlib wins; no duplicate classes.
	installedJar := filepath.Join(home, "kotlin-stdlib-2.5.0.jar")
	if err := os.WriteFile(installedJar, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	jars, err = dexInputJars([]string{installedJar}, kotlinc)
	if err != nil {
		t.Fatalf("dexInputJars() with installed stdlib error = %v", err)
	}
	if len(jars) != 1 || !strings.Contains(jars[0], "kotlin-stdlib-2.5.0.jar") {
		t.Fatalf("dexInputJars() with installed stdlib = %v, want only the installed jar", jars)
	}
}

// Package layouts link kotlinc into a shared bin directory (Termux:
// $PREFIX/bin/kotlinc -> $PREFIX/opt/kotlin/bin/kotlinc). The stdlib
// must be found through the link; resolving relative to the link
// silently omitted it and the APK crashed on launch.
func TestDexInputJarsFollowsKotlincSymlink(t *testing.T) {
	prefix := t.TempDir()
	dist := filepath.Join(prefix, "opt", "kotlin")
	if err := os.MkdirAll(filepath.Join(dist, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dist, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	realKotlinc := filepath.Join(dist, "bin", "kotlinc")
	if err := os.WriteFile(realKotlinc, []byte("kotlinc"), 0o755); err != nil {
		t.Fatal(err)
	}
	stdlib := filepath.Join(dist, "lib", "kotlin-stdlib.jar")
	if err := os.WriteFile(stdlib, []byte("stdlib"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(prefix, "bin", "kotlinc")
	if err := os.Symlink(realKotlinc, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	jars, err := dexInputJars(nil, link)
	if err != nil {
		t.Fatalf("dexInputJars() via symlink error = %v", err)
	}
	// Compare canonical paths: Windows temp dirs use 8.3 short
	// names (RUNNER~1) while resolving the symlink returns the long
	// form (runneradmin), so the raw strings differ for one file.
	wantStdlib := stdlib
	if resolved, err := filepath.EvalSymlinks(stdlib); err == nil {
		wantStdlib = resolved
	}
	if len(jars) != 1 || jars[0] != wantStdlib {
		t.Fatalf("dexInputJars() via symlink = %v, want [%s]", jars, wantStdlib)
	}
}

// A missing stdlib must fail the build loudly instead of producing an
// APK that crashes on launch.
func TestDexInputJarsMissingStdlibIsError(t *testing.T) {
	dist := t.TempDir()
	kotlinc := filepath.Join(dist, "bin", "kotlinc")
	if _, err := dexInputJars(nil, kotlinc); err == nil {
		t.Fatal("dexInputJars() without stdlib = nil error, want failure")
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
	if err := checkBuildable(compose, dir); err != nil {
		t.Errorf("compose project rejected for build: %v", err)
	}
	if !isComposeProject(compose, dir) {
		t.Error("isComposeProject(compose) = false")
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
	if err := checkBuildable(legacy, dir); err != nil {
		t.Errorf("legacy compose project rejected for build: %v", err)
	}
	if !isComposeProject(legacy, dir) {
		t.Error("isComposeProject(legacy compose sources) = false")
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
		Version: "1.0.0", Company: "Dev", PackageName: "com.dev.consoleapp",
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
