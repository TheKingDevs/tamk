package tools

// SHA-256 pins for the official tool archives tamk downloads.
// Each digest was computed from the archive served by the official
// distribution point named next to it; bumping a version pin in
// versions.go requires recomputing the matching digest from the new
// official archive. A download whose digest differs is refused
// before extraction.
const (
	// dl.google.com/android/repository/build-tools_r37_linux.zip
	BuildToolsLinuxSHA256 = "01af179347cbcd9c208b7f8171f7b21f6dd1d2f85bcd15e88caa51d5d7b86060"
	// dl.google.com/android/repository/build-tools_r37_macosx.zip
	BuildToolsMacOSSHA256 = "b5b1ac529028a49f11b596b89d9b34252e0f39388ee7dbd16ae3110f1c9c5722"
	// dl.google.com/android/repository/build-tools_r37_windows.zip
	BuildToolsWindowsSHA256 = "68075aa319ed8a01cf1a565ed1e61a3c1a801dd49191c35851248dc293c33b1a"
	// github.com/JetBrains/kotlin/releases/download/v2.5.0/kotlin-compiler-2.5.0.zip
	KotlinCompilerSHA256 = "eed3e0c994d7588d27f74e80c5623a97118006d78ed2c5bb756af97903815a27"
	// github.com/google/bundletool/releases/download/1.18.3/bundletool-all-1.18.3.jar
	BundletoolSHA256 = "a099cfa1543f55593bc2ed16a70a7c67fe54b1747bb7301f37fdfd6d91028e29"
	// github.com/skylot/jadx/releases/download/v1.5.7/jadx-1.5.7.zip
	JadxSHA256 = "1755e4242ade71a077438723689f404079592ec7764a3a0572f98fef94ebcbf3"
	// github.com/iBotPeaches/Apktool/releases/download/v3.0.3/apktool_3.0.3.jar
	ApktoolSHA256 = "dbf930b076c6b9be08d57c449cacefc3bdd6b71ebd59b3066fc0e1f5b14f9423"
)

// ToolDownloadPin describes one pinned downloadable archive for the
// lockfile and doctor output.
type ToolDownloadPin struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
}

// DownloadPins returns every pinned tool archive for this platform
// family. Windows uses the official build-tools archive too, so no
// unpinned "latest" download remains.
func DownloadPins(goos string) []ToolDownloadPin {
	buildToolsURL := "https://dl.google.com/android/repository/build-tools_r37_linux.zip"
	buildToolsSHA := BuildToolsLinuxSHA256
	switch goos {
	case "darwin":
		buildToolsURL = "https://dl.google.com/android/repository/build-tools_r37_macosx.zip"
		buildToolsSHA = BuildToolsMacOSSHA256
	case "windows":
		buildToolsURL = "https://dl.google.com/android/repository/build-tools_r37_windows.zip"
		buildToolsSHA = BuildToolsWindowsSHA256
	}
	return []ToolDownloadPin{
		{Name: "build-tools", Version: PinnedBuildToolsVersion, URL: buildToolsURL, SHA256: buildToolsSHA},
		{Name: "kotlin-compiler", Version: PinnedKotlinVersion, URL: "https://github.com/JetBrains/kotlin/releases/download/v" + PinnedKotlinVersion + "/kotlin-compiler-" + PinnedKotlinVersion + ".zip", SHA256: KotlinCompilerSHA256},
		{Name: "bundletool", Version: PinnedBundletoolVersion, URL: "https://github.com/google/bundletool/releases/download/" + PinnedBundletoolVersion + "/bundletool-all-" + PinnedBundletoolVersion + ".jar", SHA256: BundletoolSHA256},
		{Name: ToolJadx, Version: PinnedJadxVersion, URL: JadxDownloadURL, SHA256: JadxSHA256},
		{Name: ToolApktool, Version: PinnedApktoolVersion, URL: ApktoolDownloadURL, SHA256: ApktoolSHA256},
	}
}

func buildToolsSHA256(goos string) string {
	for _, pin := range DownloadPins(goos) {
		if pin.Name == "build-tools" {
			return pin.SHA256
		}
	}
	return ""
}
