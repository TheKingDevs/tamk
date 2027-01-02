package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/TheKingDevs/tamk/internal/bundled"
	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/download"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

type LibraryInfo struct {
	Name     string `json:"name"`
	Group    string `json:"group"`
	Artifact string `json:"artifact"`
	Version  string `json:"version"`
	// Jar is the artifact file name; despite the historical field name
	// it may be an .aar when Packaging is "aar".
	Jar          string   `json:"jar"`
	Packaging    string   `json:"packaging,omitempty"`
	URL          string   `json:"url"`
	Category     string   `json:"category"`
	Description  string   `json:"description"`
	Dependencies []string `json:"dependencies"`
}

type LibraryRegistry struct {
	Libraries  map[string]*LibraryInfo `json:"libraries"`
	Categories map[string]string       `json:"categories"`
}

type LibraryManager struct {
	cfg      *config.Config
	registry *LibraryRegistry
	mu       sync.RWMutex
}

func NewLibraryManager(cfg *config.Config) *LibraryManager {
	return &LibraryManager{cfg: cfg}
}

var libSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// allowedLibraryHosts are the only origins library code may come from:
// Maven Central for JVM libraries, Google Maven for AndroidX AARs.
var allowedLibraryHosts = map[string]bool{
	"repo1.maven.org":  true,
	"dl.google.com":    true,
	"maven.google.com": true,
}

// validateRegistry rejects registry entries whose fields could escape the
// libs directory or fetch code from an unexpected origin. The registry is
// a file on disk and may come from an untrusted TAMK_HOME.
func validateRegistry(reg *LibraryRegistry) error {
	for key, lib := range reg.Libraries {
		for _, seg := range []string{lib.Category, lib.Artifact, lib.Jar, lib.Version} {
			if !libSegmentPattern.MatchString(seg) || strings.Contains(seg, "..") {
				return fmt.Errorf("invalid library %q: unsafe path segment %q", key, seg)
			}
		}
		if lib.Group != "" {
			if err := validateCoordinate(mavenCoordinate{Group: lib.Group, Artifact: lib.Artifact, Version: lib.Version}); err != nil {
				return fmt.Errorf("invalid library %q: %w", key, err)
			}
		}
		if lib.Packaging != "" && lib.Packaging != "jar" && lib.Packaging != "aar" {
			return fmt.Errorf("invalid library %q: packaging must be jar or aar", key)
		}
		u, err := url.Parse(lib.URL)
		if err != nil || u.Scheme != schemeHTTPS || !allowedLibraryHosts[u.Host] {
			return fmt.Errorf("invalid library %q: URL host must be Maven Central or Google Maven over HTTPS", key)
		}
	}
	return nil
}

