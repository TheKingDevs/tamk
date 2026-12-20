package usecase

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstallServe_RequiresToken(t *testing.T) {
	dir := t.TempDir()
	apk := filepath.Join(dir, "app-release.apk")
	if err := os.WriteFile(apk, []byte("fake-apk"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, err := NewInstallUseCase(nil).Serve(ctx, dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(out.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := parsed.Query().Get("t")
	if token == "" {
		t.Fatal("install URL carries no token")
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", out.Port)
	client := &http.Client{Timeout: 5 * time.Second}

	resp, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("page without token = %d, want 403", resp.StatusCode)
	}

	resp, err = client.Get(base + "/app-release.apk")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("download without token = %d, want 403", resp.StatusCode)
	}

	resp, err = client.Get(base + "/app-release.apk?t=" + token)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "fake-apk" {
		t.Errorf("download with token = %d %q, want 200 fake-apk", resp.StatusCode, body)
	}
}

// startInstallServer serves dir with a fake APK and returns the base
// URL and session token.
func startInstallServer(t *testing.T, dir string) (string, string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	out, err := NewInstallUseCase(nil).Serve(ctx, dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(out.URL)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("http://127.0.0.1:%d", out.Port), parsed.Query().Get("t")
}

func getInstall(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func TestInstallPage_ServedWithHeadersAndData(t *testing.T) {
	dir := t.TempDir()
	apkBytes := []byte("fake-apk-bytes")
	if err := os.WriteFile(filepath.Join(dir, "MeuApp-release.apk"), apkBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	config := `{"name":"MeuApp","version":"1.2.3"}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	base, token := startInstallServer(t, dir)

	resp, body := getInstall(t, base+"/?t="+token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("page Content-Type = %q", ct)
	}
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "no-store",
		"Referrer-Policy":        "no-referrer",
		"X-Frame-Options":        "DENY",
	} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	csp := resp.Header.Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'none'", "style-src 'self'", "script-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("CSP %q missing %q", csp, directive)
		}
	}
	// Placeholders substituted: name, version, size, file, download.
	for _, want := range []string{"MeuApp", "1.2.3", "14 B", "MeuApp-release.apk", "/MeuApp-release.apk?t=" + token, "/assets/install.css?t=" + token, "/assets/install.js?t=" + token} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(body, "{{") {
		t.Error("page leaks an unsubstituted template placeholder")
	}
	// No internal path and no external network reference.
	if strings.Contains(body, dir) {
		t.Error("page leaks the project directory path")
	}
	// The favicon's SVG xmlns is a namespace name, not a fetch; what
	// must never appear is an external src/href.
	for _, external := range []string{`src="http`, `href="http`, `src="//`, `href="//`} {
		if strings.Contains(body, external) {
			t.Errorf("page references external network %q", external)
		}
	}

	// Assets are token-gated too, with their own content types.
	for path, wantCT := range map[string]string{
		"/assets/install.css": "text/css; charset=utf-8",
		"/assets/install.js":  "text/javascript; charset=utf-8",
	} {
		resp, _ := getInstall(t, base+path)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s without token = %d, want 403", path, resp.StatusCode)
		}
		resp, asset := getInstall(t, base+path+"?t="+token)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s with token = %d, want 200", path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != wantCT {
			t.Errorf("%s Content-Type = %q, want %q", path, ct, wantCT)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s missing nosniff", path)
		}
		if strings.Contains(asset, "url(") || strings.Contains(asset, "@import") || strings.Contains(asset, "fetch(") {
			t.Errorf("%s references external network", path)
		}
	}

	// Download is byte-identical and locked down.
	resp, downloaded := getInstall(t, base+"/MeuApp-release.apk?t="+token)
	if resp.StatusCode != http.StatusOK || downloaded != string(apkBytes) {
		t.Errorf("download = %d %q, want the exact APK bytes", resp.StatusCode, downloaded)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/vnd.android.package-archive" {
		t.Errorf("download Content-Type = %q", ct)
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("download missing no-store/nosniff")
	}

	// Unknown paths 404 even with the token; writes are refused.
	resp, _ = getInstall(t, base+"/tamk.config?t="+token)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("config path = %d, want 404", resp.StatusCode)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	postResp, err := client.Post(base+"/?t="+token, "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST page = %d, want 405", postResp.StatusCode)
	}
}

func TestInstallPageData_FallbackWithoutConfig(t *testing.T) {
	dir := t.TempDir()
	apk := filepath.Join(dir, "Notas-dev.apk")
	if err := os.WriteFile(apk, make([]byte, 1536), 0o644); err != nil {
		t.Fatal(err)
	}
	page := installPageData(dir, apk, "Notas-dev.apk", "tok")
	if page.AppName != "Notas" || page.Version != "" || page.Size != "1,5 KB" {
		t.Errorf("fallback page = %+v, want Notas, no version, 1,5 KB", page)
	}

	// A hostile config cannot inject markup or a fake version: the
	// name/version validators reject it and the fallback stands.
	hostile := `{"name":"<script>alert(1)</script>","version":"not-a-version"}`
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(hostile), 0o644); err != nil {
		t.Fatal(err)
	}
	page = installPageData(dir, apk, "Notas-dev.apk", "tok")
	if page.AppName != "Notas" || page.Version != "" {
		t.Errorf("hostile config page = %+v, want fallback", page)
	}
}

func TestFormatInstallSize(t *testing.T) {
	for size, want := range map[int64]string{
		0: "0 B", 812: "812 B", 1024: "1 KB", 962560: "940 KB",
		13002342: "12,4 MB", 1610612736: "1,5 GB",
	} {
		if got := formatInstallSize(size); got != want {
			t.Errorf("formatInstallSize(%d) = %q, want %q", size, got, want)
		}
	}
}
