package usecase

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// r8MetadataEntry is where Play reads the R8 optimization stats
// inside an app bundle. The file carries percentages and options
// only — no class or member names — so it is safe to ship, unlike
// mapping.txt, which stays outside the package (see
// assertNoMappingInPackage).
const r8MetadataEntry = "BUNDLE-METADATA/com.android.tools/r8.json"

// finalizeR8Metadata validates the metadata R8 wrote and rewrites
// the DEX checksums to describe the DEX files that actually ship:
// tamk strips DEX debug info after R8, so the checksums R8 recorded
// no longer match the packaged DEX. Stats without the three
// percentages Play reads are rejected instead of embedded — a
// bundle must never carry invented or malformed numbers.
func finalizeR8Metadata(metadataPath, dexDir string) error {
	data, err := os.ReadFile(metadataPath) // #nosec G304 -- scratch file written by this build's R8 run
	if err != nil {
		return err
	}
	var metadata map[string]any
	if err := json.Unmarshal(data, &metadata); err != nil {
		return fmt.Errorf("R8 build metadata is not valid JSON: %w", err)
	}
	stats, ok := metadata["stats"].(map[string]any)
	if !ok {
		return fmt.Errorf("R8 build metadata has no stats block")
	}
	for _, key := range []string{"noObfuscationPercentage", "noOptimizationPercentage", "noShrinkingPercentage"} {
		value, ok := stats[key].(float64)
		if !ok || value < 0 || value > 100 {
			return fmt.Errorf("R8 build metadata stats missing a valid %s", key)
		}
	}

	dexes := dexFiles(dexDir)
	entries := make([]any, 0, len(dexes))
	if existing, ok := metadata["dexFiles"].([]any); ok {
		entries = existing
	}
	for i, dex := range dexes {
		dexData, err := os.ReadFile(dex) // #nosec G304 -- DEX produced by this build in the scratch dir
		if err != nil {
			return err
		}
		sum := sha256.Sum256(dexData)
		entry := map[string]any{"checksum": hex.EncodeToString(sum[:]), "startup": false}
		if i < len(entries) {
			if old, ok := entries[i].(map[string]any); ok {
				for key, value := range old {
					entry[key] = value
				}
				entry["checksum"] = hex.EncodeToString(sum[:])
			}
			entries[i] = entry
		} else {
			entries = append(entries, entry)
		}
	}
	metadata["dexFiles"] = entries

	out, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	tmp := metadataPath + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Clean(metadataPath))
}
