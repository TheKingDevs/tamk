package cli

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// chunkReader delivers its bytes in fixed-size pieces so paste and
// multi-byte characters split across reads are exercised, not just
// one convenient buffer.
type chunkReader struct {
	data []byte
	size int
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := r.size
	if n > len(r.data) {
		n = len(r.data)
	}
	if n > len(p) {
		n = len(p)
	}
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func TestReadMaskedSecret(t *testing.T) {
	cases := []struct {
		name       string
		input      string
		initial    string
		chunk      int
		wantSecret string
		wantEcho   string
		wantLeft   string
		wantErr    error
	}{
		{
			name: "typing shows one asterisk per character", input: "secret1\r",
			wantSecret: "secret1", wantEcho: "*******\r\n",
		},
		{
			name: "backspace removes asterisk and character", input: "secreX\x7ft1\n",
			wantSecret: "secret1", wantEcho: "******\b \b**\r\n",
		},
		{
			name: "backspace on empty entry does nothing", input: "\x7f\x08ab\r",
			wantSecret: "ab", wantEcho: "**\r\n",
		},
		{
			name: "paste in one chunk", input: "pasted-password\r\nnext answer\n",
			wantSecret: "pasted-password", wantEcho: "***************\r\n",
			wantLeft: "next answer\n",
		},
		{
			name: "paste-ahead bytes come first", input: "word\r", initial: "pass",
			wantSecret: "password", wantEcho: "********\r\n",
		},
		{
			name: "unicode is one asterisk per character", input: "senhão🔑\r", chunk: 1,
			wantSecret: "senhão🔑", wantEcho: "*******\r\n",
		},
		{
			name: "unicode backspace removes the whole character", input: "ab🔑\x7fc\r", chunk: 2,
			wantSecret: "abc", wantEcho: "***\b \b*\r\n",
		},
		{
			name: "ctrl-u clears the entry", input: "wrong\x15right\r",
			wantSecret: "right", wantEcho: "*****\b \b\b \b\b \b\b \b\b \b*****\r\n",
		},
		{
			name: "ctrl-c cancels", input: "sec\x03",
			wantEcho: "***^C\r\n", wantErr: errPromptCanceled,
		},
		{
			name: "ctrl-d on empty entry ends input", input: "\x04",
			wantEcho: "\r\n", wantErr: errInputClosed,
		},
		{
			name: "closed input without enter", input: "sec",
			wantEcho: "***\r\n", wantErr: errInputClosed,
		},
		{
			name: "arrow keys never enter the secret", input: "ab\x1b[D\x1b[Ac\r", chunk: 1,
			wantSecret: "abc", wantEcho: "***\r\n",
		},
		{
			name:  "bracketed paste newline is content, enter after confirms",
			input: "\x1b[200~pasted\npassword\x1b[201~\r",
			// The pasted newline is stripped, not a submit.
			wantSecret: "pastedpassword", wantEcho: "**************\r\n",
		},
		{
			name: "tab and other controls are ignored", input: "a\tb\x01c\r",
			wantSecret: "abc", wantEcho: "***\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chunk := tc.chunk
			if chunk == 0 {
				chunk = 64
			}
			var echo bytes.Buffer
			secret, leftover, err := readMaskedSecret(
				&chunkReader{data: []byte(tc.input), size: chunk},
				&echo, []byte(tc.initial))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if secret != tc.wantSecret {
				t.Errorf("secret = %q, want %q", secret, tc.wantSecret)
			}
			if echo.String() != tc.wantEcho {
				t.Errorf("echo = %q, want %q", echo.String(), tc.wantEcho)
			}
			if string(leftover) != tc.wantLeft {
				t.Errorf("leftover = %q, want %q", leftover, tc.wantLeft)
			}
			// The echo must never contain the secret itself.
			if tc.wantSecret != "" && strings.Contains(echo.String(), tc.wantSecret) {
				t.Errorf("echo %q leaks the secret", echo.String())
			}
		})
	}
}
