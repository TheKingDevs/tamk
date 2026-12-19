package usecase

import (
	"context"
	"fmt"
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
// icon_source="site" and icon_source_url=<the web_url the icon was
// fetched for> in tamk.config. When web_url is edited, the next
// build fetches the new site's icon and rewrites the launcher icon
// set under res/, then records the new URL so following builds do
// not fetch again. A local or default icon, and a project created
// before the origin was recorded (empty icon_source), are never
// overwritten: only an icon the user explicitly took from the site
// follows the site.
//
// If the new site has no usable icon, the launcher falls back to
// the bundled default artwork instead of keeping the previous
// site's branding, and the new URL is still recorded so the fetch
// is not retried on every build. The fetch itself is FetchSiteIcon,
// with its SSRF guard, scheme floor and size limits unchanged; a
// fetch failure never fails the build.

func (uc *BuildProjectUseCase) refreshSiteIconIfURLChanged(ctx context.Context, project *entity.Project, projectPath string) {
	if project.Type != entity.ProjectTypeWebApp ||
		project.WebMode != entity.WebContentExternal ||
		project.IconSource != entity.IconSourceSite ||
		project.IconSourceURL == project.WebURL {
		return
	}

	fetcher := uc.siteIconFetcher
	if fetcher == nil {
		fetcher = &siteIconFetcher{}
	}
	img, source, err := fetcher.fetch(ctx, project.WebURL)
	if err != nil {
		logger.Warn(fmt.Sprintf("Could not fetch a site icon for the new web_url (%v); using the default artwork", err))
		files, derr := defaultWebAppIconFiles(uc.cfg)
		if derr != nil {
			logger.Warn(fmt.Sprintf("Default icon artwork unavailable (%v); keeping the current launcher icon", derr))
			return
		}
		if werr := writeIconFiles(projectPath, files); werr != nil {
			logger.Warn(fmt.Sprintf("Could not write the default launcher icon (%v); keeping the current one", werr))
			return
		}
	} else {
		files, gerr := GenerateIconFiles(img)
		if gerr != nil {
			logger.Warn(fmt.Sprintf("Site icon from %s is unusable (%v); keeping the current launcher icon", source, gerr))
			return
		}
		if werr := writeIconFiles(projectPath, files); werr != nil {
			logger.Warn(fmt.Sprintf("Could not write the new launcher icon (%v); keeping the current one", werr))
			return
		}
		logger.Info(fmt.Sprintf("Launcher icon updated from the new site: %s", source))
	}

	// Record the URL the icon now belongs to, whatever the outcome,
	// so the next build does not fetch again. A save failure only
	// means one extra fetch next time, never a failed build.
	project.IconSourceURL = project.WebURL
	if err := uc.projRepo.Save(ctx, project, projectPath); err != nil {
		logger.Warn(fmt.Sprintf("Could not record the icon origin in tamk.config (%v); the site icon will be fetched again on the next build", err))
	}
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
