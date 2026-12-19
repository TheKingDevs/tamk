package usecase

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
)

// siteFixture serves a page declaring one 192px icon in the given
// color, or no icon at all when withIcon is false.
func siteFixture(t *testing.T, c color.RGBA, withIcon bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if withIcon {
			fmt.Fprint(w, `<html><head><link rel="icon" type="image/png" sizes="192x192" href="/icon.png"></head></html>`)
			return
		}
		fmt.Fprint(w, `<html><head><title>no icon</title></head></html>`)
	})
	if withIcon {
		data := pngBytes(t, solidIcon(192, c))
		mux.HandleFunc("/icon.png", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(data)
		})
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// externalIconProject lays down an external WebApp whose launcher
// icon set was generated from the given color, with the recorded
// icon origin the caller wants to exercise.
func externalIconProject(t *testing.T, iconColor color.RGBA, source, sourceURL, webURL string) (string, *entity.Project) {
	t.Helper()
	dir := t.TempDir()
	project := &entity.Project{
		Name: "WebExt", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.webext",
		WebMode: entity.WebContentExternal, WebURL: webURL,
		IconSource: source, IconSourceURL: sourceURL,
		MinSDK: 24, TargetSDK: 36,
	}
	if err := repoFS.NewProjectRepository().Save(context.Background(), project, dir); err != nil {
		t.Fatal(err)
	}
	files, err := GenerateIconFiles(solidIcon(192, iconColor))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeIconFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	return dir, project
}

func foregroundCenter(t *testing.T, dir string) color.RGBA {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "res", "drawable-xxxhdpi", "ic_launcher_foreground.png"))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	r, g, bl, _ := img.At(b.Dx()/2, b.Dy()/2).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), 0xFF}
}

func refreshBuildUC(t *testing.T) *BuildProjectUseCase {
	t.Helper()
	uc := NewBuildProjectUseCase(testConfig(t), repoFS.NewBuildRepository(), repoFS.NewProjectRepository())
	uc.siteIconFetcher = &siteIconFetcher{allowPrivate: true}
	return uc
}

// The reported gap: a site icon stayed frozen at creation time.
// Editing web_url and rebuilding must fetch the new site's icon,
// record the new origin, and not fetch again while the URL stands.
func TestSiteIconFollowsWebURLChange(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	blue := color.RGBA{30, 60, 220, 255}
	siteA := siteFixture(t, red, true)
	siteB := siteFixture(t, blue, true)

	dir, project := externalIconProject(t, red, entity.IconSourceSite, siteA.URL+"/", siteA.URL+"/")
	uc := refreshBuildUC(t)

	// Same URL: no fetch, icon untouched.
	uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if got := foregroundCenter(t, dir); got != red {
		t.Fatalf("unchanged URL center = %v, want %v", got, red)
	}

	// Edited web_url: the new site's icon replaces the old one and
	// the recorded origin moves with it, on disk too.
	project.WebURL = siteB.URL + "/"
	uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if got := foregroundCenter(t, dir); got != blue {
		t.Fatalf("after web_url change center = %v, want %v (new site icon)", got, blue)
	}
	loaded, err := repoFS.NewProjectRepository().Load(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.IconSource != entity.IconSourceSite || loaded.IconSourceURL != siteB.URL+"/" {
		t.Fatalf("recorded origin = %q %q, want site %q", loaded.IconSource, loaded.IconSourceURL, siteB.URL+"/")
	}
}

// A new site without a usable icon falls back to the bundled
// default artwork, never to the previous site's branding, and the
// origin is recorded so the fetch is not retried every build.
func TestSiteIconFallbackToDefaultArtwork(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	siteA := siteFixture(t, red, true)
	siteNoIcon := siteFixture(t, red, false)

	dir, project := externalIconProject(t, red, entity.IconSourceSite, siteA.URL+"/", siteNoIcon.URL+"/")
	uc := refreshBuildUC(t)
	uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)

	defaults, err := defaultWebAppIconFiles(uc.cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "res", "drawable-xxxhdpi", "ic_launcher_foreground.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, defaults["res/drawable-xxxhdpi/ic_launcher_foreground.png"]) {
		t.Fatal("no-icon site did not fall back to the default artwork")
	}
	if project.IconSourceURL != siteNoIcon.URL+"/" {
		t.Fatalf("origin URL = %q, want the new web_url recorded", project.IconSourceURL)
	}
}

// A local, default or unrecorded (legacy) icon is the user's
// choice: a web_url edit must never overwrite it.
func TestSiteIconRefreshLeavesChosenIconsAlone(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	blue := color.RGBA{30, 60, 220, 255}
	siteB := siteFixture(t, blue, true)

	for _, source := range []string{entity.IconSourceLocal, entity.IconSourceDefault, ""} {
		dir, project := externalIconProject(t, red, source, "", siteB.URL+"/")
		refreshBuildUC(t).refreshSiteIconIfURLChanged(context.Background(), project, dir)
		if got := foregroundCenter(t, dir); got != red {
			t.Errorf("icon_source %q: center = %v, want untouched %v", source, got, red)
		}
	}
}