// loadRegistry resolves the library catalog from exactly two places,
// in this order:
//
//  1. a user override at $TAMK_HOME/libs/libraries.json, when that
//     file exists;
//  2. the catalog embedded in the binary (internal/bundled).
//
// The embedded catalog is never written to disk. Persisting it (the
// old behavior) froze the catalog at first run: upgrading only the
// binary, which is the supported install, could never deliver a newer
// catalog because the stale persisted copy kept winning. An override
// that exists but is corrupt or invalid is a hard error naming the
// file and the way back, never a silent fallback that would hide a
// broken user edit behind different library versions.
func (m *LibraryManager) loadRegistry() error {
	m.mu.RLock()
	if m.registry != nil {
		m.mu.RUnlock()
		return nil
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.registry != nil {
		return nil
	}

	registryPath := filepath.Join(m.cfg.TAMKHome, "libs", "libraries.json")
	data, err := os.ReadFile(registryPath) // #nosec G304 -- catalog override path is fixed under the user's own TAMK_HOME
	switch {
	case err == nil:
		registry, err := parseRegistry(data)
		if err != nil {
			return fmt.Errorf("library catalog override %s is invalid: %w (fix it, or delete the file to use the catalog embedded in this binary)", registryPath, err)
		}
		logger.Debug(fmt.Sprintf("Using library catalog override %s (delete it to use the catalog embedded in this binary)", registryPath))
		m.registry = registry
		return nil
	case os.IsNotExist(err):
		registry, err := parseRegistry(bundled.LibrariesJSON())
		if err != nil {
			return fmt.Errorf("embedded library catalog is invalid: %w", err)
		}
		m.registry = registry
		return nil
	default:
		return fmt.Errorf("failed to read library catalog override %s: %w", registryPath, err)
	}
}

func parseRegistry(data []byte) (*LibraryRegistry, error) {
	// An unknown top-level field is refused by name (first in
	// alphabetical order, so the error is deterministic): a typo'd
	// key in a catalog override must not be silently ignored. The
	// legacy "version" key older catalogs carried loads ignored;
	// nothing ever consumed it.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err == nil {
		var unknown []string
		for name := range fields {
			if name != "libraries" && name != "categories" && name != "version" {
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			return nil, fmt.Errorf("unknown field %q in libraries.json: remove it, or check it for a typo", unknown[0])
		}
	}
	var registry LibraryRegistry
	if err := json.Unmarshal(data, &registry); err != nil {
		return nil, fmt.Errorf("failed to parse library registry: %w", err)
	}
	if err := validateRegistry(&registry); err != nil {
		return nil, err
	}
	return &registry, nil
}

// defaultLibraryRegistry parses the catalog embedded in the binary.
// It is the single source for the shipped catalog: there is no second
// copy of the data in Go code to drift away from the JSON.
func defaultLibraryRegistry() (*LibraryRegistry, error) {
	return parseRegistry(bundled.LibrariesJSON())
}

// paintLib colors a fragment only when stdout is a terminal:
// piped or captured `tamk libs list` output stays plain text.
func paintLib(code, text string) string {
	if !logger.ColorEnabled() {
		return text
	}
	return code + text + logger.AnsiReset
}

// LibraryCatalogEntry is one catalog library with its install
// state on this machine: the structured form behind both the
// human `tamk libs list` rendering and the MCP list_libraries
// tool, so the two surfaces cannot drift.
type LibraryCatalogEntry struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Group       string `json:"group"`
	Artifact    string `json:"artifact"`
	Version     string `json:"version"`
	Category    string `json:"category"`
	Description string `json:"description"`
	// Languages names the project languages the library is meant
	// for: plain Java libraries work from Kotlin too; Kotlin and
	// Compose libraries need a Kotlin (or mixed) project.
	Languages []string `json:"languages"`
	Installed bool     `json:"installed"`
}

// libraryLanguages classifies one catalog entry by language.
func libraryLanguages(key string, lib *LibraryInfo) []string {
	if lib.Category == sourceRootKotlin || lib.Category == "kotlinx" ||
		strings.HasPrefix(key, "compose-") || key == "activity-compose" ||
		strings.HasSuffix(key, "-ktx") {
		return []string{sourceRootKotlin}
	}
	return []string{sourceRootJava, sourceRootKotlin}
}

