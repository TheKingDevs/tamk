package logger

import (
	"bytes"
	"strings"
	"testing"
)

func TestWarnAndSuccessLabels(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	Init(false)
	SetOutput(&buf)
	Warn("careful")
	Success("done")
	Step("working")
	out := buf.String()
	if !strings.Contains(out, "[WARN]") || !strings.Contains(out, "careful") {
		t.Errorf("warn output = %q, want [WARN] label", out)
	}
	if !strings.Contains(out, "[ OK ]") || !strings.Contains(out, "done") {
		t.Errorf("success output = %q, want [ OK ] label", out)
	}
	if !strings.Contains(out, "[STEP]") {
		t.Errorf("step output = %q, want [STEP] label", out)
	}
	// A buffer is not a terminal: no escape codes may leak into
	// captured output, whatever stdout happens to be.
	if strings.Contains(out, "\033") {
		t.Errorf("escape codes leaked into non-terminal output: %q", out)
	}
}

func TestColorEnabled(t *testing.T) {
	lookup := func(pairs map[string]string) func(string) (string, bool) {
		return func(key string) (string, bool) {
			value, ok := pairs[key]
			return value, ok
		}
	}
	cases := []struct {
		name       string
		isTerminal bool
		env        map[string]string
		want       bool
	}{
		{"terminal", true, map[string]string{"TERM": "xterm-256color"}, true},
		{"pipe", false, map[string]string{"TERM": "xterm-256color"}, false},
		{"NO_COLOR set", true, map[string]string{"NO_COLOR": "1"}, false},
		{"NO_COLOR empty still opts out", true, map[string]string{"NO_COLOR": ""}, false},
		{"TERM=dumb", true, map[string]string{"TERM": "dumb"}, false},
	}
	for _, tc := range cases {
		if got := colorEnabled(tc.isTerminal, lookup(tc.env)); got != tc.want {
			t.Errorf("%s: colorEnabled = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestVerboseReflectsInit(t *testing.T) {
	defer Init(false)
	Init(false)
	if Verbose() {
		t.Error("Verbose() = true after Init(false)")
	}
	Init(true)
	if !Verbose() {
		t.Error("Verbose() = false after Init(true)")
	}
	SetLevel("INFO")
	if Verbose() {
		t.Error("Verbose() = true after SetLevel(INFO)")
	}
	SetLevel("DEBUG")
	if !Verbose() {
		t.Error("Verbose() = false after SetLevel(DEBUG)")
	}
}
