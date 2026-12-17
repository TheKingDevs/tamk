package usecase

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/repository"
	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

type UpdateUseCase struct {
	cfg        *config.Config
	updateRepo repository.UpdateRepository
}

func NewUpdateUseCase(
	cfg *config.Config,
	updateRepo repository.UpdateRepository,
) *UpdateUseCase {
	return &UpdateUseCase{
		cfg:        cfg,
		updateRepo: updateRepo,
	}
}

func (uc *UpdateUseCase) Check(ctx context.Context) (*entity.UpdateInfo, error) {
	logger.Info("Checking for updates...")
	info, err := uc.updateRepo.CheckForUpdates(ctx, uc.cfg.Version)
	if err != nil {
		return nil, fmt.Errorf("update check failed: %w", err)
	}
	return info, nil
}

func (uc *UpdateUseCase) ShouldAutoInstall(info *entity.UpdateInfo) bool {
	// Only critical (security) updates install without asking. A patch
	// release is prompted like any other update.
	return info.Level == entity.UpdateLevelCritical
}

func (uc *UpdateUseCase) ShouldPrompt(info *entity.UpdateInfo) bool {
	return info.Level == entity.UpdateLevelMajor || info.Level == entity.UpdateLevelMinor
}

func (uc *UpdateUseCase) PrintUpdateInfo(info *entity.UpdateInfo) {
	levelName := map[entity.UpdateLevel]string{
		entity.UpdateLevelCritical: "CRITICAL",
		entity.UpdateLevelMajor:    "MAJOR",
		entity.UpdateLevelMinor:    "MINOR",
		entity.UpdateLevelPatch:    "PATCH",
		entity.UpdateLevelOptional: "OPTIONAL",
	}

	logger.Info(fmt.Sprintf("Update available: %s -> %s (%s)", info.CurrentVersion, info.LatestVersion, levelName[info.Level]))

	if info.ReleaseNotes != "" {
		logger.Info(fmt.Sprintf("Release notes: %s", formatReleaseNotes(info.ReleaseNotes)))
	}
}

func formatReleaseNotes(notes string) string {
	// Strip terminal escape/control sequences: release notes come from
	// the network and must not drive the user's terminal.
	var b strings.Builder
	for _, r := range notes {
		if r == '\n' || r == '\t' || (r >= 0x20 && r != 0x7f) {
			b.WriteRune(r)
		}
	}
	notes = b.String()
	if len(notes) > 500 {
		return notes[:500] + "..."
	}
	return notes
}

func (uc *UpdateUseCase) Install(ctx context.Context, info *entity.UpdateInfo) error {
	if info == nil {
		return fmt.Errorf("no update info provided")
	}

	logger.Step(fmt.Sprintf("Installing update from %s to %s", info.CurrentVersion, info.LatestVersion))

	method := uc.detectUpdateMethod()

	switch method {
	case "git":
		return uc.installViaGit(ctx)
	case "go":
		return uc.installViaGoInstall(ctx, info.LatestVersion)
	default:
		logger.Warn(fmt.Sprintf("No update method available. Install manually from %s", info.DownloadURL))
		return nil
	}
}

func (uc *UpdateUseCase) detectUpdateMethod() string {
	tamkHome := uc.cfg.TAMKHome
	gitDir := filepath.Join(tamkHome, ".git")
	if _, err := os.Stat(gitDir); err == nil {
		return "git"
	}

	if _, err := exec.LookPath("go"); err == nil {
		return "go"
	}

	return ""
}

func (uc *UpdateUseCase) installViaGit(ctx context.Context) error {
	tamkHome := uc.cfg.TAMKHome
	// Only pull when this checkout really is the tamk repository. A .git
	// directory in TAMKHome may belong to something else entirely
	// (dotfiles, another project) and must not be rebased/autostashed.
	remoteCmd := exec.CommandContext(ctx, "git", "remote", "get-url", "origin")
	remoteCmd.Dir = tamkHome
	remoteOut, err := remoteCmd.Output()
	if err != nil {
		return fmt.Errorf("failed to read git remote: %w", err)
	}
	remote := strings.TrimSpace(string(remoteOut))
	if !strings.Contains(remote, "github.com/TheKingDevs/tamk") && !strings.Contains(remote, "github.com:TheKingDevs/tamk") {
		return fmt.Errorf("refusing git update: %s origin is %q, not the tamk repository", tamkHome, remote)
	}
	cmd := exec.CommandContext(ctx, "git", "pull", "--rebase", "--autostash")
	cmd.Dir = tamkHome
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git pull failed: %s: %w", string(out), err)
	}
	logger.Success(fmt.Sprintf("Updated via git: %s", strings.TrimSpace(string(out))))
	return nil
}

func (uc *UpdateUseCase) installViaGoInstall(ctx context.Context, version string) error {
	// Pin the exact version that was checked and approved, never @latest.
	if _, err := valueobject.ParseVersion(strings.TrimPrefix(version, "v")); err != nil {
		return fmt.Errorf("invalid update version %q: %w", version, err)
	}
	cmd := exec.CommandContext(ctx, "go", "install", "github.com/TheKingDevs/tamk/cmd/tamk@v"+strings.TrimPrefix(version, "v"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go install failed: %s: %w", string(out), err)
	}
	logger.Success("Updated via go install")
	return nil
}
