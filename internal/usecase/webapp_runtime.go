package usecase

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// WebApp runtime generation.
//
// Every WebApp build regenerates a small runtime source
// (TamkWebRuntime.kt) into the build scratch directory and compiles
// it together with the project sources. The project files are never
// edited by a build. Generating the runtime per build is what makes
// tamk.config authoritative again: web_url, web_mode and the other
// package-affecting fields are read from the config on every build,
// not baked into MainActivity.kt at creation time (the old behavior,
// which made editing web_url and rebuilding keep opening the old
// site). It also means an existing project picks up runtime fixes
// (window insets, Custom Tab sign-in, encrypted local assets) on its
// next build without being recreated: when MainActivity.kt still has
// the template shape, the staged copy is wired to the runtime; a
// hand-customized MainActivity keeps building, with a warning naming
// the calls to add (see documentation/WEBAPP_TEMPLATES.md).
//
// webRuntimeVersion is part of the build cache key: bumping it
// forces a rebuild when the generated runtime changes.
const webRuntimeVersion = "4"

// browserVersion is the pinned androidx.browser release that provides
// Custom Tabs for WebApp sign-in. It is resolved through the same
// Maven pipeline as the Compose graph, only for WebApp projects, so
// XML/Compose/console builds never download it and keep working
// offline exactly as before. The first WebApp build downloads it
// once (like the first Compose build); later builds reuse the cache.
const browserVersion = "1.10.0"
const webBrowserCoordinate = "androidx.browser:browser:" + browserVersion

// barColorLuminanceGap is how far apart (relative luminance) the
// page theme-color and the real page background may be before the
// theme-color stops describing the surface under the system bars.
// A vivid accent theme-color over a near-black page (or a dark brand
// color over a white page) is a highlight, not the background:
// painting the bars with it cuts a bright band across the design.
// Within the gap the theme-color wins, as the site intended.
const barColorLuminanceGap = 0.18

// chooseBarColor is the Go mirror of the generated runtime's bar
// color choice, kept testable here like the guard mirrors: the real
// page background wins when the theme-color diverges from it in
// luminance by more than barColorLuminanceGap; otherwise the
// theme-color wins. Either may be nil (absent); both nil keeps the
// current bars. Colors are 0xRRGGBB.
func chooseBarColor(themeColor, pageBackground *uint32) *uint32 {
	if pageBackground == nil {
		return themeColor
	}
	if themeColor == nil {
		return pageBackground
	}
	if math.Abs(relativeLuminance(*themeColor)-relativeLuminance(*pageBackground)) > barColorLuminanceGap {
		return pageBackground
	}
	return themeColor
}

