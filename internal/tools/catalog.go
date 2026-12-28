package tools

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
)

// BuildTool describes one external tool the build pipeline needs and
// how tamk obtains it on each platform. This catalog is the single
// source of truth for missing-tool guidance: the build preflight, the
// interactive install offer and `tamk setup` all read it, so the
// package names and download choices can never drift apart.
//
// Termux facts (verified against the official package recipes):
//   - aapt2 is a subpackage of aapt and installs $PREFIX/bin/aapt2.
//   - zipalign has no package of its own; the aapt package ships
//     $PREFIX/bin/zipalign next to $PREFIX/bin/aapt. Asking pkg for a
//     "zipalign" package fails the whole install transaction.
//   - apksigner and d8 packages install wrappers in $PREFIX/bin over
//     jars in $PREFIX/share/java (d8.jar also provides r8); kotlin
//     installs under $PREFIX/opt/kotlin with links in $PREFIX/bin.
//     Those are all multi-platform jars/scripts, so tamk downloads
//     its pinned copies into the managed tools directory instead of
//     depending on the repository version. Resolution prefers the
//     managed pinned copy whenever one is present; the PATH/Termux
//     copy is the offline fallback, and `tamk setup` provisions the
//     pin when a tool is missing or older than the supported
//     minimum (see versions.go for the full policy).
//   - bundletool has no Termux package; it is a single jar.
//   - The JDK comes from openjdk-21 (see jdk.go).
type BuildTool struct {
	Name string
	// TermuxPackage is the pkg package that provides the tool, or ""
	// when tamk downloads it (multi-platform jar/script) instead.
	TermuxPackage string
	// Downloadable reports whether `tamk setup` can fetch the tool
	// into the managed tools directory on this platform family. On
	// desktop Linux/macOS the native tools are downloadable too; on
	// Termux (and other non-amd64 Linux) only the jars are, because
	// the official native binaries do not run there.
	Downloadable bool
}

// Canonical build tool names, shared by the catalog, resolution and
// version policy so they can never drift apart.
const (
	toolKeytool    = "keytool"
	toolJava       = "java"
	toolJavac      = "javac"
	toolAAPT2      = "aapt2"
	toolZipalign   = "zipalign"
	toolApkSigner  = "apksigner"
	toolKotlinc    = "kotlinc"
	toolD8         = "d8"
	toolR8         = "r8"
	toolBundletool = "bundletool"
	// ToolJadx and ToolApktool are the optional deep-scan tools.
	// They are not build tools: `tamk setup --scan-tools` provisions
	// their pinned copies, and a plain `tamk setup` never downloads
	// them (together they are about 90 MB).
	ToolJadx    = "jadx"
	ToolApktool = "apktool"
)

// unknownVersion is what a version probe reports when a tool does
// not run or its output carries no version.
const unknownVersion = "unknown"

// buildToolCatalog lists every tool a build can need, in the order
// guidance should present them.
var buildToolCatalog = []BuildTool{
	{Name: toolKeytool, TermuxPackage: TermuxJDKPackage},
	{Name: toolJava, TermuxPackage: TermuxJDKPackage},
	{Name: toolJavac, TermuxPackage: TermuxJDKPackage},
	{Name: toolAAPT2, TermuxPackage: toolAAPT2, Downloadable: true},
	{Name: toolZipalign, TermuxPackage: "aapt", Downloadable: true},
	{Name: toolKotlinc, Downloadable: true},
	{Name: toolApkSigner, Downloadable: true},
	{Name: toolD8, Downloadable: true},
	{Name: toolR8, Downloadable: true},
	{Name: toolBundletool, Downloadable: true},
}

// CatalogTool returns the catalog entry for name.
func CatalogTool(name string) (BuildTool, bool) {
	for _, tool := range buildToolCatalog {
		if tool.Name == name {
			return tool, true
		}
	}
	return BuildTool{Name: name}, false
}

// MissingTool is one catalog tool that could not be resolved.
type MissingTool struct {
	BuildTool
}

// TermuxPackages returns the deduplicated pkg packages that provide
// the given missing tools, in catalog order.
func TermuxPackages(missing []MissingTool) []string {
	var packages []string
	seen := make(map[string]bool)
	for _, tool := range buildToolCatalog {
		for _, m := range missing {
			if m.Name == tool.Name && tool.TermuxPackage != "" && !seen[tool.TermuxPackage] {
				seen[tool.TermuxPackage] = true
				packages = append(packages, tool.TermuxPackage)
			}
		}
	}
	return packages
}

