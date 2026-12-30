package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/repository/filesystem"
)

// Preview fidelity levels. A faithful preview is rendered by the
// same engine family the app runs on (headless Chromium for a
// WebApp, the Android preview renderer for Compose). An
// approximate preview is a wireframe drawn from the source tree;
// it is labeled as such in the result and in the PNG itself so an
// agent never presents it as a screenshot.
const (
	PreviewFaithful    = "faithful"
	PreviewApproximate = "approximate"
	// PreviewUnavailable means no image can be produced in this
	// environment (an external WebApp without a browser: tamk
	// will not invent a picture of a site it has not seen).
	PreviewUnavailable = "unavailable"
)

const (
	engineWireframe  = "tamk-wireframe"
	engineChromium   = "chromium-headless"
	engineAndroidCLI = "android-cli-preview"
	engineNone       = "none"
)

// PreviewOptions selects one screen of one project to render.
type PreviewOptions struct {
	ProjectPath string
	OutputPath  string // empty: <project>/.tamk/preview.png
	Width       int    // default 412
	Height      int    // default 915
	Theme       string // "light" (default) or "dark"
	Screen      string // entry name from ListPreviews; empty: main screen
	// AllowNetwork permits rendering an external WebApp URL. It is
	// off by default: a preview must never fetch the network
	// because a model asked for a picture.
	AllowNetwork bool
	// Faithful refuses the approximate wireframe fallback: when no
	// real engine is available the preview fails naming the setup
	// step instead of returning a drawing.
	Faithful bool
}

// PreviewResult describes one rendered PNG.
type PreviewResult struct {
	SchemaVersion int      `json:"schemaVersion"`
	Project       string   `json:"project"`
	Type          string   `json:"type"`
	Framework     string   `json:"framework,omitempty"`
	Screen        string   `json:"screen"`
	Engine        string   `json:"engine"`
	Fidelity      string   `json:"fidelity"`
	Path          string   `json:"path"`
	Width         int      `json:"width"`
	Height        int      `json:"height"`
	Size          int64    `json:"size"`
	SHA256        string   `json:"sha256"`
	Cached        bool     `json:"cached"`
	Warnings      []string `json:"warnings,omitempty"`
}

// PreviewEntry is one renderable screen discovered in a project.
type PreviewEntry struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"` // webapp, compose-preview, compose-screen, layout, console
	Source   string `json:"source"`
	Fidelity string `json:"fidelity"`
	// Engine is the renderer generation would use right now in
	// this environment, and Warning explains a degraded or
	// unavailable plan with the setup step that fixes it. Both
	// come from the same plan RenderPreview executes, so listing
	// never promises a fidelity generation cannot deliver here.
	Engine  string `json:"engine"`
	Warning string `json:"warning,omitempty"`
}

// PreviewCatalog lists what preview_app can render for a project.
type PreviewCatalog struct {
	SchemaVersion int            `json:"schemaVersion"`
	Project       string         `json:"project"`
	Type          string         `json:"type"`
	Framework     string         `json:"framework,omitempty"`
	Language      string         `json:"language,omitempty"`
	Entries       []PreviewEntry `json:"entries"`
}

func loadPreviewProject(projectPath string) (*entity.Project, error) {
	repo := filesystem.NewProjectRepository()
	project, err := repo.Load(context.Background(), projectPath)
	if err != nil {
		return nil, fmt.Errorf("no tamk project at %s (no readable tamk.config)", projectPath)
	}
	return project, nil
}

// ListPreviews discovers the screens preview can render without
// executing project code: the WebApp entry, @Preview composables
// and the main Compose screen, XML layouts, or the console entry.
func ListPreviews(projectPath string) (PreviewCatalog, error) {
	project, err := loadPreviewProject(projectPath)
	if err != nil {
		return PreviewCatalog{}, err
	}
	catalog := PreviewCatalog{
		SchemaVersion: 1,
		Project:       project.Name,
		Type:          string(project.Type),
		Framework:     string(project.UIFramework),
		Language:      string(project.Language),
		Entries:       []PreviewEntry{},
	}
	switch project.Type {
	case entity.ProjectTypeWebApp:
		source := "src/main/assets/index.html"
		if project.WebMode == entity.WebContentExternal {
			source = "web_url in tamk.config"
		}
		catalog.Entries = append(catalog.Entries, PreviewEntry{Name: "main", Kind: "webapp", Source: source, Fidelity: PreviewFaithful})
	case entity.ProjectTypeConsole:
		catalog.Entries = append(catalog.Entries, PreviewEntry{Name: "main", Kind: "console", Source: "src", Fidelity: PreviewApproximate})
	case entity.ProjectTypeUIAPK:
		if project.UIFramework == entity.UIFrameworkCompose {
			catalog.Entries = append(catalog.Entries, discoverComposePreviews(projectPath)...)
			if len(catalog.Entries) == 0 {
				catalog.Entries = append(catalog.Entries, PreviewEntry{Name: "main", Kind: "compose-screen", Source: "src/main/kotlin", Fidelity: PreviewApproximate})
			}
		} else {
			layouts, _ := filepath.Glob(filepath.Join(projectPath, "res", "layout", "*.xml"))
			sort.Strings(layouts)
			for _, layout := range layouts {
				name := strings.TrimSuffix(filepath.Base(layout), ".xml")
				catalog.Entries = append(catalog.Entries, PreviewEntry{
					Name: name, Kind: "layout",
					Source:   "res/layout/" + filepath.Base(layout),
					Fidelity: PreviewApproximate,
				})
			}
			if len(catalog.Entries) == 0 {
				catalog.Entries = append(catalog.Entries, PreviewEntry{Name: "main", Kind: "layout", Source: "res/layout", Fidelity: PreviewApproximate})
			}
		}
	}
	for i := range catalog.Entries {
		plan := previewPlanFor(project, catalog.Entries[i], PreviewOptions{})
		catalog.Entries[i].Fidelity = plan.Fidelity
		catalog.Entries[i].Engine = plan.Engine
		catalog.Entries[i].Warning = plan.Warning
	}
	return catalog, nil
}

