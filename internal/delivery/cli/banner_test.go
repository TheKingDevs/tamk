package cli

import (
	"strings"
	"testing"
	"unicode/utf8"
)

var wizardCaptions = []string{"Toolkit for Android Management and Compilation", "Terminal Wizard · v9.9.9"}

func maxLineWidth(s string) int {
	max := 0
	for _, line := range strings.Split(s, "\n") {
		if w := utf8.RuneCountInString(stripANSI(line)); w > max {
			max = w
		}
	}
	return max
}

func TestRenderBannerFullWithColor(t *testing.T) {
	out := renderBanner(80, wizardCaptions, styleTrueColor)
	if !strings.Contains(out, "\033[38;2;61;220;132m") {
		t.Error("robot is not painted Android green (truecolor)")
	}
	if !strings.Contains(out, "\033[1;38;2;56;189;248m") {
		t.Error("wordmark is not painted sky blue (truecolor)")
	}
	plain := stripANSI(out)
	if !strings.Contains(plain, "Terminal Wizard · v9.9.9") {
		t.Errorf("banner missing version caption:\n%s", plain)
	}
	if got := len(strings.Split(plain, "\n")); got != 11 {
		t.Errorf("full banner = %d lines, want 11", got)
	}
	if w := maxLineWidth(out); w > 80 {
		t.Errorf("full banner width %d exceeds terminal 80", w)
	}
	// The long expansion no longer fits beside the robot at 80
	// columns, so captions move below the art, whole.
	lines := strings.Split(plain, "\n")
	if !strings.Contains(lines[9], "Toolkit for Android Management and Compilation") {
		t.Errorf("line 9 = %q, want subtitle below art", lines[9])
	}
}

// Color must never change the layout: stripping the escapes from a
// colored render yields exactly the plain render.
func TestRenderBannerColorKeepsLayout(t *testing.T) {
	plain := renderBanner(80, wizardCaptions, styleNone)
	if strings.Contains(plain, "\x1b") {
		t.Error("plain banner contains escape codes")
	}
	for _, style := range []bannerStyle{styleBasic, style256, styleTrueColor} {
		if got := stripANSI(renderBanner(80, wizardCaptions, style)); got != plain {
			t.Errorf("style %d layout differs from plain:\n%s\n---\n%s", style, got, plain)
		}
	}
	if !strings.Contains(renderBanner(80, wizardCaptions, style256), "38;5;42") {
		t.Error("256-color render missing green palette entry")
	}
}

func TestRenderBannerNarrowTerminals(t *testing.T) {
	// 50 columns: compact art, captions below it whole.
	compact := renderBanner(50, wizardCaptions, styleNone)
	if w := maxLineWidth(compact); w > 50 {
		t.Errorf("compact banner width %d exceeds terminal 50", w)
	}
	if !strings.Contains(compact, "█") || !strings.Contains(compact, "v9.9.9") {
		t.Errorf("compact banner missing art or version:\n%s", compact)
	}
	if lines := strings.Split(compact, "\n"); len(lines) != 11 ||
		!strings.Contains(lines[8], "Toolkit for Android") {
		t.Errorf("compact banner captions not below art:\n%s", compact)
	}
	// 38 columns: compact art and captions still fit whole.
	below := renderBanner(38, wizardCaptions, styleNone)
	if lines := strings.Split(below, "\n"); len(lines) != 11 {
		t.Errorf("38-col banner = %d lines, want 11", len(lines))
	}
	if w := maxLineWidth(below); w > 38 {
		t.Errorf("38-col banner width %d exceeds terminal", w)
	}

	// 37 columns exactly: compact art still fits whole.
	exact := renderBanner(37, []string{"v9.9.9"}, styleNone)
	if w := maxLineWidth(exact); w > 37 {
		t.Errorf("exact-fit banner width %d exceeds 37", w)
	}
	if !strings.Contains(exact, "v9.9.9") {
		t.Errorf("exact-fit banner missing caption:\n%s", exact)
	}

	// Below compact width: plain text wordmark, no truncated robot.
	text := renderBanner(30, wizardCaptions, styleNone)
	if strings.Contains(text, "█") {
		t.Errorf("text fallback must not contain partial art:\n%s", text)
	}
	if !strings.HasPrefix(text, "TAMK\n") || !strings.Contains(text, "v9.9.9") {
		t.Errorf("text fallback = %q, want TAMK wordmark + captions", text)
	}
}

func TestBannerStyleFor(t *testing.T) {
	env := func(pairs map[string]string) func(string) string {
		return func(key string) string { return pairs[key] }
	}
	cases := []struct {
		name    string
		enabled bool
		env     map[string]string
		want    bannerStyle
	}{
		{"pipe or opted out", false, map[string]string{"COLORTERM": "truecolor"}, styleNone},
		{"truecolor", true, map[string]string{"COLORTERM": "truecolor", "TERM": "xterm-256color"}, styleTrueColor},
		{"24bit", true, map[string]string{"COLORTERM": "24bit"}, styleTrueColor},
		{"256color", true, map[string]string{"TERM": "xterm-256color"}, style256},
		{"basic", true, map[string]string{"TERM": "xterm"}, styleBasic},
		{"no env", true, map[string]string{}, styleBasic},
	}
	for _, tc := range cases {
		if got := bannerStyleFor(tc.enabled, env(tc.env)); got != tc.want {
			t.Errorf("%s: style = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestVersionHeaderOnlyOnTerminal(t *testing.T) {
	if got := versionHeader(false, 80, styleNone, "9.9.9"); got != "" {
		t.Errorf("piped version header = %q, want empty (stable plain output)", got)
	}
	got := versionHeader(true, 80, styleNone, "9.9.9")
	if !strings.Contains(got, "█") || !strings.Contains(got, "v9.9.9") {
		t.Errorf("terminal version header missing art/version:\n%s", got)
	}
	if strings.Contains(got, "\x1b") {
		t.Error("styleNone version header contains escapes")
	}
}
