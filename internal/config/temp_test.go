package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// scrubEnv removes every variable the resolver consults so each test
// controls the whole environment, like a Termux session started with a
// cleaned environment.
func scrubEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"TMPDIR", "PREFIX", "TERMUX_VERSION", "TAMK_HOME", "HOME", "TAMK_DEV_DIR", "TAMK_SDK_PATH", "TAMK_KEYSTORE", "TAMK_PROJECT_DIR"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
}

func TestTempDirPrefersValidTMPDIR(t *testing.T) {
	scrubEnv(t)
	want := t.TempDir()
	t.Setenv("TMPDIR", want)
	got, err := TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	if got != want {
		t.Fatalf("TempDir = %q, want TMPDIR %q", got, want)
	}
}

func TestTempDirTermuxWithoutTMPDIR(t *testing.T) {
	scrubEnv(t)
	prefix := filepath.Join(t.TempDir(), "data", "data", "com.termux", "files", "usr")
	if err := os.MkdirAll(prefix, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "0.118.0")

	got, err := TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	if want := filepath.Join(prefix, "tmp"); got != want {
		t.Fatalf("TempDir = %q, want $PREFIX/tmp %q", got, want)
	}
	if got == "/tmp" {
		t.Fatal("TempDir fell back to /tmp inside Termux")
	}
	dir, err := MkdirTemp("tamk-run-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer os.RemoveAll(dir)
	if !strings.HasPrefix(dir, filepath.Join(prefix, "tmp")) {
		t.Fatalf("MkdirTemp = %q, want under $PREFIX/tmp", dir)
	}
}

func TestTempDirSkipsInvalidTMPDIR(t *testing.T) {
	scrubEnv(t)
	// TMPDIR pointing at a regular file can never accept probe files.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", blocker)
	tamkHome := t.TempDir()
	t.Setenv("TAMK_HOME", tamkHome)

	got, err := TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	if want := filepath.Join(tamkHome, "tmp"); got != want {
		t.Fatalf("TempDir = %q, want %q", got, want)
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no Unix mode bits (it reports 0777); the 0700
	// tightening is a Unix/Termux guarantee.
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o700 {
		t.Fatalf("tamk-owned temp dir perm = %o, want 700", perm)
	}
}

func TestEnsureTempEnvExportsWorkingTMPDIR(t *testing.T) {
	scrubEnv(t)
	prefix := filepath.Join(t.TempDir(), "com.termux", "files", "usr")
	if err := os.MkdirAll(prefix, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREFIX", prefix)

	EnsureTempEnv()
	if got, want := os.Getenv("TMPDIR"), filepath.Join(prefix, "tmp"); got != want {
		t.Fatalf("TMPDIR after EnsureTempEnv = %q, want %q", got, want)
	}

	// A valid inherited TMPDIR is left untouched.
	valid := t.TempDir()
	t.Setenv("TMPDIR", valid)
	EnsureTempEnv()
	if got := os.Getenv("TMPDIR"); got != valid {
		t.Fatalf("EnsureTempEnv rewrote valid TMPDIR: %q", got)
	}
}

func TestHomeDirTermuxWithoutHOME(t *testing.T) {
	scrubEnv(t)
	// os.UserHomeDir consults USERPROFILE (then HOMEDRIVE/HOMEPATH)
	// on Windows, not HOME; scrub those too so the Termux prefix is
	// the only home signal left, as in a scrubbed Termux session.
	for _, key := range []string{"USERPROFILE", "HOMEDRIVE", "HOMEPATH"} {
		t.Setenv(key, "")
	}
	prefix := filepath.Join(t.TempDir(), "data", "data", "com.termux", "files", "usr")
	t.Setenv("PREFIX", prefix)
	want := filepath.Join(filepath.Dir(prefix), "home")
	if got := HomeDir(); got != want {
		t.Fatalf("HomeDir = %q, want %q", got, want)
	}
	if got := HomeDir(); got == "/root" || got == "/tmp" {
		t.Fatalf("HomeDir fell back to desktop assumption %q", got)
	}
}

func TestIsTermuxEnvSignals(t *testing.T) {
	scrubEnv(t)
	if IsTermuxEnv() {
		// The test host itself may be Termux; only assert the positive
		// signals below in that case.
		t.Skip("test host is Termux")
	}
	t.Setenv("TERMUX_VERSION", "0.118.0")
	if !IsTermuxEnv() {
		t.Fatal("TERMUX_VERSION not detected")
	}
	os.Unsetenv("TERMUX_VERSION")
	t.Setenv("PREFIX", "/data/data/com.termux/files/usr")
	if !IsTermuxEnv() {
		t.Fatal("PREFIX not detected")
	}
}