// relativeLuminance mirrors the runtime's WCAG relative luminance.
func relativeLuminance(rgb uint32) float64 {
	channel := func(value uint32) float64 {
		c := float64(value) / 255.0
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(rgb>>16&0xff) +
		0.7152*channel(rgb>>8&0xff) +
		0.0722*channel(rgb&0xff)
}

// barIconsDark mirrors the runtime's icon contrast choice: light
// bars take dark icons, dark bars take light icons.
func barIconsDark(rgb uint32) bool {
	return relativeLuminance(rgb) > 0.5
}

func webAppRoots() []mavenCoordinate {
	return []mavenCoordinate{
		{Group: "androidx.browser", Artifact: "browser", Version: browserVersion},
	}
}

// assetOriginHost is the virtual https origin local WebApp content is
// served from at runtime. Local pages used to load from
// file:///android_asset/, which cannot be intercepted reliably and
// gives the page a file origin; serving the same files through
// shouldInterceptRequest under a reserved host keeps relative
// CSS/JS/image/font URLs, anchors and same-origin fetch/XHR working
// while letting a release build ship the assets encrypted. The host
// is neutral (it names no tool) and under the reserved .invalid TLD,
// which never resolves: the origin exists only inside the intercept,
// and a request that somehow escapes it cannot reach a real server.
const assetOriginHost = "appassets.invalid"

// encryptedAssetDir is where sealed local web assets land inside the
// package (assets/<dir>/), with opaque blob names. Neutral on
// purpose: the distribution package must not label its own layout.
const encryptedAssetDir = "app-web"

// authHosts are the sign-in hosts that must never load inside the
// embedded WebView. Google blocks its OAuth authorization endpoint in
// embedded user agents (disallowed_useragent; secure browser policy,
// enforced since 2021-09-30) because the host app could inspect the
// credentials. The supported route is a Custom Tab in the user's own
// browser, which shares the browser session and shows the native
// account list. The WebView user agent is never spoofed to evade the
// block.
var authHosts = []string{
	"accounts.google.com",
	"accounts.youtube.com",
}

// openInCustomTab is the navigation decision, mirrored into the
// generated Kotlin runtime from this single source (authHosts) and
// unit-tested here: Google sign-in/OAuth URLs open in a Custom Tab,
// everything else stays in the WebView.
func openInCustomTab(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, auth := range authHosts {
		if host == auth {
			return true
		}
	}
	// Regional Google sign-in hosts: accounts.google.com.br,
	// accounts.google.co.uk, accounts.google.de, ... The anchored
	// shape keeps accounts.google.com.evil.example out.
	if regionalAuthHostRe.MatchString(host) {
		return true
	}
	// OAuth authorization endpoints on any Google host.
	if (host == "google.com" || strings.HasSuffix(host, ".google.com")) &&
		strings.Contains(u.Path, "/o/oauth2/") {
		return true
	}
	return false
}

// configFingerprint hashes every tamk.config field that changes the
// produced package, so editing any of them invalidates the build
// cache even when no source file changed: type, name, version,
// company, package, web_url, web_mode, auth_return_url, framework
// and SDK levels. The
// launcher icon lives under res/, which the project hash already
// covers. The fields are length-prefixed so values cannot collide
// across field boundaries.
func configFingerprint(project *entity.Project) string {
	fields := []string{
		string(project.Type),
		project.Name,
		project.Version,
		project.Company,
		project.PackageName,
		project.WebURL,
		string(project.WebMode),
		project.AuthReturnURL,
		project.IconSource,
		string(project.UIFramework),
		strconv.Itoa(project.MinSDK),
		strconv.Itoa(project.TargetSDK),
		strconv.Itoa(project.VersionCode),
		strings.Join(project.Dependencies, ","),
	}
	hasher := sha256.New()
	for _, capability := range project.Capabilities {
		fields = append(fields, "capability:"+string(capability))
	}
	if project.OTA != nil {
		fields = append(fields, "ota:"+project.OTA.UpdateURL, "ota-key:"+project.OTA.PublicKey, "ota-channel:"+project.OTA.Channel, "ota-runtime:"+strconv.Itoa(project.OTA.RuntimeVersion))
	}
	for _, field := range fields {
		fmt.Fprintf(hasher, "%d:%s\x00", len(field), field)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// effectiveWebURL is the URL the built app loads first, derived from
// the current config on every build. External WebApps load web_url
// as written. Internal WebApps load their entry page (web_url may
// name it as file:///android_asset/<entry>) from the virtual asset
// origin, where the runtime serves it plain in debug builds and
// decrypted in release builds.
func effectiveWebURL(project *entity.Project) (string, error) {
	if project.WebMode == entity.WebContentExternal {
		u, err := url.Parse(project.WebURL)
		if err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
			return "", fmt.Errorf("invalid web_url %q in tamk.config: an external WebApp needs an http(s) URL (edit tamk.config and rebuild)", project.WebURL)
		}
		return project.WebURL, nil
	}
	entry := "index.html"
	if rest, ok := strings.CutPrefix(project.WebURL, "file:///android_asset/"); ok && rest != "" {
		entry = rest
	}
	if strings.Contains(entry, "..") || strings.HasPrefix(entry, "/") {
		return "", fmt.Errorf("invalid web_url %q in tamk.config: the internal entry page must stay inside src/main/assets", project.WebURL)
	}
	return "https://" + assetOriginHost + "/" + entry, nil
}

// stagedWebApp is the per-build staging result for a WebApp: where
// the Kotlin sources and assets to package live, and whether the
// runtime wiring is in place.
type stagedWebApp struct {
	kotlinDir string
	assetsDir string // "" when the project has no local assets
	encrypted bool
	wired     bool
}

// stageWebApp prepares scratch copies of the WebApp sources and
// assets for one build. The project tree is only read.
func stageWebApp(project *entity.Project, projectPath, scratch string, debug bool) (*stagedWebApp, error) {
	return stageWebAppForProfile(project, projectPath, scratch, debug, entity.ResolvedBuildProfile{Name: "release"})
}

func stageWebAppForProfile(project *entity.Project, projectPath, scratch string, debug bool, profile entity.ResolvedBuildProfile) (*stagedWebApp, error) {
	webURL, err := effectiveWebURL(project)
	if err == nil && profile.APIURL != "" && project.WebMode == entity.WebContentExternal {
		webURL = profile.APIURL
	}
	if err != nil {
		return nil, err
	}
	authReturnURL, err := ValidateAuthReturnURL(project.AuthReturnURL)
	if err != nil {
		return nil, fmt.Errorf("%w (edit auth_return_url in tamk.config and rebuild)", err)
	}

	kotlinSrc := filepath.Join(projectPath, "src", "main", "kotlin")
	stagedKotlin := filepath.Join(scratch, "kotlin-src")
	if err := os.MkdirAll(stagedKotlin, 0o755); err != nil {
		return nil, err
	}
	if dirExists(kotlinSrc) {
		if err := copyDirTree(kotlinSrc, stagedKotlin); err != nil {
			return nil, fmt.Errorf("stage Kotlin sources: %w", err)
		}
	}

	assetsSrc := filepath.Join(projectPath, "src", "main", "assets")
	hasAssets := dirHasFiles(assetsSrc)
	encrypted := hasAssets && !debug

	// Wire the staged MainActivity to the runtime. A template-shaped
	// activity (current or from an older tamk) is patched in the
	// staged copy only; a customized one is left alone and warned
	// about, except that encrypted assets without the runtime would
	// ship an app that cannot read its own pages, so that fails.
	wired := false
	activityPath := findMainActivity(stagedKotlin)
	if activityPath != "" {
		data, err := os.ReadFile(activityPath) // #nosec G304 -- staged copy inside the build scratch dir
		if err != nil {
			return nil, err
		}
		patched, ok := wireMainActivity(string(data), webURL)
		if ok {
			wired = true
			if patched != string(data) {
				if err := os.WriteFile(activityPath, []byte(patched), 0o644); err != nil {
					return nil, err
				}
			}
		}
	}
	if !wired {
		if encrypted {
			return nil, fmt.Errorf("MainActivity.kt does not call TamkWebRuntime, so the encrypted local assets could not be served at runtime: add the runtime calls shown in documentation/WEBAPP_TEMPLATES.md (wrapWithInsets, handleNavigation, intercept, applyPageTheme) or build with --debug")
		}
		logger.Warn("MainActivity.kt does not match the tamk WebApp template, so web_url from tamk.config and the WebApp runtime (system-bar insets, Google sign-in in a Custom Tab) were not wired in; load TamkWebRuntime.WEB_URL and add the runtime calls shown in documentation/WEBAPP_TEMPLATES.md")
	}

	// Assets: plain in debug, encrypted blobs with opaque names in
	// release. The key lives in secret/ next to the keystore so the
	// dev-mode assets rebuild can re-encrypt with the same key the
	// installed app carries; it is created on the first release
	// build and never leaves the project.
	stagedAssets := ""
	var key []byte
	if hasAssets {
		if debug {
			stagedAssets = assetsSrc
		} else {
			key, err = loadOrCreateWebAssetKey(projectPath)
			if err != nil {
				return nil, err
			}
			stagedAssets = filepath.Join(scratch, "web-assets")
			if err := encryptWebAssets(assetsSrc, stagedAssets, key); err != nil {
				return nil, fmt.Errorf("encrypt local web assets: %w", err)
			}
		}
	}

	runtime := webRuntimeSourceForProject(project, webURL, authReturnURL, encrypted, key, profile)
	if err := os.WriteFile(filepath.Join(stagedKotlin, "TamkWebRuntime.kt"), []byte(runtime), 0o644); err != nil {
		return nil, err
	}

	return &stagedWebApp{
		kotlinDir: stagedKotlin,
		assetsDir: stagedAssets,
		encrypted: encrypted,
		wired:     wired,
	}, nil
}

// findMainActivity locates the staged MainActivity.kt, if any.
func findMainActivity(kotlinDir string) string {
	found := ""
	_ = filepath.Walk(kotlinDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "MainActivity.kt" {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

var regionalAuthHostRe = regexp.MustCompile(`^accounts\.google\.([a-z]{2,3}\.)?[a-z]{2,3}$`)

var (
	webURLLiteralRe   = regexp.MustCompile(`val webUrl = "(?:[^"\\]|\\.)*"`)
	fileAccessRe      = regexp.MustCompile(`allowFileAccess = (?:true|false)`)
	webViewClientRe   = regexp.MustCompile(`webViewClient = object : WebViewClient\(\) \{`)
	assetFetchPathRe  = regexp.MustCompile(`val assetPath = "/android_asset/\$path"`)
	kotlinStringEscap = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "\n", `\n`, "\r", `\r`)
)

// wireMainActivity patches a template-shaped MainActivity (staged
// copy) so it loads the config URL through the runtime. It reports
// false when the file does not have the template shape, leaving the
// caller's customized activity untouched. The current template
// already calls the runtime; for it only the URL literal (absent)
// and file access are normalised, which is a no-op.
func wireMainActivity(source, webURL string) (string, bool) {
	if !strings.Contains(source, "class MainActivity") || !strings.Contains(source, "WebView") {
		return source, false
	}
	patched := source
	if strings.Contains(patched, "TamkWebRuntime") {
		// Current template: the URL comes from the generated
		// runtime, which this build regenerated from tamk.config.
		patched = webURLLiteralRe.ReplaceAllLiteralString(patched,
			`val webUrl = "`+kotlinStringEscap.Replace(webURL)+`"`)
		patched = wireAuthReturn(patched)
		patched = wireConsoleLogging(patched)
		return patched, true
	}
	// Older template: every anchor must be present, otherwise the
	// activity was customized and patching half of it would be worse
	// than warning.
	anchors := []string{
		"setContentView(webView)",
		"object : WebViewClient()",
		"injectDevBridge()",
	}
	for _, anchor := range anchors {
		if !strings.Contains(patched, anchor) {
			return source, false
		}
	}
	if !webURLLiteralRe.MatchString(patched) {
		return source, false
	}
	patched = webURLLiteralRe.ReplaceAllLiteralString(patched,
		`val webUrl = "`+kotlinStringEscap.Replace(webURL)+`"`)
	// Local content is served by the runtime interceptor now; the
	// WebView itself gets no file access in either mode.
	patched = fileAccessRe.ReplaceAllString(patched, "allowFileAccess = false")
	patched = strings.Replace(patched, "setContentView(webView)",
		"setContentView(TamkWebRuntime.wrapWithInsets(this, webView))", 1)
	patched = webViewClientRe.ReplaceAllString(patched, `webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(
                    view: WebView?,
                    request: android.webkit.WebResourceRequest?
                ): Boolean {
                    val url = request?.url ?: return false
                    return TamkWebRuntime.handleNavigation(this@MainActivity, view, url)
                }

                override fun shouldInterceptRequest(
                    view: WebView?,
                    request: android.webkit.WebResourceRequest?
                ): android.webkit.WebResourceResponse? {
                    return TamkWebRuntime.intercept(this@MainActivity, request)
                }
`)
	patched = strings.Replace(patched, "injectDevBridge()",
		"TamkWebRuntime.applyPageTheme(webView)\n                    injectDevBridge()", 1)
	// The dev refresh fetch now goes to the virtual asset origin.
	patched = assetFetchPathRe.ReplaceAllLiteralString(patched, `val assetPath = "/$path"`)
	patched = wireAuthReturn(patched)
	patched = wireConsoleLogging(patched)
	return patched, true
}

// wireConsoleLogging routes the template's WebView console and
// load-error logging through the runtime capture for 'tamk logs'.
// The old template logged console at Log.d (compiled out of
// release builds, so invisible exactly when debugging a shipped
// app) and logged the full failing URL, query string included.
// Anchored on the exact template lines and idempotent; a
// customized activity keeps its own logging.
func wireConsoleLogging(source string) string {
	patched := source
	patched = strings.Replace(patched,
		`msg?.let { Log.d(TAG, "JS: ${it.message()}") }`,
		`TamkWebRuntime.logConsole(msg)`, 1)
	patched = strings.Replace(patched,
		`Log.e(TAG, "Error loading $failingUrl: $description")`,
		`TamkWebRuntime.logWebError(failingUrl, description)`, 1)
	return patched
}

// wireAuthReturn adds the sign-in return handling to a
// template-shaped MainActivity that predates it: the initial intent
// and onNewIntent route through TamkWebRuntime.handleReturnIntent,
// and onResume refreshes once after a Custom Tab sign-in. Each
// patch is anchored and idempotent; an anchor that is missing (a
// customized activity) simply leaves that piece for the warning
// path to name, never a half-broken file.
func wireAuthReturn(source string) string {
	patched := source
	if !strings.Contains(patched, "handleReturnIntent") {
		patched = strings.Replace(patched,
			"if (!TamkWebRuntime.handleNavigation(this, webView, Uri.parse(webUrl))) {",
			"if (!TamkWebRuntime.handleReturnIntent(this, webView, intent) &&\n            !TamkWebRuntime.handleNavigation(this, webView, Uri.parse(webUrl))) {", 1)
		if strings.Contains(patched, "override fun onResume()") {
			patched = strings.Replace(patched, "    override fun onResume() {",
				"    override fun onNewIntent(intent: android.content.Intent) {\n"+
					"        super.onNewIntent(intent)\n"+
					"        setIntent(intent)\n"+
					"        TamkWebRuntime.handleReturnIntent(this, webView, intent)\n"+
					"    }\n\n"+
					"    override fun onResume() {", 1)
		}
	}
	if !strings.Contains(patched, "TamkWebRuntime.onResume") &&
		strings.Contains(patched, "override fun onResume()") {
		patched = strings.Replace(patched,
			"    override fun onResume() {\n        super.onResume()",
			"    override fun onResume() {\n        super.onResume()\n        TamkWebRuntime.onResume(webView)", 1)
	}
	return patched
}

// webAssetKeyPath is where the per-project asset key lives: secret/,
// beside the keystore, already excluded from the project hash and
// from version control by the template .gitignore.
func webAssetKeyPath(projectPath string) string {
	return filepath.Join(projectPath, "secret", "web-assets.key")
}

// loadOrCreateWebAssetKey returns the 32-byte AES key for local web
// assets, creating secret/web-assets.key (0600) on first use. The
// same key is embedded (split and obfuscated) in the generated
// runtime, so rotating it means deleting the file and rebuilding;
// the dev-mode assets rebuild reuses it to re-encrypt updated pages
// for the already-installed app.
func loadOrCreateWebAssetKey(projectPath string) ([]byte, error) {
	path := webAssetKeyPath(projectPath)
	if data, err := os.ReadFile(path); err == nil { // #nosec G304 -- fixed path inside the project secret dir
		if len(data) != 32 {
			return nil, fmt.Errorf("%s is corrupt (expected a 32-byte key): delete it and rebuild to generate a new one", path)
		}
		return data, nil
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	return key, nil
}

// webAssetKeyFingerprint identifies the current asset key in the
// build cache without storing the key itself.
func webAssetKeyFingerprint(projectPath string) string {
	data, err := os.ReadFile(webAssetKeyPath(projectPath)) // #nosec G304 -- fixed path inside the project secret dir
	if err != nil {
		return "none"
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// webAssetEntry is one row of the encrypted asset manifest.
type webAssetEntry struct {
	Blob string `json:"b"`
	MIME string `json:"m"`
}

// encryptWebAssets writes every file under srcDir into destDir as an
// AES-256-GCM blob with an opaque name under app-web/, plus an
// encrypted manifest mapping the original relative path to its blob
// and MIME type. Plaintext is gzip-compressed before encryption so
// the package does not grow the way raw ciphertext would. Dotfiles
// and dev-mode backups are not packaged.
//
// Honest limit: the app must decrypt these files to display them, so
// anyone who runs the app (or reverse-engineers the obfuscated DEX
// to recover the key) can recover the content. The goal is the same
// as the signature guard: a decompiled APK must not hand over the
// HTML/CSS/JS readable at a glance.
func encryptWebAssets(srcDir, destDir string, key []byte) error {
	blobDir := filepath.Join(destDir, encryptedAssetDir)
	if err := os.MkdirAll(blobDir, 0o755); err != nil {
		return err
	}
	manifest := map[string]webAssetEntry{}
	var files []string
	err := filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			logger.Warn(fmt.Sprintf("Skipping symlinked web asset %s", path))
			return nil
		}
		if info.IsDir() {
			return nil
		}
		name := info.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".tamk_backup") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(files)
	// Each file seals independently on the io pool; the manifest
	// is assembled afterwards in sorted order.
	entries := make([]webAssetEntry, len(files))
	rels := make([]string, len(files))
	if err := parallelFor(len(files), currentBuildLimits().io, func(i int) error {
		rel, err := filepath.Rel(srcDir, files[i])
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		plain, err := os.ReadFile(files[i]) // #nosec G304 -- path from walking the project's own assets
		if err != nil {
			return err
		}
		blobName := webAssetBlobName(key, rel)
		sealed, err := sealWebAsset(key, plain)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(blobDir, blobName), sealed, 0o644); err != nil {
			return err
		}
		rels[i] = rel
		entries[i] = webAssetEntry{Blob: blobName, MIME: webAssetMIME(rel)}
		return nil
	}); err != nil {
		return err
	}
	for i := range files {
		manifest[rels[i]] = entries[i]
	}
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	sealed, err := sealWebAsset(key, manifestJSON)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(blobDir, "manifest.bin"), sealed, 0o644)
}

// webAssetBlobName derives the opaque packaged name for an asset.
// Keying the hash keeps the name from revealing which known file it
// is (index.html hashes differently in every project).
func webAssetBlobName(key []byte, rel string) string {
	hasher := sha256.New()
	hasher.Write(key)
	hasher.Write([]byte{0})
	hasher.Write([]byte(rel))
	return hex.EncodeToString(hasher.Sum(nil)[:12]) + ".bin"
}

// sealWebAsset gzip-compresses then AES-256-GCM-encrypts one asset.
// Layout: 12-byte random IV || ciphertext.
func sealWebAsset(key, plain []byte) ([]byte, error) {
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(plain); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return nil, err
	}
	return gcm.Seal(iv, iv, compressed.Bytes(), nil), nil
}

// openWebAsset reverses sealWebAsset. It exists for tests and for
// verifying a packaged APK carries no readable web content.
func openWebAsset(key, sealed []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, fmt.Errorf("sealed asset too short")
	}
	compressed, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], nil)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(gz)
}

