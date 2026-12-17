package usecase

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateRegistryAARAndHosts(t *testing.T) {
	reg := defaultLibraryRegistry()
	if err := validateRegistry(reg); err != nil {
		t.Fatalf("default registry invalid: %v", err)
	}
	// Compose entries are AARs from Google Maven.
	for _, key := range []string{"activity-compose", "compose-material3", "compose-ui", "compose-foundation", "lifecycle-runtime-ktx"} {
		lib, ok := reg.Libraries[key]
		if !ok {
			t.Errorf("default registry missing %q", key)
			continue
		}
		if lib.Packaging != "aar" || !strings.HasSuffix(lib.Jar, ".aar") {
			t.Errorf("%s packaging/jar = %q/%q, want aar", key, lib.Packaging, lib.Jar)
		}
		if !strings.HasPrefix(lib.URL, "https://dl.google.com/") {
			t.Errorf("%s URL = %s, want Google Maven", key, lib.URL)
		}
	}
	// A hostile registry entry pointing elsewhere is rejected.
	reg.Libraries["evil"] = &LibraryInfo{
		Name: "Evil", Group: "com.evil", Artifact: "evil", Version: "1.0",
		Jar: "evil-1.0.aar", Packaging: "aar",
		URL: "https://evil.example.com/evil-1.0.aar", Category: "androidx",
	}
	if err := validateRegistry(reg); err == nil {
		t.Error("registry with non-Maven host accepted")
	}
}

func TestComposeCompilerPluginJar(t *testing.T) {
	dist := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dist, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dist, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(dist, "lib", "compose-compiler-plugin.jar")
	if err := os.WriteFile(plugin, []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := composeCompilerPluginJar(filepath.Join(dist, "bin", "kotlinc")); got != plugin {
		t.Errorf("composeCompilerPluginJar = %q, want %q", got, plugin)
	}
	if got := composeCompilerPluginJar(filepath.Join(dist, "bin", "missing")); got != plugin {
		// Same layout: the plugin is found relative to the bin dir.
		t.Errorf("composeCompilerPluginJar(missing kotlinc) = %q", got)
	}
	empty := t.TempDir()
	if got := composeCompilerPluginJar(filepath.Join(empty, "bin", "kotlinc")); got != "" {
		t.Errorf("composeCompilerPluginJar(empty) = %q, want empty", got)
	}
}

func TestPlatformZipForAPI(t *testing.T) {
	cases := []struct {
		api     int
		zipName string
		eff     int
	}{
		{30, "", 30},
		{31, "platform-31_r01.zip", 31},
		{34, "platform-35_r02.zip", 35},
		{35, "platform-35_r02.zip", 35},
		{36, "platform-36_r02.zip", 36},
		{37, "platform-37.0_r02.zip", 37},
	}
	for _, tc := range cases {
		zipName, eff := platformZipForAPI(tc.api)
		if zipName != tc.zipName || eff != tc.eff {
			t.Errorf("platformZipForAPI(%d) = %q/%d, want %q/%d", tc.api, zipName, eff, tc.zipName, tc.eff)
		}
	}
}

func TestSkipMavenCoordinate(t *testing.T) {
	if !skipMavenCoordinate(mavenCoordinate{Group: "org.jetbrains.kotlin", Artifact: "kotlin-stdlib", Version: "2.2.20"}) {
		t.Error("kotlin-stdlib must be skipped (compiler distribution provides it)")
	}
	if skipMavenCoordinate(mavenCoordinate{Group: "org.jetbrains.kotlinx", Artifact: "kotlinx-coroutines-core-jvm", Version: "1.9.0"}) {
		t.Error("coroutines must not be skipped")
	}
}

// The shipped catalog and the embedded default registry must agree:
// a fresh TAMK_HOME gets the default, an installed one reads the file.
func TestShippedCatalogMatchesDefaultRegistry(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "libs", "libraries.json"))
	if err != nil {
		t.Fatal(err)
	}
	var shipped LibraryRegistry
	if err := json.Unmarshal(data, &shipped); err != nil {
		t.Fatal(err)
	}
	if err := validateRegistry(&shipped); err != nil {
		t.Fatalf("shipped catalog invalid: %v", err)
	}
	def := defaultLibraryRegistry()
	if len(shipped.Libraries) != len(def.Libraries) {
		t.Fatalf("shipped catalog has %d libraries, default registry %d", len(shipped.Libraries), len(def.Libraries))
	}
	for key, lib := range def.Libraries {
		other, ok := shipped.Libraries[key]
		if !ok {
			t.Errorf("shipped catalog missing %q", key)
			continue
		}
		if other.Group != lib.Group || other.Artifact != lib.Artifact ||
			other.Version != lib.Version || other.Jar != lib.Jar ||
			other.Packaging != lib.Packaging || other.URL != lib.URL {
			t.Errorf("catalog entry %q differs:\n shipped %+v\n default %+v", key, other, lib)
		}
	}
}
