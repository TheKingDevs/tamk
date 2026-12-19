package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// The success screen is the first thing seen after the keystore
// password: it must fit a phone-width terminal whole — no line past
// the width, no decorative rule residue, no absolute Termux path, no
// password flag in the suggested command, and one language (the
// wizard's English) throughout.
func TestRenderSuccessScreenFitsTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Termux home path is not absolute on Windows")
	}
	t.Setenv("HOME", "/data/data/com.termux/files/home")
	projPath := "/data/data/com.termux/files/home/projects/golang/MyApp"

	cases := []struct {
		projType  string
		framework string
		want      []string
		notWant   []string
	}{
		{
			projType: "ui_apk", framework: "compose",
			want: []string{
				"✓ Project 'MyApp' created",
				"Type      Android · Compose",
				"Package   com.developer.myapp",
				"Folder    ~/projects/golang/MyApp",
				"Keystore  secret/project.keystore",
				"Next step",
				"cd MyApp && tamk build",
				"asks for the keystore password itself",
			},
		},
		{
			projType: "ui_apk", framework: "xml",
			want: []string{"Type      Android · XML", "cd MyApp && tamk build"},
		},
		{
			projType: "webapp",
			want:     []string{"Type      WebApp", "cd MyApp && tamk build"},
		},
		{
			projType: "console",
			want:     []string{"Type      Console", "cd MyApp && tamk run"},
			notWant:  []string{"Keystore", "Package", "tamk build"},
		},
	}

	for _, tc := range cases {
		for _, width := range []int{44, 80} {
			screen := renderSuccessScreen("MyApp", "", tc.projType, tc.framework,
				projPath, "com.developer.myapp", "", width)
			if !strings.HasPrefix(screen, "\n") || !strings.HasSuffix(screen, "\n\n") {
				t.Errorf("%s width %d: screen lacks air before/after: %q", tc.projType, width, screen)
			}
			for _, line := range strings.Split(screen, "\n") {
				if utf8.RuneCountInString(line) > width {
					t.Errorf("%s width %d: line overflows (%d cols): %q",
						tc.projType, width, utf8.RuneCountInString(line), line)
				}
			}
			// Wrapped prose rejoins for phrase assertions.
			flat := strings.Join(strings.Fields(screen), " ")
			for _, want := range tc.want {
				if !strings.Contains(screen, want) && !strings.Contains(flat, want) {
					t.Errorf("%s width %d: missing %q in:\n%s", tc.projType, width, want, screen)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(screen, notWant) {
					t.Errorf("%s width %d: unexpected %q in:\n%s", tc.projType, width, notWant, screen)
				}
			}
			for _, banned := range []string{
				"\033", "═", "/data/data", " -p", "--password",
				"PROJETO", "CRIADO", "Tipo:", "Pacote:", "Destino:", "Próximo", "senha",
			} {
				if strings.Contains(screen, banned) {
					t.Errorf("%s width %d: banned %q in:\n%s", tc.projType, width, banned, screen)
				}
			}
		}
	}
}

// A project created in the current directory is named relative to
// it — "./MyApp" — not by its absolute path.
func TestRenderSuccessScreenRelativeFolder(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	screen := renderSuccessScreen("MyApp", "", "ui_apk", "compose",
		filepath.Join(cwd, "MyApp"), "com.developer.myapp", "", 44)
	if !strings.Contains(screen, "Folder    ./MyApp") {
		t.Errorf("folder not relative:\n%s", screen)
	}
	if strings.Contains(screen, cwd) {
		t.Errorf("absolute cwd leaked into screen:\n%s", screen)
	}
}

// Long names and package names wrap inside the width instead of
// pushing a line past the edge of the phone screen.
func TestRenderSuccessScreenLongValuesWrap(t *testing.T) {
	name := "MyVeryLongApplicationNameForTesting"
	screen := renderSuccessScreen(name, "", "ui_apk", "compose",
		"/data/data/com.termux/files/home/projects/golang/"+name,
		"com.verylongcompanyname.myverylongapplicationnamefortesting", "", 44)
	for _, line := range strings.Split(screen, "\n") {
		if utf8.RuneCountInString(line) > 44 {
			t.Errorf("line overflows (%d cols): %q\n%s", utf8.RuneCountInString(line), line, screen)
		}
	}
}

// Stage clearing is a terminal operation: only a real terminal that
// understands ANSI gets the sequence. Pipes, logs, CI and TERM=dumb
// never do; NO_COLOR is about color, not clearing, and does not
// block it (clearEnabled does not consult it).
func TestClearEnabled(t *testing.T) {
	for _, tc := range []struct {
		isTerminal bool
		term       string
		want       bool
	}{
		{true, "xterm-256color", true},
		{true, "", true},
		{true, "dumb", false},
		{false, "xterm-256color", false},
		{false, "dumb", false},
	} {
		if got := clearEnabled(tc.isTerminal, tc.term); got != tc.want {
			t.Errorf("clearEnabled(%v, %q) = %v, want %v", tc.isTerminal, tc.term, got, tc.want)
		}
	}
}

// The icon outcome rides the success screen so a favicon fallback is
// still visible after the stage clears, and it fits a phone width.
func TestRenderSuccessScreenIconLabel(t *testing.T) {
	screen := renderSuccessScreen("MyApp", "", "webapp", "",
		"/tmp/MyApp", "com.developer.myapp",
		"Default (site icon unavailable)", 44)
	if !strings.Contains(screen, "Icon") ||
		!strings.Contains(strings.Join(strings.Fields(screen), " "),
			"Default (site icon unavailable)") {
		t.Errorf("icon label missing:\n%s", screen)
	}
	for _, line := range strings.Split(screen, "\n") {
		if utf8.RuneCountInString(line) > 44 {
			t.Errorf("line overflows: %q", line)
		}
	}
}
