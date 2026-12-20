package usecase

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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
