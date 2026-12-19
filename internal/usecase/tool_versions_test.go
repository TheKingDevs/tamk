package usecase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

func TestToolOrigin(t *testing.T) {
	toolsDir := "/home/user/.tamk/tools/linux"
	home := "/home/user/.tamk"
	cases := []struct{ tool, want string }{
		{"/usr/bin/aapt2", "PATH"},
		{filepath.Join(toolsDir, "build-tools", "aapt2"), "managed"},
		{"/usr/lib/jvm/bin/java -cp " + filepath.Join(toolsDir, "build-tools", "lib", "d8.jar") + " com.android.tools.r8.R8", "managed"},
		{"/usr/lib/jvm/bin/java -cp /opt/sdk/lib/d8.jar com.android.tools.r8.R8", "PATH"},
		{"/usr/lib/jvm/bin/java -jar " + filepath.Join(home, "tools", "bundletool.jar"), "managed"},
	}
	for _, tc := range cases {
		if got := toolOrigin(tc.tool, toolsDir, home); got != tc.want {
			t.Errorf("toolOrigin(%q) = %q, want %q", tc.tool, got, tc.want)
		}
	}
}

func TestApksignerArgvTiered(t *testing.T) {
	jar := apksignerArgv("/opt/jdk/bin/java -jar /opt/sdk/lib/apksigner.jar")
	joined := strings.Join(jar, " ")
	if !strings.Contains(joined, "-XX:TieredStopAtLevel=1 -jar /opt/sdk/lib/apksigner.jar") {
		t.Errorf("apksigner jar argv = %q, want tiered flag before -jar", joined)
	}
	native := apksignerArgv("/opt/sdk/apksigner")
	if len(native) != 1 || native[0] != "/opt/sdk/apksigner" {
		t.Errorf("apksigner native argv = %q, want unchanged", native)
	}
	// R8/D8 keep the full JIT: toolArgv must not carry the flag.
	if strings.Contains(strings.Join(toolArgv("/opt/jdk/bin/java -cp /opt/sdk/lib/d8.jar com.android.tools.r8.R8"), " "), "TieredStopAtLevel") {
		t.Error("toolArgv gained the apksigner tiered flag")
	}
}

