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

// selectBestRelease picks the newest release the running build
// may move to: drafts never count, a prerelease counts only for
// a prerelease build (the beta sees the next beta; a stable
// build is never pushed onto a prerelease), and the same
// version or a downgrade never counts.
func selectBestRelease(releases []githubRelease, current valueobject.Version) *githubRelease {
	var best *githubRelease
	var bestVersion valueobject.Version
	for i := range releases {
		release := &releases[i]
		if release.Draft || release.TagName == "" {
			continue
		}
		v, err := valueobject.ParseVersion(strings.TrimPrefix(release.TagName, "v"))
		if err != nil {
			continue
		}
		if (release.Prerelease || v.Prerelease != "") && current.Prerelease == "" {
			continue
		}
		if !v.GreaterThan(current) {
			continue // never offer a downgrade or the same version
		}
		if best == nil || v.GreaterThan(bestVersion) {
			best, bestVersion = release, v
		}
	}
	return best
}

// newestPrerelease picks the newest non-draft prerelease
// strictly newer than current, for the stable-channel
// no-target answer. It is only ever named, never offered.
func newestPrerelease(releases []githubRelease, current valueobject.Version) *githubRelease {
	var best *githubRelease
	var bestVersion valueobject.Version
	for i := range releases {
		release := &releases[i]
		if release.Draft || release.TagName == "" {
			continue
		}
		v, err := valueobject.ParseVersion(strings.TrimPrefix(release.TagName, "v"))
		if err != nil {
			continue
		}
		if !release.Prerelease && v.Prerelease == "" {
			continue
		}
		if !v.GreaterThan(current) {
			continue
		}
		if best == nil || v.GreaterThan(bestVersion) {
			best, bestVersion = release, v
		}
	}
	return best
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
	req.Header.Set("User-Agent", "tamk-updater/"+config.DisplayVersion())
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

	best := selectBestRelease(releases, current)
	if best == nil {
		// A stable-channel build (a git-describe development
		// build included) with only a newer prerelease on
		// offer gets the honest named answer, not a parse
		// error and not a silent "no updates": the command
		// says no stable update exists and that the
		// experimental prerelease is a manual download. It
		// is never cached and never installable.
		if current.Prerelease == "" {
			if pre := newestPrerelease(releases, current); pre != nil {
				return &entity.UpdateInfo{
					CurrentVersion: currentVersion,
					LatestVersion:  strings.TrimPrefix(pre.TagName, "v"),
					Level:          entity.UpdateLevelOptional,
					ReleaseDate:    pre.PublishedAt,
					PrereleaseOnly: true,
				}, nil
			}
		}
		return nil, nil
	}

	latestTag := strings.TrimPrefix(best.TagName, "v")
	assetURL, checksumURL := pickAssetURLs(best)
	info := &entity.UpdateInfo{
		CurrentVersion: currentVersion,
		LatestVersion:  latestTag,
		Level:          r.DetectUpdateLevel(latestTag, currentVersion, best.Body),
		ReleaseNotes:   best.Body,
		DownloadURL:    assetURL,
		ChecksumURL:    checksumURL,
		ReleaseDate:    best.PublishedAt,
	}
	r.saveCache(info)
	return info, nil
}

// pickAssetURLs returns the release asset built for this platform and
// the release checksum file, when published. Asset names are exact
// (tamk-<goos>-<goarch>[.exe], as the release workflow builds them):
// falling back to "the first asset" could install a binary for the
// wrong platform over a working one.
func pickAssetURLs(release *githubRelease) (assetURL, checksumURL string) {
	want := "tamk-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		want += ".exe"
	}
	for _, asset := range release.Assets {
		switch asset.Name {
		case want:
			assetURL = asset.BrowserDownloadURL
		case "SHA256SUMS.txt":
			checksumURL = asset.BrowserDownloadURL
		}
	}
	return assetURL, checksumURL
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

// validateReleaseURL only accepts this project's own release assets
// over HTTPS. Update metadata comes from the network; a tampered or
// redirected response must not turn the updater into a downloader for
// arbitrary executables.
func validateReleaseURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" ||
		!strings.HasPrefix(u.Path, "/TheKingDevs/tamk/releases/download/") {
		return fmt.Errorf("refusing update URL %q: only this project's GitHub release assets are accepted", rawURL)
	}
	return nil
}

const maxUpdateBytes = 200 << 20

func (r *UpdateRepository) DownloadUpdate(ctx context.Context, rawURL, destPath string, onProgress func(written, total int64)) error {
	if err := validateReleaseURL(rawURL); err != nil {
		return err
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
	if resp.ContentLength > maxUpdateBytes {
		return fmt.Errorf("update download is %d bytes, over the %d byte limit", resp.ContentLength, maxUpdateBytes)
	}

	// Download to a temp file in the same directory and rename, so an
	// interrupted download never leaves a truncated binary in place.
	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".tamk-update-*")
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	var sink io.Writer = tmp
	if onProgress != nil {
		sink = &countingWriter{w: tmp, total: resp.ContentLength, report: onProgress}
	}
	written, err := io.Copy(sink, io.LimitReader(resp.Body, maxUpdateBytes+1))
	if onProgress != nil && err == nil {
		onProgress(written, resp.ContentLength)
	}
	if err != nil {
		_ = tmp.Close()
		return err
	}
	if written > maxUpdateBytes {
		_ = tmp.Close()
		return fmt.Errorf("update download exceeds the %d byte limit", maxUpdateBytes)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, destPath)
}

// FetchText downloads a small text asset (the release checksum file)
// under the same URL rules as the binary itself.
func (r *UpdateRepository) FetchText(ctx context.Context, rawURL string) (string, error) {
	if err := validateReleaseURL(rawURL); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to download %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to download %s: HTTP %d", rawURL, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		return "", err
	}
	if len(data) > 1<<20 {
		return "", fmt.Errorf("download from %s exceeds the 1 MiB limit", rawURL)
	}
	return string(data), nil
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

// countingWriter reports real bytes through to the destination,
// throttled so it can drive the loading spinner directly.
type countingWriter struct {
	w       io.Writer
	total   int64
	report  func(written, total int64)
	written int64
	last    time.Time
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.written += int64(n)
	if time.Since(c.last) >= 100*time.Millisecond {
		c.last = time.Now()
		c.report(c.written, c.total)
	}
	return n, err
}
