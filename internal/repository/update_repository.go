// Package repository implements update checking against the release API.
package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
)

const (
	githubAPI     = "https://api.github.com/repos/TheKingDevs/tamk/releases"
	cacheDuration = 6 * time.Hour
)

type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
	Draft       bool   `json:"draft"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

type UpdateRepository struct {
	client *http.Client
	cache  string
}

func NewUpdateRepository() *UpdateRepository {
	// Private per-user cache dir. A predictable shared /tmp path would let
	// another local user plant a fake "critical" update or a symlink that
	// the cache write then follows.
	base, err := os.UserCacheDir()
	if err != nil {
		// No HOME/XDG: fall back to the resolved temp root, never to a
		// bare os.TempDir() that points at a nonexistent /tmp in Termux.
		base, err = config.TempDir()
		if err != nil {
			base = config.HomeDir()
		}
	}
	cacheDir := filepath.Join(base, "tamk")
	_ = os.MkdirAll(cacheDir, 0o700)
	_ = os.Chmod(cacheDir, 0o700)

	return &UpdateRepository{
		client: &http.Client{Timeout: 30 * time.Second},
		cache:  filepath.Join(cacheDir, "update_cache.json"),
	}
}

func (r *UpdateRepository) CheckForUpdates(ctx context.Context, currentVersion string) (*entity.UpdateInfo, error) {
	if info, err := r.loadCache(); err == nil && info != nil {
		if info.CurrentVersion == currentVersion {
			return info, nil
		}
	}

	req, err := http.NewRequestWithContext(ctx, "GET", githubAPI, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "tamk-updater/"+config.Version)
	req.Header.Set("Accept", "application/json")

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to check updates: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update check failed: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var releases []githubRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, fmt.Errorf("failed to parse releases: %w", err)
	}

	current, err := valueobject.ParseVersion(strings.TrimPrefix(currentVersion, "v"))
	if err != nil {
		return nil, fmt.Errorf("invalid current version: %w", err)
	}

	var best *githubRelease
	var bestVersion valueobject.Version
	for i := range releases {
		release := &releases[i]
		if release.Draft || release.Prerelease || release.TagName == "" {
			continue
		}
		v, err := valueobject.ParseVersion(strings.TrimPrefix(release.TagName, "v"))
		if err != nil || !v.GreaterThan(current) {
			continue // never offer a downgrade or the same version
		}
		if best == nil || v.GreaterThan(bestVersion) {
			best, bestVersion = release, v
		}
	}
	if best == nil {
		return nil, nil
	}

	latestTag := strings.TrimPrefix(best.TagName, "v")
	info := &entity.UpdateInfo{
		CurrentVersion: currentVersion,
		LatestVersion:  latestTag,
		Level:          r.DetectUpdateLevel(latestTag, currentVersion, best.Body),
		ReleaseNotes:   best.Body,
		DownloadURL:    pickAssetURL(best),
		ReleaseDate:    best.PublishedAt,
	}
	r.saveCache(info)
	return info, nil
}

func pickAssetURL(release *githubRelease) string {
	want := runtime.GOOS + "-" + runtime.GOARCH
	for _, asset := range release.Assets {
		if strings.Contains(strings.ToLower(asset.Name), want) {
			return asset.BrowserDownloadURL
		}
	}
	if len(release.Assets) > 0 {
		return release.Assets[0].BrowserDownloadURL
	}
	return ""
}

var criticalNotes = regexp.MustCompile(`(?i)\b(critical|security|urgent)\b`)

func (r *UpdateRepository) DetectUpdateLevel(latestVersion, currentVersion, releaseNotes string) entity.UpdateLevel {
	if criticalNotes.MatchString(releaseNotes) {
		return entity.UpdateLevelCritical
	}
	latest, err1 := valueobject.ParseVersion(strings.TrimPrefix(latestVersion, "v"))
	current, err2 := valueobject.ParseVersion(strings.TrimPrefix(currentVersion, "v"))
	if err1 != nil || err2 != nil {
		return entity.UpdateLevelOptional
	}
	switch {
	case latest.Major != current.Major:
		return entity.UpdateLevelMajor
	case latest.Minor != current.Minor:
		return entity.UpdateLevelMinor
	case latest.Patch != current.Patch:
		return entity.UpdateLevelPatch
	default:
		return entity.UpdateLevelOptional
	}
}

func (r *UpdateRepository) DownloadUpdate(ctx context.Context, rawURL, destPath string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("refusing non-HTTPS update URL %q", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download update: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to download update: HTTP %d", resp.StatusCode)
	}

	// Download to a temp file in the same directory and rename, so an
	// interrupted download never leaves a truncated binary in place.
	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".tamk-update-*")
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, io.LimitReader(resp.Body, 200<<20)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, destPath)
}

func (r *UpdateRepository) GetCachePath() string {
	return r.cache
}

func (r *UpdateRepository) ClearCache() error {
	if _, err := os.Stat(r.cache); err == nil {
		return os.Remove(r.cache)
	}
	return nil
}

type cachedInfo struct {
	Info      entity.UpdateInfo `json:"info"`
	Timestamp time.Time         `json:"timestamp"`
}

func (r *UpdateRepository) loadCache() (*entity.UpdateInfo, error) {
	data, err := os.ReadFile(r.cache)
	if err != nil {
		return nil, err
	}

	var cached cachedInfo
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil, err
	}

	if time.Since(cached.Timestamp) > cacheDuration {
		return nil, fmt.Errorf("cache expired")
	}

	return &cached.Info, nil
}

func (r *UpdateRepository) saveCache(info *entity.UpdateInfo) {
	cached := cachedInfo{
		Info:      *info,
		Timestamp: time.Now(),
	}
	data, err := json.Marshal(cached)
	if err != nil {
		return
	}
	_ = os.WriteFile(r.cache, data, 0o600) // cache is best effort
}