// webAssetMIME maps an asset path to the content type the runtime
// serves it with. The runtime carries the same table for debug
// (plain) serving; encrypted serving reads it from the manifest.
func webAssetMIME(rel string) string {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".html", ".htm":
		return "text/html"
	case ".css":
		return "text/css"
	case ".js", ".mjs":
		return "text/javascript"
	case ".json":
		return "application/json"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	case ".otf":
		return "font/otf"
	case ".mp3":
		return "audio/mpeg"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".txt":
		return "text/plain"
	case ".xml":
		return "application/xml"
	case ".wasm":
		return "application/wasm"
	default:
		return "application/octet-stream"
	}
}

// syncManifestConfig makes the merged manifest follow tamk.config
// for the fields that affect the package: versionName and SDK
// levels are overwritten from the config on every build, the
// application label follows the project name when it is a literal,
// and WebApps gain the <queries> declarations Custom Tab provider
// discovery needs under package-visibility rules. A package mismatch
// is an error, not a silent rename: the Kotlin sources still declare
// the old package, so the app would not launch.
func syncManifestConfig(root *manifestNode, project *entity.Project) error {
	if pkg := root.attr("package"); pkg != "" && pkg != project.PackageName {
		return fmt.Errorf("package in tamk.config (%s) does not match AndroidManifest.xml (%s): rename the manifest package and the Kotlin source directories together, or revert tamk.config", project.PackageName, pkg)
	}
	if project.Version != "" {
		root.setAttr("android:versionName", project.Version)
	}
	if project.MinSDK > 0 || project.TargetSDK > 0 {
		sdk := root.child("uses-sdk")
		if sdk == nil {
			sdk = &manifestNode{Name: "uses-sdk"}
			root.Children = append([]*manifestNode{sdk}, root.Children...)
		}
		if project.MinSDK > 0 {
			sdk.setAttr("android:minSdkVersion", strconv.Itoa(project.MinSDK))
		}
		if project.TargetSDK > 0 {
			sdk.setAttr("android:targetSdkVersion", strconv.Itoa(project.TargetSDK))
		}
	}
	if app := root.child("application"); app != nil {
		if label := app.attr("android:label"); label != "" && !strings.HasPrefix(label, "@") && project.Name != "" {
			app.setAttr("android:label", project.Name)
		}
	}
	if project.Type == entity.ProjectTypeWebApp {
		ensureCustomTabQueries(root)
		if err := ensureAuthReturnFilter(root, project.AuthReturnURL); err != nil {
			return err
		}
	}
	return nil
}