// Catalog returns every library in the registry, sorted by
// category then key, with real install state. Read-only.
func (m *LibraryManager) Catalog() ([]LibraryCatalogEntry, error) {
	if err := m.loadRegistry(); err != nil {
		return nil, err
	}
	entries := make([]LibraryCatalogEntry, 0, len(m.registry.Libraries))
	for key, lib := range m.registry.Libraries {
		category := m.registry.Categories[lib.Category]
		if category == "" {
			category = lib.Category
		}
		entries = append(entries, LibraryCatalogEntry{
			Key:         key,
			Name:        lib.Name,
			Group:       lib.Group,
			Artifact:    lib.Artifact,
			Version:     lib.Version,
			Category:    category,
			Description: lib.Description,
			Languages:   libraryLanguages(key, lib),
			Installed:   m.isInstalled(lib.Artifact),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Category != entries[j].Category {
			return entries[i].Category < entries[j].Category
		}
		return entries[i].Key < entries[j].Key
	})
	return entries, nil
}

func (m *LibraryManager) ListLibraries() error {
	catalog, err := m.Catalog()
	if err != nil {
		return err
	}

	fmt.Println()
	fmt.Println("  Available libraries:")
	fmt.Println()

	category := ""
	for _, entry := range catalog {
		if entry.Category != category {
			if category != "" {
				fmt.Println()
			}
			category = entry.Category
			fmt.Printf("  %s\n", paintLib(logger.AnsiYellow+logger.AnsiBold, category))
		}
		status := paintLib(logger.AnsiGray, "[not installed]")
		if entry.Installed {
			status = paintLib(logger.AnsiGreen, "[installed]")
		}
		fmt.Printf("    %s %s %s\n", paintLib(logger.AnsiCyan, fmt.Sprintf("%-30s", entry.Key)), entry.Version, status)
		fmt.Printf("      %s (%s)\n", entry.Description, strings.Join(entry.Languages, ", "))
	}
	if len(catalog) > 0 {
		fmt.Println()
	}

	return nil
}

func (m *LibraryManager) isInstalled(artifact string) bool {
	libsDir := filepath.Join(m.cfg.TAMKHome, "libs")
	entries, err := os.ReadDir(libsDir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			sub, err := os.ReadDir(filepath.Join(libsDir, entry.Name()))
			if err == nil {
				for _, s := range sub {
					if s.IsDir() && s.Name() == artifact {
						return true
					}
				}
			}
		}
	}
	return false
}

// lookupLibrary finds a registry entry by key (compose-material3) or
// by Maven artifact name (material3), so the name shown by
// 'tamk libs list' and the coordinate both work.
func (m *LibraryManager) lookupLibrary(name string) (*LibraryInfo, bool) {
	if lib, ok := m.registry.Libraries[name]; ok {
		return lib, true
	}
	for _, lib := range m.registry.Libraries {
		if lib.Artifact == name {
			return lib, true
		}
	}
	return nil, false
}

func (m *LibraryManager) InstallLibrary(ctx context.Context, artifact string) error {
	return m.installLibrary(ctx, artifact, map[string]bool{})
}

func (m *LibraryManager) installLibrary(ctx context.Context, artifact string, visiting map[string]bool) error {
	if visiting[artifact] {
		return fmt.Errorf("cyclic library dependency involving %q", artifact)
	}
	visiting[artifact] = true
	defer delete(visiting, artifact)

	if err := m.loadRegistry(); err != nil {
		return err
	}

	lib, ok := m.lookupLibrary(artifact)
	if !ok {
		return fmt.Errorf("library '%s' not found. Use 'tamk libs list' to see available libraries", artifact)
	}

	logger.Info(fmt.Sprintf("Installing library %s %s", lib.Name, lib.Version))

	for _, dep := range lib.Dependencies {
		if !m.isInstalled(dep) {
			logger.Info(fmt.Sprintf("Installing dependency %s", dep))
			if err := m.installLibrary(ctx, dep, visiting); err != nil {
				return fmt.Errorf("failed to install dependency %s: %w", dep, err)
			}
		}
	}

	installDir := filepath.Join(m.cfg.TAMKHome, "libs", lib.Category, lib.Artifact)
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return fmt.Errorf("failed to create install directory: %w", err)
	}

	if lib.Packaging == "aar" {
		return m.installAARLibrary(ctx, lib, installDir)
	}

	jarPath := filepath.Join(installDir, lib.Jar)
	if _, err := os.Stat(jarPath); err == nil {
		logger.Info("Library already installed")
		logger.Debug(fmt.Sprintf("Library already installed at %s", jarPath))
		return nil
	}

	if err := m.downloadFile(ctx, lib.Name+" "+lib.Version, lib.URL, jarPath); err != nil {
		return fmt.Errorf("failed to download library: %w", err)
	}

	logger.Success(fmt.Sprintf("Installed %s at %s", lib.Name, config.DisplayPath(jarPath)))
	return nil
}

