package usecase

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/tools"
)

func writePreviewProject(t *testing.T, config string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPreviewXMLWireframeAndCache(t *testing.T) {
	dir := writePreviewProject(t, `{"type":"ui_apk","name":"notify","version":"1.0.0","company":"Developer","package":"com.developer.notify","ui_framework":"xml","min_sdk":24,"target_sdk":36}`, map[string]string{
		"res/layout/activity_main.xml": `<?xml version="1.0" encoding="utf-8"?>
<LinearLayout xmlns:android="http://schemas.android.com/apk/res/android" android:orientation="vertical">
    <TextView android:text="Hello preview" />
    <Button android:text="Send" />
    <EditText android:hint="Message" />
</LinearLayout>`,
	})
	catalog, err := ListPreviews(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Entries) != 1 || catalog.Entries[0].Name != "activity_main" || catalog.Entries[0].Fidelity != PreviewApproximate {
		t.Fatalf("catalog = %+v", catalog)
	}
	result, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Width: 360, Height: 640})
	if err != nil {
		t.Fatal(err)
	}
	if result.Fidelity != PreviewApproximate || result.Engine != "tamk-wireframe" || result.Cached {
		t.Fatalf("result = %+v", result)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil || !isPNG(data) || result.Width != 360 || result.Height != 640 || result.SHA256 == "" {
		t.Fatalf("png invalid: %v %+v", err, result)
	}
	again, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Width: 360, Height: 640})
	if err != nil || !again.Cached || again.SHA256 != result.SHA256 {
		t.Fatalf("cache miss on unchanged sources: %v %+v", err, again)
	}
	if err := os.WriteFile(filepath.Join(dir, "res/layout/activity_main.xml"), []byte(`<LinearLayout xmlns:android="http://schemas.android.com/apk/res/android"><TextView android:text="Changed" /></LinearLayout>`), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Width: 360, Height: 640})
	if err != nil || changed.Cached || changed.SHA256 == result.SHA256 {
		t.Fatalf("stale cache served after source change: %v %+v", err, changed)
	}
	if _, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Faithful: true}); err == nil {
		t.Fatal("faithful XML preview without an engine must fail honestly")
	}
}

func TestPreviewComposeDiscoveryAndWireframe(t *testing.T) {
	dir := writePreviewProject(t, `{"type":"ui_apk","name":"Counter","version":"1.0.0","company":"Developer","package":"com.developer.counter","ui_framework":"compose","min_sdk":24,"target_sdk":36}`, map[string]string{
		"src/main/kotlin/com/developer/counter/MainActivity.kt": `package com.developer.counter
import androidx.compose.ui.tooling.preview.Preview
@Composable fun HomeScreen() { Text("Cliques: 0"); Button(onClick = {}) { Text("Contar") } }
@Preview(showBackground = true)
@Composable fun HomeScreenPreview() { HomeScreen() }
`,
	})
	// Listing must report the fidelity generation delivers in
	// this environment: without the Android CLI that is the
	// approximate wireframe, never a faithful promise.
	t.Setenv("TAMK_ANDROID_CLI", filepath.Join(dir, "missing-android-cli"))
	catalog, err := ListPreviews(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Entries) != 1 || catalog.Entries[0].Name != "HomeScreenPreview" || catalog.Entries[0].Kind != "compose-preview" {
		t.Fatalf("catalog = %+v", catalog)
	}
	if catalog.Entries[0].Fidelity != PreviewApproximate || catalog.Entries[0].Engine != "tamk-wireframe" || !strings.Contains(catalog.Entries[0].Warning, "Android CLI") {
		t.Fatalf("catalog must promise only what generation delivers here: %+v", catalog.Entries[0])
	}
	result, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir})
	if err != nil {
		t.Fatal(err)
	}
	if result.Fidelity != PreviewApproximate || len(result.Warnings) == 0 || !strings.Contains(result.Warnings[0], "Android CLI") {
		t.Fatalf("without the Android CLI, fidelity must be approximate with the setup step: %+v", result)
	}
	if _, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Faithful: true}); err == nil || !strings.Contains(err.Error(), "Android CLI") {
		t.Fatalf("faithful compose preview must name the setup step, got %v", err)
	}
}

