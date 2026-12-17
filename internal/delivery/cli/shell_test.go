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
	if got := nextStepHint("MyApp", "ui_apk"); got != "cd MyApp && tamk build -p <senha>" {
		t.Errorf("ui hint = %q, want tamk build", got)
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
