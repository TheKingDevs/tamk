package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The state root is $HOME/.tamk no matter where the executable was
// installed. Deriving it from the executable path pointed state at
// $PREFIX or /usr/local for a globally installed binary.
func TestTAMKHomeDefaultIsHomeDotTamk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.UserHomeDir uses USERPROFILE on Windows, not HOME")
	}
	scrubEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := New()
	if want := filepath.Join(home, ".tamk"); cfg.TAMKHome != want {
		t.Errorf("TAMKHome = %q, want %q", cfg.TAMKHome, want)
	}
	if want := filepath.Join(home, ".tamk", "tools", runtime.GOOS); cfg.ToolsDir != want {
		t.Errorf("ToolsDir = %q, want %q", cfg.ToolsDir, want)
	}
	if want := filepath.Join(home, ".tamk", "development"); cfg.DevDir != want {
		t.Errorf("DevDir = %q, want %q", cfg.DevDir, want)
	}
	// The base android.jar has one canonical home, with the
	// managed tools; development/ only holds the debug keystore.
	if want := filepath.Join(home, ".tamk", "tools", runtime.GOOS, "android.jar"); cfg.SDKPath != want {
		t.Errorf("SDKPath = %q, want canonical %q", cfg.SDKPath, want)
	}
	if want := filepath.Join(home, ".tamk", "development", "secret", "debug.keystore"); cfg.Keystore != want {
		t.Errorf("Keystore = %q, want %q", cfg.Keystore, want)
	}
	if cfg.SDKPathExplicit || cfg.DevDirExplicit {
		t.Errorf("default paths marked explicit: SDKPathExplicit=%v DevDirExplicit=%v",
			cfg.SDKPathExplicit, cfg.DevDirExplicit)
	}
}

// TAMK_SDK_PATH and TAMK_DEV_DIR stay explicit user overrides: the
// config records that the user pointed at them, so nothing under
// them is ever migrated, created or overwritten automatically.
func TestSDKPathOverridesAreExplicit(t *testing.T) {
	scrubEnv(t)
	t.Setenv("HOME", t.TempDir())

	devDir := filepath.Join(t.TempDir(), "my-dev")
	t.Setenv("TAMK_DEV_DIR", devDir)
	cfg := New()
	if cfg.DevDir != devDir || !cfg.DevDirExplicit {
		t.Errorf("DevDir = %q explicit=%v, want %q explicit", cfg.DevDir, cfg.DevDirExplicit, devDir)
	}
	if want := filepath.Join(devDir, "sdk", "android.jar"); cfg.SDKPath != want {
		t.Errorf("SDKPath = %q, want the jar under the explicit dev dir %q", cfg.SDKPath, want)
	}
	if want := filepath.Join(devDir, "secret", "debug.keystore"); cfg.Keystore != want {
		t.Errorf("Keystore = %q, want %q", cfg.Keystore, want)
	}
	if cfg.SDKPathExplicit {
		t.Error("TAMK_DEV_DIR alone must not mark TAMK_SDK_PATH as pinned")
	}

	own := filepath.Join(t.TempDir(), "own-android.jar")
	t.Setenv("TAMK_SDK_PATH", own)
	cfg = New()
	if cfg.SDKPath != own || !cfg.SDKPathExplicit {
		t.Errorf("SDKPath = %q explicit=%v, want %q explicit", cfg.SDKPath, cfg.SDKPathExplicit, own)
	}
}

func TestTAMKHomeEnvOverride(t *testing.T) {
	scrubEnv(t)
	t.Setenv("HOME", t.TempDir())
	custom := filepath.Join(t.TempDir(), "state")
	t.Setenv("TAMK_HOME", custom)

	cfg := New()
	if cfg.TAMKHome != custom {
		t.Errorf("TAMKHome = %q, want override %q", cfg.TAMKHome, custom)
	}
	if want := filepath.Join(custom, "tools", runtime.GOOS); cfg.ToolsDir != want {
		t.Errorf("ToolsDir = %q, want %q", cfg.ToolsDir, want)
	}
}