func TestPreviewAndroidCLIFakeEngine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake engine is a POSIX shell script")
	}
	dir := writePreviewProject(t, `{"type":"ui_apk","name":"Counter","version":"1.0.0","company":"Developer","package":"com.developer.counter","ui_framework":"compose","min_sdk":24,"target_sdk":36}`, map[string]string{
		"src/main/kotlin/com/developer/counter/MainActivity.kt": "package com.developer.counter\n@Preview\n@Composable fun HomeScreenPreview() {}\n",
	})
	// A fake Android CLI at the boundary: writes a real PNG to
	// the --output path, proving the adapter contract.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	script := "#!/bin/sh\nout=\"\"\nwhile [ $# -gt 0 ]; do if [ \"$1\" = \"--output\" ]; then shift; out=\"$1\"; fi; shift; done\nprintf '\\211PNG\\r\\n\\032\\n' > \"$out\"\n"
	_ = pngBytes
	fake := filepath.Join(dir, "android")
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAMK_ANDROID_CLI", fake)
	catalog, err := ListPreviews(dir)
	if err != nil || len(catalog.Entries) != 1 || catalog.Entries[0].Fidelity != PreviewFaithful || catalog.Entries[0].Engine != "android-cli-preview" {
		t.Fatalf("with the engine present the catalog must say faithful: %v %+v", err, catalog)
	}
	result, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Faithful: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Fidelity != PreviewFaithful || result.Engine != "android-cli-preview" {
		t.Fatalf("result = %+v", result)
	}
}

func TestPreviewWebExternalNeedsOptIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake browser is a POSIX shell script")
	}
	dir := writePreviewProject(t, `{"type":"webapp","name":"WebLab","version":"1.0.0","company":"Developer","package":"com.developer.weblab","web_mode":"external","web_url":"https://example.com/","min_sdk":24,"target_sdk":36}`, nil)
	t.Setenv("TAMK_CHROME", writeFakeChrome(t, dir))
	catalog, err := ListPreviews(dir)
	if err != nil || len(catalog.Entries) != 1 || catalog.Entries[0].Fidelity != PreviewFaithful || !strings.Contains(catalog.Entries[0].Warning, "allow_network") {
		t.Fatalf("external catalog must say faithful plus the opt-in: %v %+v", err, catalog)
	}
	if _, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir}); err == nil || !strings.Contains(err.Error(), "allow-network") {
		t.Fatalf("external preview without opt-in must refuse, got %v", err)
	}
	if err := validatePreviewURL("http://169.254.169.254/latest/meta-data/"); err == nil {
		t.Fatal("metadata IP must be refused")
	}
	if err := validatePreviewURL("https://127.0.0.1/admin"); err == nil {
		t.Fatal("loopback must be refused")
	}
}

func TestPreviewConsole(t *testing.T) {
	dir := writePreviewProject(t, `{"type":"console","name":"tool","version":"1.0.0","company":"Developer","package":"com.developer.tool"}`, map[string]string{
		"src/main/kotlin/com/developer/tool/Main.kt": "fun main() { println(\"hello console\") }\n",
	})
	result, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Theme: "dark"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Fidelity != PreviewApproximate || result.Size == 0 {
		t.Fatalf("result = %+v", result)
	}
}

// writeFakeChrome installs a boundary fake: it writes a PNG to
// the --screenshot path without fetching anything.
func writeFakeChrome(t *testing.T, dir string) string {
	t.Helper()
	script := "#!/bin/sh\nfor arg in \"$@\"; do case \"$arg\" in --screenshot=*) printf '\\211PNG\\r\\n\\032\\n' > \"${arg#--screenshot=}\";; esac; done\n"
	fake := filepath.Join(dir, "chrome")
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return fake
}

