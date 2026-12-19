package cli

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/TheKingDevs/tamk/pkg/logger"
)

// errPromptCanceled is returned when the user cancels a secret
// prompt with Ctrl+C (or Ctrl+D on an empty entry). It is distinct
// from errInputClosed so callers can say "canceled" instead of
// treating it as a missing password.
var errPromptCanceled = errors.New("canceled")

// askSecret is the one keystore-password prompt every command uses
// (create wizard, build, dev, and the interactive shell's build and
// dev). On a real terminal the entry is masked: one asterisk per
// character typed, backspace removes the asterisk and the
// character, pasted text works, Enter confirms and Ctrl+C cancels
// cleanly. The password itself is never echoed, logged or put in
// argv. Without a terminal on both sides the behavior is unchanged:
// a plain prompt and one line read from stdin.
func askSecret(question string) (string, error) {
	if !logger.ColorEnabled() {
		_, _ = os.Stdout.WriteString("  " + question + " ❯ ")
	} else {
		prompt := logger.AnsiYellow + logger.AnsiBold + question + logger.AnsiReset +
			" " + logger.AnsiYellow + "❯" + logger.AnsiReset + " "
		_, _ = os.Stdout.WriteString(clr + "  " + prompt)
	}

	if !term.IsTerminal(int(os.Stdin.Fd())) {
		input, err := readLine()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(input), nil
	}
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		// Stdin is a terminal but the asterisks would land in a
		// pipe or log file: keep the fully hidden entry instead.
		secret, err := term.ReadPassword(int(os.Stdin.Fd()))
		if err != nil {
			return "", errInputClosed
		}
		return strings.TrimSpace(string(secret)), nil
	}

	// Bytes an earlier prompt already buffered (the user pasted
	// several answers at once) belong to this prompt first, and
	// anything pasted after the password's Enter belongs to the
	// next prompt: neither may be dropped when switching between
	// the buffered reader and raw terminal reads.
	var initial []byte
	if buffered := stdinReader.Buffered(); buffered > 0 {
		initial, _ = stdinReader.Peek(buffered)
		initial = append([]byte(nil), initial...)
		_, _ = stdinReader.Discard(buffered)
	}

	oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		secret, readErr := term.ReadPassword(int(os.Stdin.Fd()))
		_, _ = os.Stdout.WriteString("\n")
		if readErr != nil {
			return "", errInputClosed
		}
		return strings.TrimSpace(string(secret)), nil
	}
	secret, leftover, readErr := readMaskedSecret(os.Stdin, os.Stdout, initial)
	_ = term.Restore(int(os.Stdin.Fd()), oldState)
	if len(leftover) > 0 {
		stdinReader = bufio.NewReader(io.MultiReader(bytes.NewReader(leftover), os.Stdin))
	}
	if errors.Is(readErr, errPromptCanceled) {
		// Raw mode swallowed the Ctrl+C that would normally raise
		// SIGINT; raise it now that the terminal is restored, so
		// the command's context cancels exactly as it would for a
		// Ctrl+C anywhere else (dev stops, the shell returns, the
		// wizard aborts) instead of the prompt silently counting
		// as an empty password.
		if process, findErr := os.FindProcess(os.Getpid()); findErr == nil {
			_ = process.Signal(os.Interrupt)
		}
		return "", errPromptCanceled
	}
	if readErr != nil {
		return "", readErr
	}
	return strings.TrimSpace(secret), nil
}

