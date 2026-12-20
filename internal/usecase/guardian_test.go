package usecase

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// Guardian must never rewrite the user's asset sources: the old
// in-place encryption destroyed src/main/assets/** with ciphertext
// no shipped runtime could decrypt. Applying Guardian now only
// turns on the security configuration.
func TestApplyGuardianLeavesAssetSourcesUntouched(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "src", "main", "assets", "data")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(assets, "config.json")
	original := []byte(`{"api":"https://example.com"}`)
	if err := os.WriteFile(secret, original, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []entity.ProjectType{entity.ProjectTypeUIAPK, entity.ProjectTypeWebApp} {
		project := &entity.Project{Type: typ}
		applyGuardian(project, dir)
		got, err := os.ReadFile(secret)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(original) {
			t.Errorf("%s: asset source rewritten by Guardian: %q", typ, got)
		}
	}
}
