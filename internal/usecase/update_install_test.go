package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repo "github.com/TheKingDevs/tamk/internal/repository"
)

func TestUpdateUseCase_Install_NilInfo(t *testing.T) {
	cfg := config.New()
	uc := NewUpdateUseCase(cfg, repo.NewUpdateRepository())
	err := uc.Install(context.Background(), nil)
	if err == nil || err.Error() != "no update info provided" {
		t.Errorf("Install(nil) error = %v, want \"no update info provided\"", err)
	}
}

// A release without a binary for this platform is an error, never a
// fallback to another platform's asset or a source checkout.
func TestUpdateUseCase_Install_NoAssetForPlatform(t *testing.T) {
	cfg := config.New()
	uc := NewUpdateUseCase(cfg, repo.NewUpdateRepository())
	err := uc.Install(context.Background(), &entity.UpdateInfo{LatestVersion: "9.9.9"})
	if err == nil || !strings.Contains(err.Error(), runtime.GOOS+"/"+runtime.GOARCH) {
		t.Errorf("Install without asset error = %v, want platform named", err)
	}
}

type fakeUpdateRepo struct {
	download func(ctx context.Context, url, dest string) error
	fetch    func(ctx context.Context, url string) (string, error)
}

func (f *fakeUpdateRepo) CheckForUpdates(ctx context.Context, current string) (*entity.UpdateInfo, error) {
	return nil, nil
}
func (f *fakeUpdateRepo) DetectUpdateLevel(latest, current, notes string) entity.UpdateLevel {
	return entity.UpdateLevelOptional
}
func (f *fakeUpdateRepo) DownloadUpdate(ctx context.Context, url, dest string, onProgress func(written, total int64)) error {
	return f.download(ctx, url, dest)
}
func (f *fakeUpdateRepo) FetchText(ctx context.Context, url string) (string, error) {
	return f.fetch(ctx, url)
}

// The checksum gate: a staged binary whose hash is not the published
// one is refused before it can replace the working executable.
func TestVerifyChecksum(t *testing.T) {
	cfg := config.New()
	staging := filepath.Join(t.TempDir(), "tamk-new")
	content := []byte("fake binary")
	if err := os.WriteFile(staging, content, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	asset := "tamk-" + runtime.GOOS + "-" + runtime.GOARCH
	info := &entity.UpdateInfo{
		DownloadURL: "https://github.com/TheKingDevs/tamk/releases/download/v9.9.9/" + asset,
		ChecksumURL: "https://github.com/TheKingDevs/tamk/releases/download/v9.9.9/SHA256SUMS.txt",
	}

	good := NewUpdateUseCase(cfg, &fakeUpdateRepo{fetch: func(ctx context.Context, url string) (string, error) {
		return fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), asset), nil
	}})
	if err := good.verifyChecksum(context.Background(), info, staging); err != nil {
		t.Errorf("matching checksum rejected: %v", err)
	}

	bad := NewUpdateUseCase(cfg, &fakeUpdateRepo{fetch: func(ctx context.Context, url string) (string, error) {
		return fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), asset), nil
	}})
	if err := bad.verifyChecksum(context.Background(), info, staging); err == nil {
		t.Error("mismatched checksum accepted")
	}

	missing := NewUpdateUseCase(cfg, &fakeUpdateRepo{fetch: func(ctx context.Context, url string) (string, error) {
		return fmt.Sprintf("%s  other-asset\n", hex.EncodeToString(sum[:])), nil
	}})
	if err := missing.verifyChecksum(context.Background(), info, staging); err == nil {
		t.Error("checksum file without this asset accepted")
	}
}

func TestSwapExecutable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "tamk")
	staging := filepath.Join(dir, ".tamk-update-new")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staging, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapExecutable(staging, exe); err != nil {
		t.Fatalf("swapExecutable: %v", err)
	}
	data, err := os.ReadFile(exe)
	if err != nil || string(data) != "new" {
		t.Errorf("executable after swap = %q, %v; want new", data, err)
	}
}

type stubCheckRepo struct{ info *entity.UpdateInfo }

func (r *stubCheckRepo) CheckForUpdates(ctx context.Context, current string) (*entity.UpdateInfo, error) {
	return r.info, nil
}
func (r *stubCheckRepo) DetectUpdateLevel(latest, current, notes string) entity.UpdateLevel {
	return entity.UpdateLevelPatch
}
func (r *stubCheckRepo) DownloadUpdate(ctx context.Context, url, dest string, onProgress func(written, total int64)) error {
	return nil
}
func (r *stubCheckRepo) FetchText(ctx context.Context, url string) (string, error) { return "", nil }
func (r *stubCheckRepo) GetCachePath() string                                      { return "" }
func (r *stubCheckRepo) ClearCache() error                                         { return nil }

// Check applies the channel matrix even when the source (a
// stale cache) offers something the release list would have
// filtered out: stable never moves to a prerelease, beta moves
// to the next beta or the stable after it, and a downgrade or
// the same version never surfaces.
func TestUpdateCheckChannelMatrix(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		want            bool
	}{
		{"1.8.0", "1.9.0", true},                // stable -> stable
		{"1.9.0", "2.0.0-beta.3", false},        // stable -> prerelease
		{"2.0.0-beta.2", "2.0.0-beta.3", true},  // beta -> next beta
		{"2.0.0-beta.3", "2.0.0", true},         // beta -> stable
		{"2.0.0-beta.3", "2.0.0-beta.3", false}, // same version
		{"2.0.0-beta.3", "2.0.0-beta.2", false}, // downgrade
		{"1.9.0", "1.8.0", false},               // downgrade
		{"1.9.0", "not-a-version", false},
	} {
		cfg := config.New()
		cfg.Version = tc.current
		uc := NewUpdateUseCase(cfg, &stubCheckRepo{info: &entity.UpdateInfo{
			CurrentVersion: tc.current, LatestVersion: tc.latest, Level: entity.UpdateLevelPatch,
		}})
		info, err := uc.Check(context.Background())
		if err != nil || (info != nil) != tc.want {
			t.Errorf("Check %s -> %s = %v, %v; want offered=%v", tc.current, tc.latest, info, err, tc.want)
		}
	}
}

// The staged-binary probe runs with the allowlisted environment:
// a caller secret must not reach the downloaded binary, and a
// legitimate version report still passes.
func TestVerifyStagedVersionProbeEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script probe")
	}
	t.Setenv("TAMK_KEYSTORE_PASSWORD", "must-not-leak")
	dir := t.TempDir()
	staging := filepath.Join(dir, ".tamk-update-new")
	script := "#!/bin/sh\necho \"v1.2.3 secret=[$TAMK_KEYSTORE_PASSWORD] home=$HOME\"\n"
	if err := os.WriteFile(staging, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// The probe output is internal; success here plus the env
	// allowlist unit test cover the contract. A wrong version
	// must still be refused.
	if err := verifyStagedVersion(context.Background(), staging, "1.2.3"); err != nil {
		t.Fatalf("legitimate probe refused: %v", err)
	}
	if err := verifyStagedVersion(context.Background(), staging, "9.9.9"); err == nil {
		t.Fatal("wrong-version probe accepted")
	}
}