func TestPreviewWebInternalFallbackWithoutBrowser(t *testing.T) {
	dir := writePreviewProject(t, `{"type":"webapp","name":"WebLab","version":"1.0.0","company":"Developer","package":"com.developer.weblab","web_mode":"internal","min_sdk":24,"target_sdk":36}`, map[string]string{
		"src/main/assets/index.html": `<!doctype html><html><head><title>WebLab</title><script>alert(1)</script></head>
<body><h1>Playground</h1><p>Test the bridge</p><button>Share</button>
<input placeholder="Message"><img alt="Logo"></body></html>`,
	})
	t.Setenv("TAMK_CHROME", filepath.Join(dir, "missing-chrome"))
	catalog, err := ListPreviews(dir)
	if err != nil || len(catalog.Entries) != 1 {
		t.Fatalf("catalog: %v %+v", err, catalog)
	}
	entry := catalog.Entries[0]
	if entry.Fidelity != PreviewApproximate || entry.Engine != "tamk-wireframe" || !strings.Contains(entry.Warning, "TAMK_CHROME") {
		t.Fatalf("catalog must promise the wireframe generation delivers here: %+v", entry)
	}
	result, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir})
	if err != nil {
		t.Fatal(err)
	}
	if result.Fidelity != PreviewApproximate || result.Engine != "tamk-wireframe" || len(result.Warnings) == 0 || !strings.Contains(result.Warnings[0], "Chromium") {
		t.Fatalf("fallback must be a labeled wireframe naming the setup: %+v", result)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil || !isPNG(data) {
		t.Fatalf("fallback png invalid: %v", err)
	}
	if _, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Faithful: true}); err == nil || !strings.Contains(err.Error(), "Chromium") {
		t.Fatalf("faithful without a browser must name the setup, got %v", err)
	}
}

func TestPreviewWebInternalFaithfulWithBrowser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake browser is a POSIX shell script")
	}
	dir := writePreviewProject(t, `{"type":"webapp","name":"WebLab","version":"1.0.0","company":"Developer","package":"com.developer.weblab","web_mode":"internal","min_sdk":24,"target_sdk":36}`, map[string]string{
		"src/main/assets/index.html": `<!doctype html><html><body><h1>Playground</h1></body></html>`,
	})
	t.Setenv("TAMK_CHROME", writeFakeChrome(t, dir))
	catalog, err := ListPreviews(dir)
	if err != nil || len(catalog.Entries) != 1 || catalog.Entries[0].Fidelity != PreviewFaithful || catalog.Entries[0].Engine != "chromium-headless" {
		t.Fatalf("with a browser the catalog must say faithful: %v %+v", err, catalog)
	}
	result, err := RenderPreview(context.Background(), PreviewOptions{ProjectPath: dir, Faithful: true})
	if err != nil || result.Fidelity != PreviewFaithful || result.Engine != "chromium-headless" {
		t.Fatalf("result: %v %+v", err, result)
	}
}

func TestPreviewWebExternalUnavailableWithoutBrowser(t *testing.T) {
	dir := writePreviewProject(t, `{"type":"webapp","name":"WebLab","version":"1.0.0","company":"Developer","package":"com.developer.weblab","web_mode":"external","web_url":"https://example.com/","min_sdk":24,"target_sdk":36}`, nil)
	t.Setenv("TAMK_CHROME", filepath.Join(dir, "missing-chrome"))
	catalog, err := ListPreviews(dir)
	if err != nil || len(catalog.Entries) != 1 {
		t.Fatalf("catalog: %v %+v", err, catalog)
	}
	entry := catalog.Entries[0]
	if entry.Fidelity != PreviewUnavailable || entry.Engine != "none" || !strings.Contains(entry.Warning, "TAMK_CHROME") {
		t.Fatalf("external without a browser must list unavailable: %+v", entry)
	}
	// No invented picture of a site tamk has not seen, with or
	// without the network opt-in.
	for _, opts := range []PreviewOptions{
		{ProjectPath: dir},
		{ProjectPath: dir, AllowNetwork: true},
		{ProjectPath: dir, Faithful: true, AllowNetwork: true},
	} {
		if _, err := RenderPreview(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "Chromium") {
			t.Fatalf("opts %+v must refuse naming the browser setup, got %v", opts, err)
		}
	}
}

