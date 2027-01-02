package usecase

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

func devUCWithAssets(t *testing.T) (*DevModeUseCase, string) {
	t.Helper()
	assets := t.TempDir()
	if err := os.WriteFile(filepath.Join(assets, "index.html"), []byte("<html><body>hi</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	uc := &DevModeUseCase{
		project:   &entity.Project{Type: entity.ProjectTypeWebApp, WebMode: entity.WebContentInternal},
		assetsDir: assets,
		hmr:       NewHMRServer(assets),
		hmrPort:   8765,
	}
	return uc, assets
}

// DNS rebinding: a site whose hostname resolves to 127.0.0.1 sends
// that hostname as Host and must be refused; loopback names pass.
func TestDevServerRejectsNonLoopbackHost(t *testing.T) {
	uc, _ := devUCWithAssets(t)
	handler := uc.devHandler()
	for host, want := range map[string]int{
		"127.0.0.1:8765":  http.StatusOK,
		"localhost:8765":  http.StatusOK,
		"[::1]:8765":      http.StatusOK,
		"evil.example":    http.StatusForbidden,
		"evil.example:80": http.StatusForbidden,
		"192.168.0.10":    http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Host %q = %d, want %d", host, rec.Code, want)
		}
	}
}

// A symlink inside assets pointing outside must not be served.
func TestDevServerDoesNotServeSymlinkOutsideAssets(t *testing.T) {
	uc, assets := devUCWithAssets(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(assets, "leak.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/leak.txt", nil)
	rec := httptest.NewRecorder()
	uc.devHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("symlink escape served: %d %q", rec.Code, rec.Body.String())
	}
}

// Edits made to index.html during the session survive Stop: only
// the bridge is stripped. An untouched file restores the backup.
func TestDevBridgeRestorePreservesSessionEdits(t *testing.T) {
	uc, assets := devUCWithAssets(t)
	index := filepath.Join(assets, "index.html")
	if err := uc.injectDevBridge(); err != nil {
		t.Fatal(err)
	}
	injected, _ := os.ReadFile(index)
	if !strings.Contains(string(injected), "tamk-hmr-bridge") {
		t.Fatal("bridge not injected")
	}
	edited := strings.Replace(string(injected), "hi", "edited during session", 1)
	if err := os.WriteFile(index, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	uc.restoreBackup()
	got, _ := os.ReadFile(index)
	if !strings.Contains(string(got), "edited during session") {
		t.Errorf("session edit lost on restore: %q", got)
	}
	if strings.Contains(string(got), "tamk-hmr-bridge") {
		t.Errorf("bridge left behind: %q", got)
	}
	if _, err := os.Stat(index + ".tamk_backup"); !os.IsNotExist(err) {
		t.Errorf("backup left behind: %v", err)
	}

	// Untouched: exact pre-session content comes back.
	uc2, assets2 := devUCWithAssets(t)
	index2 := filepath.Join(assets2, "index.html")
	if err := uc2.injectDevBridge(); err != nil {
		t.Fatal(err)
	}
	uc2.restoreBackup()
	got2, _ := os.ReadFile(index2)
	if string(got2) != "<html><body>hi</body></html>" {
		t.Errorf("untouched restore = %q", got2)
	}
}

// The HMR server sends js-update when a .js file changes; the
// injected bridge must reload on it alongside reload, keeping the
// in-place css-update swap, or JS edits never reach the preview page.
func TestDevBridgeReloadsOnJSUpdate(t *testing.T) {
	uc, assets := devUCWithAssets(t)
	if err := uc.injectDevBridge(); err != nil {
		t.Fatal(err)
	}
	injected, err := os.ReadFile(filepath.Join(assets, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"msg.type === 'reload' || msg.type === 'js-update') { location.reload(); }",
		"msg.type === 'css-update'",
	} {
		if !strings.Contains(string(injected), want) {
			t.Errorf("injected bridge missing %q:\n%s", want, injected)
		}
	}
}

// --no-ws: websocket upgrades are refused with the reason, plain
// HTTP preview still serves.
func TestDevNoWebSocketRefusesUpgrade(t *testing.T) {
	uc, _ := devUCWithAssets(t)
	uc.SetNoWebSocket(true)
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
	req.Header.Set("Upgrade", "websocket")
	rec := httptest.NewRecorder()
	uc.devHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUpgradeRequired || !strings.Contains(rec.Body.String(), "--no-ws") {
		t.Errorf("upgrade in --no-ws = %d %q", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
	rec = httptest.NewRecorder()
	uc.devHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("plain preview in --no-ws = %d", rec.Code)
	}
}
