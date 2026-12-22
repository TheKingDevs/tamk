package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeFS builds a resolver over a set of executable file paths.
func fakeResolver(t *testing.T, goos string, termux bool, prefix, toolsDir string, env map[string]string, pathHits map[string]string, files ...string) jdkResolver {
	t.Helper()
	fileSet := map[string]bool{}
	dirs := map[string][]os.DirEntry{}
	for _, f := range files {
		fileSet[f] = true
		// Register every ancestor so readDir can list JVM roots.
		for dir := filepath.Dir(f); dir != "." && dir != string(filepath.Separator) && filepath.Dir(dir) != dir; dir = filepath.Dir(dir) {
			parent := filepath.Dir(dir)
			found := false
			for _, e := range dirs[parent] {
				if e.Name() == filepath.Base(dir) {
					found = true
				}
			}
			if !found {
				dirs[parent] = append(dirs[parent], fakeDirEntry{name: filepath.Base(dir), dir: true})
			}
		}
	}
	return jdkResolver{
		lookPath: func(name string) (string, error) {
			if p, ok := pathHits[name]; ok {
				return p, nil
			}
			return "", errors.New("not in PATH")
		},
		getenv: func(key string) string { return env[key] },
		stat: func(path string) (os.FileInfo, error) {
			if fileSet[path] {
				return fakeFileInfo{name: filepath.Base(path), mode: 0o755}, nil
			}
			return nil, os.ErrNotExist
		},
		readDir: func(path string) ([]os.DirEntry, error) {
			if entries, ok := dirs[path]; ok {
				return entries, nil
			}
			return nil, os.ErrNotExist
		},
		goos:         goos,
		termux:       termux,
		termuxPrefix: prefix,
		toolsDir:     toolsDir,
		home:         "/home/tester",
	}
}

type fakeDirEntry struct {
	name string
	dir  bool
}

func (e fakeDirEntry) Name() string               { return e.name }
func (e fakeDirEntry) IsDir() bool                { return e.dir }
func (e fakeDirEntry) Type() os.FileMode          { return 0 }
func (e fakeDirEntry) Info() (os.FileInfo, error) { return fakeFileInfo{name: e.name}, nil }

type fakeFileInfo struct {
	name string
	mode os.FileMode
}

