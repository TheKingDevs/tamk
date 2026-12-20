package usecase

import (
	"bytes"
	"log/slog"
	"os"
	"testing"

	"github.com/TheKingDevs/tamk/pkg/logger"
)

// captureLog redirects the structured log into a buffer at the
// given verbosity, restoring the normal stream afterwards. The
// logger package deliberately exports no output setter; tests
// capture through slog, which is what the logger writes through.
func captureLog(t *testing.T, verbose bool) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	logger.Init(verbose)
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { logger.Init(false) })
	return &buf
}

// TestMain points TAMK_HOME at an empty temporary directory for the
// whole package. It used to point at the repository root, which made
// every test pass only because templates and the library catalog were
// read from the checkout; that masked the installed binary failing
// when it was copied somewhere on its own. Templates and the catalog
// are embedded now, and the suite must keep proving it from an empty
// state directory.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "tamk-usecase-home-*")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("TAMK_HOME", home); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
