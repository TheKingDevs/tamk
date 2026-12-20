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
		[]string{"-p", "teste01", "--debug"}, true, false)
	if err != nil || project != "teste01" || !debug {
		t.Errorf("build -p teste01 --debug = %q %q %v %v", project, pwd, debug, err)
	}
	project, _, _, err = parseShellProjectFlag([]string{"--project=teste02"}, false, false)
	if err != nil || project != "teste02" {
		t.Errorf("--project=teste02 = %q, %v", project, err)
	}
	if _, _, _, err := parseShellProjectFlag([]string{"-p"}, true, false); err == nil ||
		!strings.Contains(err.Error(), "needs a project folder") {
		t.Errorf("bare -p error = %v", err)
	}
	if _, _, _, err := parseShellProjectFlag([]string{"--bogus"}, true, false); err == nil ||
		!strings.Contains(err.Error(), "unknown argument") {
		t.Errorf("unknown argument error = %v", err)
	}
}

// A bare name that does not exist relative to the cwd resolves in
// the usual project roots: 'tamk logs --project notify' from the
// home directory finds ~/projects/kotlin/notify.
func TestResolveProjectDirBareNameSearchesUsualRoots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("TAMK_PROJECT_DIR", "")
	notify := writeProjectFolder(t, filepath.Join(home, "projects", "kotlin"), "notify")
	// A same-named folder without tamk.config is not a project and
	// must not make the match ambiguous.
	if err := os.MkdirAll(filepath.Join(home, "workspace", "notify"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := resolveProjectDir("notify", home)
	if err != nil || got != notify {
		t.Errorf("resolveProjectDir(notify) from home = %q, %v; want %q", got, err, notify)
	}
	// A relative hit still wins over the roots search.
	local := writeProjectFolder(t, home, "notify")
	got, err = resolveProjectDir("notify", home)
	if err != nil || got != local {
		t.Errorf("resolveProjectDir(notify) with local folder = %q, %v; want %q", got, err, local)
	}
}

// Two projects with the same bare name in different roots are an
// error listing both candidates, never a silent pick.
func TestResolveProjectDirBareNameAmbiguous(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("TAMK_PROJECT_DIR", "")
	a := writeProjectFolder(t, filepath.Join(home, "projects", "kotlin"), "notify")
	b := writeProjectFolder(t, filepath.Join(home, "workspace"), "notify")
	_, err := resolveProjectDir("notify", home)
	if err == nil || !strings.Contains(err.Error(), a) || !strings.Contains(err.Error(), b) {
		t.Errorf("ambiguous bare name error = %v; want both %q and %q listed", err, a, b)
	}
}

// A bare name found nowhere suggests passing the full path and
// still never echoes the value (it may be an old password).
func TestResolveProjectDirBareNameNotFoundSuggestsPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("TAMK_PROJECT_DIR", "")
	_, err := resolveProjectDir("hunter2secret", home)
	if err == nil || !strings.Contains(err.Error(), "full path") ||
		strings.Contains(err.Error(), "hunter2secret") {
		t.Errorf("not-found bare name error = %v", err)
	}
	// A value with separators is taken literally, not searched.
	writeProjectFolder(t, filepath.Join(home, "projects", "kotlin"), "notify")
	if _, err := resolveProjectDir("kotlin/notify", home); err == nil {
		t.Error("path with separators resolved through the roots search, want literal failure")
	}
}

// dev accepts --no-ws in the shell, build does not.
func TestParseShellDevNoWS(t *testing.T) {
	_, _, noWS, err := parseShellProjectFlag([]string{"--no-ws"}, false, true)
	if err != nil || !noWS {
		t.Errorf("dev --no-ws = %v, %v", noWS, err)
	}
	if _, _, _, err := parseShellProjectFlag([]string{"--no-ws"}, true, false); err == nil {
		t.Error("build --no-ws accepted, want unknown argument")
	}
}
