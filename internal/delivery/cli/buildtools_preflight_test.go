package cli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/tools"
)

func missingTools(names ...string) []tools.MissingTool {
	var missing []tools.MissingTool
	for _, name := range names {
		tool, _ := tools.CatalogTool(name)
		missing = append(missing, tools.MissingTool{BuildTool: tool})
	}
	return missing
}

// The missing-tools block lists the tools once, spaced, wrapped to
// the terminal width, with the exact pkg command (zipalign comes
// from the aapt package) and no giant tools-dir path per tool.
func TestRenderMissingToolsBlock(t *testing.T) {
	f := newTermuxFixture(t, "exit 0")
	_ = f
	missing := missingTools("aapt2", "zipalign", "kotlinc", "apksigner", "d8", "r8")
	for _, width := range []int{44, 58, 80, 120} {
		block := renderMissingToolsBlock(missing, width)
		if strings.Contains(block, "\033") {
			t.Errorf("width %d: escape codes with color off: %q", width, block)
		}
		if !strings.HasPrefix(block, "\n  ⚠  Build tools missing\n\n") {
			t.Errorf("width %d: block does not open with air + title:\n%s", width, block)
		}
		if !strings.HasSuffix(block, "\n\n") {
			t.Errorf("width %d: block does not close with air:\n%q", width, block)
		}
		if !strings.Contains(block, "pkg install -y aapt2 aapt\n") {
			t.Errorf("width %d: exact pkg command missing:\n%s", width, block)
		}
		if strings.Contains(block, ".tamk") || strings.Contains(block, "not available") {
			t.Errorf("width %d: block repeats paths or raw errors:\n%s", width, block)
		}
		for _, line := range strings.Split(block, "\n") {
			if len([]rune(line)) > width {
				t.Errorf("width %d: line overflows: %q", width, line)
			}
		}
	}
}

// Declining the offer installs and downloads nothing, and the error
// is the short guidance block.
func TestEnsureToolsResolvedDeclined(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Termux pkg offer: the fake pkg is a POSIX shell script and Windows has no Termux/pkg")
	}
	f := newTermuxFixture(t, "exit 0")
	answerWizard(t, "n\n", true)
	downloaded := false
	err := ensureToolsResolved(context.Background(),
		missingTools("aapt2", "zipalign", "kotlinc", "apksigner", "d8", "r8"),
		func(context.Context, []string) error { downloaded = true; return nil },
		func() []tools.MissingTool { return missingTools("aapt2") },
	)
	if err == nil || !strings.Contains(err.Error(), "nothing was installed") ||
		!strings.Contains(err.Error(), "pkg install -y aapt2 aapt") {
		t.Errorf("error = %v, want declined + exact guidance", err)
	}
	if downloaded {
		t.Error("download ran despite declining")
	}
	if _, statErr := os.Stat(f.pkgLog); !os.IsNotExist(statErr) {
		t.Error("pkg ran despite declining")
	}
	if lines := strings.Count(err.Error(), "\n"); lines > 3 {
		t.Errorf("declined error has %d lines, want short:\n%s", lines+1, err)
	}
}

// Accepting runs pkg with exactly the catalog packages (aapt2 +
// aapt for zipalign, never a "zipalign" package) and downloads only
// the jars.
func TestEnsureToolsResolvedAccepted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Termux pkg offer: the fake pkg is a POSIX shell script and Windows has no Termux/pkg")
	}
	install := "/bin/mkdir -p \"$PREFIX/bin\" && " +
		"printf '#!/bin/sh\\n' > \"$PREFIX/bin/aapt2\" && " +
		"printf '#!/bin/sh\\n' > \"$PREFIX/bin/zipalign\" && " +
		"/bin/chmod +x \"$PREFIX/bin/aapt2\" \"$PREFIX/bin/zipalign\""
	f := newTermuxFixture(t, install)
	answerWizard(t, "y\n", true)
	var downloaded []string
	err := ensureToolsResolved(context.Background(),
		missingTools("aapt2", "zipalign", "kotlinc", "apksigner", "d8", "r8"),
		func(_ context.Context, names []string) error { downloaded = names; return nil },
		func() []tools.MissingTool { return nil },
	)
	if err != nil {
		t.Fatalf("ensureToolsResolved() error = %v", err)
	}
	log, err := os.ReadFile(f.pkgLog)
	if err != nil || strings.TrimSpace(string(log)) != "install -y aapt2 aapt" {
		t.Errorf("pkg argv = %q, %v; want exactly 'install -y aapt2 aapt'", log, err)
	}
	if got := strings.Join(downloaded, " "); got != "kotlinc apksigner d8 r8" {
		t.Errorf("downloaded = %q, want only the jars", got)
	}
	for _, name := range []string{"aapt2", "zipalign"} {
		if _, err := os.Stat(filepath.Join(f.prefix, "bin", name)); err != nil {
			t.Errorf("fake pkg did not install %s: %v", name, err)
		}
	}
}

// Without a TTY there is no offer and no install: one short,
// actionable error.
func TestEnsureToolsResolvedNoTTY(t *testing.T) {
	f := newTermuxFixture(t, "exit 0")
	answerWizard(t, "y\n", false)
	err := ensureToolsResolved(context.Background(),
		missingTools("aapt2", "kotlinc", "apksigner", "d8", "r8"),
		func(context.Context, []string) error { t.Error("download without TTY"); return nil },
		func() []tools.MissingTool { return nil },
	)
	if err == nil || !strings.Contains(err.Error(), "pkg install -y aapt2") ||
		!strings.Contains(err.Error(), "tamk setup") {
		t.Errorf("error = %v, want short guidance", err)
	}
	if _, statErr := os.Stat(f.pkgLog); !os.IsNotExist(statErr) {
		t.Error("pkg ran without a TTY")
	}
}
