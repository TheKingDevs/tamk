package usecase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// siteFixture serves a page declaring one 192px icon in the given
// color, or no icon at all when withIcon is false.
func siteFixture(t *testing.T, c color.RGBA, withIcon bool) *httptest.Server {
	t.Helper()
	server, _ := siteFixtureCounting(t, c, withIcon)
	return server
}

// siteFixtureCounting is siteFixture plus a counter of page hits,
// so a test can prove a build did or did not fetch.
func siteFixtureCounting(t *testing.T, c color.RGBA, withIcon bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	hits := &atomic.Int32{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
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
	return server, hits
}

// externalIconProject lays down an external WebApp whose launcher
// icon set was generated from the given color. A non-empty
// sourceURL records that origin in the local state file, exactly
// as creation or a previous build would; an empty one leaves the
// project with no state at all (cloned, copied or deleted cache).
func externalIconProject(t *testing.T, iconColor color.RGBA, source, sourceURL, webURL string) (string, *entity.Project) {
	t.Helper()
	dir := t.TempDir()
	project := &entity.Project{
		Name: "WebExt", Type: entity.ProjectTypeWebApp, Version: "1.0.0",
		Company: "acme", PackageName: "com.acme.webext",
		WebMode: entity.WebContentExternal, WebURL: webURL,
		IconSource: source,
		MinSDK:     24, TargetSDK: 36,
	}
	if err := repoFS.NewProjectRepository().Save(context.Background(), project, dir); err != nil {
		t.Fatal(err)
	}
	if sourceURL != "" {
		if err := writeSiteIconState(dir, sourceURL); err != nil {
			t.Fatal(err)
		}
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

// addLegacyIconSourceURL rewrites the project as a config from
// before the state file existed: icon_source_url recorded in
// tamk.config, in memory and on disk, and no state file.
func addLegacyIconSourceURL(t *testing.T, dir string, project *entity.Project, legacyURL string) {
	t.Helper()
	project.LegacyIconSourceURL = legacyURL
	if err := os.RemoveAll(filepath.Join(dir, ".cache")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "tamk.config"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["icon_source_url"] = legacyURL
	data, err = json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tamk.config"), data, 0o644); err != nil {
		t.Fatal(err)
	}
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

func foregroundHash(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "res", "drawable-xxxhdpi", "ic_launcher_foreground.png"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func configText(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "tamk.config"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The visible config carries the user's icon choice but never the
// origin URL, which would only duplicate web_url.
func assertConfigWithoutIconSourceURL(t *testing.T, dir string) {
	t.Helper()
	cfg := configText(t, dir)
	if strings.Contains(cfg, `"icon_source_url"`) {
		t.Errorf("tamk.config carries icon_source_url:\n%s", cfg)
	}
	if !strings.Contains(cfg, `"icon_source": "site"`) {
		t.Errorf("tamk.config lost icon_source:\n%s", cfg)
	}
}

func refreshBuildUC(t *testing.T) *BuildProjectUseCase {
	t.Helper()
	uc := NewBuildProjectUseCase(testConfig(t), repoFS.NewBuildRepository(), repoFS.NewProjectRepository())
	uc.siteIconFetcher = &siteIconFetcher{allowPrivate: true}
	return uc
}

// The reported gap: a site icon stayed frozen at creation time.
// Editing web_url and rebuilding must fetch the new site's icon,
// record the new origin in local state (never in tamk.config),
// and not fetch again while the URL stands.
func TestSiteIconFollowsWebURLChange(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	blue := color.RGBA{30, 60, 220, 255}
	siteA, hitsA := siteFixtureCounting(t, red, true)
	siteB, hitsB := siteFixtureCounting(t, blue, true)

	dir, project := externalIconProject(t, red, entity.IconSourceSite, siteA.URL+"/", siteA.URL+"/")
	uc := refreshBuildUC(t)
	hashBefore := foregroundHash(t, dir)

	// Same URL: no fetch, icon untouched.
	uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if got := foregroundCenter(t, dir); got != red {
		t.Fatalf("unchanged URL center = %v, want %v", got, red)
	}
	if hitsA.Load() != 0 {
		t.Fatalf("unchanged URL fetched %d times, want 0", hitsA.Load())
	}

	// Edited web_url, as a user would in tamk.config: the new
	// site's icon replaces the old one (the icon bytes change)
	// and the recorded origin moves with it, in the state file
	// only.
	project.WebURL = siteB.URL + "/"
	if err := repoFS.NewProjectRepository().Save(context.Background(), project, dir); err != nil {
		t.Fatal(err)
	}
	uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if got := foregroundCenter(t, dir); got != blue {
		t.Fatalf("after web_url change center = %v, want %v (new site icon)", got, blue)
	}
	if foregroundHash(t, dir) == hashBefore {
		t.Fatal("icon bytes did not change after web_url change")
	}
	assertConfigWithoutIconSourceURL(t, dir)
	if recorded, ok := readSiteIconState(dir); !ok || recorded != siteIconURLHash(siteB.URL+"/") {
		t.Fatalf("recorded origin = %q (ok=%v), want hash of %q", recorded, ok, siteB.URL+"/")
	}
	loaded, err := repoFS.NewProjectRepository().Load(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.IconSource != entity.IconSourceSite || loaded.LegacyIconSourceURL != "" {
		t.Fatalf("loaded origin = %q legacy %q, want site with no legacy field",
			loaded.IconSource, loaded.LegacyIconSourceURL)
	}

	// The URL stands now: no further fetch.
	hitsAfterChange := hitsB.Load()
	uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if hitsB.Load() != hitsAfterChange {
		t.Fatal("build after the URL change fetched again")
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
	if recorded, ok := readSiteIconState(dir); !ok || recorded != siteIconURLHash(siteNoIcon.URL+"/") {
		t.Fatalf("recorded origin = %q (ok=%v), want hash of the new web_url", recorded, ok)
	}
	assertConfigWithoutIconSourceURL(t, dir)
}

// No state at all — the project was cloned, copied to another
// machine or its cache was deleted — means the icon's origin is
// unknown: the current site's icon is fetched once, the state is
// recorded, and later builds do not fetch again. A corrupt state
// file resolves the same way instead of failing or freezing.
func TestSiteIconStateAbsentOrCorruptFetchesCurrentSiteOnce(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	blue := color.RGBA{30, 60, 220, 255}

	for _, tc := range []struct {
		name    string
		corrupt bool
	}{
		{"absent", false},
		{"corrupt", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			siteB, hitsB := siteFixtureCounting(t, blue, true)
			dir, project := externalIconProject(t, red, entity.IconSourceSite, "", siteB.URL+"/")
			if tc.corrupt {
				if err := os.MkdirAll(filepath.Join(dir, ".cache"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(siteIconStatePath(dir), []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			uc := refreshBuildUC(t)
			uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)
			if got := foregroundCenter(t, dir); got != blue {
				t.Fatalf("center = %v, want %v (current site icon)", got, blue)
			}
			if recorded, ok := readSiteIconState(dir); !ok || recorded != siteIconURLHash(siteB.URL+"/") {
				t.Fatalf("recorded origin = %q (ok=%v), want hash of web_url", recorded, ok)
			}
			assertConfigWithoutIconSourceURL(t, dir)
			hits := hitsB.Load()
			uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)
			if hitsB.Load() != hits {
				t.Fatal("second build fetched again after state was recorded")
			}
		})
	}
}

// Unknown origin plus a site with no usable icon must not keep
// what may be a previous site's branding: default artwork, with
// the origin recorded so it is not retried every build.
func TestSiteIconStateAbsentNoIconFallsBackToDefault(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	siteNoIcon := siteFixture(t, red, false)

	dir, project := externalIconProject(t, red, entity.IconSourceSite, "", siteNoIcon.URL+"/")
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
		t.Fatal("unknown origin with no-icon site kept the old icon instead of the default artwork")
	}
	if recorded, ok := readSiteIconState(dir); !ok || recorded != siteIconURLHash(siteNoIcon.URL+"/") {
		t.Fatalf("recorded origin = %q (ok=%v), want hash of web_url", recorded, ok)
	}
}

// A legacy config whose icon_source_url still matches web_url
// migrates without a fetch: the state is seeded from the recorded
// origin and the field disappears from tamk.config. The web_url
// points at a site with no icon, so any fetch would visibly
// replace the icon with the default artwork.
func TestSiteIconLegacyConfigMigratesWithoutFetch(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	siteNoIcon, hits := siteFixtureCounting(t, red, false)

	dir, project := externalIconProject(t, red, entity.IconSourceSite, "", siteNoIcon.URL+"/")
	addLegacyIconSourceURL(t, dir, project, siteNoIcon.URL+"/")

	refreshBuildUC(t).refreshSiteIconIfURLChanged(context.Background(), project, dir)

	if got := foregroundCenter(t, dir); got != red {
		t.Fatalf("center = %v, want untouched %v (migration must not fetch)", got, red)
	}
	if hits.Load() != 0 {
		t.Fatalf("migration fetched %d times, want 0", hits.Load())
	}
	if recorded, ok := readSiteIconState(dir); !ok || recorded != siteIconURLHash(siteNoIcon.URL+"/") {
		t.Fatalf("seeded origin = %q (ok=%v), want hash of web_url", recorded, ok)
	}
	assertConfigWithoutIconSourceURL(t, dir)
	if project.LegacyIconSourceURL != "" {
		t.Errorf("legacy origin still in memory: %q", project.LegacyIconSourceURL)
	}
}

// A legacy config whose web_url was edited after the icon was
// fetched behaves like any URL change: the new site's icon is
// fetched, the state records the new origin and the legacy field
// disappears from tamk.config.
func TestSiteIconLegacyConfigWithEditedURLFetchesNewSite(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	blue := color.RGBA{30, 60, 220, 255}
	siteA := siteFixture(t, red, true)
	siteB := siteFixture(t, blue, true)

	dir, project := externalIconProject(t, red, entity.IconSourceSite, "", siteB.URL+"/")
	addLegacyIconSourceURL(t, dir, project, siteA.URL+"/")

	refreshBuildUC(t).refreshSiteIconIfURLChanged(context.Background(), project, dir)

	if got := foregroundCenter(t, dir); got != blue {
		t.Fatalf("center = %v, want %v (new site icon)", got, blue)
	}
	if recorded, ok := readSiteIconState(dir); !ok || recorded != siteIconURLHash(siteB.URL+"/") {
		t.Fatalf("recorded origin = %q (ok=%v), want hash of the new web_url", recorded, ok)
	}
	assertConfigWithoutIconSourceURL(t, dir)
}

// A local, default or unrecorded (legacy) icon is the user's
// choice: a web_url edit — and even a missing state file or a
// legacy origin field — must never overwrite it, and no state is
// recorded for it.
func TestSiteIconRefreshLeavesChosenIconsAlone(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	blue := color.RGBA{30, 60, 220, 255}
	siteB, hitsB := siteFixtureCounting(t, blue, true)

	for _, source := range []string{entity.IconSourceLocal, entity.IconSourceDefault, ""} {
		dir, project := externalIconProject(t, red, source, "", siteB.URL+"/")
		addLegacyIconSourceURL(t, dir, project, "https://old.example/")
		refreshBuildUC(t).refreshSiteIconIfURLChanged(context.Background(), project, dir)
		if got := foregroundCenter(t, dir); got != red {
			t.Errorf("icon_source %q: center = %v, want untouched %v", source, got, red)
		}
		if _, err := os.Stat(siteIconStatePath(dir)); !os.IsNotExist(err) {
			t.Errorf("icon_source %q: state file recorded for a chosen icon", source)
		}
	}
	if hitsB.Load() != 0 {
		t.Fatalf("chosen icons triggered %d fetches, want 0", hitsB.Load())
	}

	// An external WebApp with no web_url is an invalid config the
	// build rejects; the icon is not touched for it either.
	dir, project := externalIconProject(t, red, entity.IconSourceSite, "", "")
	refreshBuildUC(t).refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if got := foregroundCenter(t, dir); got != red {
		t.Errorf("empty web_url: center = %v, want untouched %v", got, red)
	}
	if _, err := os.Stat(siteIconStatePath(dir)); !os.IsNotExist(err) {
		t.Error("empty web_url: state file recorded")
	}
}

// Creation records the origin in local state, never in
// tamk.config: a fetched site icon needs no refetch on the first
// build, while a creation fetch that fell back to the default
// artwork leaves no state so the first build retries once.
func TestCreateSiteIconRecordsStateNotConfig(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	blue := color.RGBA{30, 60, 220, 255}
	siteNoIcon, hitsNoIcon := siteFixtureCounting(t, red, false)
	siteB := siteFixture(t, blue, true)

	create := func(t *testing.T, name, webURL string, withImage bool) (string, *entity.Project) {
		t.Helper()
		cfg := testConfig(t)
		uc := NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
		input := CreateProjectInput{
			Name: name, Type: entity.ProjectTypeWebApp, Version: "1.0.0",
			Company: "acme", WebURL: webURL, WebMode: entity.WebContentExternal,
			IconSource: entity.IconSourceSite,
		}
		if withImage {
			input.IconImage = solidIcon(192, red)
		}
		output, err := uc.Execute(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		return output.ProjectPath, output.Project
	}

	// Fetched at creation: state seeded, config clean, first
	// build does not fetch (the site has no icon, so a fetch
	// would replace the red icon with the default artwork).
	dir, project := create(t, "FetchedIcon", siteNoIcon.URL+"/", true)
	assertConfigWithoutIconSourceURL(t, dir)
	if recorded, ok := readSiteIconState(dir); !ok || recorded != siteIconURLHash(siteNoIcon.URL+"/") {
		t.Fatalf("recorded origin = %q (ok=%v), want hash of web_url", recorded, ok)
	}
	refreshBuildUC(t).refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if got := foregroundCenter(t, dir); got != red {
		t.Fatalf("first build center = %v, want untouched %v", got, red)
	}
	if hitsNoIcon.Load() != 0 {
		t.Fatalf("first build fetched %d times, want 0", hitsNoIcon.Load())
	}

	// Fallback at creation: no state, so the first build fetches
	// the site icon once and records the origin.
	dir, project = create(t, "FallbackIcon", siteB.URL+"/", false)
	assertConfigWithoutIconSourceURL(t, dir)
	if _, err := os.Stat(siteIconStatePath(dir)); !os.IsNotExist(err) {
		t.Fatal("creation fallback recorded state; the first build must retry the fetch")
	}
	refreshBuildUC(t).refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if got := foregroundCenter(t, dir); got != blue {
		t.Fatalf("first build center = %v, want %v (retried site icon)", got, blue)
	}
	if recorded, ok := readSiteIconState(dir); !ok || recorded != siteIconURLHash(siteB.URL+"/") {
		t.Fatalf("recorded origin = %q (ok=%v), want hash of web_url", recorded, ok)
	}
}

// A failed site icon fetch warns in fixed human text: the URL,
// host and raw network error belong behind --verbose, never in
// the normal build log.
func TestSiteIconFailureLogIsClean(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	// A site that was up at creation and is gone by the next
	// build: the fetch fails with a raw connection error naming
	// the host and port.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL + "/"
	dead.Close()

	dir, project := externalIconProject(t, red, entity.IconSourceSite,
		"https://previous.example/", deadURL)
	uc := refreshBuildUC(t)

	defer logger.Init(false)
	var normal bytes.Buffer
	logger.Init(false)
	logger.SetOutput(&normal)
	uc.refreshSiteIconIfURLChanged(context.Background(), project, dir)
	if !strings.Contains(normal.String(),
		"Could not fetch a site icon for the new web_url; using the default artwork") {
		t.Errorf("normal log missing the fixed human warning: %q", normal.String())
	}
	for _, leak := range []string{"127.0.0.1", "http://", "connection refused", "previous.example"} {
		if strings.Contains(normal.String(), leak) {
			t.Errorf("normal log leaks %q: %q", leak, normal.String())
		}
	}
}