func TestFinalizeR8Metadata(t *testing.T) {
	dir := t.TempDir()
	dexDir := filepath.Join(dir, "dex")
	if err := os.MkdirAll(dexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dex := []byte("dex-bytes-after-strip")
	if err := os.WriteFile(filepath.Join(dexDir, "classes.dex"), dex, 0o644); err != nil {
		t.Fatal(err)
	}
	metadataPath := filepath.Join(dir, "r8.json")
	raw := `{"options":{"isObfuscationEnabled":true},"dexFiles":[{"checksum":"stale","startup":false}],"stats":{"noObfuscationPercentage":12.5,"noOptimizationPercentage":20.0,"noShrinkingPercentage":30.0},"version":"9.2.4-dev"}`
	if err := os.WriteFile(metadataPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := finalizeR8Metadata(metadataPath, dexDir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	var metadata map[string]any
	if err := json.Unmarshal(data, &metadata); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(dex)
	entries := metadata["dexFiles"].([]any)
	if got := entries[0].(map[string]any)["checksum"]; got != hex.EncodeToString(sum[:]) {
		t.Errorf("dex checksum = %v, want sha256 of the shipped DEX", got)
	}
	stats := metadata["stats"].(map[string]any)
	if stats["noObfuscationPercentage"] != 12.5 {
		t.Errorf("stats changed: %v", stats)
	}

	// Malformed stats are rejected, never embedded.
	if err := os.WriteFile(metadataPath, []byte(`{"stats":{"noObfuscationPercentage":12.5}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := finalizeR8Metadata(metadataPath, dexDir); err == nil {
		t.Error("metadata without all percentages accepted")
	}
}

// Tool names and versions are verbose-only detail: the normal build
// log must not carry the tools line, and -V/--verbose must.
func TestToolVersionsOnlyInVerboseLog(t *testing.T) {
	dir := t.TempDir()
	uc := &BuildProjectUseCase{cfg: &config.Config{ToolsDir: dir, TAMKHome: dir}}
	resolved := buildTools{
		aapt2:     filepath.Join(dir, "aapt2"),
		kotlinc:   filepath.Join(dir, "kotlinc"),
		r8:        filepath.Join(dir, "r8"),
		apksigner: filepath.Join(dir, "apksigner"),
		zipalign:  filepath.Join(dir, "zipalign"),
	}
	defer logger.Init(false)

	var normal bytes.Buffer
	logger.Init(false)
	logger.SetOutput(&normal)
	uc.logToolVersions(context.Background(), resolved, false, filepath.Join(dir, "probe.json"))
	if strings.Contains(normal.String(), "Tools:") || bannedLogTerms.MatchString(normal.String()) {
		t.Errorf("normal log carries tool detail: %q", normal.String())
	}

	var verbose bytes.Buffer
	logger.Init(true)
	logger.SetOutput(&verbose)
	uc.logToolVersions(context.Background(), resolved, false, filepath.Join(dir, "probe.json"))
	if !strings.Contains(verbose.String(), "Tools:") ||
		!strings.Contains(verbose.String(), "kotlinc") {
		t.Errorf("verbose log missing tool detail: %q", verbose.String())
	}
}

// A tool older than the supported minimum warns once in plain
// language in the normal log (no tool names), with the detail
// behind --verbose.
func TestOutdatedToolWarnsCleanly(t *testing.T) {
	dir := t.TempDir()
	kotlinc := filepath.Join(dir, "kotlinc")
	script := "#!/bin/sh\necho 'kotlinc-jvm 2.4.0 (JRE 21)' >&2\n"
	if err := os.WriteFile(kotlinc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	uc := &BuildProjectUseCase{cfg: &config.Config{ToolsDir: dir, TAMKHome: dir}}
	resolved := buildTools{
		aapt2:     filepath.Join(dir, "aapt2"),
		kotlinc:   kotlinc,
		r8:        filepath.Join(dir, "r8"),
		apksigner: filepath.Join(dir, "apksigner"),
		zipalign:  filepath.Join(dir, "zipalign"),
	}
	defer logger.Init(false)

	var normal bytes.Buffer
	logger.Init(false)
	logger.SetOutput(&normal)
	uc.logToolVersions(context.Background(), resolved, false, filepath.Join(dir, "probe.json"))
	if !strings.Contains(normal.String(), "older than tamk supports") ||
		!strings.Contains(normal.String(), "tamk setup") {
		t.Errorf("normal log missing the clean outdated warning: %q", normal.String())
	}
	if bannedLogTerms.MatchString(normal.String()) {
		t.Errorf("normal log names the outdated tool: %q", normal.String())
	}

	var verbose bytes.Buffer
	logger.Init(true)
	logger.SetOutput(&verbose)
	uc.logToolVersions(context.Background(), resolved, false, filepath.Join(dir, "probe.json"))
	if !strings.Contains(verbose.String(), "Outdated tools: kotlinc 2.4.0") {
		t.Errorf("verbose log missing outdated detail: %q", verbose.String())
	}
}

// A managed copy that reports no version is present but does not
// run: the build warns once in plain language and points at
// setup. A PATH zipalign reporting unknown is benign (no version
// flag, no source.properties in its package) and stays silent.
func TestManagedUnknownVersionWarnsCleanly(t *testing.T) {
	defer logger.Init(false)

	entries := []toolVersionEntry{
		{label: "kotlinc", tool: "/tools/kotlinc/bin/kotlinc"},
		{label: "zipalign", tool: "/usr/bin/zipalign"},
	}
	var normal bytes.Buffer
	logger.Init(false)
	logger.SetOutput(&normal)
	warnToolVersions(entries, []string{"unknown", "unknown"}, []string{"managed", "PATH"})
	if !strings.Contains(normal.String(), "does not run on this device") ||
		!strings.Contains(normal.String(), "tamk setup") {
		t.Errorf("normal log missing the clean not-running warning: %q", normal.String())
	}
	if bannedLogTerms.MatchString(normal.String()) {
		t.Errorf("normal log names the broken tool: %q", normal.String())
	}

	var verbose bytes.Buffer
	logger.Init(true)
	logger.SetOutput(&verbose)
	warnToolVersions(entries, []string{"unknown", "unknown"}, []string{"managed", "PATH"})
	if !strings.Contains(verbose.String(), "Managed tools not reporting a version: kotlinc") {
		t.Errorf("verbose log missing the broken tool detail: %q", verbose.String())
	}
	if strings.Contains(verbose.String(), "zipalign") {
		t.Errorf("PATH zipalign unknown was reported: %q", verbose.String())
	}

	// PATH zipalign alone: complete silence in the normal log.
	var silent bytes.Buffer
	logger.Init(false)
	logger.SetOutput(&silent)
	warnToolVersions(
		[]toolVersionEntry{{label: "zipalign", tool: "/usr/bin/zipalign"}},
		[]string{"unknown"}, []string{"PATH"})
	if silent.Len() != 0 {
		t.Errorf("PATH zipalign unknown warned: %q", silent.String())
	}
}
