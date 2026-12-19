package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeProjectFolder(t *testing.T, base, name string) string {
	t.Helper()
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// -p/--project accepts a folder name, a relative path and an
// absolute path, from outside the project.
func TestResolveProjectDir(t *testing.T) {
	base := t.TempDir()
	proj := writeProjectFolder(t, base, "teste01")
	nested := writeProjectFolder(t, filepath.Join(base, "apps"), "teste02")

	for value, want := range map[string]string{
		"teste01":         proj,
		"./teste01":       proj,
		"apps/teste02":    nested,
		"apps/../teste01": proj,
		proj:              proj,
	} {
		got, err := resolveProjectDir(value, base)
		if err != nil || got != want {
			t.Errorf("resolveProjectDir(%q) = %q, %v; want %q", value, got, err, want)
		}
	}

	// Empty means the base itself, when it is a project folder.
	if got, err := resolveProjectDir("", proj); err != nil || got != proj {
		t.Errorf("empty value in project = %q, %v", got, err)
	}
	if _, err := resolveProjectDir("", base); err == nil ||
		!strings.Contains(err.Error(), "-p/--project") {
		t.Errorf("empty value outside a project error = %v", err)
	}
}

// The old habit, tamk build -p <password>, must fail with the
// migration note and must never echo the value back: it may be the
// real keystore password.
func TestResolveProjectDirOldPasswordHabit(t *testing.T) {
	base := t.TempDir()
	writeProjectFolder(t, base, "teste01")
	empty := filepath.Join(base, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "afile")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, value := range []string{"hunter2secret", "empty", "afile", "no/such/place"} {
		_, err := resolveProjectDir(value, base)
		if err == nil {
			t.Errorf("resolveProjectDir(%q) succeeded, want error", value)
			continue
		}
		if !strings.Contains(err.Error(), "-p now selects the project") ||
			!strings.Contains(err.Error(), "--password") {
			t.Errorf("resolveProjectDir(%q) error lacks migration note: %v", value, err)
		}
		if strings.Contains(err.Error(), "hunter2secret") {
			t.Errorf("error echoes the given value, which may be a password: %v", err)
		}
	}
}

// -p before the subcommand, or on a command that never took it,
// gets the same migration note instead of a bare unknown-flag error.
func TestOldPasswordShorthandGetsMigrationNote(t *testing.T) {
	for _, args := range [][]string{
		{"-p", "hunter2secret", "build"},
		{"create", "-p", "hunter2secret"},
		{"version", "-p", "hunter2secret"},
	} {
		cmd := NewRootCmd()
		cmd.SetArgs(args)
		cmd.SetOut(new(strings.Builder))
		cmd.SetErr(new(strings.Builder))
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "-p now selects the project") {
			t.Errorf("args %v error = %v, want migration note", args, err)
		}
	}
}

// Inside the shell, -p means project too; --password and --debug
// keep working for build, and unknown arguments are named.
func TestParseShellProjectFlag(t *testing.T) {
	project, pwd, debug, err := parseShellProjectFlag(
		[]string{"-p", "teste01", "--debug"}, true)
	if err != nil || project != "teste01" || !debug {
		t.Errorf("build -p teste01 --debug = %q %q %v %v", project, pwd, debug, err)
	}
	project, _, _, err = parseShellProjectFlag([]string{"--project=teste02"}, false)
	if err != nil || project != "teste02" {
		t.Errorf("--project=teste02 = %q, %v", project, err)
	}
	if _, _, _, err := parseShellProjectFlag([]string{"-p"}, true); err == nil ||
		!strings.Contains(err.Error(), "needs a project folder") {
		t.Errorf("bare -p error = %v", err)
	}
	if _, _, _, err := parseShellProjectFlag([]string{"--bogus"}, true); err == nil ||
		!strings.Contains(err.Error(), "unknown argument") {
		t.Errorf("unknown argument error = %v", err)
	}
}
