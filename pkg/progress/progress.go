// Package progress provides the single text-loading component used
// wherever tamk waits on something slow: package installs, tool and
// library downloads, dependency resolution, long build stages and
// self-update.
//
// The spinner is deliberately honest. It shows what is happening and
// how long it has really taken; a percentage only ever appears when
// the caller feeds it real progress (bytes downloaded, artifacts
// fetched) through SetDetail. Nothing here invents progress.
//
// On a real terminal the spinner animates in place on one line. In a
// pipe, a log file, NO_COLOR or TERM=dumb there is no animation and
// no escape code: a plain start line and a plain finish line, so
// captured output stays readable.
package progress

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

// ASCII frames on purpose: braille spinner glyphs render as tofu
// boxes in fonts without braille coverage (common on phones), and
// a loading indicator must never look broken on the target device.
var frames = []string{"|", "/", "-", `\`}

const (
	ansiReset = "\033[0m"
	ansiCyan  = "\033[36m"
	ansiGreen = "\033[32m"
	ansiRed   = "\033[31m"
	ansiGray  = "\033[90m"
	ansiBold  = "\033[1m"
	clearLine = "\r\033[2K"
)

// Spinner is one running loading indicator. The zero value is not
// usable; call Start. All methods are safe for concurrent use, so
// parallel workers can report real progress through SetDetail.
type Spinner struct {
	w        io.Writer
	label    string
	indent   string
	animated bool
	width    int
	start    time.Time

	mu     sync.Mutex
	detail string
	done   bool
	stopCh chan struct{}
	wg     sync.WaitGroup
}

// Option customizes a Spinner.
type Option func(*Spinner)

// WithIndent prefixes every line (the wizard indents its UI by two
// spaces; log-style callers use none).
func WithIndent(indent string) Option {
	return func(s *Spinner) { s.indent = indent }
}

// Start begins a loading indicator for label on w and returns it.
// Call exactly one of Done, Fail or Stop when the work ends.
func Start(w io.Writer, label string, opts ...Option) *Spinner {
	s := &Spinner{w: w, label: label, start: time.Now(), stopCh: make(chan struct{})}
	for _, opt := range opts {
		opt(s)
	}
	s.animated, s.width = animationFor(w)
	if !s.animated {
		fmt.Fprintf(w, "%s%s...\n", s.indent, label)
		return s
	}
	s.wg.Add(1)
	go s.animate()
	return s
}

// animationFor decides whether w may carry an in-place animation:
// only a real terminal, never a pipe or log, and never when the
// user opted out of color/escapes with NO_COLOR or TERM=dumb. The
// returned width caps the line so it never wraps (a wrapped spinner
// line cannot be cleared cleanly).
func animationFor(w io.Writer) (bool, int) {
	f, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return false, 0
	}
	if _, optedOut := os.LookupEnv("NO_COLOR"); optedOut {
		return false, 0
	}
	if os.Getenv("TERM") == "dumb" {
		return false, 0
	}
	width, _, err := term.GetSize(int(f.Fd()))
	if err != nil || width <= 0 {
		width = 80
	}
	return true, width
}

func (s *Spinner) animate() {
	defer s.wg.Done()
	ticker := time.NewTicker(90 * time.Millisecond)
	defer ticker.Stop()
	frame := 0
	s.render(frames[0])
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			frame = (frame + 1) % len(frames)
			s.render(frames[frame])
		}
	}
}

func (s *Spinner) render(frame string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}
	line := s.indent + ansiCyan + frame + ansiReset + " " + s.label
	plain := s.indent + frame + " " + s.label
	if s.detail != "" {
		line += ansiGray + " · " + s.detail + ansiReset
		plain += " · " + s.detail
	}
	elapsed := " · " + formatElapsed(time.Since(s.start))
	line += ansiGray + elapsed + ansiReset
	plain += elapsed
	if s.width > 0 && utf8.RuneCountInString(plain) > s.width {
		// Truncate the plain layout first, then repaint simply:
		// a too-long label loses its tail, never wraps.
		runes := []rune(plain)
		line = s.indent + ansiCyan + frame + ansiReset + " " +
			string(runes[utf8.RuneCountInString(s.indent)+2:s.width-1]) + "…"
	}
	_, _ = fmt.Fprint(s.w, clearLine+line)
}

// SetDetail replaces the real-progress detail shown next to the
// label (for example "12.3 MB / 45.6 MB · 27%" or "3/64"). Pass an
// empty string to clear it. Only feed it measured progress.
func (s *Spinner) SetDetail(detail string) {
	s.mu.Lock()
	s.detail = detail
	s.mu.Unlock()
}

// Elapsed reports how long the spinner has been running.
func (s *Spinner) Elapsed() time.Duration {
	return time.Since(s.start)
}

// Done finishes with a clean success line: "✓ label (12s)".
func (s *Spinner) Done() { s.finish(true, s.label) }

// DoneMsg finishes with a clean success line carrying msg instead
// of the label: "✓ msg (12s)".
func (s *Spinner) DoneMsg(msg string) { s.finish(true, msg) }

// Fail finishes with a failure line: "✗ label (12s)". The caller is
// responsible for showing the actual error after it.
func (s *Spinner) Fail() { s.finish(false, s.label) }

// FailMsg finishes with a failure line carrying msg.
func (s *Spinner) FailMsg(msg string) { s.finish(false, msg) }

// Stop clears the animation without printing a finish line, for
// interruptions where the caller prints its own explanation.
func (s *Spinner) Stop() {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return
	}
	s.done = true
	s.mu.Unlock()
	if s.animated {
		close(s.stopCh)
		s.wg.Wait()
		_, _ = fmt.Fprint(s.w, clearLine)
	}
}

func (s *Spinner) finish(ok bool, msg string) {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return
	}
	s.done = true
	s.mu.Unlock()
	elapsed := formatElapsed(time.Since(s.start))
	if s.animated {
		close(s.stopCh)
		s.wg.Wait()
		mark, color := "✓", ansiGreen
		if !ok {
			mark, color = "✗", ansiRed
		}
		fmt.Fprintf(s.w, "%s%s%s%s%s %s %s(%s)%s\n",
			clearLine, s.indent, color, ansiBold, mark, msg, ansiGray, elapsed, ansiReset)
		return
	}
	mark := "✓"
	if !ok {
		mark = "✗"
	}
	fmt.Fprintf(s.w, "%s%s %s (%s)\n", s.indent, mark, msg, elapsed)
}

// formatElapsed renders a real elapsed duration compactly: "3s",
// "1m05s", "1h02m". Sub-second work still reads "0s" — honest, and
// the finish line only appears after real work anyway.
func formatElapsed(d time.Duration) string {
	seconds := int(d.Round(time.Second).Seconds())
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	default:
		return fmt.Sprintf("%dh%02dm", seconds/3600, (seconds%3600)/60)
	}
}

// FormatBytes renders a byte count for progress details.
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// BytesDetail builds a real-progress detail from measured bytes.
// The percentage appears only when the total is actually known.
func BytesDetail(written, total int64) string {
	if total > 0 {
		pct := written * 100 / total
		if pct > 100 {
			pct = 100
		}
		return fmt.Sprintf("%s / %s · %d%%", FormatBytes(written), FormatBytes(total), pct)
	}
	return FormatBytes(written)
}

// WrapText word-wraps text to width columns without ever breaking a
// word in the middle: a word longer than the width gets its own
// line and overflows rather than splitting (the wizard's old
// "keyst/ore" break). Existing newlines are preserved as paragraph
// breaks. Used by the install-offer block and anywhere else prose
// must respect a phone-width terminal.
func WrapText(text string, width int) []string {
	if width < 8 {
		width = 8
	}
	var lines []string
	for _, paragraph := range strings.Split(text, "\n") {
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		current := words[0]
		for _, word := range words[1:] {
			if utf8.RuneCountInString(current)+1+utf8.RuneCountInString(word) > width {
				lines = append(lines, current)
				current = word
			} else {
				current += " " + word
			}
		}
		lines = append(lines, current)
	}
	return lines
}

// Run executes fn behind a spinner labeled label, finishing with a
// success or failure line. It is the one-line form for long
// operations with no measurable progress: the elapsed time shown is
// real, and no percentage is invented.
func Run(w io.Writer, label string, fn func() error, opts ...Option) error {
	s := Start(w, label, opts...)
	if err := fn(); err != nil {
		s.Fail()
		return err
	}
	s.Done()
	return nil
}

// RunBytes is Run for downloads: fn receives a report callback for
// the real bytes written and total (total <= 0 when unknown), which
// becomes the spinner detail. Wire it straight to
// download.ToFileWithProgress.
func RunBytes(w io.Writer, label string, fn func(report func(written, total int64)) error, opts ...Option) error {
	s := Start(w, label, opts...)
	report := func(written, total int64) {
		s.SetDetail(BytesDetail(written, total))
	}
	if err := fn(report); err != nil {
		s.Fail()
		return err
	}
	s.Done()
	return nil
}
