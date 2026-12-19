package usecase

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

func TestOpenInCustomTabDecision(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"https://accounts.google.com/o/oauth2/v2/auth?client_id=x", true},
		{"https://accounts.google.com/signin/v2/identifier", true},
		{"https://accounts.google.com/ServiceLogin", true},
		{"https://accounts.google.com.br/signin", true},
		{"https://accounts.google.co.uk/signin", true},
		{"https://accounts.youtube.com/accounts/SetSID", true},
		{"https://www.google.com/o/oauth2/v2/auth", true},
		{"https://example.com/login", false},
		{"https://example.com/o/oauth2/v2/auth", false},
		{"https://accounts.google.com.evil.example/signin", false},
		{"https://notaccounts.google.com/signin", false},
		{"https://www.google.com/search?q=x", false},
		{"https://appassets.invalid/index.html", false},
		{"file:///android_asset/index.html", false},
		{"intent://scan/#Intent;scheme=zxing;end", false},
		{"not a url", false},
	}
	for _, tc := range cases {
		if got := openInCustomTab(tc.url); got != tc.want {
			t.Errorf("openInCustomTab(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestConfigFingerprintCoversPackageFields(t *testing.T) {
	base := &entity.Project{
		Name: "MyApp", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.myapp",
		WebURL: "https://old.example.com", WebMode: entity.WebContentExternal,
		MinSDK: 24, TargetSDK: 36,
	}
	baseHash := configFingerprint(base)
	mutations := map[string]func(p *entity.Project){
		"web_url":   func(p *entity.Project) { p.WebURL = "https://new.example.com" },
		"web_mode":  func(p *entity.Project) { p.WebMode = entity.WebContentInternal },
		"name":      func(p *entity.Project) { p.Name = "OtherApp" },
		"version":   func(p *entity.Project) { p.Version = "1.0.1" },
		"company":   func(p *entity.Project) { p.Company = "other" },
		"package":   func(p *entity.Project) { p.PackageName = "com.other.myapp" },
		"framework": func(p *entity.Project) { p.UIFramework = entity.UIFrameworkCompose },
		"min_sdk":   func(p *entity.Project) { p.MinSDK = 26 },
		"target":    func(p *entity.Project) { p.TargetSDK = 35 },
		"type":      func(p *entity.Project) { p.Type = entity.ProjectTypeUIAPK },
	}
	for field, mutate := range mutations {
		clone := *base
		mutate(&clone)
		if configFingerprint(&clone) == baseHash {
			t.Errorf("changing %s did not change the config fingerprint", field)
		}
	}
}

func TestEffectiveWebURL(t *testing.T) {
	external := &entity.Project{WebMode: entity.WebContentExternal, WebURL: "https://example.com/app"}
	if got, err := effectiveWebURL(external); err != nil || got != "https://example.com/app" {
		t.Fatalf("external = %q, %v", got, err)
	}
	external.WebURL = ""
	if _, err := effectiveWebURL(external); err == nil {
		t.Fatal("empty external web_url must fail the build")
	}
	internal := &entity.Project{WebMode: entity.WebContentInternal, WebURL: "file:///android_asset/pages/home.html"}
	if got, err := effectiveWebURL(internal); err != nil || got != "https://appassets.invalid/pages/home.html" {
		t.Fatalf("internal = %q, %v", got, err)
	}
	internal.WebURL = "file:///android_asset/../secret.html"
	if _, err := effectiveWebURL(internal); err == nil {
		t.Fatal("entry page escaping assets must fail")
	}
}

const legacyMainActivity = `package com.acme.myapp

import android.webkit.WebView
import android.webkit.WebViewClient

class MainActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        webView = WebView(this).apply {
            settings.apply {
                allowFileAccess = true
            }
            webViewClient = object : WebViewClient() {
                override fun onPageFinished(view: WebView?, url: String?) {
                    injectDevBridge()
                }
            }
        }
        setContentView(webView)
        val webUrl = "https://old.example.com"
        webView.loadUrl(webUrl)
    }
    private fun injectDevBridge() {}
    private fun refreshAsset(path: String) {
        val assetPath = "/android_asset/$path"
    }
}
`

func TestWireMainActivityLegacyTemplate(t *testing.T) {
	patched, ok := wireMainActivity(legacyMainActivity, "https://new.example.com")
	if !ok {
		t.Fatal("legacy template activity was not wired")
	}
	for _, want := range []string{
		`val webUrl = "https://new.example.com"`,
		"allowFileAccess = false",
		"setContentView(TamkWebRuntime.wrapWithInsets(this, webView))",
		"TamkWebRuntime.handleNavigation(this@MainActivity, view, url)",
		"TamkWebRuntime.intercept(this@MainActivity, request)",
		"TamkWebRuntime.applyPageTheme(webView)",
		`val assetPath = "/$path"`,
	} {
		if !strings.Contains(patched, want) {
			t.Errorf("patched activity missing %q", want)
		}
	}
	if strings.Contains(patched, "old.example.com") {
		t.Error("old web_url survived the wiring")
	}
}

func TestWireMainActivityCustomizedLeftAlone(t *testing.T) {
	custom := "package com.acme.myapp\nclass MainActivity : Activity() { /* mine */ }\n"
	if _, ok := wireMainActivity(custom, "https://new.example.com"); ok {
		t.Fatal("customized activity must not be patched")
	}
	current := "package com.acme.myapp\nclass MainActivity { val v = TamkWebRuntime.WEB_URL; val w: WebView? = null }\n"
	if _, ok := wireMainActivity(current, "https://new.example.com"); !ok {
		t.Fatal("current template activity must count as wired")
	}
}

func TestEncryptWebAssetsRoundTripAndOpacity(t *testing.T) {
	src := t.TempDir()
	files := map[string]string{
		"index.html":             "<html><head><title>SecretTitle</title></head><body>hello</body></html>",
		"css/site.css":           "body { color: rebeccapurple; }",
		"js/app.js":              "console.log('secret-marker');",
		"img/logo.svg":           "<svg><text>logo</text></svg>",
		".gitignore":             "*\n",
		"index.html.tamk_backup": "<html>backup</html>",
	}
	for rel, content := range files {
		path := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	dest := filepath.Join(t.TempDir(), "staged")
	if err := encryptWebAssets(src, dest, key); err != nil {
		t.Fatal(err)
	}
	// No readable web content and no original names in the output.
	var packaged []string
	err := filepath.Walk(dest, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dest, path)
		packaged = append(packaged, filepath.ToSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, marker := range []string{"SecretTitle", "rebeccapurple", "secret-marker", "<html", "index.html", "site.css", "app.js"} {
			if strings.Contains(string(data), marker) || strings.Contains(rel, marker) {
				t.Errorf("packaged asset %s leaks %q", rel, marker)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// 4 assets + manifest; dotfile and backup excluded.
	if len(packaged) != 5 {
		t.Fatalf("packaged = %v, want 4 blobs + manifest", packaged)
	}
	// The manifest decrypts with the key and every blob round-trips.
	manifestSealed, err := os.ReadFile(filepath.Join(dest, encryptedAssetDir, "manifest.bin"))
	if err != nil {
		t.Fatal(err)
	}
	manifestPlain, err := openWebAsset(key, manifestSealed)
	if err != nil {
		t.Fatal(err)
	}
	for rel, content := range files {
		if strings.HasPrefix(rel, ".") || strings.HasSuffix(rel, ".tamk_backup") {
			continue
		}
		blob := webAssetBlobName(key, rel)
		sealed, err := os.ReadFile(filepath.Join(dest, encryptedAssetDir, blob))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		plain, err := openWebAsset(key, sealed)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if string(plain) != content {
			t.Errorf("%s round-trip = %q", rel, plain)
		}
		if !strings.Contains(string(manifestPlain), rel) {
			t.Errorf("manifest missing %s", rel)
		}
	}
	// A wrong key must not decrypt.
	wrong := make([]byte, 32)
	if _, err := openWebAsset(wrong, manifestSealed); err == nil {
		t.Fatal("manifest decrypted with the wrong key")
	}
}

func TestSyncManifestConfig(t *testing.T) {
	manifest := `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android"
    package="com.acme.myapp" android:versionCode="1" android:versionName="1.0.0">
    <uses-sdk android:minSdkVersion="24" android:targetSdkVersion="36" />
    <application android:label="OldName" android:theme="@style/AppTheme" />
</manifest>`
	root, err := parseManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	project := &entity.Project{
		Name: "NewName", Type: entity.ProjectTypeWebApp, Version: "2.3.4",
		PackageName: "com.acme.myapp", MinSDK: 26, TargetSDK: 35,
	}
	if err := syncManifestConfig(root, project); err != nil {
		t.Fatal(err)
	}
	if got := root.attr("android:versionName"); got != "2.3.4" {
		t.Errorf("versionName = %q", got)
	}
	sdk := root.child("uses-sdk")
	if sdk.attr("android:minSdkVersion") != "26" || sdk.attr("android:targetSdkVersion") != "35" {
		t.Errorf("uses-sdk not synced: %+v", sdk.Attrs)
	}
	if got := root.child("application").attr("android:label"); got != "NewName" {
		t.Errorf("label = %q", got)
	}
	// Custom Tab queries added once, even when synced twice.
	if err := syncManifestConfig(root, project); err != nil {
		t.Fatal(err)
	}
	queries := 0
	for _, child := range root.Children {
		if child.Name == "queries" {
			queries++
		}
	}
	if queries != 1 {
		t.Errorf("queries blocks = %d, want 1", queries)
	}
	// Package mismatch is a clear error, not a silent rename.
	project.PackageName = "com.other.myapp"
	if err := syncManifestConfig(root, project); err == nil {
		t.Fatal("package mismatch must fail")
	}
}

func TestWebRuntimeSourceCarriesConfigAndKeyShares(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(200 - i)
	}
	src := webRuntimeSource("com.acme.myapp", "https://example.com/?a=$b", "myapp://auth/callback", true, true, key)
	for _, want := range []string{
		"package com.acme.myapp",
		`const val WEB_URL: String = "https://example.com/?a=\$b"`,
		"accounts.google.com",
		"CustomTabsIntent",
		"wrapWithInsets",
		"fun intercept",
		`const val AUTH_RETURN_URL: String = "myapp://auth/callback"`,
		"fun handleReturnIntent",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("runtime source missing %q", want)
		}
	}
	if strings.Contains(src, "__WEB_URL__") || strings.Contains(src, "__KEY_A__") {
		t.Error("unreplaced placeholder in runtime source")
	}
}

// The bars must follow the surface they sit on. A vivid accent
// theme-color over a near-black page used to paint bright green bars
// over a dark site; a dark brand theme-color over a white page did
// the reverse. The real background wins when the two diverge in
// luminance; a theme-color close to the background still wins, as
// the site intended, and icon contrast follows the chosen color.
func TestChooseBarColor(t *testing.T) {
	rgb := func(v uint32) *uint32 { return &v }
	cases := []struct {
		name       string
		theme      *uint32
		background *uint32
		want       *uint32
		darkIcons  bool
	}{
		// Dark site, vivid green accent theme-color: dark bars,
		// light icons.
		{"dark page vivid theme", rgb(0x00e676), rgb(0x0a0f0a), rgb(0x0a0f0a), false},
		{"black page green theme", rgb(0x2eff8f), rgb(0x000000), rgb(0x000000), false},
		// Light site: light bars, dark icons, whether the
		// theme-color is light or a dark brand color.
		{"light page light theme", rgb(0xffffff), rgb(0xfafafa), rgb(0xffffff), true},
		{"light page dark brand theme", rgb(0x6200ee), rgb(0xffffff), rgb(0xffffff), true},
		// Theme-color describing the same surface wins.
		{"dark page dark theme", rgb(0x121212), rgb(0x000000), rgb(0x121212), false},
		{"green page green theme", rgb(0x14532d), rgb(0x0f3d22), rgb(0x14532d), false},
		// Only one signal present.
		{"theme only", rgb(0x1565c0), nil, rgb(0x1565c0), false},
		{"background only", nil, rgb(0xf5f5f5), rgb(0xf5f5f5), true},
		{"neither", nil, nil, nil, false},
	}
	for _, tc := range cases {
		got := chooseBarColor(tc.theme, tc.background)
		switch {
		case tc.want == nil && got != nil:
			t.Errorf("%s: chooseBarColor = %#06x, want nil", tc.name, *got)
		case tc.want != nil && got == nil:
			t.Errorf("%s: chooseBarColor = nil, want %#06x", tc.name, *tc.want)
		case tc.want != nil && *got != *tc.want:
			t.Errorf("%s: chooseBarColor = %#06x, want %#06x", tc.name, *got, *tc.want)
		case tc.want != nil && barIconsDark(*got) != tc.darkIcons:
			t.Errorf("%s: darkIcons = %v, want %v", tc.name, barIconsDark(*got), tc.darkIcons)
		}
	}
}

// The generated runtime must report both signals and apply the same
// choice: sampling the real background (not just theme-color) is the
// behavior, and the luminance gap must match the Go mirror.
func TestWebRuntimeSamplesPageBackground(t *testing.T) {
	src := webRuntimeSource("com.acme.myapp", "https://example.com", "", true, false, nil)
	for _, want := range []string{
		"document.elementFromPoint(",
		"getComputedStyle(chain[j]).backgroundColor",
		"JSON.stringify(",
		"{ theme: theme, background: background }",
		"chooseBarColor(",
		"colorOf(\"theme\"), colorOf(\"background\")",
		"if (gap > 0.18) pageBackground else themeColor",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated runtime missing %q", want)
		}
	}
	if barColorLuminanceGap != 0.18 {
		t.Errorf("barColorLuminanceGap = %v, want 0.18 to match the runtime", barColorLuminanceGap)
	}
}
