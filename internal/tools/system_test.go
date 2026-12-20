//go:build !windows

package tools

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tools downloaded by `tamk setup` into the tools directory must resolve
// even when the PATH has none of them.
func TestResolveToolFromToolsDir(t *testing.T) {
	toolsDir := t.TempDir()
	m := newSystemManager(Config{ToolsDir: toolsDir})

	// Empty PATH: nothing resolves from the system.
	t.Setenv("PATH", t.TempDir())

	aapt2 := filepath.Join(toolsDir, "build-tools", "aapt2")
	if err := os.MkdirAll(filepath.Dir(aapt2), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aapt2, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := m.AAPT2(context.Background())
	if err != nil || got != aapt2 {
		t.Errorf("AAPT2() = %q, %v; want %q", got, err, aapt2)
	}

	kotlinc := filepath.Join(toolsDir, "kotlinc", "bin", "kotlinc")
	if err := os.MkdirAll(filepath.Dir(kotlinc), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kotlinc, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = m.KotlinCompiler(context.Background())
	if err != nil || got != kotlinc {
		t.Errorf("KotlinCompiler() = %q, %v; want %q", got, err, kotlinc)
	}

	// Missing tools must say how to get them.
	if _, err := m.Zipalign(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "tamk setup") {
		t.Errorf("Zipalign() error = %v, want hint to run tamk setup", err)
	}
}

// R8 resolves through the d8.jar downloaded with build-tools.
func TestR8ResolvesViaD8Jar(t *testing.T) {
	toolsDir := t.TempDir()
	m := newSystemManager(Config{ToolsDir: toolsDir})
	t.Setenv("PATH", t.TempDir())

	jdk := t.TempDir()
	t.Setenv("JAVA_HOME", jdk)
	if err := os.MkdirAll(filepath.Join(jdk, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	javaPath := filepath.Join(jdk, "bin", "java")
	if err := os.WriteFile(javaPath, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}

	d8Jar := filepath.Join(toolsDir, "build-tools", "lib", "d8.jar")
	if err := os.MkdirAll(filepath.Dir(d8Jar), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d8Jar, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := m.R8(context.Background())
	if err != nil {
		t.Fatalf("R8() error = %v", err)
	}
	want := javaPath + " -cp " + d8Jar + " com.android.tools.r8.R8"
	if got != want {
		t.Errorf("R8() = %q, want %q", got, want)
	}
}

// extractZip strips the archive's top directory, keeps only allowed
// files, preserves executable bits and refuses zip-slip entries.
func TestExtractZipSubsetAndSlip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "tools.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	write := func(name, body string, mode os.FileMode) {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write("android-15/aapt2", "binary", 0o755)
	write("android-15/lib/d8.jar", "jar", 0o644)
	write("android-15/lld", "huge", 0o755)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	dest := filepath.Join(dir, "build-tools")
	if err := extractZip(zipPath, dest, true, func(rel string) bool {
		return buildToolsFiles[rel]
	}); err != nil {
		t.Fatalf("extractZip() error = %v", err)
	}
	info, err := os.Stat(filepath.Join(dest, "aapt2"))
	if err != nil {
		t.Fatalf("aapt2 not extracted: %v", err)
	}
	if info.Mode()&0o111 == 0 {
		t.Error("aapt2 lost its executable bit")
	}
	if _, err := os.Stat(filepath.Join(dest, "lib", "d8.jar")); err != nil {
		t.Errorf("d8.jar not extracted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "lld")); !os.IsNotExist(err) {
		t.Error("unneeded file lld was extracted")
	}

	// Zip-slip entry must be rejected, nothing written outside.
	evilPath := filepath.Join(dir, "evil.zip")
	f, err = os.Create(evilPath)
	if err != nil {
		t.Fatal(err)
	}
	zw = zip.NewWriter(f)
	w, err := zw.Create("../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("evil"))
	zw.Close()
	f.Close()
	err = extractZip(evilPath, filepath.Join(dir, "out"), false, func(string) bool { return true })
	if err == nil {
		t.Error("extractZip accepted a zip-slip entry")
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); !os.IsNotExist(err) {
		t.Error("zip-slip entry was written outside the target directory")
	}
}

// The managed build-tools apksigner/d8 scripts exec a bare `java`
// from the PATH. With a scrubbed PATH (JDK only in JAVA_HOME) they
// must resolve to the sibling jar run through the resolved java,
// exactly like the Termux package wrappers.
func TestManagedApksignerAndD8ResolveViaJar(t *testing.T) {
	toolsDir := t.TempDir()
	m := newSystemManager(Config{ToolsDir: toolsDir})
	t.Setenv("PATH", t.TempDir())

	jdk := t.TempDir()
	t.Setenv("JAVA_HOME", jdk)
	if err := os.MkdirAll(filepath.Join(jdk, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	javaPath := filepath.Join(jdk, "bin", "java")
	if err := os.WriteFile(javaPath, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		filepath.Join("build-tools", "apksigner"),
		filepath.Join("build-tools", "d8"),
		filepath.Join("build-tools", "lib", "apksigner.jar"),
		filepath.Join("build-tools", "lib", "d8.jar"),
	} {
		path := filepath.Join(toolsDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fake"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got, err := m.ApkSigner(context.Background())
	if err != nil {
		t.Fatalf("ApkSigner() error = %v", err)
	}
	want := javaPath + " -jar " + filepath.Join(toolsDir, "build-tools", "lib", "apksigner.jar")
	if got != want {
		t.Errorf("ApkSigner() = %q, want %q", got, want)
	}
	got, err = m.D8(context.Background())
	if err != nil {
		t.Fatalf("D8() error = %v", err)
	}
	want = javaPath + " -cp " + filepath.Join(toolsDir, "build-tools", "lib", "d8.jar") + " com.android.tools.r8.D8"
	if got != want {
		t.Errorf("D8() = %q, want %q", got, want)
	}
}

// The managed pinned copy wins over the PATH and over Termux
// package locations: the same sources must not build differently
// because a device carries an older tool. Without a managed copy,
// the PATH/Termux copy still resolves (offline builds keep working).
func TestManagedPinnedToolsWinOverPathAndTermux(t *testing.T) {
	root := t.TempDir()
	toolsDir := filepath.Join(root, "tools")
	prefix := filepath.Join(root, "usr")
	pathDir := filepath.Join(root, "bin")
	write := func(base, rel string, mode os.FileMode) string {
		path := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fake"), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// PATH copies of everything.
	for _, name := range []string{"aapt2", "zipalign", "kotlinc", "bundletool"} {
		write(pathDir, name, 0o755)
	}
	// Termux package jars and kotlin.
	write(prefix, filepath.Join("share", "java", "d8.jar"), 0o644)
	write(prefix, filepath.Join("share", "java", "apksigner.jar"), 0o644)
	write(prefix, filepath.Join("opt", "kotlin", "bin", "kotlinc"), 0o755)
	// Managed pinned copies.
	managedAAPT2 := write(toolsDir, filepath.Join("build-tools", "aapt2"), 0o755)
	managedZipalign := write(toolsDir, filepath.Join("build-tools", "zipalign"), 0o755)
	managedKotlinc := write(toolsDir, filepath.Join("kotlinc", "bin", "kotlinc"), 0o755)
	managedD8Jar := write(toolsDir, filepath.Join("build-tools", "lib", "d8.jar"), 0o644)
	managedSignerJar := write(toolsDir, filepath.Join("build-tools", "lib", "apksigner.jar"), 0o644)
	managedBundleJar := write(toolsDir, "bundletool.jar", 0o644)
	jdk := filepath.Join(root, "jdk")
	java := write(jdk, filepath.Join("bin", "java"), 0o755)

	t.Setenv("PATH", pathDir)
	t.Setenv("JAVA_HOME", jdk)
	t.Setenv("PREFIX", prefix)
	t.Setenv("HOME", root)
	// Not a Termux environment for the native preference; the
	// prefix locations above still exercise the jar preference.
	t.Setenv("TERMUX_VERSION", "")

	m := newSystemManager(Config{ToolsDir: toolsDir})
	ctx := context.Background()
	checks := []struct {
		name string
		got  func() (string, error)
		want string
	}{
		{"aapt2", func() (string, error) { return m.AAPT2(ctx) }, managedAAPT2},
		{"zipalign", func() (string, error) { return m.Zipalign(ctx) }, managedZipalign},
		{"kotlinc", func() (string, error) { return m.KotlinCompiler(ctx) }, managedKotlinc},
		{"d8", func() (string, error) { return m.D8(ctx) }, java + " -cp " + managedD8Jar + " com.android.tools.r8.D8"},
		{"r8", func() (string, error) { return m.R8(ctx) }, java + " -cp " + managedD8Jar + " com.android.tools.r8.R8"},
		{"apksigner", func() (string, error) { return m.ApkSigner(ctx) }, java + " -jar " + managedSignerJar},
		{"bundletool", func() (string, error) { return m.Bundletool(ctx) }, java + " -jar " + managedBundleJar},
	}
	for _, c := range checks {
		got, err := c.got()
		if err != nil || got != c.want {
			t.Errorf("%s = %q, %v; want managed %q", c.name, got, err, c.want)
		}
	}
}

// Setup's jar step must not extract the managed copy beside a jar
// the user pointed at: their file is the one source.
func TestEnsureAndroidJarSkipsManagedCopyForUserJar(t *testing.T) {
	home := t.TempDir()
	devDir := filepath.Join(home, "development")
	toolsDir := filepath.Join(home, "tools", "linux")
	own := filepath.Join(home, "my-sdk", "android.jar")
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("my-platform"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := newSystemManager(Config{
		DevDir: devDir, SDKPath: own, SDKPathExplicit: true, ToolsDir: toolsDir,
	})
	if err := m.ensureAndroidJar(); err != nil {
		t.Fatalf("ensureAndroidJar: %v", err)
	}
	if _, err := os.Stat(canonicalAndroidJarPath(toolsDir)); !os.IsNotExist(err) {
		t.Errorf("managed copy extracted beside the user's jar: %v", err)
	}
	got, err := m.SDKJar()
	if err != nil || got != own {
		t.Errorf("SDKJar = %q, %v; want the user's %q", got, err, own)
	}
}
