// Package download provides the single hardened download path used for
// SDKs, tools and libraries: HTTPS only (loopback HTTP allowed for local
// development), status checked, size limited, redirects cannot downgrade
// to plain HTTP, and files land via temp file + rename so an interrupted
// download never leaves a truncated artifact that later looks cached.
package download

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// HTTPError reports a non-200 response so callers can distinguish a
// missing artifact (404, try the next repository) from a real failure.
type HTTPError struct {
	StatusCode int
	URL        string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("download failed: HTTP %d from %s", e.StatusCode, e.URL)
}

var client = &http.Client{
	Timeout: 10 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many redirects")
		}
		return ValidateURL(req.URL.String())
	},
}

// ValidateURL accepts HTTPS URLs, plus HTTP on loopback for local testing.
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid download URL %q", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("refusing non-HTTPS download URL %q", raw)
}

func get(ctx context.Context, rawURL string) (*http.Response, error) {
	if err := ValidateURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, &HTTPError{StatusCode: resp.StatusCode, URL: rawURL}
	}
	return resp, nil
}

// Fetch downloads at most limit bytes into memory.
func Fetch(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	resp, err := get(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download from %s exceeds %d bytes", rawURL, limit)
	}
	return data, nil
}

// ToFile downloads at most limit bytes to destPath atomically.
func ToFile(ctx context.Context, rawURL, destPath string, limit int64) error {
	return ToFileWithProgress(ctx, rawURL, destPath, limit, nil)
}

// ToFileWithProgress is ToFile plus a measured-progress callback:
// onProgress receives the real bytes written so far and the total
// from Content-Length (-1 when the server does not declare one, in
// which case callers must not invent a percentage). The callback is
// throttled to at most one call per 100ms plus a final call, so it
// can drive a spinner directly.
func ToFileWithProgress(ctx context.Context, rawURL, destPath string, limit int64, onProgress func(written, total int64)) error {
	resp, err := get(ctx, rawURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tamk-download-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	var sink io.Writer = tmp
	if onProgress != nil {
		sink = &progressWriter{w: tmp, total: resp.ContentLength, report: onProgress}
	}
	written, err := io.Copy(sink, io.LimitReader(resp.Body, limit+1))
	if onProgress != nil && err == nil {
		onProgress(written, resp.ContentLength)
	}
	if err != nil {
		tmp.Close()
		return err
	}
	if written > limit {
		tmp.Close()
		return fmt.Errorf("download from %s exceeds %d bytes", rawURL, limit)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, destPath)
}

// progressWriter counts bytes through to the destination file and
// reports them, throttled, to the progress callback.
type progressWriter struct {
	w       io.Writer
	total   int64
	report  func(written, total int64)
	written int64
	last    time.Time
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.written += int64(n)
	if time.Since(p.last) >= 100*time.Millisecond {
		p.last = time.Now()
		p.report(p.written, p.total)
	}
	return n, err
}
