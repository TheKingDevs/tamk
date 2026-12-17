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

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/download"
	"github.com/TheKingDevs/tamk/pkg/logger"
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
	Version    string                  `json:"version"`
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
		if err != nil || u.Scheme != "https" || !allowedLibraryHosts[u.Host] {
			return fmt.Errorf("invalid library %q: URL host must be Maven Central or Google Maven over HTTPS", key)
		}
	}
	return nil
}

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
	data, err := os.ReadFile(registryPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("failed to load library registry: %w", err)
		}
		logger.Debug(fmt.Sprintf("libraries.json not found at %s, creating default registry", registryPath))
		registry := defaultLibraryRegistry()
		if err := m.persistRegistry(registryPath, registry); err != nil {
			logger.Warn(fmt.Sprintf("could not persist default library registry: %v", err))
		}
		m.registry = registry
		return nil
	}

	var registry LibraryRegistry
	if err := json.Unmarshal(data, &registry); err != nil {
		return fmt.Errorf("failed to parse library registry: %w", err)
	}
	if err := validateRegistry(&registry); err != nil {
		return err
	}

	m.registry = &registry
	return nil
}

func (m *LibraryManager) persistRegistry(path string, reg *LibraryRegistry) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("failed to create libs directory: %w", err)
	}
	data, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal registry: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("failed to write registry: %w", err)
	}
	return nil
}

