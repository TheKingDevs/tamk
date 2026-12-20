package cli

import (
	"strings"
	"testing"
)

func TestMaskSecrets(t *testing.T) {
	cases := map[string]string{
		"build -p hunter2":         "build -p ********",
		"build --password hunter2": "build --password ********",
		"build --password=hunter2": "build --password=********",
		"build":                    "build",
		"run Main.kt":              "run Main.kt",
	}
	for in, want := range cases {
		if got := maskSecrets(in); got != want {
			t.Errorf("maskSecrets(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNextStepHint(t *testing.T) {
	if got := nextStepHint("MyApp", "console"); got != "cd MyApp && tamk run" {
		t.Errorf("console hint = %q, want tamk run", got)
	}
	// No password flag in the hint: tamk build asks for the
	// keystore password with a password prompt, and a password in
	// argv lands in shell history and the process list.
	if got := nextStepHint("MyApp", "ui_apk"); got != "cd MyApp && tamk build" {
		t.Errorf("ui hint = %q, want tamk build without a password flag", got)
	}
	if got := nextStepHint("MyApp", "webapp"); got != "cd MyApp && tamk build" {
		t.Errorf("webapp hint = %q, want tamk build without a password flag", got)
	}
}

// The root command must not print the error plus usage itself: main
// prints the returned error exactly once.
func TestRootCmdSilencesCobraErrorPrinting(t *testing.T) {
	cmd := NewRootCmd()
	if !cmd.SilenceUsage || !cmd.SilenceErrors {
		t.Error("root command should silence cobra usage/error printing")
	}
}

// The shell runs the CLI commands themselves: unsupported
// methods, removed spellings and unknown arguments are errors
// there too, in the same words, never silently ignored.
func TestShellDeviceAndInstallArgs(t *testing.T) {
	s := &shellState{cwd: t.TempDir()}
	if err := s.exec("device --connect --method local"); err == nil {
		t.Error("shell device connect --method local succeeded on a non-Termux host")
	}
	if err := s.exec("device bogus"); err == nil {
		t.Error("shell device bogus succeeded")
	}
	if err := s.exec("install --method bogus"); err == nil {
		t.Error("shell install --method bogus succeeded")
	}
	if err := s.exec("install --bogus"); err == nil {
		t.Error("shell install --bogus succeeded")
	}
	if err := s.exec("logs --method bogus"); err == nil {
		t.Error("shell logs --method bogus succeeded")
	}
	if err := s.exec("device list"); err == nil ||
		!strings.Contains(err.Error(), "tamk device --list") {
		t.Errorf("shell device list migration error = %v", err)
	}
	if err := s.exec("install device 1"); err == nil ||
		!strings.Contains(err.Error(), "tamk install --device 1") {
		t.Errorf("shell install device 1 error = %v", err)
	}
	if err := s.exec("boguscmd"); err == nil ||
		!strings.Contains(err.Error(), "unknown command") {
		t.Errorf("shell boguscmd error = %v", err)
	}
	if err := s.exec("versio"); err == nil ||
		!strings.Contains(err.Error(), "Did you mean 'version'?") {
		t.Errorf("shell versio suggestion error = %v", err)
	}
	if err := s.exec("exit extra"); err == nil {
		t.Error("shell exit extra succeeded")
	}
	if err := s.exec("libs bogus"); err == nil {
		t.Error("shell libs bogus succeeded")
	}
}