// ensureCustomTabQueries adds the <queries> block that lets the app
// discover a Custom Tabs provider (and a browser fallback) on
// Android 11+ package-visibility rules.
func ensureCustomTabQueries(root *manifestNode) {
	for _, child := range root.Children {
		if child.Name != "queries" {
			continue
		}
		for _, intent := range child.Children {
			for _, el := range intent.Children {
				if el.Name == "action" && el.attr("android:name") == "android.support.customtabs.action.CustomTabsService" {
					return
				}
			}
		}
	}
	queries := &manifestNode{Name: "queries", Children: []*manifestNode{
		{Name: "intent", Children: []*manifestNode{
			{Name: "action", Attrs: []manifestAttr{{Name: "android:name", Value: "android.support.customtabs.action.CustomTabsService"}}},
		}},
		{Name: "intent", Children: []*manifestNode{
			{Name: "action", Attrs: []manifestAttr{{Name: "android:name", Value: "android.intent.action.VIEW"}}},
			{Name: "data", Attrs: []manifestAttr{{Name: "android:scheme", Value: "https"}}},
		}},
	}}
	root.Children = append(root.Children, queries)
}

// stageResources copies res/ into the scratch directory and syncs
// the app_name string with the project name from tamk.config, so
// renaming the project in the config renames the installed app on
// the next build. The project tree is only read.
func stageResources(project *entity.Project, projectPath, scratch string) (string, error) {
	src := filepath.Join(projectPath, "res")
	staged := filepath.Join(scratch, "res")
	if err := os.MkdirAll(staged, 0o755); err != nil {
		return "", err
	}
	if dirExists(src) {
		if err := copyDirTree(src, staged); err != nil {
			return "", fmt.Errorf("stage resources: %w", err)
		}
	}
	if project.Name == "" {
		return staged, nil
	}
	stringsPath := filepath.Join(staged, "values", "strings.xml")
	data, err := os.ReadFile(stringsPath) // #nosec G304 -- staged copy inside the build scratch dir
	if err != nil {
		return staged, nil
	}
	re := regexp.MustCompile(`(<string name="app_name"[^>]*>)[^<]*(</string>)`)
	patched := re.ReplaceAllString(string(data), "${1}"+escapeXMLText(project.Name)+"${2}")
	if patched != string(data) {
		if err := os.WriteFile(stringsPath, []byte(patched), 0o644); err != nil {
			return "", err
		}
	}
	return staged, nil
}
