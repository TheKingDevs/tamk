package assets

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// The embedded logo must be the logo.ascii file itself, byte for
// byte: one source of truth, no divergent second copy, and present
// in the binary so a lone executable renders the banner anywhere.
func TestLogoEmbeddedMatchesFile(t *testing.T) {
	onDisk, err := os.ReadFile("logo.ascii")
	if err != nil {
		t.Fatalf("read logo.ascii: %v", err)
	}
	if string(onDisk) != logoASCII {
		t.Error("embedded logo differs from logo.ascii on disk")
	}
	if strings.Contains(logoASCII, "\x1b") {
		t.Error("logo.ascii must stay plain text without escape codes")
	}
}

func TestLogoVariants(t *testing.T) {
	full, compact, err := Logo()
	if err != nil {
		t.Fatalf("Logo: %v", err)
	}
	if full.Width != 58 || len(full.Lines) != 15 || full.RobotWidth != 24 {
		t.Errorf("full = %d cols x %d lines, robot %d; want 58x15, robot 24",
			full.Width, len(full.Lines), full.RobotWidth)
	}
	if compact.Width != 37 || len(compact.Lines) != 10 || compact.RobotWidth != 16 {
		t.Errorf("compact = %d cols x %d lines, robot %d; want 37x10, robot 16",
			compact.Width, len(compact.Lines), compact.RobotWidth)
	}
	// The robot must stay inside its columns on every line, or the
	// renderer's color split would paint wordmark green (or the
	// reverse). Wordmark rows start after at least 2 gap columns.
	for name, variant := range map[string]LogoVariant{"full": full, "compact": compact} {
		for i, line := range variant.Lines {
			runes := []rune(line)
			if len(runes) <= variant.RobotWidth {
				continue
			}
			for col := variant.RobotWidth; col < variant.RobotWidth+2 && col < len(runes); col++ {
				if runes[col] != ' ' {
					t.Errorf("%s line %d: column %d = %q, want gap space", name, i, col, runes[col])
				}
			}
		}
		if variant.CaptionRow >= len(variant.Lines) {
			t.Errorf("%s caption row %d outside %d art lines", name, variant.CaptionRow, len(variant.Lines))
		}
		if w := utf8.RuneCountInString(variant.Lines[0]); w > variant.Width {
			t.Errorf("%s first line wider than variant width", name)
		}
	}
}

func TestParseLogoRejectsMalformed(t *testing.T) {
	cases := map[string]string{
		"unknown variant": "@huge robot=1 caption=0\n██ ██\n",
		"bad robot value": "@full robot=x caption=0\n██ ██\n@compact robot=1 caption=0\n█ █\n",
		"missing compact": "@full robot=1 caption=0\n██ ██\n",
		"art first":       "██ ██\n@full robot=1 caption=0\n██ ██\n@compact robot=1 caption=0\n█ █\n",
		"no wordmark":     "@full robot=4 caption=0\n████\n@compact robot=1 caption=0\n█ █\n",
	}
	for name, text := range cases {
		if _, _, err := ParseLogo(text); err == nil {
			t.Errorf("%s: ParseLogo succeeded, want error", name)
		}
	}
}
