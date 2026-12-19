package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/TheKingDevs/tamk/internal/bundled"
	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Site icon refresh on build.
//
// An external WebApp created with the site icon records
// icon_source="site" in tamk.config. Which web_url the launcher
// icon on disk belongs to is local state, not config: a SHA-256 of
// that URL in .cache/tamk-icon-state.json inside the project (the
// generated .gitignore already excludes .cache/, so the state is
// never versioned, and storing a hash keeps the URL itself out of
// a second file). When web_url is edited, the next build sees the
// hash no longer matches, fetches the new site's icon, rewrites
// the launcher icon set under res/ and records the new hash, so
// following builds do not fetch again.
//
// Missing or unreadable state — a project cloned or copied without
// its cache, state deleted, a creation-time fetch that fell back
// to the default artwork — means the icon's origin is unknown, so
// the current site's icon is fetched once and the state recorded.
// That can replace an icon that was already correct, but it never
// keeps a previous site's branding. A local or default icon, and
// a project created before the origin was recorded (empty
// icon_source), are never overwritten: only an icon the user
// explicitly took from the site follows the site.
//
// Configs written before the state file existed recorded the
// origin URL in tamk.config as icon_source_url, duplicating
// web_url. That field is read on load only: when it still matches
// web_url the state is seeded from it without a fetch, and the
// next config save (the migration save below, or any later one)
// drops the field for good.
//
// If the new site has no usable icon, the launcher falls back to
// the bundled default artwork instead of keeping the previous
// site's branding, and the new origin is still recorded so the
// fetch is not retried on every build. The fetch itself is
// FetchSiteIcon, with its SSRF guard, scheme floor and size limits
// unchanged; a fetch failure never fails the build.

func (uc *BuildProjectUseCase) refreshSiteIconIfURLChanged(ctx context.Context, project *entity.Project, projectPath string) {
	if project.Type != entity.ProjectTypeWebApp ||
		project.WebMode != entity.WebContentExternal ||
		project.IconSource != entity.IconSourceSite ||
		project.WebURL == "" {
		// An external WebApp without web_url is an invalid config
		// the build itself rejects; never touch the icon for it.
		return
	}

	currentHash := siteIconURLHash(project.WebURL)
	if recordedHash, ok := readSiteIconState(projectPath); ok && recordedHash == currentHash {
		// The icon already belongs to the configured site. Only a
		// legacy config field may still need dropping.
		uc.dropLegacyIconSourceURL(ctx, project, projectPath)
		return
	} else if !ok && project.LegacyIconSourceURL != "" &&
		siteIconURLHash(project.LegacyIconSourceURL) == currentHash {
		// Legacy config, URL unchanged since the icon was fetched:
		// seed the state file from the recorded origin instead of
		// fetching an icon that is already correct. The legacy
		// field is dropped only once the state is safely recorded;
		// if that write fails, the field stays as the fallback
		// record and the next build retries the seeding.
		if err := writeSiteIconState(projectPath, project.WebURL); err != nil {
			logger.Warn("Could not record the site icon origin; it will be retried on the next build")
			logger.Debug(fmt.Sprintf("Recording the site icon origin failed: %v", err))
			return
		}
		uc.dropLegacyIconSourceURL(ctx, project, projectPath)
		return
	}

	fetcher := uc.siteIconFetcher
	if fetcher == nil {
		fetcher = &siteIconFetcher{}
	}
	img, source, err := fetcher.fetch(ctx, project.WebURL)
	if err != nil {
		logger.Warn("Could not fetch a site icon for the new web_url; using the default artwork")
		logger.Debug(fmt.Sprintf("Fetching the site icon failed: %v", err))
		files, derr := defaultWebAppIconFiles(uc.cfg)
		if derr != nil {
			logger.Warn("Default icon artwork unavailable; keeping the current launcher icon")
			logger.Debug(fmt.Sprintf("Loading the default icon artwork failed: %v", derr))
			return
		}
		if werr := writeIconFiles(projectPath, files); werr != nil {
			logger.Warn("Could not write the default launcher icon; keeping the current one")
			logger.Debug(fmt.Sprintf("Writing the default launcher icon failed: %v", werr))
			return
		}
	} else {
		files, gerr := GenerateIconFiles(img)
		if gerr != nil {
			logger.Warn("The site icon is unusable; keeping the current launcher icon")
			logger.Debug(fmt.Sprintf("Site icon from %s is unusable: %v", source, gerr))
			return
		}
		if werr := writeIconFiles(projectPath, files); werr != nil {
			logger.Warn("Could not write the new launcher icon; keeping the current one")
			logger.Debug(fmt.Sprintf("Writing the new launcher icon failed: %v", werr))
			return
		}
		logger.Info("Launcher icon updated from the new site")
		logger.Debug(fmt.Sprintf("Launcher icon source: %s", source))
	}

	// Record the origin the icon now belongs to, whatever the
	// outcome above, so the next build does not fetch again. A
	// state write failure only means one extra fetch next time,
	// never a failed build, and the legacy config field (when
	// present) is kept until the state is recorded.
	if err := writeSiteIconState(projectPath, project.WebURL); err != nil {
		logger.Warn("Could not record the site icon origin; the site icon will be fetched again on the next build")
		logger.Debug(fmt.Sprintf("Recording the site icon origin failed: %v", err))
		return
	}
	uc.dropLegacyIconSourceURL(ctx, project, projectPath)
}

