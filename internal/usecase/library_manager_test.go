package usecase

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
)

func libraryManagerWithHome(t *testing.T) (*LibraryManager, string) {
	t.Helper()
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	return NewLibraryManager(cfg), cfg.TAMKHome
}

// With no override file, the catalog is the one embedded in the
// binary, and loading it writes nothing to disk. Persisting the
// default froze the catalog at first run, so a binary-only upgrade
// could never deliver a newer one.
func TestLoadRegistry_EmbeddedDefaultNotPersisted(t *testing.T) {
	m, home := libraryManagerWithHome(t)
	if err := m.loadRegistry(); err != nil {
		t.Fatalf("loadRegistry: %v", err)
	}
	if len(m.registry.Libraries) == 0 {
		t.Fatal("embedded catalog has no libraries")
	}
	if _, ok := m.registry.Libraries["kotlin-stdlib"]; !ok {
		t.Error("embedded catalog missing kotlin-stdlib")
	}
	if _, err := os.Stat(filepath.Join(home, "libs", "libraries.json")); !os.IsNotExist(err) {
		t.Errorf("default catalog was persisted to disk (stat err = %v)", err)
	}
}

const overrideCatalog = `{
  "version": "9.9.9",
  "categories": {"utils": "Utils"},
  "libraries": {
    "only-lib": {
      "name": "Only Lib",
      "group": "com.example",
      "artifact": "only-lib",
      "version": "1.2.3",
      "jar": "only-lib-1.2.3.jar",
      "url": "https://repo1.maven.org/maven2/com/example/only-lib/1.2.3/only-lib-1.2.3.jar",
      "category": "utils",
      "description": "override marker",
      "dependencies": []
    }
  }
}`

// A user catalog override wins over the embedded catalog.
func TestLoadRegistry_OverrideWins(t *testing.T) {
	m, home := libraryManagerWithHome(t)
	path := filepath.Join(home, "libs", "libraries.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(overrideCatalog), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.loadRegistry(); err != nil {
		t.Fatalf("loadRegistry: %v", err)
	}
	if len(m.registry.Libraries) != 1 {
		t.Fatalf("registry has %d libraries, want the single override entry", len(m.registry.Libraries))
	}
	if _, ok := m.registry.Libraries["only-lib"]; !ok {
		t.Error("override catalog was not used")
	}
}

// A corrupt override is a hard error that names the file and how to
// get back to the embedded catalog, never a silent fallback to
// different library versions than the user asked for.
func TestLoadRegistry_CorruptOverrideFailsLoudly(t *testing.T) {
	m, home := libraryManagerWithHome(t)
	path := filepath.Join(home, "libs", "libraries.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := m.loadRegistry()
	if err == nil {
		t.Fatal("corrupt override catalog was accepted")
	}
	if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "delete") {
		t.Errorf("error does not name the file and the way back: %v", err)
	}
}

// An unknown top-level field in libraries.json is refused by name
// (first alphabetically, deterministically); the legacy "version"
// key older catalogs carried loads ignored.
func TestParseRegistryUnknownFieldRefusedLegacyVersionLoads(t *testing.T) {
	legacy := `{"version":"1.1.0","categories":{"utils":"Utils"},"libraries":{}}`
	if _, err := parseRegistry([]byte(legacy)); err != nil {
		t.Errorf("legacy catalog with version must load: %v", err)
	}
	unknown := `{"categories":{},"libraries":{},"zzz_unknown":{},"aaa_unknown":{}}`
	_, err := parseRegistry([]byte(unknown))
	if err == nil {
		t.Fatal("catalog with unknown fields parsed")
	}
	if !strings.Contains(err.Error(), `"aaa_unknown"`) {
		t.Errorf("error = %v, want it to name aaa_unknown (first alphabetically)", err)
	}
	if strings.Contains(err.Error(), "zzz_unknown") {
		t.Errorf("error = %v, want only the first unknown field named", err)
	}
}
