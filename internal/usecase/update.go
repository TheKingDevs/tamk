package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/repository"
	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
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
	if info != nil && info.PrereleaseOnly {
		// The named no-target answer for a stable build:
		// pass it through so the command can say it plainly.
		// It is never installable (isInstallableUpdate and
		// Install both refuse it).
		return info, nil
	}
	if info != nil && !isInstallableUpdate(info) {
		// Never offer a downgrade, the same version, or a
		// prerelease to a stable build, whatever the source
		// said: a stale cache entry must not resurrect one the
		// release list would have filtered out.
		logger.Debug(fmt.Sprintf("Ignoring non-installable update %s -> %s", info.CurrentVersion, info.LatestVersion))
		return nil, nil
	}
	return info, nil
}

// isInstallableUpdate reports whether info is a strictly newer
// release than the running version on the same channel: a
// prerelease build updates to the next prerelease (or to the
// stable release after it), while a stable build is never
// pushed onto a prerelease.
func isInstallableUpdate(info *entity.UpdateInfo) bool {
	if info.PrereleaseOnly {
		return false
	}
	latest, err := valueobject.ParseVersion(strings.TrimPrefix(info.LatestVersion, "v"))
	if err != nil {
		return false
	}
	current, err := valueobject.ParseVersion(strings.TrimPrefix(info.CurrentVersion, "v"))
	if err != nil {
		return false
	}
	if latest.Prerelease != "" && current.Prerelease == "" {
		return false
	}
	return latest.GreaterThan(current)
}

func (uc *UpdateUseCase) ShouldAutoInstall(info *entity.UpdateInfo) bool {
	// Only critical (security) updates install without asking. A patch
	// release is prompted like any other update.
	return info.Level == entity.UpdateLevelCritical
}

// ShouldPrompt reports whether an explicit update run asks before
// installing. Every non-critical level prompts, patch and optional
// included: the user ran `tamk update`, so silently doing nothing
// for the most common release kind was the bug. Critical installs
// without asking (ShouldAutoInstall).
func (uc *UpdateUseCase) ShouldPrompt(info *entity.UpdateInfo) bool {
	return info != nil && !info.PrereleaseOnly && !uc.ShouldAutoInstall(info)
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

// Install replaces the running executable with the release binary for
// this platform, in place. The binary is the whole distribution
// (templates and catalog are embedded), so an update touches exactly
// one file: per-user state and overrides under TAMK_HOME are never
// modified, wherever the executable was installed ($PREFIX/bin,
// ~/.local/bin, %LocalAppData%\Programs\tamk, /usr/local/bin).
//
// The staged binary is verified before it replaces anything: the
// release checksum file is checked when the release publishes one,
// and the staged executable must run and report the expected version.
func (uc *UpdateUseCase) Install(ctx context.Context, info *entity.UpdateInfo) error {
	if info == nil {
		return fmt.Errorf("no update info provided")
	}
	if info.PrereleaseOnly {
		return fmt.Errorf("release %s is an experimental prerelease; a stable build is never updated onto it — download it manually from https://github.com/TheKingDevs/tamk/releases if you want to test it", info.LatestVersion)
	}
	if info.DownloadURL == "" {
		return fmt.Errorf("release %s publishes no binary for %s/%s; install manually from https://github.com/TheKingDevs/tamk/releases",
			info.LatestVersion, runtime.GOOS, runtime.GOARCH)
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot locate the running executable: %w", err)
	}
	// Replace the real file behind a symlink, keeping the link (and
	// therefore the PATH entry) intact.
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}

	staging := filepath.Join(filepath.Dir(exe), ".tamk-update-new"+filepath.Ext(exe))
	defer os.Remove(staging)
	err = progress.RunBytes(os.Stderr, fmt.Sprintf("Downloading update %s to %s", info.CurrentVersion, info.LatestVersion), func(report func(written, total int64)) error {
		return uc.updateRepo.DownloadUpdate(ctx, info.DownloadURL, staging, report)
	})
	if err != nil {
		return fmt.Errorf("update download failed: %w", err)
	}
	if err := uc.verifyChecksum(ctx, info, staging); err != nil {
		return err
	}
	if err := verifyStagedVersion(ctx, staging, info.LatestVersion); err != nil {
		return err
	}
	if err := swapExecutable(staging, exe); err != nil {
		return fmt.Errorf("failed to replace %s (is its directory writable?): %w", exe, err)
	}
	logger.Success(fmt.Sprintf("Updated %s to v%s; state and overrides in %s were not touched",
		exe, strings.TrimPrefix(info.LatestVersion, "v"), uc.cfg.TAMKHome))
	return nil
}

func (uc *UpdateUseCase) verifyChecksum(ctx context.Context, info *entity.UpdateInfo, staging string) error {
	if info.ChecksumURL == "" {
		logger.Warn("This release has no checksum file; relying on the secure connection and the version check")
		return nil
	}
	sums, err := uc.updateRepo.FetchText(ctx, info.ChecksumURL)
	if err != nil {
		return fmt.Errorf("failed to fetch release checksums: %w", err)
	}
	u, err := url.Parse(info.DownloadURL)
	if err != nil {
		return fmt.Errorf("invalid download URL %q: %w", info.DownloadURL, err)
	}
	asset := path.Base(u.Path)
	want := ""
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == asset {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("release checksums do not list %s; refusing to install", asset)
	}
	f, err := os.Open(staging) // #nosec G304 -- staging is the update file this process just downloaded next to the executable
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s; refusing to install", asset, got, want)
	}
	return nil
}

// verifyStagedVersion runs the staged binary before it replaces the
// working one, so a truncated or wrong-platform download is caught
// while the old binary is still in place. The downloaded binary is
// untrusted until it is installed, so the probe runs with the
// allowlisted environment and a scratch home (see child_run.go);
// on Linux the Gecko line also Landlock-confines it, and here the
// note names the unconfined run instead of implying a barrier.
func verifyStagedVersion(ctx context.Context, staging, latestVersion string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tempDir, err := config.TempDir()
	if err != nil {
		return fmt.Errorf("cannot prepare the update probe: %w", err)
	}
	scratch, err := os.MkdirTemp(tempDir, "tamk-update-probe-*")
	if err != nil {
		return fmt.Errorf("cannot prepare the update probe: %w", err)
	}
	defer os.RemoveAll(scratch)
	argv := []string{staging, "version"}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) // #nosec G204 -- staged update binary, fixed argv
	cmd.Dir = scratch
	if note := prepareChild(cmd, childSpec{argv: argv, readPaths: []string{staging}, scratch: scratch, subject: "the downloaded binary"}); note != "" {
		logger.Warn("Update probe" + note)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("downloaded binary does not run: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	want := "v" + strings.TrimPrefix(latestVersion, "v")
	if !strings.Contains(string(out), want) {
		return fmt.Errorf("downloaded binary reports %q, want version %s; refusing to install",
			strings.TrimSpace(string(out)), want)
	}
	return nil
}

// swapExecutable atomically replaces exe with the staged binary. On
// Windows a running executable cannot be overwritten, so it is first
// renamed aside (and restored if the swap fails); the leftover .old
// file is removed on a best-effort basis.
func swapExecutable(staging, exe string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(staging, exe)
	}
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(staging, exe); err != nil {
		_ = os.Rename(old, exe) // roll back to the working binary
		return err
	}
	_ = os.Remove(old)
	return nil
}
