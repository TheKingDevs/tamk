package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func scanFixtureZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, body := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// fakeScanJava answers --version probes the way the pinned tools
// do, keyed on the main class / jar it was asked to run.
func fakeScanJava(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake java is a POSIX script")
	}
	path := filepath.Join(t.TempDir(), "java")
	script := "#!/bin/sh\ncase \"$*\" in *jadx*) echo 1.5.7;; *) echo 3.0.3;; esac\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func serveScanFixtures(t *testing.T, jadxZip, apktoolJar []byte) *int64 {
	t.Helper()
	var hits int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		if strings.Contains(r.URL.Path, "jadx") {
			_, _ = w.Write(jadxZip)
			return
		}
		_, _ = w.Write(apktoolJar)
	}))
	t.Cleanup(server.Close)
	oldJadxURL, oldApktoolURL := jadxDownloadURL, apktoolDownloadURL
	oldJadxSHA, oldApktoolSHA := jadxDownloadSHA256, apktoolDownloadSHA256
	jadxDownloadURL = server.URL + "/jadx.zip"
	apktoolDownloadURL = server.URL + "/apktool.jar"
	jadxDownloadSHA256 = sha256Hex(jadxZip)
	apktoolDownloadSHA256 = sha256Hex(apktoolJar)
	t.Cleanup(func() {
		jadxDownloadURL, apktoolDownloadURL = oldJadxURL, oldApktoolURL
		jadxDownloadSHA256, apktoolDownloadSHA256 = oldJadxSHA, oldApktoolSHA
	})
	return &hits
}

func scanFixtures(t *testing.T) (jadxZip, apktoolJar []byte) {
	t.Helper()
	jadxZip = scanFixtureZip(t, map[string]string{
		"LICENSE":                "license",
		"NOTICE":                 "notice",
		"README.md":              "readme",
		"bin/jadx":               "#!/bin/sh\n",
		"bin/jadx-gui":           "#!/bin/sh\n",
		"lib/jadx-1.5.7-all.jar": "jadx-jar",
	})
	apktoolJar = []byte("apktool-jar")
	return jadxZip, apktoolJar
}

func TestScanToolPinsAreOfficialAndExact(t *testing.T) {
	if PinnedJadxVersion != "1.5.7" || PinnedApktoolVersion != "3.0.3" {
		t.Fatalf("pins = %s/%s", PinnedJadxVersion, PinnedApktoolVersion)
	}
	if JadxDownloadURL != "https://github.com/skylot/jadx/releases/download/v1.5.7/jadx-1.5.7.zip" {
		t.Errorf("jadx URL = %s", JadxDownloadURL)
	}
	if ApktoolDownloadURL != "https://github.com/iBotPeaches/Apktool/releases/download/v3.0.3/apktool_3.0.3.jar" {
		t.Errorf("apktool URL = %s", ApktoolDownloadURL)
	}
	if JadxSHA256 != "1755e4242ade71a077438723689f404079592ec7764a3a0572f98fef94ebcbf3" {
		t.Errorf("jadx sha = %s", JadxSHA256)
	}
	if ApktoolSHA256 != "dbf930b076c6b9be08d57c449cacefc3bdd6b71ebd59b3066fc0e1f5b14f9423" {
		t.Errorf("apktool sha = %s", ApktoolSHA256)
	}
	pins := DownloadPins("linux")
	found := map[string]bool{}
	for _, pin := range pins {
		found[pin.Name] = true
		if len(pin.SHA256) != 64 {
			t.Errorf("pin %s sha length = %d", pin.Name, len(pin.SHA256))
		}
	}
	if !found[ToolJadx] || !found[ToolApktool] {
		t.Errorf("DownloadPins missing scan tools: %v", pins)
	}
}

