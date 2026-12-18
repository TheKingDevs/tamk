// Package bundled carries the read-only assets that ship inside the
// tamk binary: the project templates and the library catalog.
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
	"path"
	"strings"
)

// The all: prefix keeps files whose names start with "." or "_" in the
// embedded tree; without it go:embed silently drops them, which would
// turn a future dotfile template into a missing-template failure at
// runtime instead of a build-time fact.
//
//go:embed all:templates libraries.json
var assets embed.FS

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

// SecurityTemplate returns a bundled Guardian security template by file
// name, for example SecurityTemplate("GuardianBridge.kt.tmpl").
func SecurityTemplate(name string) ([]byte, error) {
	return Template("security/kotlin", name)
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
