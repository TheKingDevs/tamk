package download

import (
	"context"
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
