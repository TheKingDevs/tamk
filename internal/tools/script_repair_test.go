//go:build !windows

package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/pkg/logger"
)

// fakeTermuxPrefix lays down a prefix with the interpreters a real
// Termux prefix carries and points the environment at it, so the
// repair logic sees the same layout it sees on a device while the
// test host keeps its own /usr.
func fakeTermuxPrefix(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	prefix := filepath.Join(root, "usr")
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"env", "bash", "sh"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("no %s on the test host", name)
		}
		if err := os.Symlink(real, filepath.Join(prefix, "bin", name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TERMUX_VERSION", "test")
	t.Setenv("PREFIX", prefix)
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("PATH", filepath.Join(prefix, "bin")+string(os.PathListSeparator)+"/usr/bin:/bin")
	return prefix
}

func writeZipFile(t *testing.T, entries map[string]string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tools.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(mode)
		w, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func firstLine(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line, _, _ := strings.Cut(string(data), "\n")
	return line
}

// The downloaded Kotlin launcher names an interpreter Termux does
// not have (#!/usr/bin/env bash; there is no /usr). Extraction on
// Termux must rewrite the shebang to the prefix interpreter, make
// bin/ entries executable, and leave the sibling layout the build
// resolves the standard library from untouched — and the result
// must actually exec, which is the whole point.
func TestExtractZipRepairsManagedScriptsOnTermux(t *testing.T) {
	prefix := fakeTermuxPrefix(t)
	zipPath := writeZipFile(t, map[string]string{
		"kotlinc/bin/kotlinc":                     "#!/usr/bin/env bash\necho \"kotlinc-jvm 2.5.0 (JRE 21)\" >&2\n",
		"kotlinc/bin/kotlin":                      "#!/bin/sh\necho kotlin-launcher\n",
		"kotlinc/lib/kotlin-stdlib.jar":           "stdlib-bytes",
		"kotlinc/lib/compose-compiler-plugin.jar": "plugin-bytes",
	}, 0o644)
	toolsDir := filepath.Join(t.TempDir(), "tools", "android")
	if err := extractZip(zipPath, toolsDir, false, func(rel string) bool {
		return strings.HasPrefix(rel, "kotlinc/")
	}); err != nil {
		t.Fatalf("extractZip() error = %v", err)
	}

	kotlinc := filepath.Join(toolsDir, "kotlinc", "bin", "kotlinc")
	if got, want := firstLine(t, kotlinc), "#!"+filepath.Join(prefix, "bin", "bash"); got != want {
		t.Errorf("kotlinc shebang = %q, want %q", got, want)
	}
	if got, want := firstLine(t, filepath.Join(toolsDir, "kotlinc", "bin", "kotlin")),
		"#!"+filepath.Join(prefix, "bin", "sh"); got != want {
		t.Errorf("kotlin shebang = %q, want %q", got, want)
	}
	for _, rel := range []string{"kotlinc/bin/kotlinc", "kotlinc/bin/kotlin"} {
		info, err := os.Stat(filepath.Join(toolsDir, rel))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Errorf("%s mode = %o, want 755", rel, info.Mode().Perm())
		}
	}
	// Jars are not scripts: content and mode stay as extracted.
	jar := filepath.Join(toolsDir, "kotlinc", "lib", "kotlin-stdlib.jar")
	if data, err := os.ReadFile(jar); err != nil || string(data) != "stdlib-bytes" {
		t.Errorf("stdlib jar = %q, %v; want untouched", data, err)
	}

	// The resolved managed copy executes and reports its version.
	m := newSystemManager(Config{ToolsDir: toolsDir})
	resolved, err := m.KotlinCompiler(context.Background())
	if err != nil || resolved != kotlinc {
		t.Fatalf("KotlinCompiler() = %q, %v; want %q", resolved, err, kotlinc)
	}
	if got := ProbeVersion(context.Background(), []string{resolved, "-version"}); got != PinnedKotlinVersion {
		t.Errorf("managed kotlinc version = %q, want %q", got, PinnedKotlinVersion)
	}
}

// Outside Termux extraction stays verbatim: a desktop script's
// shebang is correct there and must not be rewritten.
func TestExtractZipVerbatimOutsideTermux(t *testing.T) {
	t.Setenv("TERMUX_VERSION", "")
	t.Setenv("PREFIX", "")
	zipPath := writeZipFile(t, map[string]string{
		"kotlinc/bin/kotlinc": "#!/usr/bin/env bash\necho hi\n",
	}, 0o755)
	toolsDir := filepath.Join(t.TempDir(), "tools")
	if err := extractZip(zipPath, toolsDir, false, func(string) bool { return true }); err != nil {
		t.Fatalf("extractZip() error = %v", err)
	}
	if got := firstLine(t, filepath.Join(toolsDir, "kotlinc", "bin", "kotlinc")); got != "#!/usr/bin/env bash" {
		t.Errorf("desktop shebang = %q, want verbatim", got)
	}
}

// An installation downloaded before the extraction repair existed
// is healed in place: setup's repair pass fixes the launcher
// without re-downloading or deleting anything beside it.
func TestRepairBrokenManagedInstallInPlace(t *testing.T) {
	prefix := fakeTermuxPrefix(t)
	toolsDir := filepath.Join(t.TempDir(), "tools", "android")
	kotlinc := filepath.Join(toolsDir, "kotlinc", "bin", "kotlinc")
	jar := filepath.Join(toolsDir, "kotlinc", "lib", "kotlin-compiler.jar")
	for path, body := range map[string]string{
		kotlinc: "#!/usr/bin/env bash\necho \"kotlinc-jvm 2.5.0\" >&2\n",
		jar:     "compiler-jar-bytes",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		// The broken install: desktop shebang, no executable bit.
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	repaired, err := repairManagedScripts(toolsDir)
	if err != nil {
		t.Fatalf("repairManagedScripts() error = %v", err)
	}
	if len(repaired) != 1 || repaired[0] != kotlinc {
		t.Fatalf("repaired = %v, want only the launcher", repaired)
	}
	if got, want := firstLine(t, kotlinc), "#!"+filepath.Join(prefix, "bin", "bash"); got != want {
		t.Errorf("repaired shebang = %q, want %q", got, want)
	}
	if data, err := os.ReadFile(jar); err != nil || string(data) != "compiler-jar-bytes" {
		t.Errorf("compiler jar = %q, %v; want untouched (no re-download)", data, err)
	}
	out, err := exec.Command(kotlinc, "-version").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "2.5.0") {
		t.Errorf("repaired launcher output = %q, %v; want it to run", out, err)
	}

	// A second pass is a no-op: the install is healthy now.
	repaired, err = repairManagedScripts(toolsDir)
	if err != nil || len(repaired) != 0 {
		t.Errorf("second repair = %v, %v; want no changes", repaired, err)
	}
}

// When the managed copy still cannot run after repair, resolution
// falls back to the copy installed on the device instead of
// shadowing it, and says so once in plain language.
func TestResolveFallsBackToSystemWhenManagedCannotRun(t *testing.T) {
	prefix := fakeTermuxPrefix(t)
	root := t.TempDir()
	toolsDir := filepath.Join(root, "tools", "android")
	managed := filepath.Join(toolsDir, "kotlinc", "bin", "kotlinc")
	if err := os.MkdirAll(filepath.Dir(managed), 0o755); err != nil {
		t.Fatal(err)
	}
	// An interpreter program that exists nowhere: repair rewrites
	// the shebang to the prefix env, and it still cannot run.
	if err := os.WriteFile(managed, []byte("#!/usr/bin/env tamk-no-such-shell\necho never\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	system := filepath.Join(prefix, "opt", "kotlin", "bin", "kotlinc")
	if err := os.MkdirAll(filepath.Dir(system), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!" + filepath.Join(prefix, "bin", "sh") + "\necho \"kotlinc-jvm 2.5.0\" >&2\n"
	if err := os.WriteFile(system, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir()) // scrubbed: only the prefix location can find it

	defer logger.Init(false)
	var log bytes.Buffer
	logger.Init(false)
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))

	m := newSystemManager(Config{ToolsDir: toolsDir})
	got, err := m.KotlinCompiler(context.Background())
	if err != nil || got != system {
		t.Fatalf("KotlinCompiler() = %q, %v; want the system copy %q", got, err, system)
	}
	if !strings.Contains(log.String(), "could not run on this device") ||
		!strings.Contains(log.String(), "tamk setup") {
		t.Errorf("fallback warning missing or unclear: %q", log.String())
	}
	if strings.Contains(log.String(), managed) || strings.Contains(log.String(), "kotlinc") {
		t.Errorf("normal log carries tool detail: %q", log.String())
	}
}

// setupFixture lays down a complete managed tool set whose probes
// report the pinned versions, with a fake JDK whose java answers
// each jar tool's version probe. The Kotlin launcher's reported
// version is the variable under test.
func setupFixture(t *testing.T, kotlincScript string) (toolsDir string) {
	t.Helper()
	root := t.TempDir()
	toolsDir = filepath.Join(root, "tools")
	jdk := filepath.Join(root, "jdk")
	write := func(path, body string, mode os.FileMode) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(jdk, "bin", "java"), `#!/bin/sh
case "$*" in
  *bundletool*) echo 1.18.3 ;;
  *apksigner*) echo 0.9 ;;
  *D8*) echo "D8 9.2.4" ;;
  *R8*) echo "R8 9.2.4" ;;
  *) echo 'openjdk version "21.0.13"' >&2 ;;
esac
`, 0o755)
	write(filepath.Join(toolsDir, "build-tools", "aapt2"),
		"#!/bin/sh\necho 'Android Asset Packaging Tool (aapt) 2.19-1'\n", 0o755)
	write(filepath.Join(toolsDir, "build-tools", "zipalign"), "#!/bin/sh\necho 'Usage: zipalign [-f] [-p] [-P <pagesize_kb>] [-v] 4 in.apk out.apk' >&2\nexit 1\n", 0o755)
	write(filepath.Join(toolsDir, "build-tools", "source.properties"),
		"Pkg.Revision="+PinnedBuildToolsVersion+"\n", 0o644)
	write(filepath.Join(toolsDir, "build-tools", "lib", "apksigner.jar"), "jar", 0o644)
	write(filepath.Join(toolsDir, "build-tools", "lib", "d8.jar"), "jar", 0o644)
	write(filepath.Join(toolsDir, "bundletool.jar"), "jar", 0o644)
	write(filepath.Join(toolsDir, "kotlinc", "bin", "kotlinc"), kotlincScript, 0o755)

	t.Setenv("PATH", t.TempDir())
	t.Setenv("JAVA_HOME", jdk)
	t.Setenv("PREFIX", "")
	t.Setenv("TERMUX_VERSION", "")
	t.Setenv("HOME", root)
	return toolsDir
}

// Setup must not call itself ready on resolution alone: a managed
// tool that does not run, or reports a version other than the pin,
// makes setup incomplete even after it re-downloads the pin (the
// fixture server serves the same broken copy), while a healthy
// set passes with no download at all.
func TestSetupValidatesToolsActuallyRun(t *testing.T) {
	serveKotlin := func(t *testing.T, script string) *int {
		t.Helper()
		hits := new(int)
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		header := &zip.FileHeader{Name: "kotlinc/bin/kotlinc", Method: zip.Deflate}
		header.SetMode(0o755)
		w, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(script)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*hits++
			if r.URL.Path == "/kotlin.zip" {
				_, _ = w.Write(buf.Bytes())
				return
			}
			http.NotFound(w, r)
		}))
		t.Cleanup(server.Close)
		oldBuild, oldKotlin, oldBundle := buildToolsDownloadURL, kotlinDownloadURL, bundletoolDownloadURL
		buildToolsDownloadURL = server.URL + "/build-tools.zip"
		buildToolsDownloadSHA256 = ""
		kotlinDownloadSHA256 = ""
		bundletoolDownloadSHA256 = ""
		kotlinDownloadURL = server.URL + "/kotlin.zip"
		bundletoolDownloadURL = server.URL + "/bundletool.jar"
		t.Cleanup(func() {
			buildToolsDownloadURL, kotlinDownloadURL, bundletoolDownloadURL = oldBuild, oldKotlin, oldBundle
			buildToolsDownloadSHA256, kotlinDownloadSHA256, bundletoolDownloadSHA256 = "", KotlinCompilerSHA256, BundletoolSHA256
		})
		return hits
	}

	t.Run("healthy tools are ready without downloading", func(t *testing.T) {
		toolsDir := setupFixture(t, "#!/bin/sh\necho 'kotlinc-jvm 2.5.0' >&2\n")
		hits := serveKotlin(t, "#!/bin/sh\necho 'kotlinc-jvm 2.5.0' >&2\n")
		m := newSystemManager(Config{ToolsDir: toolsDir})
		if err := m.Setup(); err != nil {
			t.Fatalf("Setup() error = %v, want ready", err)
		}
		if *hits != 0 {
			t.Errorf("setup downloaded %d time(s) despite healthy tools", *hits)
		}
	})

	t.Run("tool that does not run is not ready", func(t *testing.T) {
		broken := "#!/bin/sh\nexit 1\n"
		toolsDir := setupFixture(t, broken)
		serveKotlin(t, broken)
		m := newSystemManager(Config{ToolsDir: toolsDir})
		err := m.Setup()
		if err == nil || !strings.Contains(err.Error(), "does not run") {
			t.Fatalf("Setup() error = %v, want incomplete naming the broken tool", err)
		}
	})

	t.Run("managed version other than the pin is not ready", func(t *testing.T) {
		wrong := "#!/bin/sh\necho 'kotlinc-jvm 2.6.0' >&2\n"
		toolsDir := setupFixture(t, wrong)
		serveKotlin(t, wrong)
		m := newSystemManager(Config{ToolsDir: toolsDir})
		err := m.Setup()
		if err == nil || !strings.Contains(err.Error(), "expected "+PinnedKotlinVersion) {
			t.Fatalf("Setup() error = %v, want incomplete naming the pin", err)
		}
	})
}
