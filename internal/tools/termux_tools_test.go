//go:build !windows

package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The official build-tools archive only provides runnable native
// binaries on desktop amd64/macOS. On Termux and non-amd64 Linux
// tamk must extract the jars only — never install a binary that
// cannot execute and then fail mid-build.
func TestBuildToolsPlanJarsOnlyWhereNativeCannotRun(t *testing.T) {
	cases := []struct {
		goos, goarch string
		termux       bool
		jarsOnly     bool
	}{
		{"linux", "amd64", false, false},
		{"darwin", "arm64", false, false},
		{"linux", "arm64", true, true},   // Termux, linux build
		{"android", "arm64", true, true}, // Termux, android build
		{"linux", "arm64", false, true},  // desktop arm64: no native download
		{"linux", "amd64", true, true},   // Termux x86_64: bionic, still jars only
	}
	for _, c := range cases {
		url, jarsOnly, err := buildToolsPlan(c.goos, c.goarch, c.termux)
		if err != nil {
			t.Errorf("buildToolsPlan(%s/%s termux=%v) error = %v", c.goos, c.goarch, c.termux, err)
			continue
		}
		if jarsOnly != c.jarsOnly {
			t.Errorf("buildToolsPlan(%s/%s termux=%v) jarsOnly = %v, want %v", c.goos, c.goarch, c.termux, jarsOnly, c.jarsOnly)
		}
		if !strings.HasPrefix(url, "https://dl.google.com/android/repository/build-tools_r") {
			t.Errorf("buildToolsPlan(%s/%s) url = %q, want official Google repository", c.goos, c.goarch, url)
		}
		// The archive name drops trailing .0 components: the
		// 37.0.0 pin ships as build-tools_r37_<os>.zip, and the
		// full-pin name would 404.
		if strings.Contains(url, "r37.0.0") || !strings.Contains(url, "build-tools_r37_") {
			t.Errorf("buildToolsPlan(%s/%s) url = %q, want r37 archive name for the 37.0.0 pin", c.goos, c.goarch, url)
		}
	}
}