// dropLegacyIconSourceURL rewrites tamk.config without the legacy
// icon_source_url field once the origin lives in the state file.
// A save failure is not fatal: the field stays in the config and
// the migration is retried on the next build.
func (uc *BuildProjectUseCase) dropLegacyIconSourceURL(ctx context.Context, project *entity.Project, projectPath string) {
	if project.LegacyIconSourceURL == "" {
		return
	}
	project.LegacyIconSourceURL = ""
	if err := uc.projRepo.Save(ctx, project, projectPath); err != nil {
		logger.Warn("Could not rewrite tamk.config without the legacy icon origin; it will be retried on the next build")
		logger.Debug(fmt.Sprintf("Rewriting tamk.config failed: %v", err))
	}
}

// siteIconState is the on-disk shape of the local icon origin
// record. Only the hash of the web_url the icon was fetched for
// is stored, never the URL itself.
type siteIconState struct {
	Version      int    `json:"version"`
	WebURLSHA256 string `json:"web_url_sha256"`
}

func siteIconStatePath(projectPath string) string {
	return filepath.Join(projectPath, ".cache", "tamk-icon-state.json")
}

func siteIconURLHash(webURL string) string {
	sum := sha256.Sum256([]byte(webURL))
	return hex.EncodeToString(sum[:])
}

// readSiteIconState returns the recorded origin hash. The second
// result is false when there is no usable state — file absent,
// unreadable, corrupt or from an unknown version — which the
// caller treats as "origin unknown" and resolves with one fetch.
func readSiteIconState(projectPath string) (string, bool) {
	// A cloned project is untrusted input: never follow a symlinked
	// cache directory out of the project.
	if info, err := os.Lstat(filepath.Join(projectPath, ".cache")); err == nil &&
		(info.Mode()&os.ModeSymlink != 0 || !info.IsDir()) {
		return "", false
	}
	f, err := os.Open(siteIconStatePath(projectPath)) // #nosec G304 -- fixed state path inside the project
	if err != nil {
		return "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return "", false
	}
	var state siteIconState
	if err := json.Unmarshal(data, &state); err != nil || state.Version != 1 {
		return "", false
	}
	if len(state.WebURLSHA256) != sha256.Size*2 {
		return "", false
	}
	if _, err := hex.DecodeString(state.WebURLSHA256); err != nil {
		return "", false
	}
	return state.WebURLSHA256, true
}

// writeSiteIconState records webURL as the origin of the launcher
// icon on disk. The write is atomic (temp file in the same
// directory, then rename) so an interrupted build cannot leave a
// half-written state behind.
func writeSiteIconState(projectPath, webURL string) error {
	cacheDir := filepath.Join(projectPath, ".cache")
	if info, err := os.Lstat(cacheDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("%s is not a directory", cacheDir)
		}
	} else if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(siteIconState{Version: 1, WebURLSHA256: siteIconURLHash(webURL)})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(cacheDir, ".tamk-icon-state-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, siteIconStatePath(projectPath))
}

// writeIconFiles writes a generated launcher icon set into the
// project, confined to the fixed res/ destinations GenerateIconFiles
// and defaultWebAppIconFiles produce.
func writeIconFiles(projectPath string, files map[string][]byte) error {
	for dest, data := range files {
		full := config.SecurePath(projectPath, dest)
		if full == filepath.Clean(projectPath) {
			return fmt.Errorf("invalid icon destination %q", dest)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// defaultWebAppIconFiles returns the bundled WebApp launcher icon
// set (the same files project creation writes), honoring a user
// template override under TAMK_HOME like creation does.
func defaultWebAppIconFiles(cfg *config.Config) (map[string][]byte, error) {
	files := map[string][]byte{}
	load := func(dest, template string) error {
		data, _, err := bundled.Load(cfg.TAMKHome, "webapp", template)
		if err != nil {
			return err
		}
		files[dest] = data
		return nil
	}
	for _, dpi := range iconDensities {
		if err := load("res/drawable-"+dpi.name+"/ic_launcher_foreground.png",
			"icons/webapp/foreground-"+dpi.name+".png"); err != nil {
			return nil, err
		}
		if err := load("res/mipmap-"+dpi.name+"/ic_launcher.png",
			"icons/webapp/launcher-"+dpi.name+".png"); err != nil {
			return nil, err
		}
		if err := load("res/mipmap-"+dpi.name+"/ic_launcher_round.png",
			"icons/webapp/launcher-round-"+dpi.name+".png"); err != nil {
			return nil, err
		}
	}
	if err := load("res/drawable/ic_launcher_background.xml",
		"xml/icon_webapp_background.xml.tmpl"); err != nil {
		return nil, err
	}
	adaptive, _, err := bundled.Load(cfg.TAMKHome, "webapp", "xml/icon_webapp_adaptive.xml.tmpl")
	if err != nil {
		return nil, err
	}
	files["res/mipmap-anydpi-v26/ic_launcher.xml"] = adaptive
	files["res/mipmap-anydpi-v26/ic_launcher_round.xml"] = adaptive
	return files, nil
}
