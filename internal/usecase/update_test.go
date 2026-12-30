package usecase

import (
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repo "github.com/TheKingDevs/tamk/internal/repository"
)

func TestUpdateUseCase_DetectLevel(t *testing.T) {
	repo := repo.NewUpdateRepository()

	tests := []struct {
		latest  string
		current string
		notes   string
		level   entity.UpdateLevel
	}{
		{"1.1.0", "1.0.0", "critical security fix", entity.UpdateLevelCritical},
		{"1.0.1", "1.0.0", "bugfix release", entity.UpdateLevelPatch},
		{"1.1.0", "1.0.0", "prefix fixed", entity.UpdateLevelMinor},
		{"2.0.0", "1.0.0", "new features", entity.UpdateLevelMajor},
		{"1.1.0", "1.0.0", "minor improvements", entity.UpdateLevelMinor},
		{"1.0.5", "1.0.0", "docs update", entity.UpdateLevelPatch},
		{"1.10.0", "1.9.0", "features", entity.UpdateLevelMinor},
	}

	for _, tt := range tests {
		name := tt.notes
		if len(name) > 20 {
			name = name[:20]
		}
		t.Run(name, func(t *testing.T) {
			level := repo.DetectUpdateLevel(tt.latest, tt.current, tt.notes)
			if level != tt.level {
				t.Errorf("DetectUpdateLevel() = %d, want %d", level, tt.level)
			}
		})
	}
}

func TestUpdateUseCase_AutoInstall(t *testing.T) {
	cfg := config.New()
	updateRepo := repo.NewUpdateRepository()
	uc := NewUpdateUseCase(cfg, updateRepo)

	critical := &entity.UpdateInfo{Level: entity.UpdateLevelCritical}
	if !uc.ShouldAutoInstall(critical) {
		t.Error("CRITICAL should auto-install")
	}

	patch := &entity.UpdateInfo{Level: entity.UpdateLevelPatch}
	if uc.ShouldAutoInstall(patch) {
		t.Error("PATCH should NOT auto-install")
	}

	minor := &entity.UpdateInfo{Level: entity.UpdateLevelMinor}
	if uc.ShouldAutoInstall(minor) {
		t.Error("MINOR should NOT auto-install")
	}
}

// An explicit `tamk update` prompts for every non-critical level,
// patch and optional included; before, those fell through to a
// silent no-op and the update never installed.
func TestUpdateUseCase_PromptsForPatchAndOptional(t *testing.T) {
	uc := NewUpdateUseCase(config.New(), repo.NewUpdateRepository())
	for _, level := range []entity.UpdateLevel{
		entity.UpdateLevelOptional, entity.UpdateLevelPatch,
		entity.UpdateLevelMinor, entity.UpdateLevelMajor,
	} {
		if !uc.ShouldPrompt(&entity.UpdateInfo{Level: level}) {
			t.Errorf("level %d should prompt on an explicit update run", level)
		}
	}
	if uc.ShouldPrompt(&entity.UpdateInfo{Level: entity.UpdateLevelCritical}) {
		t.Error("critical auto-installs, it must not also prompt")
	}
	if uc.ShouldPrompt(nil) {
		t.Error("no update info must not prompt")
	}
}

// The prerelease-only answer is named, never prompted and
// never installed.
func TestUpdateUseCase_PrereleaseOnlyNeverInstalls(t *testing.T) {
	uc := NewUpdateUseCase(config.New(), repo.NewUpdateRepository())
	info := &entity.UpdateInfo{
		CurrentVersion: "1.0.0-177-g06f745c",
		LatestVersion:  "2.0.0-beta.5",
		PrereleaseOnly: true,
	}
	if uc.ShouldPrompt(info) || uc.ShouldAutoInstall(info) {
		t.Error("prerelease-only answer must not prompt or auto-install")
	}
	if isInstallableUpdate(info) {
		t.Error("prerelease-only answer must not be installable")
	}
	if err := uc.Install(t.Context(), info); err == nil {
		t.Error("Install(prerelease-only) must refuse")
	}
}
