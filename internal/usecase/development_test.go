package usecase

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
)

// writeDevProject lays down a minimal project of the given kind.
func writeDevProject(t *testing.T, project *entity.Project, withAssets bool) string {
	t.Helper()
	dir := t.TempDir()
	repo := repoFS.NewProjectRepository()
	if err := repo.Save(context.Background(), project, dir); err != nil {
		t.Fatal(err)
	}
	if withAssets {
		assets := filepath.Join(dir, "src", "main", "assets")
		if err := os.MkdirAll(filepath.Join(assets, "css"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(assets, "index.html"),
			[]byte("<html><body>dev-preview-marker</body></html>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(assets, "css", "site.css"),
			[]byte("body { color: red; }"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func devUseCase(t *testing.T) *DevModeUseCase {
	t.Helper()
	cfg := testConfig(t)
	buildUC := NewBuildProjectUseCase(cfg, repoFS.NewBuildRepository(), repoFS.NewProjectRepository())
	return NewDevModeUseCase(cfg, buildUC, repoFS.NewProjectRepository())
}

func getDev(t *testing.T, uc *DevModeUseCase, path string) (int, string) {
	t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d%s", uc.hmrPort, path)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// The reported bug: tamk dev in an external WebApp (no local assets)
// died with "assets directory not found: build failed". It must
// start, serve a real page naming the configured site, and answer
// health/status requests.
func TestDevExternalWebAppServesStatusPage(t *testing.T) {
	dir := writeDevProject(t, &entity.Project{
		Name: "WebExt", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.webext",
		WebMode: entity.WebContentExternal, WebURL: "https://example.com/app",
		MinSDK: 24, TargetSDK: 36,
	}, false)
	uc := devUseCase(t)
	if err := uc.Start(context.Background(), dir, ""); err != nil {
		t.Fatalf("external dev start: %v", err)
	}
	defer uc.Stop(context.Background())

	code, body := getDev(t, uc, "/")
	if code != http.StatusOK || !strings.Contains(body, "https://example.com/app") {
		t.Fatalf("status page = %d %q", code, body)
	}
	code, body = getDev(t, uc, "/__tamk/health")
	if code != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("health = %d %q", code, body)
	}
	code, body = getDev(t, uc, "/__tamk/status")
	if code != http.StatusOK || !strings.Contains(body, `"web_mode":"external"`) ||
		!strings.Contains(body, "https://example.com/app") {
		t.Fatalf("status = %d %q", code, body)
	}
	if status := uc.GetStatus(); status["web_url"] != "https://example.com/app" {
		t.Fatalf("GetStatus web_url = %v", status["web_url"])
	}
}

func TestDevInternalWebAppServesAssets(t *testing.T) {
	dir := writeDevProject(t, &entity.Project{
		Name: "WebLocal", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.weblocal",
		WebMode: entity.WebContentInternal, WebURL: "file:///android_asset/index.html",
		MinSDK: 24, TargetSDK: 36,
	}, true)
	uc := devUseCase(t)
	if err := uc.Start(context.Background(), dir, ""); err != nil {
		t.Fatalf("internal dev start: %v", err)
	}
	code, body := getDev(t, uc, "/")
	if code != http.StatusOK || !strings.Contains(body, "dev-preview-marker") {
		t.Fatalf("preview = %d %q", code, body)
	}
	code, body = getDev(t, uc, "/css/site.css")
	if code != http.StatusOK || !strings.Contains(body, "color: red") {
		t.Fatalf("css preview = %d %q", code, body)
	}
	code, _ = getDev(t, uc, "/../tamk.config")
	if code == http.StatusOK {
		t.Fatal("path traversal out of assets must not be served")
	}
	uc.Stop(context.Background())
	// The bridge injection is restored on stop.
	data, err := os.ReadFile(filepath.Join(dir, "src", "main", "assets", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "tamk-hmr-bridge") {
		t.Fatal("index.html still carries the dev bridge after Stop")
	}
}

func TestDevInternalWebAppMissingAssetsIsActionable(t *testing.T) {
	dir := writeDevProject(t, &entity.Project{
		Name: "WebLocal", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.weblocal",
		WebMode: entity.WebContentInternal, WebURL: "file:///android_asset/index.html",
		MinSDK: 24, TargetSDK: 36,
	}, false)
	uc := devUseCase(t)
	err := uc.Start(context.Background(), dir, "")
	if err == nil || !strings.Contains(err.Error(), "src/main/assets/index.html") {
		t.Fatalf("missing assets error = %v", err)
	}
}

func TestDevOtherKindsFailWithTheRightCommand(t *testing.T) {
	cases := []struct {
		project *entity.Project
		want    string
	}{
		{&entity.Project{
			Name: "UiApp", Type: entity.ProjectTypeUIAPK, Version: "1.0.0",
			Company: "acme", PackageName: "com.acme.uiapp",
			UIFramework: entity.UIFrameworkXML, MinSDK: 24, TargetSDK: 36,
		}, "tamk build"},
		{&entity.Project{
			Name: "CliApp", Type: entity.ProjectTypeConsole, Version: "1.0.0",
			Company: "acme", PackageName: "com.acme.cliapp",
		}, "tamk run"},
	}
	for _, tc := range cases {
		dir := writeDevProject(t, tc.project, false)
		uc := devUseCase(t)
		err := uc.Start(context.Background(), dir, "")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s dev error = %v, want mention of %q", tc.project.Type, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "assets directory not found") {
			t.Errorf("%s dev error is the old generic one: %v", tc.project.Type, err)
		}
	}
}

// AssetsOnlyBuild must explain itself per kind instead of the old
// generic "assets directory not found: build failed".
func TestAssetsOnlyBuildExplainsPerKind(t *testing.T) {
	cfg := testConfig(t)
	buildUC := NewBuildProjectUseCase(cfg, repoFS.NewBuildRepository(), repoFS.NewProjectRepository())
	cases := []struct {
		project *entity.Project
		want    string
	}{
		{&entity.Project{
			Name: "WebExt", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
			Company: "acme", PackageName: "com.acme.webext",
			WebMode: entity.WebContentExternal, WebURL: "https://example.com",
			MinSDK: 24, TargetSDK: 36,
		}, "no local assets"},
		{&entity.Project{
			Name: "UiApp", Type: entity.ProjectTypeUIAPK, Version: "1.0.0",
			Company: "acme", PackageName: "com.acme.uiapp",
			UIFramework: entity.UIFrameworkXML, MinSDK: 24, TargetSDK: 36,
		}, "tamk build"},
		{&entity.Project{
			Name: "WebLocal", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
			Company: "acme", PackageName: "com.acme.weblocal",
			WebMode: entity.WebContentInternal, WebURL: "file:///android_asset/index.html",
			MinSDK: 24, TargetSDK: 36,
		}, "index.html"},
	}
	for _, tc := range cases {
		dir := writeDevProject(t, tc.project, false)
		_, err := buildUC.AssetsOnlyBuild(context.Background(), BuildInput{ProjectPath: dir})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s assets-only error = %v, want mention of %q", tc.project.Name, err, tc.want)
		}
	}
}

// A dev rebuild over an encrypted (distribution) base must ship
// encrypted assets again, never plain ones the runtime cannot read
// as pages — and never readable ones either.
func TestStageDevAssetsEncrypted(t *testing.T) {
	dir := writeDevProject(t, &entity.Project{
		Name: "WebLocal", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.weblocal",
		WebMode: entity.WebContentInternal, WebURL: "file:///android_asset/index.html",
		MinSDK: 24, TargetSDK: 36,
	}, true)
	key, err := loadOrCreateWebAssetKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	assetsDir := filepath.Join(dir, "src", "main", "assets")
	dest := filepath.Join(t.TempDir(), "assets")
	if err := stageDevAssets(dir, assetsDir, dest, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, encryptedAssetDir, "manifest.bin")); err != nil {
		t.Fatalf("encrypted manifest missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "index.html")); !os.IsNotExist(err) {
		t.Fatal("plain index.html staged into an encrypted dev APK")
	}
	blob := webAssetBlobName(key, "index.html")
	sealed, err := os.ReadFile(filepath.Join(dest, encryptedAssetDir, blob))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := openWebAsset(key, sealed)
	if err != nil || !strings.Contains(string(plain), "dev-preview-marker") {
		t.Fatalf("dev asset round-trip = %q, %v", plain, err)
	}
	// Without the key the error must say how to recover.
	if err := os.Remove(webAssetKeyPath(dir)); err != nil {
		t.Fatal(err)
	}
	err = stageDevAssets(dir, assetsDir, filepath.Join(t.TempDir(), "assets"), true)
	if err == nil || !strings.Contains(err.Error(), "tamk build") {
		t.Fatalf("missing key error = %v", err)
	}
}

// The reported bug: an asset edit in tamk dev failed the rebuild
// with "keystore password required" because the session never asked
// for it. An interactive session must ask once at start, keep the
// password in memory for every rebuild, and clear it on Stop.
func TestDevAsksPasswordOnceAtStart(t *testing.T) {
	dir := writeDevProject(t, &entity.Project{
		Name: "WebLocal", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.weblocal",
		WebMode: entity.WebContentInternal, WebURL: "file:///android_asset/index.html",
		MinSDK: 24, TargetSDK: 36,
	}, true)
	// A base APK from an earlier build is what makes the session
	// need the password at all.
	base := filepath.Join(dir, apkFilename(&entity.Project{Name: "WebLocal", Version: "1.0.0"}, "release"))
	if err := os.WriteFile(base, []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "secret"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := createTestKeystore(filepath.Join(dir, "secret", "project.keystore"), "devpass123"); err != nil {
		t.Skipf("keytool not available: %v", err)
	}

	uc := devUseCase(t)
	prompts := 0
	answers := []string{"wrongpass", "devpass123"}
	uc.SetPasswordPrompt(func() string {
		prompts++
		if prompts <= len(answers) {
			return answers[prompts-1]
		}
		return ""
	})
	if err := uc.Start(context.Background(), dir, ""); err != nil {
		t.Fatalf("dev start: %v", err)
	}
	// One wrong try, then the right password: asked at start only,
	// and the validated password is what the session keeps.
	if prompts != 2 {
		t.Errorf("prompts at start = %d, want 2 (wrong, then right)", prompts)
	}
	uc.mu.Lock()
	kept := uc.password
	uc.mu.Unlock()
	if kept != "devpass123" {
		t.Errorf("session password = %q, want the validated one kept in memory", kept)
	}
	uc.Stop(context.Background())
	uc.mu.Lock()
	kept = uc.password
	uc.mu.Unlock()
	if kept != "" {
		t.Error("password must be cleared on Stop")
	}
}

// Without a terminal (no prompt) the session still serves the
// preview; it just has no password for dev APK rebuilds, and the
// rebuild step says so instead of the bare old failure. A session
// with no base APK never prompts at all.
func TestDevWithoutPromptServesPreviewOnly(t *testing.T) {
	dir := writeDevProject(t, &entity.Project{
		Name: "WebLocal", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.weblocal",
		WebMode: entity.WebContentInternal, WebURL: "file:///android_asset/index.html",
		MinSDK: 24, TargetSDK: 36,
	}, true)
	uc := devUseCase(t)
	prompts := 0
	uc.SetPasswordPrompt(func() string { prompts++; return "devpass123" })
	if err := uc.Start(context.Background(), dir, ""); err != nil {
		t.Fatalf("dev start: %v", err)
	}
	defer uc.Stop(context.Background())
	if prompts != 0 {
		t.Errorf("prompts without a base APK = %d, want 0", prompts)
	}
	code, body := getDev(t, uc, "/")
	if code != http.StatusOK || !strings.Contains(body, "dev-preview-marker") {
		t.Fatalf("preview = %d %q", code, body)
	}
}