// readMaskedSecret reads one secret from in, echoing one asterisk
// per character to out. It is the pure state machine behind
// askSecret's raw-terminal mode, separated so typing, backspace,
// paste and cancellation are testable without a terminal.
//
// initial holds bytes already read from the terminal (paste-ahead);
// bytes after the confirming Enter are returned as leftover for the
// next prompt. Enter (\r or \n) confirms, backspace (DEL or BS)
// removes the last character and its asterisk, Ctrl+U clears the
// entry, Ctrl+C cancels with errPromptCanceled, Ctrl+D on an empty
// entry ends input, and escape sequences (arrow keys, bracketed
// paste markers) never enter the secret.
func readMaskedSecret(in io.Reader, out io.Writer, initial []byte) (secret string, leftover []byte, err error) {
	// One chunk per character so backspace removes exactly the
	// character that produced one asterisk, multi-byte included.
	var chars [][]byte
	queue := append([]byte(nil), initial...)
	chunk := make([]byte, 64)
	inBracketedPaste := false

	erase := func(n int) {
		for i := 0; i < n; i++ {
			_, _ = io.WriteString(out, "\b \b")
		}
	}
	finish := func() (string, []byte, error) {
		_, _ = io.WriteString(out, "\r\n")
		var b bytes.Buffer
		for _, c := range chars {
			b.Write(c)
		}
		return b.String(), queue, nil
	}

	for {
		if len(queue) == 0 {
			n, readErr := in.Read(chunk)
			if n > 0 {
				queue = append(queue, chunk[:n]...)
			}
			if readErr != nil {
				if len(queue) == 0 {
					_, _ = io.WriteString(out, "\r\n")
					return "", nil, errInputClosed
				}
				// Process what arrived first; the close is reported
				// on the next pass if no Enter was in it.
			}
			if n == 0 && readErr == nil {
				continue
			}
			if len(queue) == 0 {
				continue
			}
		}

		b := queue[0]
		switch {
		case b == '\r' || b == '\n':
			if inBracketedPaste {
				// A newline inside a bracketed paste is paste
				// content, not the confirming Enter.
				queue = queue[1:]
				continue
			}
			// A pasted CRLF is one Enter, not an empty next answer.
			queue = queue[1:]
			if b == '\r' && len(queue) > 0 && queue[0] == '\n' {
				queue = queue[1:]
			}
			return finish()
		case b == 0x03: // Ctrl+C
			_, _ = io.WriteString(out, "^C\r\n")
			return "", nil, errPromptCanceled
		case b == 0x04: // Ctrl+D
			queue = queue[1:]
			if len(chars) == 0 {
				_, _ = io.WriteString(out, "\r\n")
				return "", nil, errInputClosed
			}
		case b == 0x7f || b == 0x08: // Backspace
			queue = queue[1:]
			if len(chars) > 0 {
				chars = chars[:len(chars)-1]
				erase(1)
			}
		case b == 0x15: // Ctrl+U clears the entry
			queue = queue[1:]
			erase(len(chars))
			chars = nil
		case b == 0x1b: // Escape sequence: consume it, never store it
			consumed, paste, complete := consumeEscape(queue)
			if !complete {
				// The rest of the sequence is still in flight;
				// read more before deciding.
				n, readErr := in.Read(chunk)
				if n > 0 {
					queue = append(queue, chunk[:n]...)
					continue
				}
				if readErr != nil {
					_, _ = io.WriteString(out, "\r\n")
					return "", nil, errInputClosed
				}
				continue
			}
			queue = queue[consumed:]
			if paste != nil {
				inBracketedPaste = *paste
			}
		case b < 0x20:
			// Other control characters (Tab included) are not
			// password characters here.
			queue = queue[1:]
		default:
			// One rune per asterisk. Wait for the rest of a
			// multi-byte rune split across reads; an invalid byte
			// is stored as-is so no pasted byte is silently lost.
			if b >= 0x80 && !utf8.FullRune(queue) && len(queue) < utf8.UTFMax {
				n, readErr := in.Read(chunk)
				if n > 0 {
					queue = append(queue, chunk[:n]...)
					continue
				}
				if readErr != nil && len(queue) == 0 {
					_, _ = io.WriteString(out, "\r\n")
					return "", nil, errInputClosed
				}
				// Fall through and store what we have.
			}
			_, size := utf8.DecodeRune(queue)
			if size <= 0 {
				size = 1
			}
			if size > len(queue) {
				size = len(queue)
			}
			char := append([]byte(nil), queue[:size]...)
			queue = queue[size:]
			chars = append(chars, char)
			_, _ = io.WriteString(out, "*")
		}
	}
}

// consumeEscape parses one escape sequence at the head of queue:
// CSI sequences (ESC [ ... final byte, including the bracketed
// paste markers ESC [ 200 ~ and ESC [ 201 ~), SS3 sequences
// (ESC O x) and a lone ESC. complete is false when the sequence is
// split across reads and more bytes are needed. paste is non-nil
// only for the bracketed-paste start/end markers.
func consumeEscape(queue []byte) (consumed int, paste *bool, complete bool) {
	if len(queue) < 2 {
		return 0, nil, false
	}
	switch queue[1] {
	case '[':
		for i := 2; i < len(queue); i++ {
			if queue[i] >= 0x40 && queue[i] <= 0x7e {
				seq := string(queue[:i+1])
				switch seq {
				case "\x1b[200~":
					start := true
					return i + 1, &start, true
				case "\x1b[201~":
					end := false
					return i + 1, &end, true
				}
				return i + 1, nil, true
			}
		}
		return 0, nil, false
	case 'O':
		if len(queue) < 3 {
			return 0, nil, false
		}
		return 3, nil, true
	default:
		return 2, nil, true
	}
}