func TestWireframeFooterFitsEverySize(t *testing.T) {
	root := &wireNode{Kind: "screen", Text: "notify", Children: []*wireNode{
		{Kind: "Text", Text: "Hello preview"},
		{Kind: "Button", Text: "Send"},
	}}
	for _, size := range [][2]int{{412, 915}, {360, 640}, {240, 320}, {1600, 3200}} {
		width, height := size[0], size[1]
		lines, footerHeight := wireframeFooter(width)
		for _, line := range lines {
			if textWidth(line, 12)+32 > width {
				t.Fatalf("%dx%d footer line %q is %dpx wide", width, height, line, textWidth(line, 12))
			}
		}
		img := drawWireframe(PreviewOptions{Width: width, Height: height, Theme: "light"}, &entity.Project{Name: "notify"}, PreviewEntry{Name: "activity_main", Kind: "layout"}, root)
		// The muted footer text must sit inside the footer band
		// with margin below the descenders, never on the edge.
		minY, maxY := height, -1
		for y := height - footerHeight; y < height; y++ {
			for x := 0; x < width; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				if r>>8 == 107 && g>>8 == 114 && b>>8 == 128 {
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
		if maxY < 0 {
			t.Fatalf("%dx%d footer text missing", width, height)
		}
		if minY < height-footerHeight+4 || maxY > height-5 {
			t.Fatalf("%dx%d footer text rows %d..%d escape the band %d..%d", width, height, minY, maxY, height-footerHeight, height)
		}
	}
}

func writeScanAPK(t *testing.T, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app-release.apk")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for name, content := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScanEmbeddedFindingsAndSecretRedaction(t *testing.T) {
	secret := "AIza" + strings.Repeat("A", 35)
	path := writeScanAPK(t, map[string]string{
		"classes.dex":           "dex\n035\x00 addJavascriptInterface setJavaScriptEnabled DexClassLoader X509TrustManager rawQuery MODE_WORLD_READABLE " + secret + " https://api.example.com/v1 http://insecure.example.com/x",
		"assets/app.json":       `{"api_key": "super-secret-value-123"}`,
		"lib/arm64-v8a/libx.so": "ELF",
		"META-INF/MANIFEST.MF":  "Manifest-Version: 1.0\n",
	})
	report, err := ScanPackage(context.Background(), nil, nil, path, ScanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, finding := range report.Findings {
		ids[finding.ID] = true
		if strings.Contains(finding.Evidence, secret) || strings.Contains(finding.Evidence, "super-secret-value-123") {
			t.Fatalf("secret leaked in finding %+v", finding)
		}
	}
	for _, want := range []string{"dex-webview-js-bridge", "dex-dynamic-loading", "dex-tls-trust-all", "secret-google-api-key", "secret-assignment", "endpoint-cleartext", "native-libs"} {
		if !ids[want] {
			t.Errorf("missing finding %s in %v", want, ids)
		}
	}
	if len(report.Plan) == 0 || report.Plan[0].Order != 1 {
		t.Fatalf("plan = %+v", report.Plan)
	}
	data, err := json.Marshal(report)
	if err != nil || strings.Contains(string(data), secret) {
		t.Fatalf("report JSON leaks the secret: %v", err)
	}
	if len(report.Tools) != 2 || report.Tools[0].Status != "skipped" {
		t.Fatalf("tools = %+v", report.Tools)
	}
}

func TestScanDeepToolsAbsentReported(t *testing.T) {
	path := writeScanAPK(t, map[string]string{"classes.dex": "dex\n035\x00 hello world strings here"})
	t.Setenv("TAMK_JADX", filepath.Join(t.TempDir(), "missing-jadx"))
	t.Setenv("TAMK_APKTOOL", filepath.Join(t.TempDir(), "missing-apktool.jar"))
	report, err := ScanPackage(context.Background(), nil, nil, path, ScanOptions{Deep: true, WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Tools) != 2 {
		t.Fatalf("tools = %+v", report.Tools)
	}
	for _, tool := range report.Tools {
		if tool.Status != "skipped" || !strings.Contains(tool.Detail, "tamk setup --scan-tools") {
			t.Fatalf("absent tool must be skipped with setup step: %+v", tool)
		}
	}
}

func TestScanDeepFakeTools(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tools are POSIX shell scripts")
	}
	path := writeScanAPK(t, map[string]string{"classes.dex": "dex\n035\x00 hello world strings here"})
	dir := t.TempDir()
	jadx := filepath.Join(dir, "jadx")
	jadxScript := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'jadx 1.5.7'; exit 0; fi\nout=\"\"\nwhile [ $# -gt 0 ]; do if [ \"$1\" = \"-d\" ]; then shift; out=\"$1\"; fi; shift; done\nmkdir -p \"$out/com/example\"\nprintf 'class A { void f() { webView.addJavascriptInterface(x, \"bridge\"); } }\\n' > \"$out/com/example/A.java\"\n"
	if err := os.WriteFile(jadx, []byte(jadxScript), 0o700); err != nil {
		t.Fatal(err)
	}
	apktool := filepath.Join(dir, "apktool")
	apktoolScript := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo '3.0.3'; exit 0; fi\nout=\"\"\nwhile [ $# -gt 0 ]; do if [ \"$1\" = \"-o\" ]; then shift; out=\"$1\"; fi; shift; done\nmkdir -p \"$out/smali\"\nprintf '<manifest package=\"com.example\"/>\\n' > \"$out/AndroidManifest.xml\"\nprintf '.class public LA;\\n' > \"$out/smali/A.smali\"\n"
	if err := os.WriteFile(apktool, []byte(apktoolScript), 0o700); err != nil {
		t.Fatal(err)
	}
	report, err := ScanPackage(context.Background(), nil, nil, path, ScanOptions{
		Deep: true, WorkDir: t.TempDir(), JadxPath: jadx, ApktoolPath: apktool,
	})
	if err != nil {
		t.Fatal(err)
	}
	used := 0
	found := false
	for _, tool := range report.Tools {
		if tool.Status == "used" {
			used++
		}
	}
	for _, finding := range report.Findings {
		if finding.ID == "deep-webview-bridge-call" {
			found = true
		}
	}
	if used != 2 || !found {
		t.Fatalf("used=%d found=%v report=%+v", used, found, report)
	}
}

func TestDoctorScanToolsOptional(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TAMK_HOME", home)
	t.Setenv("TAMK_JADX", "")
	t.Setenv("TAMK_APKTOOL", "")
	t.Setenv("PATH", t.TempDir())
	cfg := config.New()
	uc := NewDoctorUseCase(cfg, tools.New(tools.ConfigFor(cfg)))
	report := uc.RunWithOptions(context.Background(), DoctorOptions{NoProbe: true})
	byID := map[string]DoctorCheck{}
	for _, check := range report.Checks {
		byID[check.ID] = check
	}
	for _, name := range []string{"jadx", "apktool"} {
		check, ok := byID["tool."+name]
		if !ok {
			t.Fatalf("doctor missing tool.%s check", name)
		}
		if check.Status != doctorStatusInfo {
			t.Errorf("absent %s status = %s, want info (optional)", name, check.Status)
		}
		if !strings.Contains(check.Fix, "tamk setup --scan-tools") {
			t.Errorf("absent %s fix = %q", name, check.Fix)
		}
	}

	// A managed copy reports as the pinned copy, still ok.
	jar := filepath.Join(cfg.ToolsDir, "scan", "jadx-1.5.7", "lib", "jadx-1.5.7-all.jar")
	if err := os.MkdirAll(filepath.Dir(jar), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jar, []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	report = uc.RunWithOptions(context.Background(), DoctorOptions{NoProbe: true})
	for _, check := range report.Checks {
		if check.ID == "tool.jadx" {
			if check.Status != doctorStatusOK || !strings.Contains(check.Detail, "pinned copy") {
				t.Errorf("managed jadx check = %+v", check)
			}
		}
	}
}
