package tools

import (
	"path/filepath"
	"strings"
	"testing"
)

func missingOf(names ...string) []MissingTool {
	var missing []MissingTool
	for _, name := range names {
		tool, _ := CatalogTool(name)
		missing = append(missing, MissingTool{BuildTool: tool})
	}
	return missing
}

// zipalign has no Termux package of its own: it ships in the aapt
// package, while aapt2 is its own subpackage. Asking pkg for a
// "zipalign" package fails the whole install transaction, so the
// catalog must never produce it.
func TestTermuxPackagesZipalignComesFromAapt(t *testing.T) {
	packages := TermuxPackages(missingOf("keytool", "java", "aapt2", "zipalign", "kotlinc", "d8"))
	want := []string{TermuxJDKPackage, "aapt2", "aapt"}
	if strings.Join(packages, " ") != strings.Join(want, " ") {
		t.Errorf("TermuxPackages = %v, want %v", packages, want)
	}
	for _, pkg := range packages {
		if pkg == "zipalign" || pkg == "kotlin" || pkg == "d8" || pkg == "apksigner" {
			t.Errorf("package %q must not be requested from pkg (jar download or aapt instead)", pkg)
		}
	}
}

// On Termux only the multi-platform jars/scripts are downloadable;
// the native tools and the JDK come from pkg.
func TestDownloadableNamesTermuxExcludesNativeAndJDK(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "usr")
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "test")

	got := DownloadableNames(missingOf("keytool", "aapt2", "zipalign", "kotlinc", "apksigner", "d8", "r8", "bundletool"))
	want := "kotlinc apksigner d8 r8 bundletool"
	if strings.Join(got, " ") != want {
		t.Errorf("DownloadableNames = %v, want [%s]", got, want)
	}
}

// The missing-tools error is one short block: names once, the exact
// pkg command, and the setup download line — never a repeated
// per-tool tools-dir path.
func TestMissingGuidanceTermuxShortBlock(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "usr")
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "test")

	guidance := MissingGuidance(missingOf("aapt2", "zipalign", "kotlinc", "apksigner", "d8", "r8"))
	lines := strings.Split(guidance, "\n")
	if len(lines) > 3 {
		t.Errorf("guidance has %d lines, want at most 3:\n%s", len(lines), guidance)
	}
	for _, want := range []string{
		"missing build tools: aapt2, zipalign, kotlinc, apksigner, d8, r8",
		"pkg install -y aapt2 aapt",
		"tamk setup",
	} {
		if !strings.Contains(guidance, want) {
			t.Errorf("guidance lacks %q:\n%s", want, guidance)
		}
	}
	if strings.Contains(guidance, ".tamk") || strings.Contains(guidance, prefix) {
		t.Errorf("guidance leaks a filesystem path:\n%s", guidance)
	}
	if strings.Contains(guidance, "pkg install -y aapt2 zipalign") {
		t.Errorf("guidance asks pkg for the nonexistent zipalign package:\n%s", guidance)
	}
}

// On non-amd64 desktop Linux the native tools are not downloadable
// either (only the jars are); guidance must not send the user into
// a setup loop that can never provide them.
func TestDownloadableNamesLinuxArm64ExcludesNative(t *testing.T) {
	got := downloadableNames(missingOf("aapt2", "zipalign", "kotlinc", "d8"), "linux", "arm64", false)
	if strings.Join(got, " ") != "kotlinc d8" {
		t.Errorf("downloadableNames(linux/arm64) = %v, want [kotlinc d8]", got)
	}
	got = downloadableNames(missingOf("aapt2", "zipalign", "kotlinc"), "linux", "amd64", false)
	if strings.Join(got, " ") != "aapt2 zipalign kotlinc" {
		t.Errorf("downloadableNames(linux/amd64) = %v, want all", got)
	}
}