func defaultLibraryRegistry() *LibraryRegistry {
	return &LibraryRegistry{
		Version: "1.1.0",
		Categories: map[string]string{
			"kotlin":     "Kotlin",
			"kotlinx":    "KotlinX",
			"networking": "Networking",
			"json":       "JSON",
			"logging":    "Logging",
			"utils":      "Utils",
			"androidx":   "AndroidX",
		},
		Libraries: map[string]*LibraryInfo{
			"kotlin-stdlib": {
				Name:        "Kotlin Standard Library",
				Group:       "org.jetbrains.kotlin",
				Artifact:    "kotlin-stdlib",
				Version:     "2.5.0",
				Jar:         "kotlin-stdlib-2.5.0.jar",
				URL:         "https://repo1.maven.org/maven2/org/jetbrains/kotlin/kotlin-stdlib/2.5.0/kotlin-stdlib-2.5.0.jar",
				Category:    "kotlin",
				Description: "Kotlin standard library with core utilities and collections",
			},
			"kotlinx-coroutines-core": {
				Name:         "KotlinX Coroutines Core",
				Group:        "org.jetbrains.kotlinx",
				Artifact:     "kotlinx-coroutines-core",
				Version:      "1.11.0",
				Jar:          "kotlinx-coroutines-core-1.11.0.jar",
				URL:          "https://repo1.maven.org/maven2/org/jetbrains/kotlinx/kotlinx-coroutines-core/1.11.0/kotlinx-coroutines-core-1.11.0.jar",
				Category:     "kotlinx",
				Description:  "Kotlin coroutines core library for async programming",
				Dependencies: []string{"kotlin-stdlib"},
			},
			"kotlinx-coroutines-android": {
				Name:         "KotlinX Coroutines Android",
				Group:        "org.jetbrains.kotlinx",
				Artifact:     "kotlinx-coroutines-android",
				Version:      "1.11.0",
				Jar:          "kotlinx-coroutines-android-1.11.0.jar",
				URL:          "https://repo1.maven.org/maven2/org/jetbrains/kotlinx/kotlinx-coroutines-android/1.11.0/kotlinx-coroutines-android-1.11.0.jar",
				Category:     "kotlinx",
				Description:  "Kotlin coroutines Android dispatcher (Main thread)",
				Dependencies: []string{"kotlinx-coroutines-core"},
			},
			"kotlinx-serialization-core": {
				Name:         "KotlinX Serialization Core",
				Group:        "org.jetbrains.kotlinx",
				Artifact:     "kotlinx-serialization-core",
				Version:      "1.6.3",
				Jar:          "kotlinx-serialization-core-1.6.3.jar",
				URL:          "https://repo1.maven.org/maven2/org/jetbrains/kotlinx/kotlinx-serialization-core/1.6.3/kotlinx-serialization-core-1.6.3.jar",
				Category:     "kotlinx",
				Description:  "Kotlin multiplatform serialization framework",
				Dependencies: []string{"kotlin-stdlib"},
			},
			"okhttp3": {
				Name:        "OkHttp 3",
				Group:       "com.squareup.okhttp3",
				Artifact:    "okhttp3",
				Version:     "4.12.0",
				Jar:         "okhttp-4.12.0.jar",
				URL:         "https://repo1.maven.org/maven2/com/squareup/okhttp3/okhttp/4.12.0/okhttp-4.12.0.jar",
				Category:    "networking",
				Description: "HTTP/HTTPS client for Android with connection pooling",
			},
			"okhttp3-logging": {
				Name:         "OkHttp 3 Logging Interceptor",
				Group:        "com.squareup.okhttp3",
				Artifact:     "okhttp3-logging",
				Version:      "4.12.0",
				Jar:          "logging-interceptor-4.12.0.jar",
				URL:          "https://repo1.maven.org/maven2/com/squareup/okhttp3/logging-interceptor/4.12.0/logging-interceptor-4.12.0.jar",
				Category:     "networking",
				Description:  "OkHttp logging interceptor for request/response logging",
				Dependencies: []string{"okhttp3"},
			},
			"retrofit2": {
				Name:         "Retrofit 2",
				Group:        "com.squareup.retrofit2",
				Artifact:     "retrofit2",
				Version:      "2.11.0",
				Jar:          "retrofit-2.11.0.jar",
				URL:          "https://repo1.maven.org/maven2/com/squareup/retrofit2/retrofit/2.11.0/retrofit-2.11.0.jar",
				Category:     "networking",
				Description:  "Type-safe HTTP client for Android and Java",
				Dependencies: []string{"okhttp3"},
			},
			"retrofit2-gson": {
				Name:         "Retrofit 2 Gson Converter",
				Group:        "com.squareup.retrofit2",
				Artifact:     "retrofit2-gson",
				Version:      "2.11.0",
				Jar:          "converter-gson-2.11.0.jar",
				URL:          "https://repo1.maven.org/maven2/com/squareup/retrofit2/converter-gson/2.11.0/converter-gson-2.11.0.jar",
				Category:     "networking",
				Description:  "Retrofit Gson converter for JSON serialization",
				Dependencies: []string{"retrofit2", "gson"},
			},
			"gson": {
				Name:        "Gson",
				Group:       "com.google.code.gson",
				Artifact:    "gson",
				Version:     "2.11.0",
				Jar:         "gson-2.11.0.jar",
				URL:         "https://repo1.maven.org/maven2/com/google/code/gson/gson/2.11.0/gson-2.11.0.jar",
				Category:    "json",
				Description: "Google JSON library for Java object serialization",
			},
			"jackson-databind": {
				Name:        "Jackson Databind",
				Group:       "com.fasterxml.jackson.core",
				Artifact:    "jackson-databind",
				Version:     "2.17.2",
				Jar:         "jackson-databind-2.17.2.jar",
				URL:         "https://repo1.maven.org/maven2/com/fasterxml/jackson/core/jackson-databind/2.17.2/jackson-databind-2.17.2.jar",
				Category:    "json",
				Description: "Jackson JSON data binding library",
			},
			"slf4j-api": {
				Name:        "SLF4J API",
				Group:       "org.slf4j",
				Artifact:    "slf4j-api",
				Version:     "2.0.13",
				Jar:         "slf4j-api-2.0.13.jar",
				URL:         "https://repo1.maven.org/maven2/org/slf4j/slf4j-api/2.0.13/slf4j-api-2.0.13.jar",
				Category:    "logging",
				Description: "Simple Logging Facade for Java",
			},
			"logback-classic": {
				Name:         "Logback Classic",
				Group:        "ch.qos.logback",
				Artifact:     "logback-classic",
				Version:      "1.5.6",
				Jar:          "logback-classic-1.5.6.jar",
				URL:          "https://repo1.maven.org/maven2/ch/qos/logback/logback-classic/1.5.6/logback-classic-1.5.6.jar",
				Category:     "logging",
				Description:  "Logback classic logging implementation (SLF4J binding)",
				Dependencies: []string{"slf4j-api"},
			},
			"guava": {
				Name:        "Guava",
				Group:       "com.google.guava",
				Artifact:    "guava",
				Version:     "33.2.1-jre",
				Jar:         "guava-33.2.1-jre.jar",
				URL:         "https://repo1.maven.org/maven2/com/google/guava/guava/33.2.1-jre/guava-33.2.1-jre.jar",
				Category:    "utils",
				Description: "Google core libraries for Java (collections, caching, primitives)",
			},
			"apache-commons-lang3": {
				Name:        "Apache Commons Lang 3",
				Group:       "org.apache.commons",
				Artifact:    "apache-commons-lang3",
				Version:     "3.14.0",
				Jar:         "commons-lang3-3.14.0.jar",
				URL:         "https://repo1.maven.org/maven2/org/apache/commons/commons-lang3/3.14.0/commons-lang3-3.14.0.jar",
				Category:    "utils",
				Description: "Apache Commons Lang utility library (string, math, concurrency)",
			},
			"activity-compose": {
				Name:        "Activity Compose",
				Group:       "androidx.activity",
				Artifact:    "activity-compose",
				Version:     "1.13.0",
				Jar:         "activity-compose-1.13.0.aar",
				Packaging:   "aar",
				URL:         "https://dl.google.com/dl/android/maven2/androidx/activity/activity-compose/1.13.0/activity-compose-1.13.0.aar",
				Category:    "androidx",
				Description: "ComponentActivity and setContent for Jetpack Compose (transitive dependencies resolved automatically)",
			},
			"compose-material3": {
				Name:        "Compose Material3",
				Group:       "androidx.compose.material3",
				Artifact:    "material3",
				Version:     "1.5.0",
				Jar:         "material3-android-1.5.0.aar",
				Packaging:   "aar",
				URL:         "https://dl.google.com/dl/android/maven2/androidx/compose/material3/material3-android/1.5.0/material3-android-1.5.0.aar",
				Category:    "androidx",
				Description: "Material3 components for Jetpack Compose, BOM 2026.12.00 (transitive dependencies resolved automatically)",
			},
			"compose-ui": {
				Name:        "Compose UI",
				Group:       "androidx.compose.ui",
				Artifact:    "ui",
				Version:     "1.13.1",
				Jar:         "ui-android-1.13.1.aar",
				Packaging:   "aar",
				URL:         "https://dl.google.com/dl/android/maven2/androidx/compose/ui/ui-android/1.13.1/ui-android-1.13.1.aar",
				Category:    "androidx",
				Description: "Compose UI toolkit, BOM 2026.12.00 (transitive dependencies resolved automatically)",
			},
			"compose-foundation": {
				Name:        "Compose Foundation",
				Group:       "androidx.compose.foundation",
				Artifact:    "foundation",
				Version:     "1.13.1",
				Jar:         "foundation-android-1.13.1.aar",
				Packaging:   "aar",
				URL:         "https://dl.google.com/dl/android/maven2/androidx/compose/foundation/foundation-android/1.13.1/foundation-android-1.13.1.aar",
				Category:    "androidx",
				Description: "Compose foundation layouts and gestures, BOM 2026.12.00 (transitive dependencies resolved automatically)",
			},
			"lifecycle-runtime-ktx": {
				Name:        "Lifecycle Runtime KTX",
				Group:       "androidx.lifecycle",
				Artifact:    "lifecycle-runtime-ktx",
				Version:     "2.11.1",
				Jar:         "lifecycle-runtime-ktx-android-2.11.1.aar",
				Packaging:   "aar",
				URL:         "https://dl.google.com/dl/android/maven2/androidx/lifecycle/lifecycle-runtime-ktx-android/2.11.1/lifecycle-runtime-ktx-android-2.11.1.aar",
				Category:    "androidx",
				Description: "Lifecycle-aware coroutines scopes (transitive dependencies resolved automatically)",
			},
		},
	}
}

