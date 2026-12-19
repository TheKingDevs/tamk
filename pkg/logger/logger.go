// Package logger provides the terminal logging helpers.
package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"

	"golang.org/x/term"
)

type Level slog.Level

const (
	LevelDebug Level = Level(slog.LevelDebug)
	LevelInfo  Level = Level(slog.LevelInfo)
	LevelWarn  Level = Level(slog.LevelWarn)
	LevelError Level = Level(slog.LevelError)
	// Custom levels sit between Info (0) and Warn (4); Success must
	// not reuse 4, which is slog.LevelWarn and would render warnings
	// as successes.
	LevelStep    Level = Level(slog.Level(2))
	LevelSuccess Level = Level(slog.Level(3))
)

var programLevel = new(slog.LevelVar)

func Init(verbose bool) {
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	programLevel.Set(level)

	handler := &consoleHandler{
		level: programLevel,
		w:     os.Stderr,
		color: colorEnabled(term.IsTerminal(int(os.Stderr.Fd())), os.LookupEnv),
	}
	slog.SetDefault(slog.New(handler))
}

func SetOutput(w io.Writer) {
	handler := &consoleHandler{
		level: programLevel,
		w:     w,
		color: writerColorEnabled(w),
	}
	slog.SetDefault(slog.New(handler))
}

// Verbose reports whether detailed (debug) logging is on, via
// -V/--verbose. Normal output stays clean and human; tool names,
// versions, paths and other backstage detail belong behind it.
func Verbose() bool {
	return programLevel.Level() <= slog.LevelDebug
}

func SetLevel(level string) {
	switch level {
	case "DEBUG":
		programLevel.Set(slog.LevelDebug)
	case "INFO":
		programLevel.Set(slog.LevelInfo)
	case "WARN":
		programLevel.Set(slog.LevelWarn)
	case "ERROR":
		programLevel.Set(slog.LevelError)
	}
}

func Debug(msg string, args ...any) {
	slog.Debug(msg, args...)
}

func Info(msg string, args ...any) {
	slog.Info(msg, args...)
}

func Step(msg string, args ...any) {
	slog.Log(context.Background(), slog.Level(2), msg, args...)
}

func Success(msg string, args ...any) {
	slog.Log(context.Background(), slog.Level(3), msg, args...)
}

func Warn(msg string, args ...any) {
	slog.Warn(msg, args...)
}

func Error(msg string, args ...any) {
	slog.Error(msg, args...)
}

const (
	AnsiReset  = "\033[0m"
	AnsiBold   = "\033[1m"
	AnsiDim    = "\033[2m"
	AnsiCyan   = "\033[36m"
	AnsiGreen  = "\033[32m"
	AnsiYellow = "\033[33m"
	AnsiRed    = "\033[31m"
	AnsiGray   = "\033[90m"
	AnsiBlue   = "\033[34m"
	AnsiPurple = "\033[35m"
)

// ColorEnabled reports whether ANSI color may be written to stdout:
// only on a real terminal, never into a pipe or log file, and never
// when the user opted out with NO_COLOR or a dumb terminal. Every
// surface that paints output (banner, shell prompt, separators)
// decides through here so escapes cannot leak into redirected output.
func ColorEnabled() bool {
	return colorEnabled(term.IsTerminal(int(os.Stdout.Fd())), os.LookupEnv)
}

func colorEnabled(isTerminal bool, lookupEnv func(string) (string, bool)) bool {
	if _, optedOut := lookupEnv("NO_COLOR"); optedOut {
		return false
	}
	if termName, _ := lookupEnv("TERM"); termName == "dumb" {
		return false
	}
	return isTerminal
}

type consoleHandler struct {
	level *slog.LevelVar
	w     io.Writer
	// color is decided for this handler's own stream: log lines go
	// to stderr, so a piped stderr (or NO_COLOR, or TERM=dumb) must
	// not collect escape codes just because stdout is a terminal.
	color bool
	mu    sync.Mutex
}

// writerColorEnabled reports whether w may carry ANSI color: only a
// real terminal file, never a pipe, buffer or log file.
func writerColorEnabled(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && colorEnabled(term.IsTerminal(int(f.Fd())), os.LookupEnv)
}

func (h *consoleHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level.Level()
}

func (h *consoleHandler) Handle(_ context.Context, r slog.Record) error {
	level := r.Level
	var label string
	var color string

	switch {
	case level == slog.Level(3):
		label = " OK "
		color = AnsiGreen
	case level == slog.Level(2):
		label = "STEP"
		color = AnsiCyan
	case level >= slog.LevelError:
		label = "ERROR"
		color = AnsiRed
	case level >= slog.LevelWarn:
		label = "WARN"
		color = AnsiYellow
	case level >= slog.LevelInfo:
		label = "INFO"
		color = AnsiBlue
	default:
		label = "DEBUG"
		color = AnsiGray
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.color {
		fmt.Fprintf(h.w, "%s[%s]%s %s", color, label, AnsiReset, r.Message)
	} else {
		fmt.Fprintf(h.w, "[%s] %s", label, r.Message)
	}

	r.Attrs(func(a slog.Attr) bool {
		if a.Value.Kind() != slog.KindGroup {
			fmt.Fprintf(h.w, " %s=%v", a.Key, a.Value.Any())
		}
		return true
	})

	fmt.Fprintln(h.w)
	return nil
}

func (h *consoleHandler) WithAttrs(_ []slog.Attr) slog.Handler {
	return h
}

func (h *consoleHandler) WithGroup(_ string) slog.Handler {
	return h
}