var composePreviewPattern = regexp.MustCompile(`(?s)@Preview(?:\([^)]*\))?(?:\s*@\w+(?:\([^)]*\))?)*\s*(?:private\s+|internal\s+)?fun\s+(\w+)\s*\(`)

func discoverComposePreviews(projectPath string) []PreviewEntry {
	var entries []PreviewEntry
	root := filepath.Join(projectPath, "src", "main", "kotlin")
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".kt") {
			return nil
		}
		data, err := os.ReadFile(path) // #nosec G304 G122 -- project sources the owner pointed preview at; walk stays in that tree the owner pointed preview at
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(projectPath, path)
		for _, match := range composePreviewPattern.FindAllStringSubmatch(string(data), -1) {
			entries = append(entries, PreviewEntry{
				Name: match[1], Kind: "compose-preview",
				Source: filepath.ToSlash(rel), Fidelity: PreviewFaithful,
			})
		}
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries
}

// RenderPreview renders one screen to a PNG without installing or
// running the app. Results are cached under <project>/.tamk by a
// hash of the sources, options and engine, so a changed screen
// never serves a stale image.
func RenderPreview(ctx context.Context, opts PreviewOptions) (PreviewResult, error) {
	if opts.Width == 0 {
		opts.Width = 412
	}
	if opts.Height == 0 {
		opts.Height = 915
	}
	if opts.Width < 240 || opts.Width > 1600 || opts.Height < 320 || opts.Height > 3200 {
		return PreviewResult{}, fmt.Errorf("preview size %dx%d is out of range (width 240-1600, height 320-3200)", opts.Width, opts.Height)
	}
	if opts.Theme == "" {
		opts.Theme = "light"
	}
	if opts.Theme != "light" && opts.Theme != "dark" {
		return PreviewResult{}, fmt.Errorf("preview theme must be light or dark, got %q", opts.Theme)
	}
	project, err := loadPreviewProject(opts.ProjectPath)
	if err != nil {
		return PreviewResult{}, err
	}
	catalog, err := ListPreviews(opts.ProjectPath)
	if err != nil {
		return PreviewResult{}, err
	}
	entry, err := pickPreviewEntry(catalog, opts.Screen, project)
	if err != nil {
		return PreviewResult{}, err
	}
	output := opts.OutputPath
	if output == "" {
		output = filepath.Join(opts.ProjectPath, ".tamk", "preview.png")
	}
	if !strings.HasSuffix(strings.ToLower(output), ".png") {
		return PreviewResult{}, fmt.Errorf("preview output must be a .png file, got %s", filepath.Base(output))
	}

	plan := previewPlanFor(project, entry, opts)
	engine, fidelity := plan.Engine, plan.Fidelity
	if fidelity == PreviewUnavailable {
		return PreviewResult{}, fmt.Errorf("%s", plan.Warning)
	}
	if opts.Faithful && fidelity != PreviewFaithful {
		return PreviewResult{}, faithfulUnavailableError(project, entry, plan)
	}

	cacheKey := previewCacheKey(opts, project, entry, engine)
	cacheDir := filepath.Join(opts.ProjectPath, ".tamk", "preview-cache")
	cacheFile := filepath.Join(cacheDir, cacheKey+".png")
	result := PreviewResult{
		SchemaVersion: 1, Project: project.Name, Type: string(project.Type),
		Framework: string(project.UIFramework), Screen: entry.Name,
		Engine: engine, Fidelity: fidelity, Path: output,
		Width: opts.Width, Height: opts.Height,
	}
	if data, err := os.ReadFile(cacheFile); err == nil && isPNG(data) { // #nosec G304 -- cache inside the project
		if err := writePreviewFile(output, data); err != nil {
			return PreviewResult{}, err
		}
		result.Cached = true
		if plan.Warning != "" {
			result.Warnings = []string{plan.Warning}
		}
		return finishPreviewResult(result, data), nil
	}

	data, actualFidelity, warnings, err := renderPreviewPNG(ctx, opts, project, entry, engine)
	if err != nil {
		return PreviewResult{}, err
	}
	result.Fidelity = actualFidelity
	if actualFidelity == PreviewApproximate && engine != engineWireframe {
		result.Engine = engineWireframe
	}
	if plan.Warning != "" {
		warnings = append([]string{plan.Warning}, warnings...)
	}
	result.Warnings = warnings
	if err := writePreviewFile(output, data); err != nil {
		return PreviewResult{}, err
	}
	// Only cache what the plan promised: a present-but-failing
	// engine that degraded to a wireframe must not be served
	// later under the faithful engine's cache key.
	if actualFidelity == fidelity {
		_ = os.MkdirAll(cacheDir, 0o750)
		_ = os.WriteFile(cacheFile, data, 0o600)
	}
	return finishPreviewResult(result, data), nil
}