func (m *LibraryManager) RemoveLibrary(artifact string) error {
	if err := m.loadRegistry(); err != nil {
		return err
	}

	lib, ok := m.lookupLibrary(artifact)
	if !ok {
		return fmt.Errorf("library '%s' not found", artifact)
	}

	installDir := filepath.Join(m.cfg.TAMKHome, "libs", lib.Category, lib.Artifact)
	if _, err := os.Stat(installDir); os.IsNotExist(err) {
		return fmt.Errorf("library '%s' is not installed", artifact)
	}

	if err := os.RemoveAll(installDir); err != nil {
		return fmt.Errorf("failed to remove library: %w", err)
	}

	logger.Success(fmt.Sprintf("Removed library %s", lib.Name))
	return nil
}

// JarPaths returns every installed library jar, sorted.
func (m *LibraryManager) JarPaths() []string {
	libsDir := filepath.Join(m.cfg.TAMKHome, "libs")
	var jars []string

	filepath.Walk(libsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() && strings.HasSuffix(path, ".jar") {
			jars = append(jars, path)
		}
		return nil
	})

	sort.Strings(jars)
	return jars
}

// AARPaths returns every installed Android library archive, sorted.
// Transitive artifacts installed alongside an AAR library live under
// its deps/ directory and are included.
func (m *LibraryManager) AARPaths() []string {
	libsDir := filepath.Join(m.cfg.TAMKHome, "libs")
	var aars []string
	filepath.Walk(libsDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".aar") {
			aars = append(aars, path)
		}
		return nil
	})
	sort.Strings(aars)
	return aars
}

func (m *LibraryManager) GetClasspath() (string, error) {
	return strings.Join(m.JarPaths(), string(os.PathListSeparator)), nil
}

func (m *LibraryManager) GetInstalledLibraries() []string {
	libsDir := filepath.Join(m.cfg.TAMKHome, "libs")
	seen := map[string]bool{}
	var installed []string

	filepath.Walk(libsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() && (strings.HasSuffix(path, ".jar") || strings.HasSuffix(path, ".aar")) {
			rel, _ := filepath.Rel(libsDir, path)
			parts := strings.Split(rel, string(os.PathSeparator))
			// libs/<category>/<artifact>/[deps/]<file>: the library
			// name is the artifact directory, transitives under deps/
			// belong to it.
			if len(parts) >= 3 && !seen[parts[1]] {
				seen[parts[1]] = true
				installed = append(installed, parts[1])
			}
		}
		return nil
	})
	sort.Strings(installed)
	return installed
}

func (m *LibraryManager) downloadFile(ctx context.Context, label, url, destPath string) error {
	return progress.RunBytes(os.Stderr, "Downloading "+label, func(report func(written, total int64)) error {
		return download.ToFileWithProgress(ctx, url, destPath, 128<<20, report)
	})
}

// installAARLibrary resolves the library coordinate and its transitive
// graph, downloads every artifact, and copies them into the install
// directory (root artifact at the top, transitives under deps/). The
// build pipeline discovers .aar/.jar files under libs/ and merges
// their resources, manifests and classes into the APK.
func (m *LibraryManager) installAARLibrary(ctx context.Context, lib *LibraryInfo, installDir string) error {
	root := mavenCoordinate{Group: lib.Group, Artifact: lib.Artifact, Version: lib.Version}
	if err := validateCoordinate(root); err != nil {
		return err
	}
	artifacts, err := ensureArtifacts(ctx, m.cfg, []mavenCoordinate{root})
	if err != nil {
		return fmt.Errorf("resolve %s: %w", root, err)
	}
	for _, artifact := range artifacts {
		src := artifactCachePath(m.cfg, artifact)
		destDir := filepath.Join(installDir, "deps")
		if artifact.Depth == 0 {
			destDir = installDir
		}
		dest := filepath.Join(destDir, artifact.File)
		if err := copyFileAtomic(src, dest); err != nil {
			return fmt.Errorf("install %s: %w", artifact.Coordinate, err)
		}
	}
	logger.Success(fmt.Sprintf("Installed %s %s with %d artifacts at %s", lib.Name, lib.Version, len(artifacts), config.DisplayPath(installDir)))
	return nil
}

func copyFileAtomic(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src) // #nosec G304 -- src is a resolved artifact inside the tamk cache
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".tamk-lib-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, dest)
}
