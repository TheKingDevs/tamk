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
