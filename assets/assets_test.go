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
	if full.Width != 58 || len(full.Lines) != 9 || full.RobotWidth != 24 {
		t.Errorf("full = %d cols x %d lines, robot %d; want 58x9, robot 24",
			full.Width, len(full.Lines), full.RobotWidth)
	}
	if compact.Width != 37 || len(compact.Lines) != 8 || compact.RobotWidth != 12 {
		t.Errorf("compact = %d cols x %d lines, robot %d; want 37x8, robot 12",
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

// The installer logo is the same v2 identity as the product logo
// (Android head with antennas + wordmark); the caption tells the
// installer apart, not different art.
func TestInstallerLogoVariants(t *testing.T) {
	onDisk, err := os.ReadFile("logo-installer.ascii")
	if err != nil {
		t.Fatalf("read logo-installer.ascii: %v", err)
	}
	if string(onDisk) != installerLogoASCII {
		t.Error("embedded installer logo differs from logo-installer.ascii on disk")
	}
	if strings.Contains(installerLogoASCII, "\x1b") {
		t.Error("logo-installer.ascii must stay plain text without escape codes")
	}
	full, compact, err := InstallerLogo()
	if err != nil {
		t.Fatalf("InstallerLogo: %v", err)
	}
	if full.Width != 58 || len(full.Lines) != 9 || full.RobotWidth != 24 {
		t.Errorf("full = %d cols x %d lines, robot %d; want 58x9, robot 24",
			full.Width, len(full.Lines), full.RobotWidth)
	}
	if compact.Width != 37 || len(compact.Lines) != 8 || compact.RobotWidth != 12 {
		t.Errorf("compact = %d cols x %d lines, robot %d; want 37x8, robot 12",
			compact.Width, len(compact.Lines), compact.RobotWidth)
	}
	// Same art as the product logo, line for line.
	logoFull, logoCompact, err := Logo()
	if err != nil {
		t.Fatalf("Logo: %v", err)
	}
	if strings.Join(full.Lines, "\n") != strings.Join(logoFull.Lines, "\n") ||
		strings.Join(compact.Lines, "\n") != strings.Join(logoCompact.Lines, "\n") {
		t.Error("installer art differs from the product logo art")
	}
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
		// Caption may sit one row past the art (below it), never further.
		if variant.CaptionRow > len(variant.Lines) {
			t.Errorf("%s caption row %d outside %d art lines", name, variant.CaptionRow, len(variant.Lines))
		}
	}
}

// The shell installers embed the installer art between heredoc
// markers because they run standalone outside the repo. Extract
// those blocks, strip the "|" robot-boundary marker, and require
// byte equality with this asset file — the copies can never drift
// silently.
func TestInstallerScriptsEmbedSameArt(t *testing.T) {
	full, compact, err := InstallerLogo()
	if err != nil {
		t.Fatalf("InstallerLogo: %v", err)
	}
	scripts := []string{
		"../setup-install.sh",
		"../scripts/install-termux.sh",
		"../scripts/install-linux.sh",
		"../scripts/install-macos.sh",
	}
	for _, script := range scripts {
		data, err := os.ReadFile(script)
		if err != nil {
			t.Fatalf("read %s: %v", script, err)
		}
		for marker, variant := range map[string]LogoVariant{
			"TAMK_INSTALLER_ART_FULL":    full,
			"TAMK_INSTALLER_ART_COMPACT": compact,
		} {
			got := extractHeredocArt(string(data), marker)
			if got == nil {
				t.Errorf("%s: %s block not found", script, marker)
				continue
			}
			if len(got) != len(variant.Lines) {
				t.Errorf("%s %s: %d lines, want %d", script, marker, len(got), len(variant.Lines))
				continue
			}
			for i, line := range got {
				plain := strings.TrimRight(strings.Replace(line, "|", "", 1), " ")
				if plain != variant.Lines[i] {
					t.Errorf("%s %s line %d = %q, want %q", script, marker, i, plain, variant.Lines[i])
				}
				// The marker must sit exactly at the robot boundary
				// (or at end of a robot-only line) so the script's
				// color split matches the asset geometry.
				if idx := strings.Index(line, "|"); idx < 0 {
					t.Errorf("%s %s line %d: missing | marker", script, marker, i)
				} else if col := utf8.RuneCountInString(line[:idx]); col != variant.RobotWidth && idx != len(line)-1 {
					t.Errorf("%s %s line %d: marker at column %d, want %d", script, marker, i, col, variant.RobotWidth)
				}
			}
		}
	}
}

// extractHeredocArt returns the lines between the first heredoc
// opener naming marker and the line that is exactly the marker.
func extractHeredocArt(script, marker string) []string {
	lines := strings.Split(script, "\n")
	start := -1
	for i, line := range lines {
		if strings.Contains(line, "<<'"+marker+"'") {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return nil
	}
	var art []string
	for _, line := range lines[start:] {
		if line == marker {
			return art
		}
		art = append(art, line)
	}
	return nil
}