func TestInstallScanToolsIdempotentRepairAndForce(t *testing.T) {
	jadxZip, apktoolJar := scanFixtures(t)
	hits := serveScanFixtures(t, jadxZip, apktoolJar)
	java := fakeScanJava(t)
	toolsDir := t.TempDir()
	ctx := context.Background()

	if err := installScanTools(ctx, toolsDir, false, java); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(hits); got != 2 {
		t.Fatalf("downloads = %d, want 2", got)
	}
	// Managed layout: jars only, no GUI launchers installed.
	if _, err := os.Stat(filepath.Join(toolsDir, "scan", "jadx-1.5.7", "bin", "jadx")); !os.IsNotExist(err) {
		t.Errorf("jadx GUI launcher installed: %v", err)
	}
	resolution, ok := ResolveScanTool(toolsDir, ToolJadx, "")
	if !ok || resolution.Origin != "managed" || resolution.Version != PinnedJadxVersion {
		t.Fatalf("jadx resolution = %+v ok=%v", resolution, ok)
	}
	if len(resolution.Argv) != 4 || resolution.Argv[1] != "-cp" || resolution.Argv[3] != "jadx.cli.JadxCLI" {
		t.Errorf("jadx argv = %v", resolution.Argv)
	}
	resolution, ok = ResolveScanTool(toolsDir, ToolApktool, "")
	if !ok || resolution.Origin != "managed" || len(resolution.Argv) != 3 || resolution.Argv[1] != "-jar" {
		t.Fatalf("apktool resolution = %+v ok=%v", resolution, ok)
	}

	// Idempotent: a healthy pinned copy downloads nothing.
	if err := installScanTools(ctx, toolsDir, false, java); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(hits); got != 2 {
		t.Fatalf("idempotent run downloaded: hits = %d", got)
	}

	// Corruption is repaired by re-downloading only that tool.
	jar := filepath.Join(toolsDir, "scan", "apktool-3.0.3", "apktool_3.0.3.jar")
	if err := os.WriteFile(jar, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installScanTools(ctx, toolsDir, false, java); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(hits); got != 3 {
		t.Fatalf("repair downloads: hits = %d, want 3", got)
	}
	data, err := os.ReadFile(jar)
	if err != nil || string(data) != "apktool-jar" {
		t.Fatalf("repaired jar = %q, %v", data, err)
	}

	// Force re-downloads both even when intact.
	if err := installScanTools(ctx, toolsDir, true, java); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(hits); got != 5 {
		t.Fatalf("force downloads: hits = %d, want 5", got)
	}
}

func TestInstallScanToolsChecksumMismatchInstallsNothing(t *testing.T) {
	jadxZip, apktoolJar := scanFixtures(t)
	serveScanFixtures(t, jadxZip, apktoolJar)
	jadxDownloadSHA256 = strings.Repeat("0", 64)
	toolsDir := t.TempDir()
	err := installScanTools(context.Background(), toolsDir, false, fakeScanJava(t))
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v, want checksum refusal", err)
	}
	if _, statErr := os.Stat(filepath.Join(toolsDir, "scan", "jadx-1.5.7")); !os.IsNotExist(statErr) {
		t.Errorf("mismatched jadx installed: %v", statErr)
	}
}

func TestInstallScanToolsTraversalArchiveRefused(t *testing.T) {
	jadxZip := scanFixtureZip(t, map[string]string{
		"../evil":                "evil",
		"lib/jadx-1.5.7-all.jar": "jadx-jar",
	})
	_, apktoolJar := scanFixtures(t)
	serveScanFixtures(t, jadxZip, apktoolJar)
	toolsDir := t.TempDir()
	err := installScanTools(context.Background(), toolsDir, false, fakeScanJava(t))
	if err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("err = %v, want traversal refusal", err)
	}
	if _, statErr := os.Stat(filepath.Join(toolsDir, "evil")); !os.IsNotExist(statErr) {
		t.Errorf("traversal entry written: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(toolsDir, "scan", "jadx-1.5.7")); !os.IsNotExist(statErr) {
		t.Errorf("traversal jadx installed: %v", statErr)
	}
}

func TestResolveScanToolPrecedence(t *testing.T) {
	toolsDir := t.TempDir()
	managed := filepath.Join(toolsDir, "scan", "jadx-1.5.7", "lib", "jadx-1.5.7-all.jar")
	if err := os.MkdirAll(filepath.Dir(managed), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(managed, []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	pathDir := t.TempDir()
	// Windows LookPath only matches PATHEXT extensions.
	pathTool := filepath.Join(pathDir, "jadx.bat")
	if err := os.WriteFile(pathTool, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", pathDir)
	t.Setenv("TAMK_JADX", "")

	resolution, ok := ResolveScanTool(toolsDir, ToolJadx, "")
	if !ok || resolution.Origin != "managed" || resolution.Path != managed {
		t.Fatalf("managed should win over PATH: %+v ok=%v", resolution, ok)
	}

	envTool := filepath.Join(t.TempDir(), "jadx-env.jar")
	if err := os.WriteFile(envTool, []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAMK_JADX", envTool)
	resolution, ok = ResolveScanTool(toolsDir, ToolJadx, "")
	if !ok || resolution.Origin != "environment" || resolution.Path != envTool {
		t.Fatalf("env should win over managed: %+v ok=%v", resolution, ok)
	}

	explicit := filepath.Join(t.TempDir(), "jadx-explicit")
	if err := os.WriteFile(explicit, []byte("bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	resolution, ok = ResolveScanTool(toolsDir, ToolJadx, explicit)
	if !ok || resolution.Origin != "explicit" || resolution.Path != explicit {
		t.Fatalf("explicit should win: %+v ok=%v", resolution, ok)
	}

	// A named copy that does not exist never falls back silently.
	if _, ok := ResolveScanTool(toolsDir, ToolJadx, filepath.Join(t.TempDir(), "missing")); ok {
		t.Error("missing explicit path resolved")
	}
	t.Setenv("TAMK_JADX", filepath.Join(t.TempDir(), "missing"))
	if _, ok := ResolveScanTool(toolsDir, ToolJadx, ""); ok {
		t.Error("missing env path resolved")
	}

	// PATH is the last resort.
	t.Setenv("TAMK_JADX", "")
	if err := os.Remove(managed); err != nil {
		t.Fatal(err)
	}
	resolution, ok = ResolveScanTool(toolsDir, ToolJadx, "")
	if !ok || resolution.Origin != "path" {
		t.Fatalf("PATH fallback = %+v ok=%v", resolution, ok)
	}
}
