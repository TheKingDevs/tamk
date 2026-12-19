package usecase

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
)

// `tamk run` promises Kotlin and Java. A lone .java file used to go
// to kotlinc, which only accepts Java sources alongside Kotlin and
// failed with javac's "no source files".
func TestRunJavaFile(t *testing.T) {
	if findJavac() == "" {
		t.Skip("no JDK on this machine")
	}
	dir := t.TempDir()
	src := "public class Hi { public static void main(String[] args) { System.out.println(\"hello-java\"); } }\n"
	if err := os.WriteFile(filepath.Join(dir, "Hi.java"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.New()
	uc := NewRunUseCase(tools.New(tools.Config{DevDir: cfg.DevDir, SDKPath: cfg.SDKPath, ToolsDir: cfg.ToolsDir}))
	out, err := uc.Execute(context.Background(), RunInput{ProjectPath: dir, FileName: "Hi.java"})
	if err != nil {
		t.Fatalf("run Hi.java: %v", err)
	}
	if out.ExitCode != 0 {
		t.Errorf("exit code = %d, want 0", out.ExitCode)
	}
}

func TestRunUnsupportedAndMissing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.New()
	uc := NewRunUseCase(tools.New(tools.Config{DevDir: cfg.DevDir, SDKPath: cfg.SDKPath, ToolsDir: cfg.ToolsDir}))
	if _, err := uc.Execute(context.Background(), RunInput{ProjectPath: dir, FileName: "notes.txt"}); err == nil ||
		!strings.Contains(err.Error(), "unsupported file type") {
		t.Errorf("run notes.txt error = %v, want unsupported file type", err)
	}
	if _, err := uc.Execute(context.Background(), RunInput{ProjectPath: dir, FileName: "Missing.kt"}); err == nil ||
		!strings.Contains(err.Error(), "file not found") {
		t.Errorf("run Missing.kt error = %v, want file not found", err)
	}
	if _, err := uc.Execute(context.Background(), RunInput{ProjectPath: dir, FileName: "../escape.kt"}); err == nil ||
		!strings.Contains(err.Error(), "inside the project") {
		t.Errorf("run ../escape.kt error = %v, want containment error", err)
	}
}

// Piped `tamk libs list` output must stay plain: no ANSI escapes in
// captured output.
func TestPaintLibPlainWhenNotTerminal(t *testing.T) {
	if got := paintLib("\033[36m", "gson"); strings.Contains(got, "\033") && !strings.Contains(got, "gson") {
		t.Errorf("paintLib = %q", got)
	}
	// In the test process stdout is not a terminal, so no escapes.
	if got := paintLib("\033[36m", "gson"); got != "gson" {
		t.Errorf("paintLib non-terminal = %q, want plain gson", got)
	}
}
