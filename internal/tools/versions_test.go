package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"2.4.0", "2.5.0", -1, true},
		{"2.5.0", "2.5.0", 0, true},
		{"2.5.1", "2.5.0", 1, true},
		{"2.4.0-release-123", "2.5.0", -1, true},
		{"9.6.0-alpha15", "9.2.0", 1, true},
		{"8.6.2-dev", "9.2.0", -1, true},
		{"2.19-12874835", "2.19", 0, true},
		{"2.20", "2.19", 1, true},
		{"21.0.13", "21", 1, true},
		{"1.8.0", "21", -1, true},
		{"35.0.1", "35.0.0", 1, true},
		// Numeric per component, never lexicographic: as text
		// "35.0.2" sorts after "35.0.10", but 10 > 2.
		{"35.0.10", "35.0.2", 1, true},
		{"35.0.2", "35.0.10", -1, true},
		{"unknown", "2.5.0", 0, false},
		{"", "2.5.0", 0, false},
		{"2.5.0", "unknown", 0, false},
	}
	for _, tc := range cases {
		got, ok := CompareVersions(tc.a, tc.b)
		if got != tc.want || ok != tc.ok {
			t.Errorf("CompareVersions(%q, %q) = %d, %v; want %d, %v",
				tc.a, tc.b, got, ok, tc.want, tc.ok)
		}
	}
}

func TestBelowMinimum(t *testing.T) {
	cases := []struct {
		tool, version string
		want          bool
	}{
		// The versions seen on a real device: an older Kotlin
		// compiler and an R8 without build metadata are below the
		// floor; an unknown zipalign is not evidence of old.
		{"kotlinc", "2.4.0", true},
		{"kotlinc", PinnedKotlinVersion, false},
		{"r8", "8.6.2-dev", true},
		{"r8", "9.2.4", false},
		{"d8", "9.6.0-alpha15", false},
		{"zipalign", "unknown", false},
		{"zipalign", "34.0.0", true},
		{"aapt2", "2.19-12874835", false},
		{"apksigner", "0.9", false},
		{"java", "17.0.1", true},
		{"java", "21.0.13", false},
		{"nosuchtool", "0.0.1", false},
	}
	for _, tc := range cases {
		if got := BelowMinimum(tc.tool, tc.version); got != tc.want {
			t.Errorf("BelowMinimum(%q, %q) = %v, want %v", tc.tool, tc.version, got, tc.want)
		}
	}
}

func TestExtractVersion(t *testing.T) {
	cases := []struct{ output, want string }{
		// The Termux launcher warning names a native library's
		// version before the compiler's own; the compiler's wins.
		{"Failed to load native library:jansi-2.4.0-d02d6718-libjansi.so. osinfo: Linux/arm64\n" +
			"info: kotlinc-jvm 2.5.0 (JRE 21.0.13.1)\n", "2.5.0"},
		{"kotlinc-jvm 2.4.0 (JRE 21)", "2.4.0"},
		{"Android Asset Packaging Tool (aapt) 2.19-12874835", "2.19-12874835"},
		{"D8 9.2.4-dev", "9.2.4-dev"},
		{"R8 9.6.0-alpha15", "9.6.0-alpha15"},
		{"0.9", "0.9"},
		{"1.18.3", "1.18.3"},
		{"openjdk version \"21.0.13.1\" 2026-11-17", "21.0.13"},
		{"no version here", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := ExtractVersion(tc.output); got != tc.want {
			t.Errorf("ExtractVersion(%q) = %q, want %q", tc.output, got, tc.want)
		}
	}
}

// The 16 KB capability is probed from the tool's own usage, never
// guessed from a version that Termux packages do not carry: a
// pre-35 zipalign (no "-P") and a tool that cannot run both fail.
func TestZipalignSupports16K(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("script fixture is POSIX-only")
	}
	write := func(script string) string {
		path := filepath.Join(t.TempDir(), "zipalign")
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	modern := write("#!/bin/sh\necho 'Usage: zipalign [-f] [-p] [-P <pagesize_kb>] [-v] 4 in.apk out.apk' >&2\nexit 1\n")
	if !ZipalignSupports16K(context.Background(), modern) {
		t.Error("build-tools 35+ usage not recognized as 16 KB capable")
	}
	old := write("#!/bin/sh\necho 'Usage: zipalign [-f] [-p] [-v] 4 in.apk out.apk' >&2\nexit 1\n")
	if ZipalignSupports16K(context.Background(), old) {
		t.Error("pre-35 usage without -P reported as 16 KB capable")
	}
	broken := write("#!/bin/sh\nexit 127\n")
	if ZipalignSupports16K(context.Background(), broken) {
		t.Error("non-running tool reported as 16 KB capable")
	}
	if ZipalignSupports16K(context.Background(), filepath.Join(t.TempDir(), "missing")) {
		t.Error("missing tool reported as 16 KB capable")
	}
	if ZipalignSupports16K(context.Background(), "") {
		t.Error("empty path reported as 16 KB capable")
	}
}