// DownloadableNames returns the missing tools tamk can download into
// the managed tools directory. On Termux the native tools (aapt2,
// zipalign) are excluded: their official binaries target desktop
// Linux/macOS and cannot run under Termux, so they must come from
// pkg. The JDK is never downloaded.
func DownloadableNames(missing []MissingTool) []string {
	return downloadableNames(missing, runtime.GOOS, runtime.GOARCH, config.IsTermuxEnv())
}

// nativeDownloadable reports whether the official build-tools
// archive ships native binaries that run on this platform: desktop
// Linux x86_64 and macOS. Termux (bionic) and other Linux
// architectures only get the jars from the archive.
func nativeDownloadable(goos, goarch string, termux bool) bool {
	if termux {
		return false
	}
	return goos == "darwin" || (goos == "linux" && goarch == "amd64") || goos == "windows"
}

func downloadableNames(missing []MissingTool, goos, goarch string, termux bool) []string {
	var names []string
	for _, m := range missing {
		if !m.Downloadable {
			continue
		}
		if m.TermuxPackage != "" && !nativeDownloadable(goos, goarch, termux) {
			continue
		}
		names = append(names, m.Name)
	}
	return names
}

// Names returns just the tool names, in the order given.
func Names(missing []MissingTool) []string {
	names := make([]string, 0, len(missing))
	for _, m := range missing {
		names = append(names, m.Name)
	}
	return names
}

// CheckMissing resolves every named tool through the manager and
// returns the ones that are missing, in catalog order. It only
// resolves paths: no downloads, no installs.
func CheckMissing(ctx context.Context, m ToolManager, names []string) []MissingTool {
	resolvers := map[string]func(context.Context) (string, error){
		toolKeytool:    m.Keytool,
		toolJava:       m.Java,
		toolJavac:      func(context.Context) (string, error) { return ResolveJavac(m.ToolsDir()) },
		toolAAPT2:      m.AAPT2,
		toolZipalign:   m.Zipalign,
		toolKotlinc:    m.KotlinCompiler,
		toolApkSigner:  m.ApkSigner,
		toolD8:         m.D8,
		toolR8:         m.R8,
		toolBundletool: m.Bundletool,
	}
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[name] = true
	}
	var missing []MissingTool
	for _, tool := range buildToolCatalog {
		if !wanted[tool.Name] {
			continue
		}
		resolve, ok := resolvers[tool.Name]
		if !ok {
			continue
		}
		if _, err := resolve(ctx); err != nil {
			missing = append(missing, MissingTool{BuildTool: tool})
		}
	}
	return missing
}

// MissingGuidance renders the short, actionable error for missing
// tools: the names once, then exactly how to get them on this
// platform. No per-tool paths, no repetition.
func MissingGuidance(missing []MissingTool) string {
	if len(missing) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "missing build tools: %s", strings.Join(Names(missing), ", "))
	if config.IsTermuxEnv() {
		if packages := TermuxPackages(missing); len(packages) > 0 {
			fmt.Fprintf(&b, "\n  install the native tools with: pkg install -y %s", strings.Join(packages, " "))
		}
		if names := DownloadableNames(missing); len(names) > 0 {
			fmt.Fprintf(&b, "\n  run 'tamk setup' to download %s", strings.Join(names, ", "))
		}
		return b.String()
	}
	// Desktop: setup downloads everything except the JDK — and,
	// where the official native binaries do not run (non-amd64
	// Linux), except aapt2/zipalign, which come from the system
	// package manager there.
	downloadable := DownloadableNames(missing)
	var jdk, native []string
	for _, m := range missing {
		switch {
		case IsJDKTool(m.Name) || m.Name == toolJavac:
			jdk = append(jdk, m.Name)
		case m.TermuxPackage != "" && !nativeDownloadable(runtime.GOOS, runtime.GOARCH, false):
			native = append(native, m.Name)
		}
	}
	if len(downloadable) > 0 {
		fmt.Fprintf(&b, "\n  run 'tamk setup' to download %s", strings.Join(downloadable, ", "))
	}
	if len(native) > 0 {
		fmt.Fprintf(&b, "\n  install %s with your package manager and put them on the PATH (no official download runs on %s/%s)",
			strings.Join(native, ", "), runtime.GOOS, runtime.GOARCH)
	}
	if len(jdk) > 0 {
		fmt.Fprintf(&b, "\n  %s", JDKInstallGuidance())
	}
	return b.String()
}
