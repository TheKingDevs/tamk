// Package bundled carries the read-only assets that ship inside the
// tamk binary: the project templates, the library catalog, and the
// pages tamk itself serves (pages/, for example the install page).
//
// The binary is the distribution unit. A user copies one executable to
// a global location ($PREFIX/bin on Termux, ~/.local/bin on Linux and
// macOS, %LocalAppData%\Programs\tamk on Windows) and it must work
// from any working directory without a deployed asset tree next to it.
// Anything that has to exist for tamk to function therefore lives here,
// embedded with go:embed, instead of being read from the filesystem.
//
// Mutable per-user state (downloaded tools, installed libraries,
// caches, keystores) is not bundled; it lives under TAMK_HOME
// (~/.tamk by default). Users may override a bundled template or the
// catalog by placing a file under TAMK_HOME; see the template
// repository and the library manager for the exact precedence.
package bundled

import (
	"embed"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// The all: prefix keeps files whose names start with "." or "_" in the
// embedded tree; without it go:embed silently drops them, which would
// turn a future dotfile template into a missing-template failure at
// runtime instead of a build-time fact.
//
//go:embed all:templates all:pages all:gradle libraries.json
var assets embed.FS

// Page returns one file of a page tamk serves itself, for example
// Page("install/index.html.tmpl") or Page("install/install.css").
//
// Unlike templates, pages have no TAMK_HOME override: the install
// page carries the session token and is served on the LAN, so its
// markup, style and script must be exactly what shipped in the
// binary, never a file dropped next to it. The same path validation
// as templates applies.
func Page(name string) ([]byte, error) {
	if err := ValidatePath(name); err != nil {
		return nil, fmt.Errorf("invalid page name: %w", err)
	}
	data, err := assets.ReadFile(path.Join("pages", name))
	if err != nil {
		return nil, fmt.Errorf("bundled page %s not found: %w", name, err)
	}
	return data, nil
}

// Template returns the bundled template for a project type, for
// example Template("ui_apk", "xml/AndroidManifestCompose.xml.tmpl") or
// Template("security/kotlin", "GuardianBridge.kt.tmpl").
//
// projectType and name are slash-separated relative paths. Absolute
// paths, backslashes and "." or ".." segments are rejected: names reach
// this function from project-type mappings, and the same validation
// guards the on-disk override lookup, so a crafted name can never
// escape the template tree in either place.
func Template(projectType, name string) ([]byte, error) {
	if err := ValidatePath(projectType); err != nil {
		return nil, fmt.Errorf("invalid template type: %w", err)
	}
	if err := ValidatePath(name); err != nil {
		return nil, fmt.Errorf("invalid template name: %w", err)
	}
	data, err := assets.ReadFile(path.Join("templates", projectType, name))
	if err != nil {
		return nil, fmt.Errorf("bundled template %s/%s not found: %w", projectType, name, err)
	}
	return data, nil
}

// Load resolves a template through the single documented precedence:
//
//  1. a user override at <overrideRoot>/templates/<type>/<name>, when
//     that file exists (overrideRoot is TAMK_HOME);
//  2. the template embedded in the binary.
//
// It returns the override path when one was used, so callers can log
// it. Nothing is read from the working directory or an install tree.
// An override that exists but cannot be read is an error, not a
// silent fallback to different content than the user installed.
func Load(overrideRoot, projectType, name string) (data []byte, overridePath string, err error) {
	if err := ValidatePath(projectType); err != nil {
		return nil, "", fmt.Errorf("invalid template type: %w", err)
	}
	if err := ValidatePath(name); err != nil {
		return nil, "", fmt.Errorf("invalid template name: %w", err)
	}

	override := filepath.Join(overrideRoot, "templates",
		filepath.FromSlash(projectType), filepath.FromSlash(name))
	data, err = os.ReadFile(override) // #nosec G304 -- override path is built from the validated type/name under the user's own TAMK_HOME
	switch {
	case err == nil:
		return data, override, nil
	case os.IsNotExist(err):
		// No override: fall through to the embedded template.
	default:
		return nil, "", fmt.Errorf("template override %s exists but cannot be read: %w", override, err)
	}

	data, err = Template(projectType, name)
	if err != nil {
		return nil, "", fmt.Errorf("required template %s/%s not found (no override at %s and none embedded in this binary): %w",
			projectType, name, override, err)
	}
	return data, "", nil
}

// GradleWrapperJar returns the pinned Gradle wrapper jar written
// into exported projects, so an export builds without a prior
// Gradle installation. It is the official wrapper from the Gradle
// 8.9.0 tag (sha256 498495120a03b9a6ab5d155f5de3c8f0d986a449153702fb80fc80e134484f17);
// the distribution it downloads is pinned by URL and SHA-256 in
// gradle-wrapper.properties.
func GradleWrapperJar() []byte {
	data, err := assets.ReadFile("gradle/gradle-wrapper.jar")
	if err != nil {
		panic(fmt.Sprintf("bundled gradle wrapper unreadable: %v", err))
	}
	return data
}

// LibrariesJSON returns the bundled library catalog. The returned slice
// is a copy; callers may not mutate the embedded asset.
func LibrariesJSON() []byte {
	data, err := assets.ReadFile("libraries.json")
	if err != nil {
		// The catalog is embedded at build time; a read failure here is
		// a broken build, not a runtime condition to paper over.
		panic(fmt.Sprintf("bundled library catalog unreadable: %v", err))
	}
	return data
}

// ValidatePath reports whether p is a clean slash-separated relative
// path that stays inside its tree: non-empty, not absolute, no
// backslashes, and no empty, "." or ".." segments.
func ValidatePath(p string) error {
	if p == "" {
		return fmt.Errorf("empty path")
	}
	if strings.Contains(p, `\`) {
		return fmt.Errorf("%q must use forward slashes", p)
	}
	if path.IsAbs(p) {
		return fmt.Errorf("%q must be relative", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%q contains an invalid segment %q", p, seg)
		}
	}
	return nil
}