func pickPreviewEntry(catalog PreviewCatalog, screen string, project *entity.Project) (PreviewEntry, error) {
	if screen != "" {
		for _, entry := range catalog.Entries {
			if entry.Name == screen {
				return entry, nil
			}
		}
		names := make([]string, 0, len(catalog.Entries))
		for _, entry := range catalog.Entries {
			names = append(names, entry.Name)
		}
		return PreviewEntry{}, fmt.Errorf("no preview screen %q in %s; available: %s", screen, project.Name, strings.Join(names, ", "))
	}
	// Default: the main screen. For XML that is activity_main; for
	// Compose the first @Preview; otherwise the first entry.
	for _, entry := range catalog.Entries {
		if entry.Name == "activity_main" || entry.Name == "main" {
			return entry, nil
		}
	}
	if len(catalog.Entries) > 0 {
		return catalog.Entries[0], nil
	}
	return PreviewEntry{}, fmt.Errorf("no previewable screen found in %s", project.Name)
}

// previewPlan is the single decision list and generation share:
// which engine renders this screen in this environment, the
// fidelity it honestly delivers, and why it is degraded when a
// faithful engine exists but is not installed here.
type previewPlan struct {
	Engine   string
	Fidelity string
	Warning  string
}

func previewPlanFor(project *entity.Project, entry PreviewEntry, opts PreviewOptions) previewPlan {
	switch project.Type {
	case entity.ProjectTypeWebApp:
		if findChromium() != "" {
			plan := previewPlan{Engine: engineChromium, Fidelity: PreviewFaithful}
			if project.WebMode == entity.WebContentExternal && !opts.AllowNetwork {
				plan.Warning = "external WebApp preview fetches the configured URL over the network; pass --allow-network (CLI) or allow_network=true (MCP) to opt in"
			}
			return plan
		}
		if project.WebMode == entity.WebContentExternal {
			return previewPlan{Engine: engineNone, Fidelity: PreviewUnavailable,
				Warning: "no headless Chromium found for the external WebApp preview: install Chromium/Chrome or set TAMK_CHROME to its path (on Termux: pkg install chromium); tamk does not download a browser silently and will not invent a picture of a site it has not seen"}
		}
		return previewPlan{Engine: engineWireframe, Fidelity: PreviewApproximate,
			Warning: "no headless Chromium found, so this is a labeled approximate wireframe drawn from the local HTML assets; install Chromium/Chrome or set TAMK_CHROME to its path (on Termux: pkg install chromium) for a faithful screenshot; tamk does not download a browser silently"}
	case entity.ProjectTypeConsole:
		return previewPlan{Engine: engineWireframe, Fidelity: PreviewApproximate}
	default:
		if project.UIFramework == entity.UIFrameworkCompose {
			if entry.Kind == "compose-preview" && androidPreviewCLI() != "" {
				return previewPlan{Engine: engineAndroidCLI, Fidelity: PreviewFaithful}
			}
			if entry.Kind == "compose-preview" {
				return previewPlan{Engine: engineWireframe, Fidelity: PreviewApproximate,
					Warning: "no faithful Compose preview engine is available here, so this is a labeled approximate wireframe; install the Android CLI (its 'android preview render' renders @Preview composables to PNG without a device) or set TAMK_ANDROID_CLI to its path for a faithful preview"}
			}
			return previewPlan{Engine: engineWireframe, Fidelity: PreviewApproximate,
				Warning: "no @Preview composable found, so this is a labeled approximate wireframe; add a @Preview function and install the Android CLI (or set TAMK_ANDROID_CLI) for a faithful preview"}
		}
		return previewPlan{Engine: engineWireframe, Fidelity: PreviewApproximate}
	}
}

func faithfulUnavailableError(project *entity.Project, entry PreviewEntry, plan previewPlan) error {
	if plan.Warning != "" {
		return fmt.Errorf("%s", plan.Warning)
	}
	return fmt.Errorf("no faithful preview engine is available for this project type here; preview returns a labeled approximate wireframe, or install the app to see the real screen")
}

func finishPreviewResult(result PreviewResult, data []byte) PreviewResult {
	sum := sha256.Sum256(data)
	result.Size = int64(len(data))
	result.SHA256 = hex.EncodeToString(sum[:])
	if cfg, _, err := image.DecodeConfig(strings.NewReader(string(data))); err == nil {
		result.Width, result.Height = cfg.Width, cfg.Height
	}
	return result
}

func isPNG(data []byte) bool {
	return len(data) >= 8 && string(data[1:4]) == "PNG"
}

func writePreviewFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func previewCacheKey(opts PreviewOptions, project *entity.Project, entry PreviewEntry, engine string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%dx%d|%s|%t|%t\n", project.Type, project.UIFramework, entry.Name, opts.Width, opts.Height, opts.Theme, opts.AllowNetwork, opts.Faithful)
	fmt.Fprintf(h, "preview-v2 engine=%s\n", engine)
	hashPreviewSources(h, opts.ProjectPath, project)
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// hashPreviewSources folds the files a preview can show into the
// cache key. Bounded: at most 2000 files, 64 MiB hashed.
func hashPreviewSources(h hash.Hash, projectPath string, project *entity.Project) {
	roots := []string{"tamk.config", "res", "src/main/kotlin", "src/main/java", "src/main/assets", "src/Main.kt", "src/Main.java", "src/Helper.java"}
	var files []string
	for _, root := range roots {
		full := filepath.Join(projectPath, filepath.FromSlash(root))
		info, err := os.Stat(full)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			files = append(files, full)
			continue
		}
		_ = filepath.WalkDir(full, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
				files = append(files, path)
			}
			return nil
		})
	}
	sort.Strings(files)
	var hashed int64
	for i, file := range files {
		if i >= 2000 || hashed > 64<<20 {
			break
		}
		rel, _ := filepath.Rel(projectPath, file)
		fmt.Fprintf(h, "%s\n", filepath.ToSlash(rel))
		f, err := os.Open(file) // #nosec G304 G122 -- project sources the owner pointed preview at; walk stays in that tree
		if err != nil {
			continue
		}
		n, _ := io.Copy(h, io.LimitReader(f, 8<<20))
		hashed += n
		_ = f.Close()
	}
}

