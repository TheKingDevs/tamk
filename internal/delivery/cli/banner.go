package cli

import (
	"os"
	"strings"
	"unicode/utf8"

	"github.com/TheKingDevs/tamk/assets"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// bannerStyle is the color depth the banner may use. The art itself
// is plain text (assets/logo.ascii); color is applied here, per
// region, so the layout is byte-identical with and without color.
type bannerStyle int

const (
	styleNone      bannerStyle = iota // pipe, NO_COLOR, TERM=dumb
	styleBasic                        // 16-color ANSI
	style256                          // 256-color palette
	styleTrueColor                    // 24-bit RGB
)

// Palette: Android green for the robot, sky blue for the wordmark,
// muted gray for captions. Sky and gray stay readable on light and
// dark terminal themes; the green is the mascot's brand color.
var bannerPalette = map[bannerStyle][3]string{
	styleBasic:     {logger.AnsiGreen, logger.AnsiCyan + logger.AnsiBold, logger.AnsiGray},
	style256:       {"\033[38;5;42m", "\033[1;38;5;39m", "\033[38;5;245m"},
	styleTrueColor: {"\033[38;2;61;220;132m", "\033[1;38;2;56;189;248m", "\033[38;2;139;148;158m"},
}

const (
	paintRobot = iota
	paintWordmark
	paintCaption
)

// currentBannerStyle resolves the style for this process: no color
// at all unless logger.ColorEnabled allows it, then the deepest
// palette the terminal advertises.
func currentBannerStyle() bannerStyle {
	return bannerStyleFor(logger.ColorEnabled(), os.Getenv)
}

func bannerStyleFor(colorEnabled bool, getenv func(string) string) bannerStyle {
	if !colorEnabled {
		return styleNone
	}
	switch getenv("COLORTERM") {
	case "truecolor", "24bit":
		return styleTrueColor
	}
	if strings.Contains(getenv("TERM"), "256color") {
		return style256
	}
	return styleBasic
}

// paint wraps text in a palette color, or returns it untouched when
// color is off. Used by the banner and the shell's own chrome so no
// escape code reaches a pipe or log.
func paint(style bannerStyle, region int, text string) string {
	if style == styleNone || text == "" {
		return text
	}
	return bannerPalette[style][region] + text + logger.AnsiReset
}

// renderBanner renders the logo for a terminal of the given width:
// the full art when it fits, the compact art on narrow terminals
// (a phone in portrait), and a plain text wordmark below that, so
// the robot is never truncated or wrapped mid-drawing. Captions
// (subtitle, version) sit right of the robot when they fit there
// and move below the art when they do not. The result is centered
// as a block with one uniform left pad, preserving alignment.
func renderBanner(width int, captions []string, style bannerStyle) string {
	full, compact, err := assets.Logo()
	if err != nil {
		return renderTextBanner(width, captions, style)
	}
	variant := full
	if width < full.Width {
		variant = compact
	}
	if width < variant.Width {
		return renderTextBanner(width, captions, style)
	}

	// Captions align with the wordmark column, derived from the
	// art itself (robot + gap), so variants may use different gaps.
	captionCol := variant.RobotWidth + 3
	for _, line := range variant.Lines {
		runes := []rune(line)
		if len(runes) <= variant.RobotWidth {
			continue
		}
		for col := variant.RobotWidth; col < len(runes); col++ {
			if runes[col] != ' ' {
				captionCol = col
				break
			}
		}
		break
	}
	pad := (width - variant.Width) / 2
	if pad < 0 {
		pad = 0
	}
	beside := true
	for _, caption := range captions {
		if pad+captionCol+utf8.RuneCountInString(caption) > width {
			beside = false
		}
	}

	lines := make([]string, len(variant.Lines))
	for i, line := range variant.Lines {
		lines[i] = colorizeArtLine(line, variant.RobotWidth, style)
	}
	if beside {
		for i, caption := range captions {
			row := variant.CaptionRow + i
			for row >= len(lines) {
				lines = append(lines, "")
			}
			plain := stripANSI(lines[row])
			pad := captionCol - utf8.RuneCountInString(plain)
			if pad < 1 {
				pad = 1
			}
			lines[row] += strings.Repeat(" ", pad) + paint(style, paintCaption, caption)
		}
	}
	indent := strings.Repeat(" ", pad)
	for i := range lines {
		if lines[i] != "" {
			lines[i] = indent + lines[i]
		}
	}
	if !beside {
		for _, caption := range captions {
			for _, wrapped := range wrapCaption(caption, width-pad) {
				lines = append(lines, indent+paint(style, paintCaption, wrapped))
			}
		}
	}
	return strings.Join(lines, "\n")
}

// colorizeArtLine paints the robot columns green and the wordmark
// columns sky blue. Splitting by rune keeps block characters (three
// bytes each) aligned; trailing spaces are dropped so no color code
// wraps blank cells.
func colorizeArtLine(line string, robotWidth int, style bannerStyle) string {
	if style == styleNone {
		return line
	}
	runes := []rune(line)
	if len(runes) <= robotWidth {
		return paint(style, paintRobot, strings.TrimRight(line, " "))
	}
	robot := strings.TrimRight(string(runes[:robotWidth]), " ")
	rest := string(runes[robotWidth:])
	gap := len(rest) - len(strings.TrimLeft(rest, " "))
	return paint(style, paintRobot, robot) +
		strings.Repeat(" ", robotWidth-utf8.RuneCountInString(robot)+gap) +
		paint(style, paintWordmark, strings.TrimRight(rest[gap:], " "))
}

// renderTextBanner is the fallback for terminals too narrow for
// even the compact art: a clean wordmark with the captions under
// it, wrapping as ordinary text instead of breaking the drawing.
func renderTextBanner(width int, captions []string, style bannerStyle) string {
	lines := []string{paint(style, paintWordmark, "TAMK")}
	for _, caption := range captions {
		for _, wrapped := range wrapCaption(caption, width) {
			lines = append(lines, paint(style, paintCaption, wrapped))
		}
	}
	return strings.Join(lines, "\n")
}

// paintError renders a shell error in the same format as the
// CLI's own error line ([ERROR] ...), red when color is allowed
// and plain otherwise. No date, no second format to learn.
func paintError(style bannerStyle, err error) string {
	if style == styleNone {
		return "[ERROR] " + err.Error()
	}
	return logger.AnsiRed + "[ERROR]" + logger.AnsiReset + " " + err.Error()
}

// versionHeader is the logo shown above `tamk version` details. It
// appears only on a real terminal: piped or redirected version
// output keeps its stable plain-text shape for scripts.
func versionHeader(isTerminal bool, width int, style bannerStyle, version string) string {
	if !isTerminal {
		return ""
	}
	return renderBanner(width, []string{
		"Toolkit for Android Management and Compilation",
		"v" + version,
	}, style) + "\n\n"
}

// wrapCaption breaks a caption on word boundaries so a long
// subtitle never overflows a narrow terminal.
func wrapCaption(caption string, width int) []string {
	if width < 1 {
		width = 1
	}
	var lines []string
	current := ""
	for _, word := range strings.Fields(caption) {
		if current == "" {
			current = word
		} else if utf8.RuneCountInString(current)+1+utf8.RuneCountInString(word) <= width {
			current += " " + word
		} else {
			lines = append(lines, current)
			current = word
		}
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}