func (i fakeFileInfo) Name() string       { return i.name }
func (i fakeFileInfo) Size() int64        { return 1 }
func (i fakeFileInfo) Mode() os.FileMode  { return i.mode }
func (i fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (i fakeFileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i fakeFileInfo) Sys() any           { return nil }

// Precedence: PATH beats JAVA_HOME beats the Termux JVM beats the
// managed tools directory.
func TestJDKResolverPrecedence(t *testing.T) {
	prefix := "/data/data/com.termux/files/usr"
	toolsDir := "/home/tester/.tamk/tools/android"
	javaHome := "/opt/jdk"
	termuxKeytool := filepath.Join(prefix, "lib", "jvm", "java-21-openjdk", "bin", "keytool")
	managedKeytool := filepath.Join(toolsDir, "bin", "keytool")
	javaHomeKeytool := filepath.Join(javaHome, "bin", "keytool")

	all := []string{termuxKeytool, managedKeytool, javaHomeKeytool}

	r := fakeResolver(t, "android", true, prefix, toolsDir,
		map[string]string{"JAVA_HOME": javaHome},
		map[string]string{"keytool": "/prefix/bin/keytool"}, all...)
	if got, err := r.resolve("keytool"); err != nil || got != "/prefix/bin/keytool" {
		t.Errorf("PATH: got %q, %v", got, err)
	}

	r = fakeResolver(t, "android", true, prefix, toolsDir,
		map[string]string{"JAVA_HOME": javaHome}, nil, all...)
	if got, err := r.resolve("keytool"); err != nil || got != javaHomeKeytool {
		t.Errorf("JAVA_HOME: got %q, %v; want %q", got, err, javaHomeKeytool)
	}

	r = fakeResolver(t, "android", true, prefix, toolsDir, nil, nil, all...)
	if got, err := r.resolve("keytool"); err != nil || got != termuxKeytool {
		t.Errorf("Termux JVM: got %q, %v; want %q", got, err, termuxKeytool)
	}

	r = fakeResolver(t, "android", true, prefix, toolsDir, nil, nil, managedKeytool)
	if got, err := r.resolve("keytool"); err != nil || got != managedKeytool {
		t.Errorf("managed: got %q, %v; want %q", got, err, managedKeytool)
	}
}

// The Termux failure mode: keytool exists only inside the JVM
// directory, off the PATH and without JAVA_HOME. It must still
// resolve, java-21 must win over java-17, and java-17 alone must
// still work as a fallback.
func TestJDKResolverTermuxJVMVariants(t *testing.T) {
	prefix := "/data/data/com.termux/files/usr"
	kt21 := filepath.Join(prefix, "lib", "jvm", "java-21-openjdk", "bin", "keytool")
	kt17 := filepath.Join(prefix, "lib", "jvm", "java-17-openjdk", "bin", "keytool")
	prefixBin := filepath.Join(prefix, "bin", "keytool")

	r := fakeResolver(t, "android", true, prefix, "", nil, nil, kt17, kt21, prefixBin)
	if got, err := r.resolve("keytool"); err != nil || got != kt21 {
		t.Errorf("21 over 17/prefix-bin: got %q, %v; want %q", got, err, kt21)
	}

	r = fakeResolver(t, "android", true, prefix, "", nil, nil, kt17)
	if got, err := r.resolve("keytool"); err != nil || got != kt17 {
		t.Errorf("17 fallback: got %q, %v; want %q", got, err, kt17)
	}

	r = fakeResolver(t, "android", true, prefix, "", nil, nil, prefixBin)
	if got, err := r.resolve("keytool"); err != nil || got != prefixBin {
		t.Errorf("prefix bin: got %q, %v; want %q", got, err, prefixBin)
	}

	// $PREFIX alone (other Termux signals scrubbed) still finds it.
	r = fakeResolver(t, "linux", false, "", "",
		map[string]string{"PREFIX": prefix}, nil, kt21)
	if got, err := r.resolve("keytool"); err != nil || got != kt21 {
		t.Errorf("PREFIX env: got %q, %v; want %q", got, err, kt21)
	}
}

// JVM directory names order by numeric version, never as text:
// lexicographic order puts java-9 ahead of java-17 and 21.0.2
// ahead of 21.0.10, so the older JDK would shadow the newer one
// whenever the pinned java-21 directory is absent.
func TestJDKResolverNumericVersionOrder(t *testing.T) {
	prefix := "/data/data/com.termux/files/usr"
	jvm := func(name string) string {
		return filepath.Join(prefix, "lib", "jvm", name, "bin", "keytool")
	}

	r := fakeResolver(t, "android", true, prefix, "", nil, nil,
		jvm("java-9-openjdk"), jvm("java-17-openjdk"))
	if got, err := r.resolve("keytool"); err != nil || got != jvm("java-17-openjdk") {
		t.Errorf("17 over 9: got %q, %v; want %q", got, err, jvm("java-17-openjdk"))
	}

	r = fakeResolver(t, "android", true, prefix, "", nil, nil,
		jvm("java-21.0.2-openjdk"), jvm("java-21.0.10-openjdk"))
	if got, err := r.resolve("keytool"); err != nil || got != jvm("java-21.0.10-openjdk") {
		t.Errorf("21.0.10 over 21.0.2: got %q, %v; want %q", got, err, jvm("java-21.0.10-openjdk"))
	}
}

func TestJDKResolverMissingGuidance(t *testing.T) {
	cases := []struct {
		goos   string
		termux bool
		want   string
	}{
		{"android", true, "pkg install -y openjdk-21"},
		{"linux", false, "sudo apt install openjdk-21-jdk"},
		{"darwin", false, "brew install openjdk@21"},
		{"windows", false, "winget install --exact --id Microsoft.OpenJDK.21"},
	}
	for _, tc := range cases {
		r := fakeResolver(t, tc.goos, tc.termux, "", "", nil, nil)
		_, err := r.resolve("keytool")
		if err == nil {
			t.Fatalf("%s: expected error", tc.goos)
		}
		if !errors.Is(err, ErrJDKToolNotFound) {
			t.Errorf("%s: error %v does not match ErrJDKToolNotFound", tc.goos, err)
		}
		var missing *MissingJDKToolError
		if !errors.As(err, &missing) || missing.Tool != "keytool" {
			t.Errorf("%s: error %v is not a typed missing-keytool error", tc.goos, err)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: guidance %q does not contain %q", tc.goos, err.Error(), tc.want)
		}
	}
}

// Windows: a plain "java" request finds java.exe under JAVA_HOME.
func TestJDKResolverWindowsExe(t *testing.T) {
	javaHome := `C:\Program Files\Microsoft\jdk-21`
	want := filepath.Join(javaHome, "bin", "java.exe")
	r := fakeResolver(t, "windows", false, "", "",
		map[string]string{"JAVA_HOME": javaHome}, nil, want)
	if got, err := r.resolve("java"); err != nil || got != want {
		t.Errorf("windows java.exe: got %q, %v; want %q", got, err, want)
	}
}

// Real filesystem: keytool only in the simulated Termux JVM tree,
// empty PATH, no JAVA_HOME.
func TestResolveKeytoolTermuxTreeOnDisk(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "usr")
	binDir := filepath.Join(prefix, "lib", "jvm", "java-21-openjdk", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(binDir, "keytool")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("JAVA_HOME", "")
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "test")
	got, err := ResolveKeytool(t.TempDir())
	if err != nil || got != want {
		t.Errorf("ResolveKeytool() = %q, %v; want %q", got, err, want)
	}
}