func renderPreviewPNG(ctx context.Context, opts PreviewOptions, project *entity.Project, entry PreviewEntry, engine string) ([]byte, string, []string, error) {
	switch engine {
	case engineChromium:
		data, warnings, err := renderWebPreview(ctx, opts, project)
		if err == nil {
			return data, PreviewFaithful, warnings, nil
		}
		if opts.Faithful || project.WebMode == entity.WebContentExternal {
			return nil, "", nil, err
		}
		// A present-but-failing browser degrades like a failing
		// Android CLI: labeled wireframe plus the reason, never a
		// silent screenshot substitute. External sites get no
		// wireframe: tamk has not seen the page.
		data, wireErr := renderWireframePreview(opts, project, entry)
		return data, PreviewApproximate, []string{"headless Chromium failed (" + err.Error() + "); showing a labeled approximate wireframe drawn from the local HTML assets instead"}, wireErr
	case engineAndroidCLI:
		data, err := renderAndroidCLIPreview(ctx, opts, project, entry)
		if err == nil {
			return data, PreviewFaithful, nil, nil
		}
		if opts.Faithful {
			return nil, "", nil, err
		}
		// A present-but-failing engine must not silently become a
		// wireframe the agent mistakes for the real screen; the
		// warning travels with the result.
		data, wireErr := renderWireframePreview(opts, project, entry)
		return data, PreviewApproximate, []string{"android preview engine failed (" + err.Error() + "); showing a labeled approximate wireframe instead"}, wireErr
	default:
		data, err := renderWireframePreview(opts, project, entry)
		return data, PreviewApproximate, nil, err
	}
}

// --- WebApp: headless Chromium ------------------------------------

func findChromium() string {
	if env := os.Getenv("TAMK_CHROME"); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
		return ""
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome", "chrome-headless-shell", "microsoft-edge"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	for _, path := range []string{
		"/usr/bin/chromium", "/usr/bin/google-chrome",
		"/opt/google/chrome/chrome",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func renderWebPreview(ctx context.Context, opts PreviewOptions, project *entity.Project) ([]byte, []string, error) {
	var target string
	var warnings []string
	if project.WebMode == entity.WebContentExternal {
		if !opts.AllowNetwork {
			return nil, nil, fmt.Errorf("external WebApp preview fetches %s over the network; pass --allow-network (CLI) or allow_network=true (MCP) to opt in", redactURL(project.WebURL))
		}
		if err := validatePreviewURL(project.WebURL); err != nil {
			return nil, nil, err
		}
		target = project.WebURL
	} else {
		index := filepath.Join(opts.ProjectPath, "src", "main", "assets", "index.html")
		if _, err := os.Stat(index); err != nil {
			return nil, nil, fmt.Errorf("internal WebApp has no src/main/assets/index.html to preview")
		}
		abs, err := filepath.Abs(index)
		if err != nil {
			return nil, nil, err
		}
		target = (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
	}
	chrome := findChromium()
	if chrome == "" {
		return nil, nil, fmt.Errorf("no headless Chromium found for the WebApp preview: install Chromium/Chrome or set TAMK_CHROME to its path; tamk does not download a browser silently")
	}
	scratch, err := os.MkdirTemp("", "tamk-preview-*")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(scratch)
	shot := filepath.Join(scratch, "shot.png")
	args := []string{
		"--headless=new", "--disable-gpu", "--hide-scrollbars",
		"--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--mute-audio",
		"--user-data-dir=" + filepath.Join(scratch, "profile"),
		fmt.Sprintf("--window-size=%d,%d", opts.Width, opts.Height),
		"--force-device-scale-factor=1",
		"--virtual-time-budget=8000",
		"--screenshot=" + shot,
	}
	if !opts.AllowNetwork {
		// Local assets only: external fonts/CDN in the template
		// must not turn a preview into a network fetch. The page
		// still renders with local CSS and fallback fonts.
		args = append(args, "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost")
		warnings = append(warnings, "network disabled for the preview; external fonts/CDN assets fall back to local rendering")
	}
	if opts.Theme == "dark" {
		args = append(args, "--force-dark-mode")
	}
	if os.Geteuid() == 0 {
		// Chromium refuses to start as root with its sandbox;
		// containers and some Termux setups run as uid 0. The
		// profile is still throwaway and network stays off
		// unless the owner opted in.
		args = append(args, "--no-sandbox")
		warnings = append(warnings, "Chromium ran with --no-sandbox because the process uid is 0")
	}
	args = append(args, target)
	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, chrome, args...) // #nosec G204 -- resolved browser, fixed argv, target validated
	out, err := cmd.CombinedOutput()
	data, readErr := os.ReadFile(shot) // #nosec G304 -- our own scratch file
	if readErr != nil || !isPNG(data) {
		detail := strings.TrimSpace(string(out))
		if len(detail) > 300 {
			detail = detail[len(detail)-300:]
		}
		return nil, nil, fmt.Errorf("headless Chromium did not produce a screenshot: %v %s", err, detail)
	}
	return data, warnings, nil
}

// validatePreviewURL refuses non-http(s) and private/metadata
// targets for an external preview, even though the URL comes from
// the owner's config: a model must not turn preview into an SSRF
// probe of the local network.
func validatePreviewURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("external WebApp URL %q is not a valid http(s) URL", redactURL(raw))
	}
	host := parsed.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return fmt.Errorf("external WebApp preview refuses private or loopback target %s", host)
		}
		return nil
	}
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("external WebApp preview refuses local target %s", host)
	}
	return nil
}

func redactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "[url]"
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

// --- Compose: Android CLI preview engine --------------------------

func androidPreviewCLI() string {
	if env := os.Getenv("TAMK_ANDROID_CLI"); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
		return ""
	}
	if path, err := exec.LookPath("android"); err == nil {
		return path
	}
	return ""
}

// renderAndroidCLIPreview delegates to the Android CLI preview
// renderer when installed. The CLI surface is young, so the
// adapter tolerates flag spelling variants and verifies a real
// PNG came back; anything else is an error, never a fake image.
func renderAndroidCLIPreview(ctx context.Context, opts PreviewOptions, project *entity.Project, entry PreviewEntry) ([]byte, error) {
	cli := androidPreviewCLI()
	if cli == "" {
		return nil, fmt.Errorf("android CLI not found")
	}
	scratch, err := os.MkdirTemp("", "tamk-preview-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	shot := filepath.Join(scratch, "preview.png")
	// The Android CLI builds a Gradle/Bazel workspace; a tamk
	// project is neither, so prefer the exported Gradle bridge
	// beside the project when the owner created one.
	workDir := opts.ProjectPath
	if exported := opts.ProjectPath + "-gradle"; dirExists(exported) {
		workDir = exported
	}
	fqn := entry.Name
	if project.PackageName != "" && !strings.Contains(entry.Name, ".") {
		fqn = project.PackageName + "." + entry.Name
	}
	args := []string{"preview", "render",
		"--fqn", fqn,
		"--build-working-dir", workDir,
		"--output", shot,
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, cli, args...) // #nosec G204 -- resolved Android CLI, fixed argv
	cmd.Dir = workDir
	out, err := cmd.CombinedOutput()
	if data, readErr := os.ReadFile(shot); readErr == nil && isPNG(data) { // #nosec G304 -- our scratch file
		return data, nil
	}
	// The renderer may treat --output as a directory.
	if entries, readErr := os.ReadDir(shot); readErr == nil {
		for _, entry := range entries {
			if strings.HasSuffix(strings.ToLower(entry.Name()), ".png") {
				if data, err := os.ReadFile(filepath.Join(shot, entry.Name())); err == nil && isPNG(data) { // #nosec G304 -- renderer output in our scratch dir
					return data, nil
				}
			}
		}
	}
	detail := strings.TrimSpace(string(out))
	if len(detail) > 300 {
		detail = detail[len(detail)-300:]
	}
	return nil, fmt.Errorf("android preview render failed: %v %s", err, detail)
}

// --- Wireframe: XML layouts, Compose screens, console -------------

type wireNode struct {
	Kind     string
	Text     string
	Hint     string
	Children []*wireNode
}

func renderWireframePreview(opts PreviewOptions, project *entity.Project, entry PreviewEntry) ([]byte, error) {
	var root *wireNode
	switch {
	case project.Type == entity.ProjectTypeWebApp:
		root = webWireNode(opts.ProjectPath, project)
	case project.Type == entity.ProjectTypeConsole:
		root = consoleWireNode(opts.ProjectPath, project)
	case project.UIFramework == entity.UIFrameworkCompose:
		root = composeWireNode(opts.ProjectPath, project, entry)
	default:
		root = xmlWireNode(opts.ProjectPath, entry)
	}
	img := drawWireframe(opts, project, entry, root)
	var buf strings.Builder
	enc := &png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&previewBuffer{&buf}, img); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

type previewBuffer struct{ b *strings.Builder }

func (p *previewBuffer) Write(data []byte) (int, error) { return p.b.Write(data) }

type xmlElement struct {
	XMLName  xml.Name
	Attrs    []xml.Attr   `xml:",any,attr"`
	Children []xmlElement `xml:",any"`
}

func (e *xmlElement) attr(name string) string {
	for _, attr := range e.Attrs {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

func xmlWireNode(projectPath string, entry PreviewEntry) *wireNode {
	layout := filepath.Join(projectPath, "res", "layout", entry.Name+".xml")
	data, err := os.ReadFile(layout) // #nosec G304 -- project layout
	if err != nil {
		return &wireNode{Kind: "screen", Text: entry.Name}
	}
	var root xmlElement
	if err := xml.Unmarshal(data, &root); err != nil {
		return &wireNode{Kind: "screen", Text: entry.Name}
	}
	stringsMap := loadStringResources(projectPath)
	var convert func(e *xmlElement, depth int) *wireNode
	convert = func(e *xmlElement, depth int) *wireNode {
		node := &wireNode{Kind: e.XMLName.Local}
		node.Text = resolveResourceText(e.attr("text"), stringsMap)
		node.Hint = resolveResourceText(e.attr("hint"), stringsMap)
		if node.Text == "" {
			node.Text = resolveResourceText(e.attr("contentDescription"), stringsMap)
		}
		if depth < 6 {
			for i := range e.Children {
				node.Children = append(node.Children, convert(&e.Children[i], depth+1))
			}
		}
		return node
	}
	return convert(&root, 0)
}

func loadStringResources(projectPath string) map[string]string {
	result := map[string]string{}
	files, _ := filepath.Glob(filepath.Join(projectPath, "res", "values", "*.xml"))
	for _, file := range files {
		data, err := os.ReadFile(file) // #nosec G304 -- project resources
		if err != nil {
			continue
		}
		var doc struct {
			Strings []struct {
				Name  string `xml:"name,attr"`
				Value string `xml:",chardata"`
			} `xml:"string"`
		}
		if xml.Unmarshal(data, &doc) == nil {
			for _, s := range doc.Strings {
				result[s.Name] = strings.TrimSpace(s.Value)
			}
		}
	}
	return result
}

func resolveResourceText(value string, stringsMap map[string]string) string {
	if strings.HasPrefix(value, "@string/") {
		if resolved, ok := stringsMap[strings.TrimPrefix(value, "@string/")]; ok {
			return resolved
		}
		return strings.TrimPrefix(value, "@string/")
	}
	if strings.HasPrefix(value, "@") || strings.HasPrefix(value, "?") {
		return ""
	}
	return value
}

var composeTextPattern = regexp.MustCompile(`Text\(\s*(?:text\s*=\s*)?"([^"]{1,80})"`)
var composeButtonPattern = regexp.MustCompile(`Button\([^)]*\)\s*\{\s*Text\(\s*"([^"]{1,40})"`)

func composeWireNode(projectPath string, project *entity.Project, entry PreviewEntry) *wireNode {
	root := &wireNode{Kind: "screen", Text: project.Name}
	seen := map[string]bool{}
	add := func(kind, text string) {
		text = strings.ReplaceAll(text, "$count", "0")
		text = regexp.MustCompile(`\$\{[^}]*\}`).ReplaceAllString(text, "")
		text = strings.TrimSpace(text)
		if text == "" || seen[text] || len(root.Children) >= 24 {
			return
		}
		seen[text] = true
		root.Children = append(root.Children, &wireNode{Kind: kind, Text: text})
	}
	filepath.WalkDir(filepath.Join(projectPath, "src", "main", "kotlin"), func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(path, ".kt") {
			return nil
		}
		data, err := os.ReadFile(path) // #nosec G304 G122 -- project sources the owner pointed preview at; walk stays in that tree
		if err != nil {
			return nil
		}
		for _, match := range composeButtonPattern.FindAllStringSubmatch(string(data), -1) {
			add("Button", match[1])
		}
		for _, match := range composeTextPattern.FindAllStringSubmatch(string(data), -1) {
			add("Text", match[1])
		}
		return nil
	})
	if len(root.Children) == 0 {
		root.Children = append(root.Children, &wireNode{Kind: "Text", Text: entry.Name})
	}
	return root
}

// webWireNode draws the approximate fallback for an internal
// WebApp without a browser: headings, text, buttons, inputs and
// images read statically from index.html. No JavaScript runs and
// nothing is fetched; the PNG is labeled approximate like every
// other wireframe.
var (
	webScriptStylePattern = regexp.MustCompile(`(?is)<(script|style)\b[^>]*>.*?</(script|style)>`)
	webElementPattern     = regexp.MustCompile(`(?is)<(h[1-6]|p|button|a|li|label|title)\b[^>]*>(.*?)</(h[1-6]|p|button|a|li|label|title)>|<(input|img)\b([^>]*)>`)
	webTagPattern         = regexp.MustCompile(`(?s)<[^>]+>`)
	webAttrPattern        = regexp.MustCompile(`(?i)(placeholder|value|alt)\s*=\s*"([^"]*)"|(placeholder|value|alt)\s*=\s*'([^']*)'`)
)

func webWireNode(projectPath string, project *entity.Project) *wireNode {
	root := &wireNode{Kind: "screen", Text: project.Name}
	index := filepath.Join(projectPath, "src", "main", "assets", "index.html")
	data, err := os.ReadFile(index) // #nosec G304 -- project assets the owner pointed preview at
	if err != nil {
		root.Children = append(root.Children, &wireNode{Kind: "Text", Text: "index.html"})
		return root
	}
	if len(data) > 512<<10 {
		data = data[:512<<10]
	}
	source := webScriptStylePattern.ReplaceAllString(string(data), " ")
	seen := map[string]bool{}
	add := func(kind, text string) {
		text = strings.Join(strings.Fields(html.UnescapeString(webTagPattern.ReplaceAllString(text, " "))), " ")
		if text == "" || len(root.Children) >= 24 {
			return
		}
		key := kind + "|" + text
		if seen[key] {
			return
		}
		seen[key] = true
		root.Children = append(root.Children, &wireNode{Kind: kind, Text: truncateRunes(text, 120)})
	}
	for _, match := range webElementPattern.FindAllStringSubmatch(source, -1) {
		if match[1] != "" {
			kind := "Text"
			if match[1] == "button" || match[1] == "a" {
				kind = "Button"
			}
			add(kind, match[2])
			continue
		}
		attrs := map[string]string{}
		for _, attr := range webAttrPattern.FindAllStringSubmatch(match[5], -1) {
			name, value := attr[1], attr[2]
			if name == "" {
				name, value = attr[3], attr[4]
			}
			attrs[strings.ToLower(name)] = value
		}
		if match[4] == "img" {
			add("Image", firstNonEmpty(attrs["alt"], "Image"))
		} else {
			add("EditText", firstNonEmpty(attrs["placeholder"], attrs["value"], "Input"))
		}
	}
	if len(root.Children) == 0 {
		root.Children = append(root.Children, &wireNode{Kind: "Text", Text: project.Name})
	}
	return root
}

func consoleWireNode(projectPath string, project *entity.Project) *wireNode {
	root := &wireNode{Kind: "console", Text: project.Name}
	printlnPattern := regexp.MustCompile(`(?:println|System\.out\.println)\(\s*"([^"]{1,80})"`)
	srcDir := filepath.Join(projectPath, "src")
	files := append(collectSourcesByExt(srcDir, ".kt"), collectSourcesByExt(srcDir, ".java")...)
	for _, path := range files {
		if strings.Contains(filepath.ToSlash(path), "/src/test/") {
			continue
		}
		data, err := os.ReadFile(path) // #nosec G304 -- project sources the owner pointed preview at
		if err != nil {
			continue
		}
		for _, match := range printlnPattern.FindAllStringSubmatch(string(data), -1) {
			text := regexp.MustCompile(`\$\{[^}]*\}|\$\w+`).ReplaceAllString(match[1], "…")
			text = strings.ReplaceAll(text, `\"`, `"`)
			if len(root.Children) < 24 {
				root.Children = append(root.Children, &wireNode{Kind: "line", Text: text})
			}
		}
	}
	return root
}

// drawWireframe renders the approximate preview. The approximation
// label is drawn into the image so a screenshot of the PNG still
// carries its fidelity.
func drawWireframe(opts PreviewOptions, project *entity.Project, entry PreviewEntry, root *wireNode) image.Image {
	dark := opts.Theme == "dark"
	bg := color.RGBA{0xf7, 0xf7, 0xf8, 0xff}
	surface := color.RGBA{0xff, 0xff, 0xff, 0xff}
	ink := color.RGBA{0x18, 0x18, 0x1b, 0xff}
	muted := color.RGBA{0x6b, 0x72, 0x80, 0xff}
	accent := color.RGBA{0x25, 0x63, 0xeb, 0xff}
	border := color.RGBA{0xd4, 0xd4, 0xd8, 0xff}
	if dark {
		bg = color.RGBA{0x09, 0x09, 0x0b, 0xff}
		surface = color.RGBA{0x18, 0x18, 0x1b, 0xff}
		ink = color.RGBA{0xf4, 0xf4, 0xf5, 0xff}
		muted = color.RGBA{0xa1, 0xa1, 0xaa, 0xff}
		border = color.RGBA{0x3f, 0x3f, 0x46, 0xff}
	}
	img := image.NewRGBA(image.Rect(0, 0, opts.Width, opts.Height))
	draw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	// Status bar.
	fillRect(img, 0, 0, opts.Width, 28, surface)
	drawText(img, 16, 19, "9:41", 13, muted, false)
	drawTextRight(img, opts.Width-16, 19, "tamk preview", 12, muted)

	y := 56
	drawText(img, 24, y, truncateRunes(project.Name, 28), 30, ink, true)
	y += 26
	drawText(img, 24, y, truncateRunes(entry.Name+" - approximate wireframe", 40), 14, muted, false)
	y += 22
	footerLines, footerHeight := wireframeFooter(opts.Width)
	_ = drawWireChildren(img, root, 24, y, opts.Width-48, opts.Height-footerHeight-12, wirePalette{surface, ink, muted, accent, border})
	// Footer label, fully inside the image at every supported
	// size: one line when it fits, two when it does not.
	fillRect(img, 0, opts.Height-footerHeight, opts.Width, footerHeight, surface)
	for i, line := range footerLines {
		baseline := opts.Height - footerHeight + 22 + i*18
		drawText(img, 16, baseline, line, 12, muted, true)
	}
	return img
}

type wirePalette struct {
	surface, ink, muted, accent, border color.RGBA
}

// wireframeFooter lays out the approximation label so the whole
// text fits the image width with margin on both sides.
func wireframeFooter(width int) ([]string, int) {
	const label = "APPROXIMATE PREVIEW - not a screenshot"
	if textWidth(label, 12)+32 <= width {
		return []string{label}, 34
	}
	return []string{"APPROXIMATE PREVIEW", "not a screenshot"}, 52
}

func drawWireChildren(img *image.RGBA, node *wireNode, x, y, width, maxY int, pal wirePalette) int {
	for _, child := range node.Children {
		if y > maxY {
			break
		}
		y = drawWireNode(img, child, x, y, width, maxY, pal)
	}
	return y
}

func drawWireNode(img *image.RGBA, node *wireNode, x, y, width, maxY int, pal wirePalette) int {
	kind := node.Kind
	label := node.Text
	if label == "" {
		label = node.Hint
	}
	switch {
	case kind == "RadioButton" || kind == "CheckBox" || kind == "Switch":
		strokeRect(img, x, y+4, 22, 22, pal.muted)
		drawText(img, x+36, y+22, truncateRunes(firstNonEmpty(label, kind), 36), 16, pal.ink, false)
		return y + 38
	case strings.Contains(kind, "Button"):
		fillRounded(img, x, y, width, 48, pal.accent)
		drawTextCentered(img, x+width/2, y+30, truncateRunes(firstNonEmpty(label, kind), 36), 16, color.RGBA{0xff, 0xff, 0xff, 0xff}, true)
		return y + 60
	case strings.Contains(kind, "EditText") || strings.Contains(kind, "TextField"):
		fillRounded(img, x, y, width, 52, pal.surface)
		strokeRect(img, x, y, width, 52, pal.border)
		drawText(img, x+14, y+32, truncateRunes(firstNonEmpty(label, "Input"), 40), 15, pal.muted, false)
		return y + 64
	case strings.Contains(kind, "Image"):
		fillRounded(img, x, y, width, 120, pal.surface)
		strokeRect(img, x, y, width, 120, pal.border)
		drawTextCentered(img, x+width/2, y+66, truncateRunes(firstNonEmpty(label, "Image"), 36), 14, pal.muted, false)
		return y + 132
	case strings.Contains(kind, "Text") || kind == "line":
		if label == "" {
			return y
		}
		size := 16
		if len([]rune(label)) <= 24 && y < 220 {
			size = 20
		}
		for _, line := range wrapRunes(label, max(12, width*13/(7*size))) {
			if y > maxY {
				break
			}
			drawText(img, x, y+size, line, size, pal.ink, size >= 20)
			y += size + 8
		}
		return y + 6
	case strings.Contains(kind, "Layout") || strings.Contains(kind, "Scroll") || strings.Contains(kind, "Group") || strings.Contains(kind, "Card") || kind == "screen" || kind == "console":
		if len(node.Children) == 0 {
			return y
		}
		startY := y
		innerY := drawWireChildren(img, node, x+12, y+12, width-24, maxY, pal)
		if innerY > startY+24 {
			strokeRect(img, x, startY, width, innerY-startY, pal.border)
		}
		return innerY + 10
	default:
		if label != "" {
			drawText(img, x, y+18, truncateRunes(kind+": "+label, 48), 14, pal.muted, false)
			return y + 28
		}
		return drawWireChildren(img, node, x, y, width, maxY, pal)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

func wrapRunes(s string, width int) []string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	current := words[0]
	for _, word := range words[1:] {
		if len([]rune(current))+1+len([]rune(word)) > width {
			lines = append(lines, current)
			current = word
		} else {
			current += " " + word
		}
	}
	return append(lines, current)
}

func fillRect(img *image.RGBA, x, y, w, h int, c color.Color) {
	draw.Draw(img, image.Rect(x, y, x+w, y+h), &image.Uniform{c}, image.Point{}, draw.Src)
}

func fillRounded(img *image.RGBA, x, y, w, h int, c color.Color) {
	// Square corners read fine at wireframe fidelity; the label
	// carries the honesty, not the corner radius.
	fillRect(img, x, y, w, h, c)
}

func strokeRect(img *image.RGBA, x, y, w, h int, c color.Color) {
	fillRect(img, x, y, w, 1, c)
	fillRect(img, x, y+h-1, w, 1, c)
	fillRect(img, x, y, 1, h, c)
	fillRect(img, x+w-1, y, 1, h, c)
}

// drawText renders with the bundled 7x13 bitmap face scaled to
// the requested size. A wireframe does not justify a font
// dependency tree; scaled bitmap text stays legible and honest.
func drawText(img *image.RGBA, x, y int, text string, size int, c color.Color, bold bool) {
	text = transliteratePreviewText(text)
	if text == "" {
		return
	}
	face := basicfont.Face7x13
	width := font.MeasureString(face, text).Ceil()
	if width <= 0 {
		return
	}
	// Taller than the 13px face so descenders (p, g) are not
	// clipped at the bottom of the glyph canvas.
	small := image.NewRGBA(image.Rect(0, 0, width, 16))
	drawer := &font.Drawer{Dst: small, Src: &image.Uniform{c}, Face: face, Dot: fixed.P(0, 11)}
	drawer.DrawString(text)
	if bold {
		drawer.Dot = fixed.P(1, 11)
		drawer.DrawString(text)
	}
	scale := float64(size) / 13.0
	if scale < 0.8 {
		scale = 0.8
	}
	scaledW := int(float64(width) * scale)
	scaledH := int(16 * scale)
	if scaledW <= 0 || scaledH <= 0 {
		return
	}
	// y is the baseline: 11px of the canvas sits above it, the
	// remaining 5 below carry descenders inside the image.
	dst := image.Rect(x, y-int(11*scale), x+scaledW, y-int(11*scale)+scaledH)
	xdraw.NearestNeighbor.Scale(img, dst, small, small.Bounds(), xdraw.Over, nil)
}

// transliteratePreviewText maps accented Latin letters to ASCII
// for the bitmap face, which has no glyphs beyond Latin-1 basics;
// a wireframe label stays readable instead of showing boxes.
func transliteratePreviewText(text string) string {
	replacer := strings.NewReplacer(
		"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a",
		"é", "e", "è", "e", "ê", "e", "ë", "e",
		"í", "i", "ì", "i", "î", "i",
		"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
		"ú", "u", "ù", "u", "û", "u", "ü", "u",
		"ç", "c", "ñ", "n",
		"Á", "A", "À", "A", "Â", "A", "Ã", "A",
		"É", "E", "È", "E", "Ê", "E",
		"Í", "I", "Ó", "O", "Ô", "O", "Õ", "O",
		"Ú", "U", "Ç", "C",
		"·", "-", "—", "-", "–", "-", "…", "...",
	)
	return replacer.Replace(text)
}

func textWidth(text string, size int) int {
	text = transliteratePreviewText(text)
	scale := float64(size) / 13.0
	if scale < 0.8 {
		scale = 0.8
	}
	return int(float64(font.MeasureString(basicfont.Face7x13, text).Ceil()) * scale)
}

func drawTextRight(img *image.RGBA, right, y int, text string, size int, c color.Color) {
	drawText(img, right-textWidth(text, size), y, text, size, c, false)
}

func drawTextCentered(img *image.RGBA, center, y int, text string, size int, c color.Color, bold bool) {
	drawText(img, center-textWidth(text, size)/2, y, text, size, c, bold)
}

// previewResultJSON is a small helper for CLI --json parity.
func previewResultJSON(result PreviewResult) ([]byte, error) {
	return json.Marshal(result)
}

var _ = previewResultJSON
