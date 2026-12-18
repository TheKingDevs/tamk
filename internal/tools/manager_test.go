package tools

import (
	"path/filepath"
	"testing"
)

// The tool manager must not re-derive a state root: callers pass the
// ToolsDir derived from config.Config.TAMKHome, so tools always share
// the one state directory with everything else.
func TestNewUsesProvidedToolsDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tools")
	m := New(Config{ToolsDir: dir})
	if m.ToolsDir() != dir {
		t.Errorf("ToolsDir() = %q, want %q", m.ToolsDir(), dir)
	}
}

func TestNewRequiresToolsDir(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("New without ToolsDir did not panic")
		}
	}()
	_ = New(Config{})
}
