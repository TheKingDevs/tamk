package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateURL(t *testing.T) {
	for _, u := range []string{"https://example.com/x.jar", "http://127.0.0.1:8080/x", "http://localhost/x"} {
		if err := ValidateURL(u); err != nil {
			t.Errorf("ValidateURL(%q) = %v, want nil", u, err)
		}
	}
	for _, u := range []string{"http://example.com/x.jar", "ftp://example.com/x", "javascript:alert(1)", "not a url"} {
		if err := ValidateURL(u); err == nil {
			t.Errorf("ValidateURL(%q) = nil, want error", u)
		}
	}
}

func TestToFile_StatusAndLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(strings.Repeat("a", 100)))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "out.bin")
	if err := ToFile(context.Background(), srv.URL+"/missing", dest, 1024); err == nil {
		t.Error("404 download succeeded")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Error("failed download left a file behind")
	}
	if err := ToFile(context.Background(), srv.URL+"/big", dest, 10); err == nil {
		t.Error("oversized download succeeded")
	}
	if err := ToFile(context.Background(), srv.URL+"/ok", dest, 1024); err != nil {
		t.Fatalf("valid download failed: %v", err)
	}
	data, err := os.ReadFile(dest)
	if err != nil || len(data) != 100 {
		t.Errorf("downloaded %d bytes, err %v", len(data), err)
	}
}

// Regression: the progress writer must wrap the hashing sink, not
// bypass it. With progress attached, a verified download used to
// hash zero bytes and refuse every pinned tool archive.
func TestToFileVerifiedWithProgress(t *testing.T) {
	payload := []byte(strings.Repeat("tamk", 4096))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "tool.zip")
	var lastWritten int64
	err := ToFileVerifiedWithProgress(context.Background(), srv.URL+"/tool.zip", dest, 1<<20,
		hex.EncodeToString(func() []byte { sum := sha256.Sum256(payload); return sum[:] }()), func(written, total int64) { lastWritten = written })
	if err != nil {
		t.Fatalf("verified download with progress failed: %v", err)
	}
	if lastWritten != int64(len(payload)) {
		t.Errorf("progress reported %d bytes, want %d", lastWritten, len(payload))
	}
	data, err := os.ReadFile(dest)
	if err != nil || len(data) != len(payload) {
		t.Errorf("downloaded %d bytes, err %v", len(data), err)
	}

	// A wrong pin refuses and leaves the previous file untouched.
	if err := ToFileVerifiedWithProgress(context.Background(), srv.URL+"/tool.zip", dest, 1<<20,
		strings.Repeat("0", 64), func(written, total int64) {}); err == nil {
		t.Error("checksum mismatch was accepted")
	}
	data, err = os.ReadFile(dest)
	if err != nil || len(data) != len(payload) {
		t.Errorf("refused download clobbered destination: %d bytes, err %v", len(data), err)
	}
}
