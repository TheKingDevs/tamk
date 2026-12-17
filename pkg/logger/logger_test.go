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
}
