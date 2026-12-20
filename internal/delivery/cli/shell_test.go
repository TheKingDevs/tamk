package cli

import "testing"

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

// The shell mirrors the device command tree and the install flags:
// unsupported methods and unknown arguments are errors there too,
// never silently ignored.
func TestShellDeviceAndInstallArgs(t *testing.T) {
	s := &shellState{cwd: t.TempDir()}
	if err := s.exec("device connect --method local"); err == nil {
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
}