func (m *LibraryManager) ListLibraries() error {
	if err := m.loadRegistry(); err != nil {
		return err
	}

	type entry struct {
		key string
		lib *LibraryInfo
	}
	categories := make(map[string][]entry)
	for key, lib := range m.registry.Libraries {
		categories[lib.Category] = append(categories[lib.Category], entry{key: key, lib: lib})
	}
	for cat := range categories {
		sort.Slice(categories[cat], func(i, j int) bool { return categories[cat][i].key < categories[cat][j].key })
	}

	sortedCats := make([]string, 0, len(categories))
	for cat := range categories {
		sortedCats = append(sortedCats, cat)
	}
	sort.Strings(sortedCats)

	fmt.Println()
	fmt.Println("  Available libraries:")
	fmt.Println()

	for _, cat := range sortedCats {
		catName := m.registry.Categories[cat]
		if catName == "" {
			catName = cat
		}
		fmt.Printf("  \033[1;33m%s\033[0m\n", catName)
		for _, e := range categories[cat] {
			lib := e.lib
			installed := m.isInstalled(lib.Artifact)
			status := "\033[90m[not installed]\033[0m"
			if installed {
				status = "\033[32m[installed]\033[0m"
			}
			fmt.Printf("    \033[36m%-30s\033[0m %s %s\n", e.key, lib.Version, status)
			fmt.Printf("      %s\n", lib.Description)
		}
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
		logger.Info(fmt.Sprintf("Library already installed at %s", jarPath))
		return nil
	}

	logger.Step(fmt.Sprintf("Downloading from %s", lib.URL))
	if err := m.downloadFile(ctx, lib.URL, jarPath); err != nil {
		return fmt.Errorf("failed to download library: %w", err)
	}

	logger.Success(fmt.Sprintf("Installed %s at %s", lib.Name, jarPath))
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

func (m *LibraryManager) downloadFile(ctx context.Context, url, destPath string) error {
	return download.ToFile(ctx, url, destPath, 128<<20)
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
	logger.Success(fmt.Sprintf("Installed %s %s with %d artifacts at %s", lib.Name, lib.Version, len(artifacts), installDir))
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
