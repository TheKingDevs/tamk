package usecase

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
)

// A project created from a community template reports its origin as
// an info check naming template@version and the author fingerprint;
// a plain project has no such check.
func TestDoctorProjectTemplateOrigin(t *testing.T) {
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	uc := &DoctorUseCase{cfg: cfg}

	writeProject := func(t *testing.T, configJSON string) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "tamk.config"), []byte(configJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "AndroidManifest.xml"), []byte("<manifest/>"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	findOrigin := func(checks []DoctorCheck) *DoctorCheck {
		for i := range checks {
			if checks[i].ID == "project.template-origin" {
				return &checks[i]
			}
		}
		return nil
	}

	community := writeProject(t, `{"type":"ui_apk","name":"MyApp","version":"1.0.0","company":"acme","package":"com.acme.myapp","template_origin":{"name":"acme/starter","version":"1.2.0","fingerprint":"abc123"}}`)
	origin := findOrigin(uc.projectChecks(community))
	if origin == nil {
		t.Fatal("community project has no project.template-origin check")
	}
	if origin.Status != doctorStatusInfo {
		t.Errorf("template-origin status = %q, want info", origin.Status)
	}
	wantDetail := "community template acme/starter@1.2.0, author fingerprint abc123"
	if origin.Detail != wantDetail {
		t.Errorf("template-origin detail = %q, want %q", origin.Detail, wantDetail)
	}

	plain := writeProject(t, `{"type":"ui_apk","name":"MyApp","version":"1.0.0","company":"acme","package":"com.acme.myapp"}`)
	if origin := findOrigin(uc.projectChecks(plain)); origin != nil {
		t.Errorf("plain project has template-origin check %+v, want none", origin)
	}
}