// Tools installed by Termux packages resolve from where the packages
// actually put them, with a scrubbed PATH: native binaries and
// wrappers in $PREFIX/bin, kotlin under $PREFIX/opt/kotlin, and the
// apksigner/d8 jars in $PREFIX/share/java run through the resolved
// JDK java (the wrappers exec a bare `java` from the PATH).
func TestResolveToolsFromTermuxPackageLocations(t *testing.T) {
	root := t.TempDir()
	prefix := filepath.Join(root, "usr")
	toolsDir := filepath.Join(root, "home", ".tamk", "tools", "android")
	write := func(rel string, mode os.FileMode) string {
		path := filepath.Join(prefix, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fake"), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	java := write(filepath.Join("lib", "jvm", "java-21-openjdk", "bin", "java"), 0o755)
	aapt2 := write(filepath.Join("bin", "aapt2"), 0o755)
	zipalign := write(filepath.Join("bin", "zipalign"), 0o755)
	kotlinc := write(filepath.Join("opt", "kotlin", "bin", "kotlinc"), 0o755)
	d8Jar := write(filepath.Join("share", "java", "d8.jar"), 0o644)
	apksignerJar := write(filepath.Join("share", "java", "apksigner.jar"), 0o644)
	// Wrappers exist too; the jar form must win for d8/r8/apksigner.
	write(filepath.Join("bin", "d8"), 0o755)
	write(filepath.Join("bin", "r8"), 0o755)
	write(filepath.Join("bin", "apksigner"), 0o755)

	t.Setenv("PATH", t.TempDir())
	t.Setenv("JAVA_HOME", "")
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "test")
	t.Setenv("HOME", filepath.Join(root, "home"))

	m := newSystemManager(Config{ToolsDir: toolsDir})
	ctx := context.Background()
	checks := []struct {
		name string
		got  func() (string, error)
		want string
	}{
		{"aapt2", func() (string, error) { return m.AAPT2(ctx) }, aapt2},
		{"zipalign", func() (string, error) { return m.Zipalign(ctx) }, zipalign},
		{"kotlinc", func() (string, error) { return m.KotlinCompiler(ctx) }, kotlinc},
		{"d8", func() (string, error) { return m.D8(ctx) }, java + " -cp " + d8Jar + " com.android.tools.r8.D8"},
		{"r8", func() (string, error) { return m.R8(ctx) }, java + " -cp " + d8Jar + " com.android.tools.r8.R8"},
		{"apksigner", func() (string, error) { return m.ApkSigner(ctx) }, java + " -jar " + apksignerJar},
	}
	for _, c := range checks {
		got, err := c.got()
		if err != nil || got != c.want {
			t.Errorf("%s = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	if missing := CheckMissing(ctx, m, []string{"java", "aapt2", "zipalign", "kotlinc", "apksigner", "d8", "r8"}); len(missing) > 0 {
		t.Errorf("CheckMissing = %v, want none", Names(missing))
	}
}

// On Termux, downloading the missing tools fetches the jars and the
// Kotlin compiler into the managed tools directory and extracts NO
// native binary from the build-tools archive; aapt2/zipalign stay
// missing for pkg. Fixture archives are served over loopback.
func TestDownloadMissingToolsTermuxJarsOnly(t *testing.T) {
	zipBytes := func(entries map[string]string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, body := range entries {
			w, err := zw.Create(name)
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
		return buf.Bytes()
	}
	buildToolsZip := zipBytes(map[string]string{
		"android-15/aapt2":             "native-x86_64",
		"android-15/zipalign":          "native-x86_64",
		"android-15/lib/apksigner.jar": "apksigner-jar",
		"android-15/lib/d8.jar":        "d8-jar",
		"android-15/NOTICE.txt":        "notice",
	})
	kotlinZip := zipBytes(map[string]string{
		"kotlinc/bin/kotlinc":                     "#!/bin/sh\n",
		"kotlinc/lib/compose-compiler-plugin.jar": "plugin",
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/build-tools.zip":
			_, _ = w.Write(buildToolsZip)
		case "/kotlin.zip":
			_, _ = w.Write(kotlinZip)
		case "/bundletool.jar":
			_, _ = w.Write([]byte("bundletool-jar"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	oldBuild, oldKotlin, oldBundle := buildToolsDownloadURL, kotlinDownloadURL, bundletoolDownloadURL
	buildToolsDownloadURL = server.URL + "/build-tools.zip"
	buildToolsDownloadSHA256 = ""
	kotlinDownloadSHA256 = ""
	bundletoolDownloadSHA256 = ""
	kotlinDownloadURL = server.URL + "/kotlin.zip"
	bundletoolDownloadURL = server.URL + "/bundletool.jar"
	defer func() {
		buildToolsDownloadURL, kotlinDownloadURL, bundletoolDownloadURL = oldBuild, oldKotlin, oldBundle
		buildToolsDownloadSHA256, kotlinDownloadSHA256, bundletoolDownloadSHA256 = "", KotlinCompilerSHA256, BundletoolSHA256
	}()

	root := t.TempDir()
	prefix := filepath.Join(root, "usr")
	toolsDir := filepath.Join(root, "home", ".tamk", "tools", "android")
	jdk := filepath.Join(root, "jdk")
	if err := os.MkdirAll(filepath.Join(jdk, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jdk, "bin", "java"), []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("JAVA_HOME", jdk)
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "test")
	t.Setenv("HOME", filepath.Join(root, "home"))

	m := newSystemManager(Config{ToolsDir: toolsDir})
	ctx := context.Background()
	names := []string{"aapt2", "zipalign", "kotlinc", "apksigner", "d8", "r8", "bundletool"}
	if err := m.DownloadMissingTools(ctx, names); err != nil {
		t.Fatalf("DownloadMissingTools() error = %v", err)
	}

	for _, rel := range []string{
		filepath.Join("build-tools", "lib", "apksigner.jar"),
		filepath.Join("build-tools", "lib", "d8.jar"),
		filepath.Join("kotlinc", "bin", "kotlinc"),
		"bundletool.jar",
	} {
		if _, err := os.Stat(filepath.Join(toolsDir, rel)); err != nil {
			t.Errorf("downloaded tool %s missing: %v", rel, err)
		}
	}
	for _, rel := range []string{
		filepath.Join("build-tools", "aapt2"),
		filepath.Join("build-tools", "zipalign"),
	} {
		if _, err := os.Stat(filepath.Join(toolsDir, rel)); !os.IsNotExist(err) {
			t.Errorf("native binary %s was extracted on Termux; it cannot run there", rel)
		}
	}
	missing := CheckMissing(ctx, m, names)
	if got := strings.Join(Names(missing), " "); got != "aapt2 zipalign" {
		t.Errorf("still missing = %q, want only the pkg natives", got)
	}
	if guidance := MissingGuidance(missing); !strings.Contains(guidance, "pkg install -y aapt2 aapt") {
		t.Errorf("guidance = %q, want exact pkg command", guidance)
	}
}

// Setup (nil names) provisions the pinned copy of a tool whose PATH
// version is below the supported minimum, and leaves a tool at or
// above the minimum alone: no download without need.
func TestSetupDownloadsOnlyOutdatedOrMissingTools(t *testing.T) {
	zipBytes := func(entries map[string]string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, body := range entries {
			w, err := zw.Create(name)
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
		return buf.Bytes()
	}
	buildToolsZip := zipBytes(map[string]string{
		"android-15/aapt2":             "native",
		"android-15/zipalign":          "native",
		"android-15/lib/apksigner.jar": "apksigner-jar",
		"android-15/lib/d8.jar":        "d8-jar",
	})
	kotlinZip := zipBytes(map[string]string{
		"kotlinc/bin/kotlinc": "#!/bin/sh\n",
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/build-tools.zip":
			_, _ = w.Write(buildToolsZip)
		case "/kotlin.zip":
			_, _ = w.Write(kotlinZip)
		case "/bundletool.jar":
			_, _ = w.Write([]byte("bundletool-jar"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldBuild, oldKotlin, oldBundle := buildToolsDownloadURL, kotlinDownloadURL, bundletoolDownloadURL
	buildToolsDownloadURL = server.URL + "/build-tools.zip"
	buildToolsDownloadSHA256 = ""
	kotlinDownloadSHA256 = ""
	bundletoolDownloadSHA256 = ""
	kotlinDownloadURL = server.URL + "/kotlin.zip"
	bundletoolDownloadURL = server.URL + "/bundletool.jar"
	defer func() {
		buildToolsDownloadURL, kotlinDownloadURL, bundletoolDownloadURL = oldBuild, oldKotlin, oldBundle
		buildToolsDownloadSHA256, kotlinDownloadSHA256, bundletoolDownloadSHA256 = "", KotlinCompilerSHA256, BundletoolSHA256
	}()

	for _, tc := range []struct {
		name        string
		pathVersion string
		wantManaged bool
	}{
		{"outdated PATH compiler is replaced by the pin", "2.4.0", true},
		{"current PATH compiler is left alone", PinnedKotlinVersion, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			pathDir := filepath.Join(root, "bin")
			if err := os.MkdirAll(pathDir, 0o755); err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\necho 'kotlinc-jvm " + tc.pathVersion + " (JRE 21)' >&2\n"
			if err := os.WriteFile(filepath.Join(pathDir, "kotlinc"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			jdk := filepath.Join(root, "jdk")
			if err := os.MkdirAll(filepath.Join(jdk, "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(jdk, "bin", "java"), []byte("fake"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", pathDir)
			t.Setenv("JAVA_HOME", jdk)
			t.Setenv("PREFIX", "")
			t.Setenv("TERMUX_VERSION", "")
			t.Setenv("HOME", root)

			toolsDir := filepath.Join(root, "tools")
			m := newSystemManager(Config{ToolsDir: toolsDir})
			if err := m.downloadMissingTools(context.Background(), nil); err != nil {
				t.Fatalf("downloadMissingTools(setup) error = %v", err)
			}
			managed := filepath.Join(toolsDir, "kotlinc", "bin", "kotlinc")
			if _, err := os.Stat(managed); tc.wantManaged && err != nil {
				t.Errorf("managed kotlinc not downloaded for PATH %s: %v", tc.pathVersion, err)
			} else if !tc.wantManaged && !os.IsNotExist(err) {
				t.Errorf("managed kotlinc downloaded despite PATH %s being current", tc.pathVersion)
			}
			// Missing tools are provisioned either way.
			if _, err := os.Stat(filepath.Join(toolsDir, "build-tools", "lib", "d8.jar")); err != nil {
				t.Errorf("missing build tools not downloaded: %v", err)
			}
		})
	}
}