// A TAMK_HOME that would scatter state across the filesystem root or
// shared storage is ignored in favor of the default.
func TestTAMKHomeInvalidValuesIgnored(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("path semantics differ on Windows")
	}
	scrubEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	prefix := filepath.Join(t.TempDir(), "data", "data", "com.termux", "files", "usr")
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "0.118.0")

	for _, bad := range []string{"/", "/sdcard", "/sdcard/tamk", "."} {
		t.Setenv("TAMK_HOME", bad)
		if cfg := New(); cfg.TAMKHome != filepath.Join(home, ".tamk") {
			t.Errorf("TAMK_HOME=%q: TAMKHome = %q, want default under HOME", bad, cfg.TAMKHome)
		}
	}
}

// Inside Termux, a HOME pointing at shared storage is never trusted:
// /sdcard cannot hold executable private state. The home is
// reconstructed from $PREFIX instead.
func TestHomeDirRejectsSdcardInTermux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.UserHomeDir uses USERPROFILE on Windows, not HOME")
	}
	scrubEnv(t)
	prefix := filepath.Join(t.TempDir(), "data", "data", "com.termux", "files", "usr")
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "0.118.0")
	t.Setenv("HOME", "/sdcard")

	want := filepath.Join(filepath.Dir(prefix), "home")
	if got := HomeDir(); got != want {
		t.Errorf("HomeDir = %q, want reconstructed %q", got, want)
	}
	if cfg := New(); cfg.TAMKHome != filepath.Join(want, ".tamk") {
		t.Errorf("TAMKHome = %q, want %q", cfg.TAMKHome, filepath.Join(want, ".tamk"))
	}
}

// A version stamped with a leading "v" must never render doubled.
func TestDisplayVersionNeverDoublesV(t *testing.T) {
	orig := Version
	t.Cleanup(func() { Version = orig })
	for _, tc := range []struct{ stamped, want string }{
		{"1.0.0", "1.0.0"},
		{"v1.0.0", "1.0.0"},
		{"v1.0.0-55-g7f7cdd3", "1.0.0-55-g7f7cdd3"},
		{"1.0.0-55-g7f7cdd3", "1.0.0-55-g7f7cdd3"},
	} {
		Version = tc.stamped
		if got := DisplayVersion(); got != tc.want {
			t.Errorf("DisplayVersion with Version=%q = %q, want %q", tc.stamped, got, tc.want)
		}
		if cfg := New(); cfg.Version != tc.want {
			t.Errorf("Config.Version with Version=%q = %q, want %q", tc.stamped, cfg.Version, tc.want)
		}
	}
}

// DisplayPath names a path relative to where the user stands, so a
// success line on a phone reads "./MyApp" instead of the absolute
// Termux path wrapping mid-word.
func TestDisplayPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.UserHomeDir uses USERPROFILE on Windows, not HOME")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := filepath.Join(home, "projects", "golang")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// Resolve the home the same way Getwd resolved the cwd (symlinked
	// temp dirs), so the "~" cases compare like with like.
	home = filepath.Dir(filepath.Dir(cwd))

	cases := []struct{ path, want string }{
		{filepath.Join(cwd, "MyApp"), "./MyApp"},
		{filepath.Join(cwd, "MyApp", "app.apk"), "./MyApp/app.apk"},
		{cwd, "."},
		{filepath.Join(filepath.Dir(cwd), "Other"), "../Other"},
		{filepath.Join(home, "elsewhere", "MyApp"), "~/elsewhere/MyApp"},
		{home, "~"},
		{"/opt/elsewhere/MyApp", "/opt/elsewhere/MyApp"},
		{"relative/path", "relative/path"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := DisplayPath(tc.path); got != tc.want {
			t.Errorf("DisplayPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
