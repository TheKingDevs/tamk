package progress

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// A pipe (bytes.Buffer is not a terminal file) gets plain start and
// finish lines: no animation frames, no escape codes, ever.
func TestSpinnerPipePlainLines(t *testing.T) {
	var buf bytes.Buffer
	s := Start(&buf, "Installing openjdk-21", WithIndent("  "))
	s.SetDetail("1.0 MB")
	s.DoneMsg("JDK 21 ready")
	out := buf.String()
	if strings.Contains(out, "\033") {
		t.Errorf("pipe output contains escape codes: %q", out)
	}
	if !strings.Contains(out, "  Installing openjdk-21...\n") {
		t.Errorf("missing plain start line: %q", out)
	}
	if !strings.Contains(out, "  ✓ JDK 21 ready (") {
		t.Errorf("missing plain finish line: %q", out)
	}
}

func TestSpinnerPipeFailAndStop(t *testing.T) {
	var buf bytes.Buffer
	Start(&buf, "Downloading tools").Fail()
	if !strings.Contains(buf.String(), "✗ Downloading tools (") {
		t.Errorf("missing fail line: %q", buf.String())
	}

	buf.Reset()
	s := Start(&buf, "Installing")
	s.Stop()
	if strings.Contains(buf.String(), "✓") || strings.Contains(buf.String(), "✗") {
		t.Errorf("Stop must not print a finish line: %q", buf.String())
	}
}

// Double finish is a no-op, so deferred cleanup paths cannot print
// two finish lines.
func TestSpinnerFinishOnce(t *testing.T) {
	var buf bytes.Buffer
	s := Start(&buf, "Working")
	s.Done()
	s.Fail()
	s.Stop()
	if strings.Count(buf.String(), "✓") != 1 || strings.Contains(buf.String(), "✗") {
		t.Errorf("finish printed more than once: %q", buf.String())
	}
}

func TestFormatElapsed(t *testing.T) {
	cases := map[time.Duration]string{
		0:                       "0s",
		3 * time.Second:         "3s",
		65 * time.Second:        "1m05s",
		3725 * time.Second:      "1h02m",
		1500 * time.Millisecond: "2s",
	}
	for d, want := range cases {
		if got := formatElapsed(d); got != want {
			t.Errorf("formatElapsed(%v) = %q, want %q", d, got, want)
		}
	}
}

// Percentages come only from a known total; unknown totals show the
// measured bytes alone instead of an invented percentage.
func TestBytesDetailHonest(t *testing.T) {
	if got := BytesDetail(512, 1024); got != "512 B / 1.0 KB · 50%" {
		t.Errorf("BytesDetail(512,1024) = %q", got)
	}
	if got := BytesDetail(2048, -1); strings.Contains(got, "%") {
		t.Errorf("unknown total invented a percentage: %q", got)
	}
	if got := BytesDetail(2048, 1024); !strings.HasSuffix(got, "100%") {
		t.Errorf("over-total not capped: %q", got)
	}
}

// The wrap that fixes the wizard's mid-word break: words move whole
// to the next line, long words overflow unsplit, paragraphs keep
// their breaks.
func TestWrapTextNeverBreaksWords(t *testing.T) {
	lines := WrapText("Android and WebApp projects need a JDK 21 to generate the signing keystore.", 30)
	for _, line := range lines {
		if len([]rune(line)) > 30 {
			t.Errorf("line over width: %q", line)
		}
	}
	joined := strings.Join(lines, " ")
	if !strings.Contains(joined, "keystore.") {
		t.Errorf("keystore was split: %q", lines)
	}

	long := WrapText("run pkg install -y openjdk-21 now", 10)
	found := false
	for _, line := range long {
		if line == "openjdk-21" {
			found = true
		}
	}
	if !found {
		t.Errorf("long word not kept whole on its own line: %q", long)
	}

	paras := WrapText("one two\n\nthree", 20)
	if len(paras) != 3 || paras[1] != "" {
		t.Errorf("paragraph breaks lost: %q", paras)
	}
}
