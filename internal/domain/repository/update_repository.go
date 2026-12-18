package repository

import (
	"context"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

//go:generate mockgen -source=update_repository.go -destination=mock/update_repository.go -package=mock

type UpdateRepository interface {
	CheckForUpdates(ctx context.Context, currentVersion string) (*entity.UpdateInfo, error)
	DetectUpdateLevel(latestVersion, currentVersion, releaseNotes string) entity.UpdateLevel
	// DownloadUpdate streams the release binary to destPath,
	// reporting real bytes written/total (total <= 0 when the
	// server does not declare a length) for the loading display.
	DownloadUpdate(ctx context.Context, url, destPath string, onProgress func(written, total int64)) error
	FetchText(ctx context.Context, url string) (string, error)
	GetCachePath() string
	ClearCache() error
}
