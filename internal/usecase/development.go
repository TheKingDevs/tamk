package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/repository"
	"github.com/TheKingDevs/tamk/pkg/errors"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/watcher"
)

type DevModeUseCase struct {
	cfg      *config.Config
	buildUC  *BuildProjectUseCase
	projRepo repository.ProjectRepository
	watcher  *watcher.Watcher
	hmr      *HMRServer
	hmrSrv   *http.Server
	hmrPort  int

	password string
	// passwordPrompt, when set by the CLI on an interactive
	// terminal, asks for the keystore password once at session
	// start. The answer is kept in memory for the session only:
	// never in argv, never logged, cleared on Stop.
	passwordPrompt func() string
	projectPath    string
	assetsDir      string
	project        *entity.Project
	mu             sync.Mutex
	buildCooldown  atomic.Int64

	devBridgeInjected bool
	backupPath        string
	// injectedIndex is the exact index.html content this session
	// wrote (bridge included). Stop restores the pre-session
	// backup only when the file still equals it; edits made
	// during the session are kept, with just the bridge stripped.
	injectedIndex []byte
	// noWebSocket is the --no-ws mode: plain HTTP preview, no
	// bridge injection, no reload pushes (refresh by hand).
	noWebSocket bool
}

// SetNoWebSocket selects the --no-ws mode for the next Start.
func (uc *DevModeUseCase) SetNoWebSocket(noWS bool) {
	uc.mu.Lock()
	uc.noWebSocket = noWS
	uc.mu.Unlock()
}

// SetPasswordPrompt installs the interactive prompt used to ask
// for the keystore password once when a dev session starts. The
// CLI sets it only on a real terminal; without it (pipe, CI) the
// session serves the preview and explains how to enable dev APK
// rebuilds instead of failing on the first asset edit.
func (uc *DevModeUseCase) SetPasswordPrompt(prompt func() string) {
	uc.mu.Lock()
	uc.passwordPrompt = prompt
	uc.mu.Unlock()
}

func NewDevModeUseCase(
	cfg *config.Config,
	buildUC *BuildProjectUseCase,
	projRepo repository.ProjectRepository,
) *DevModeUseCase {
	return &DevModeUseCase{
		cfg:      cfg,
		buildUC:  buildUC,
		projRepo: projRepo,
	}
}

// Start runs the dev session for one project.
//
// What "dev" means per project kind:
//   - WebApp internal: serve src/main/assets over loopback HTTP,
//     inject the HMR bridge into index.html (restored on Stop),
//     watch the assets and push reloads; HTML changes also rebuild
//     the dev APK assets when no HMR client is connected.
//   - WebApp external: there are no local assets to serve or watch
//     (that used to fail with "assets directory not found"). The
//     session serves a status page naming the configured web_url,
//     watches tamk.config and pushes a reload when it changes, so
//     editing web_url is visible immediately; the app itself picks
//     the new URL up on the next tamk build.
//   - UI APK / console: HMR has nothing to reload, so Start fails
//     with the command that does work instead of a generic error.
//
// The dev APK rebuild re-signs with the project keystore: the
// installed app only accepts updates from its own signer, and a
// distribution base carries a signature check for that signer, so
// a throwaway dev key would produce an APK that neither installs
// over the app nor starts. Instead the password is asked once at
// session start (interactive terminal) and kept in memory; asset
// edits then rebuild without prompting again. Without a terminal
// or a --password, the preview and HMR still work and the rebuild
// step explains itself instead of failing with a bare
// "keystore password required".
func (uc *DevModeUseCase) Start(ctx context.Context, projectPath, password string) error {
	uc.mu.Lock()
	uc.projectPath = projectPath
	uc.password = password
	uc.mu.Unlock()

	if !uc.projRepo.Exists(ctx, projectPath) {
		return fmt.Errorf("no project found at %s: run tamk dev inside a project folder (the one with tamk.config): %w", projectPath, errors.ErrProjectNotFound)
	}

	project, err := uc.projRepo.Load(ctx, projectPath)
	if err != nil {
		return fmt.Errorf("failed to load project: %w", err)
	}
	switch project.Type {
	case entity.ProjectTypeConsole:
		return fmt.Errorf("tamk dev is the WebApp HMR session; console projects run directly with 'tamk run': %w", errors.ErrNotAWebAppProject)
	case entity.ProjectTypeUIAPK:
		return fmt.Errorf("tamk dev is the WebApp HMR session; for a UI APK edit the sources, run 'tamk build' and install the APK ('tamk install' serves it to the phone): %w", errors.ErrNotAWebAppProject)
	case entity.ProjectTypeWebApp:
	default:
		return fmt.Errorf("tamk dev does not support project type %q: %w", project.Type, errors.ErrNotAWebAppProject)
	}

	external := project.WebMode == entity.WebContentExternal
	assetsDir := filepath.Join(projectPath, "src", "main", "assets")
	if !external {
		if _, err := os.Stat(filepath.Join(assetsDir, "index.html")); err != nil {
			return fmt.Errorf("internal WebApp has no src/main/assets/index.html to serve: create it (or switch web_mode to external in tamk.config and set web_url to your site)")
		}
	}
	uc.mu.Lock()
	uc.project = project
	uc.assetsDir = assetsDir
	uc.mu.Unlock()

	if !external {
		uc.ensureDevPassword(ctx, project)
	}

	// Bind before injecting the bridge so the injected script carries
	// the port that actually listened. Port 8765 is preferred, but a
	// collision (second dev session, another tool) used to kill HMR
	// silently; fall back to an ephemeral loopback port instead.
	// Loopback only: binding every interface would only expose project
	// paths to the LAN.
	listener, err := net.Listen("tcp", "127.0.0.1:8765")
	if err != nil {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			logger.Warn("The preview port is busy, using another port")
		}
	}
	if err != nil {
		return fmt.Errorf("could not start the dev server on loopback: %w", err)
	}
	if addr, ok := listener.Addr().(*net.TCPAddr); ok {
		uc.hmrPort = addr.Port
	} else {
		uc.hmrPort = 8765
	}

	if !external && !uc.noWebSocket {
		if err := uc.injectDevBridge(); err != nil {
			_ = listener.Close()
			return fmt.Errorf("failed to inject dev bridge: %w", err)
		}
	}

	watchPath := assetsDir
	if external {
		watchPath = projectPath
	}
	uc.watcher = watcher.New(uc.onFileChanged, 500*time.Millisecond)
	if err := uc.watcher.Start(watchPath); err != nil {
		uc.restoreBackup()
		_ = listener.Close()
		return fmt.Errorf("failed to start file watcher: %w", err)
	}

	uc.hmr = NewHMRServer(assetsDir)
	uc.hmrSrv = &http.Server{
		Handler:           uc.devHandler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error(fmt.Sprintf("The preview server stopped unexpectedly: %v", r))
			}
		}()
		if err := uc.hmrSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
			logger.Debug(fmt.Sprintf("HMR server stopped: %v", err))
		}
	}()

	logger.Success(fmt.Sprintf("Preview: http://127.0.0.1:%d/", uc.hmrPort))
	if external {
		logger.Info(fmt.Sprintf("Showing the site from tamk.config: %s", project.WebURL))
		logger.Info("Edit web_url in tamk.config and connected pages reload; run 'tamk build' to put the new URL in the app")
	} else {
		logger.Info("Watching your files for changes")
		logger.Debug(fmt.Sprintf("Watching for changes in %s", assetsDir))
	}
	logger.Info("Press Ctrl+C to stop")
	return nil
}

// devHandler is the dev server's HTTP surface, wrapped in the
// loopback Host check.
func (uc *DevModeUseCase) devHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/__tamk/health", uc.handleDevHealth)
	mux.HandleFunc("/__tamk/status", uc.handleDevStatus)
	mux.HandleFunc("/", uc.handleDevRoot)
	return loopbackHostOnly(mux)
}

// loopbackHostOnly rejects requests whose Host header is not a
// loopback name. The server binds 127.0.0.1, but a DNS-rebinding
// site resolves its own hostname to 127.0.0.1 and the browser then
// sends that hostname as Host; without this check any website the
// user visits could read the preview and the status endpoint.
func loopbackHostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(host string) bool {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.Trim(name, "[]")
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}

// handleDevRoot serves the WebSocket upgrade for HMR clients and,
// for plain HTTP, the dev preview: the project's own assets for an
// internal WebApp, a status page for an external one.
func (uc *DevModeUseCase) handleDevRoot(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		if uc.noWebSocket {
			http.Error(w, "websocket disabled (--no-ws): refresh the preview by hand", http.StatusUpgradeRequired)
			return
		}
		uc.hmr.HandleWebSocket(w, r)
		return
	}
	uc.mu.Lock()
	project := uc.project
	assetsDir := uc.assetsDir
	uc.mu.Unlock()
	if project == nil {
		http.Error(w, "no dev session", http.StatusServiceUnavailable)
		return
	}
	if project.WebMode == entity.WebContentExternal {
		uc.serveExternalStatusPage(w, project)
		return
	}
	// Static preview of the local assets, confined to assetsDir.
	rel := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")
	if rel == "" || rel == "." {
		rel = "index.html"
	}
	full := filepath.Join(assetsDir, filepath.FromSlash(rel))
	if full != assetsDir && !strings.HasPrefix(full, assetsDir+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}
	// A symlink inside assets must not serve files outside it:
	// resolve both sides and require containment of the real path.
	realAssets, err := filepath.EvalSymlinks(assetsDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	realFull, err := filepath.EvalSymlinks(full)
	if err != nil || (realFull != realAssets && !strings.HasPrefix(realFull, realAssets+string(os.PathSeparator))) {
		http.NotFound(w, r)
		return
	}
	full = realFull
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(full) // #nosec G304 -- path confined to the project assets dir above
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, info.Name(), info.ModTime(), bytes.NewReader(data))
}

func (uc *DevModeUseCase) serveExternalStatusPage(w http.ResponseWriter, project *entity.Project) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="pt-BR"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="theme-color" content="#09090b">
<title>%s — tamk dev</title>
<style>body{background:#09090b;color:#fafafa;font-family:system-ui,sans-serif;margin:2rem;line-height:1.5}
a{color:#60a5fa}code{background:#18181b;padding:.1rem .35rem;border-radius:.35rem}</style>
</head><body>
<h1>%s</h1>
<p>WebApp externo em modo dev. O app abre:</p>
<p><a href="%s">%s</a></p>
<p>Edite <code>web_url</code> no <code>tamk.config</code> e esta página
recarrega sozinha; depois rode <code>tamk build</code> para colocar a
URL nova no app. Não há assets locais para servir neste modo.</p>
<p><small>Desenvolvido pela TheKingDevs</small></p>
%s
</body></html>`,
		html.EscapeString(project.Name), html.EscapeString(project.Name),
		html.EscapeString(project.WebURL), html.EscapeString(project.WebURL),
		devStatusScript(uc.noWebSocket))
}

func devStatusScript(noWebSocket bool) string {
	if noWebSocket {
		return ""
	}
	return `<script>
var ws = new WebSocket('ws://' + location.host + '/');
ws.onmessage = function(e) {
  var msg = JSON.parse(e.data);
  if (msg.type === 'reload') location.reload();
};
</script>`
}

func (uc *DevModeUseCase) handleDevHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "service": "tamk-dev"})
}

func (uc *DevModeUseCase) handleDevStatus(w http.ResponseWriter, r *http.Request) {
	uc.mu.Lock()
	project := uc.project
	uc.mu.Unlock()
	status := map[string]any{"ok": true}
	if project != nil {
		status["name"] = project.Name
		status["type"] = string(project.Type)
		status["web_mode"] = string(project.WebMode)
		status["web_url"] = project.WebURL
	}
	if uc.hmr != nil {
		status["hmr_clients"] = uc.hmr.ClientCount()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(status)
}

func (uc *DevModeUseCase) Stop(ctx context.Context) {
	if uc.watcher != nil {
		uc.watcher.Stop()
		uc.watcher = nil
	}
	if uc.hmrSrv != nil {
		_ = uc.hmrSrv.Close()
		uc.hmrSrv = nil
	}
	if uc.hmr != nil {
		uc.hmr.Close()
		uc.hmr = nil
	}
	uc.restoreBackup()
	uc.mu.Lock()
	uc.password = ""
	uc.mu.Unlock()
	logger.Info("Dev mode stopped")
}

func (uc *DevModeUseCase) onFileChanged(path string) {
	if filepath.Base(path) == "tamk.config" {
		// External WebApp: a web_url edit is the change that
		// matters. Reload the in-memory project and push a reload
		// so the status page (and any HMR client) shows the new
		// URL; the app itself gets it on the next tamk build.
		if project, err := uc.projRepo.Load(context.Background(), uc.projectPath); err == nil {
			uc.mu.Lock()
			uc.project = project
			uc.mu.Unlock()
			logger.Info(fmt.Sprintf("tamk.config changed: web_url is now %s (run 'tamk build' to update the app)", project.WebURL))
		}
		if !uc.noWebSocket && uc.hmr != nil {
			uc.hmr.SendReload()
		}
		return
	}
	// An external WebApp watches the whole project only to catch
	// tamk.config edits; source/resource changes have no local page
	// to reload and must not trigger an assets rebuild (there are
	// no local assets — that rebuild only errors).
	uc.mu.Lock()
	external := uc.project != nil && uc.project.WebMode == entity.WebContentExternal
	uc.mu.Unlock()
	if external {
		return
	}
	ext := strings.ToLower(filepath.Ext(path))

	if !uc.noWebSocket && uc.hmr != nil && uc.hmr.ClientCount() > 0 {
		uc.hmr.OnFileChanged(path)
		logger.Info(fmt.Sprintf("%s changed, preview updated on %d connected pages", ext, uc.hmr.ClientCount()))
		return
	}

	switch ext {
	case ".css", ".js":
		logger.Info(fmt.Sprintf("%s changed (no page connected to the preview yet)", ext))
	default:
		logger.Info("A file changed, updating the preview app")
		logger.Debug(fmt.Sprintf("File changed: %s", path))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		uc.quickAssetsBuild(ctx)
	}
}

func (uc *DevModeUseCase) quickAssetsBuild(ctx context.Context) {
	now := time.Now().UnixNano()
	cooldown := uc.buildCooldown.Load()
	if now < cooldown {
		return
	}
	if !uc.buildCooldown.CompareAndSwap(cooldown, now+time.Second.Nanoseconds()) {
		return
	}

	logger.Step("Updating the preview app...")

	uc.mu.Lock()
	projPath := uc.projectPath
	pass := uc.password
	uc.mu.Unlock()

	if pass == "" {
		// No password this session (non-interactive start, or the
		// prompt was skipped): the preview above already serves the
		// edited page; only the dev APK cannot be re-signed.
		logger.Error("Dev APK not rebuilt: no keystore password this session. The preview already serves the edited page; restart 'tamk dev' in an interactive terminal to enter the password once, or pass --password")
		return
	}

	result, err := uc.buildUC.AssetsOnlyBuild(ctx, BuildInput{
		ProjectPath: projPath,
		Password:    pass,
	})
	if err != nil {
		if err == errors.ErrKeystoreInvalidPass {
			uc.mu.Lock()
			uc.password = ""
			uc.mu.Unlock()
			logger.Error("Rebuild failed: wrong keystore password. Restart 'tamk dev' and enter the password again")
			return
		}
		logger.Error(fmt.Sprintf("Rebuild failed: %v", err))
		return
	}

	if result.Success {
		logger.Success(fmt.Sprintf("Preview app updated: %s", config.DisplayPath(result.APKPath)))
	}
}

// ensureDevPassword settles the session keystore password before
// the first asset edit can trigger a rebuild: a password given up
// front (--password) is validated, an interactive session is asked
// once, and a non-interactive one is told up front that dev APK
// rebuilds are off while the preview keeps working. It only runs
// when a base APK exists to rebuild from; without one there is
// nothing to sign yet and asking would be wasted.
func (uc *DevModeUseCase) ensureDevPassword(ctx context.Context, project *entity.Project) {
	uc.mu.Lock()
	projPath, pass, prompt := uc.projectPath, uc.password, uc.passwordPrompt
	uc.mu.Unlock()

	if !devBaseAPKExists(projPath, project) {
		return
	}

	if pass != "" {
		if err := uc.buildUC.validateProjectPassword(ctx, projPath, pass); err != nil {
			if err == errors.ErrKeystoreInvalidPass {
				logger.Warn("The given keystore password is wrong; dev APK rebuilds need the right one")
				pass = ""
			} else {
				// Keytool/keystore trouble is reported by the
				// rebuild itself; keep the password for it.
				logger.Debug(fmt.Sprintf("Dev password validation deferred: %v", err))
				return
			}
		} else {
			return
		}
	}

	if prompt != nil {
		for attempt := 0; attempt < 3 && pass == ""; attempt++ {
			entered := prompt()
			if entered == "" {
				break // skipped: preview-only session
			}
			if err := uc.buildUC.validateProjectPassword(ctx, projPath, entered); err != nil {
				if err == errors.ErrKeystoreInvalidPass {
					logger.Warn("Wrong keystore password, try again")
					continue
				}
				logger.Debug(fmt.Sprintf("Dev password validation deferred: %v", err))
				pass = entered
				break
			}
			pass = entered
		}
	}

	uc.mu.Lock()
	uc.password = pass
	uc.mu.Unlock()

	if pass == "" {
		logger.Warn("No keystore password this session: the preview works, but file edits will not rebuild the dev app. Restart 'tamk dev' in an interactive terminal to enter the password once, or pass --password")
	}
}

// devBaseAPKExists reports whether an earlier build left an APK the
// assets-only dev rebuild can repackage.
func devBaseAPKExists(projectPath string, project *entity.Project) bool {
	for _, env := range []string{"release", "debug", "dev"} {
		if _, err := os.Stat(filepath.Join(projectPath, apkFilename(project, env))); err == nil {
			return true
		}
	}
	return false
}

//lint:ignore U1000 kept for a future auto-install toggle; removal needs owner approval
func (uc *DevModeUseCase) installAPK() {
	uc.mu.Lock()
	p := uc.projectPath
	uc.mu.Unlock()

	apkPath := uc.findAPK(p)
	if apkPath == "" {
		logger.Error("No app found to install")
		return
	}

	cmd := exec.Command("adb", "install", "-r", apkPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		logger.Error(fmt.Sprintf("Install failed: %s", stageCause(out, err)))
	} else {
		logger.Success("App installed")
	}
}

func (uc *DevModeUseCase) findAPK(projectPath string) string {
	path, _ := FindAPKInDir(projectPath)
	return path
}

func (uc *DevModeUseCase) injectDevBridge() error {
	uc.mu.Lock()
	aDir := uc.assetsDir
	uc.mu.Unlock()

	indexPath := filepath.Join(aDir, "index.html")
	if info, err := os.Lstat(indexPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		// Never write through a symlink: the bridge would land
		// in a file outside the project. The preview serves
		// index.html as-is (when it resolves inside assets).
		logger.Warn("index.html is a symlink; the live-reload bridge was not injected")
		return nil
	}
	data, err := os.ReadFile(indexPath)
	if err != nil {
		return fmt.Errorf("index.html not found: %w", err)
	}

	if strings.Contains(string(data), "tamk-hmr-bridge") || strings.Contains(string(data), "ws://localhost:8765") {
		// Bridge already injected (previous run died before restoring).
		// Keep the existing backup untouched; Stop strips the
		// bridge instead of restoring over session edits.
		uc.backupPath = indexPath + ".tamk_backup"
		uc.devBridgeInjected = true
		uc.injectedIndex = nil
		return nil
	}

	uc.backupPath = indexPath + ".tamk_backup"
	if err := os.WriteFile(uc.backupPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to back up index.html: %w", err)
	}

	port := uc.hmrPort
	if port == 0 {
		port = 8765
	}
	bridgeScript := fmt.Sprintf(`<script>
/* tamk-hmr-bridge */
(function() {
    var ws = new WebSocket('ws://localhost:%d');
    ws.onmessage = function(e) {
        var msg = JSON.parse(e.data);
        if (msg.type === 'reload') { location.reload(); }
        else if (msg.type === 'css-update') {
            document.querySelectorAll('link[rel="stylesheet"]').forEach(function(link) {
                link.href = link.href.split('?')[0] + '?t=' + Date.now();
            });
        }
    };
    ws.onopen = function() {
        ws.send(JSON.stringify({type: 'hello', url: window.location.href}));
    };
})();
</script>`, port)

	content := string(data)
	if strings.Contains(content, "</body>") {
		content = strings.Replace(content, "</body>", bridgeScript+"\n</body>", 1)
	} else {
		content += bridgeScript
	}

	if err := os.WriteFile(indexPath, []byte(content), 0o644); err != nil {
		_ = os.Remove(uc.backupPath)
		return fmt.Errorf("failed to write index.html: %w", err)
	}
	uc.devBridgeInjected = true
	uc.injectedIndex = []byte(content)

	return nil
}

// restoreBackup undoes the bridge injection without ever losing
// work: when index.html still equals exactly what this session
// injected, the pre-session backup goes back; when the user edited
// the file during the session, their version stays and only the
// bridge script is stripped from it.
func (uc *DevModeUseCase) restoreBackup() {
	uc.mu.Lock()
	inj := uc.devBridgeInjected
	backup := uc.backupPath
	assets := uc.assetsDir
	injected := uc.injectedIndex
	uc.mu.Unlock()

	if !inj {
		return
	}
	indexPath := filepath.Join(assets, "index.html")
	current, err := os.ReadFile(indexPath)
	if err != nil {
		logger.Error(fmt.Sprintf("Failed to read index.html, backup kept at %s: %v", backup, err))
		return
	}

	edited := injected == nil || !bytes.Equal(current, injected)
	if !edited {
		data, err := os.ReadFile(backup)
		if err != nil {
			// Never overwrite index.html with empty data, and keep the
			// backup so the user can restore it by hand.
			logger.Error(fmt.Sprintf("Failed to read index.html backup, keeping it at %s: %v", backup, err))
			return
		}
		if err := os.WriteFile(indexPath, data, 0o644); err != nil {
			logger.Error(fmt.Sprintf("Failed to restore index.html, backup kept at %s: %v", backup, err))
			return
		}
		logger.Debug("Index.html restored from backup")
	} else {
		stripped := stripDevBridge(string(current))
		if stripped != string(current) {
			if err := os.WriteFile(indexPath, []byte(stripped), 0o644); err != nil {
				logger.Error(fmt.Sprintf("Failed to remove the dev bridge from index.html, backup kept at %s: %v", backup, err))
				return
			}
		}
		logger.Debug("Index.html edits from the dev session kept; bridge removed")
	}
	_ = os.Remove(backup)
	uc.mu.Lock()
	uc.devBridgeInjected = false
	uc.injectedIndex = nil
	uc.mu.Unlock()
}

// stripDevBridge removes the injected bridge script block, leaving
// everything else byte-identical.
func stripDevBridge(content string) string {
	for {
		start := strings.Index(content, "<script>\n/* tamk-hmr-bridge */")
		if start < 0 {
			return content
		}
		end := strings.Index(content[start:], "</script>")
		if end < 0 {
			return content
		}
		end += start + len("</script>")
		// Swallow one following newline, the one injection added.
		if end < len(content) && content[end] == '\n' {
			end++
		}
		content = content[:start] + content[end:]
	}
}

func (uc *DevModeUseCase) GetStatus() map[string]any {
	uc.mu.Lock()
	defer uc.mu.Unlock()

	status := map[string]any{
		"project":  uc.projectPath,
		"watching": uc.assetsDir,
		"watcher":  uc.watcher != nil && uc.watcher.IsRunning(),
		"bridge":   uc.devBridgeInjected,
	}
	if uc.project != nil {
		status["web_mode"] = string(uc.project.WebMode)
		status["web_url"] = uc.project.WebURL
	}
	if uc.hmr != nil {
		status["hmr_clients"] = uc.hmr.ClientCount()
		status["hmr_port"] = uc.hmrPort
	}
	return status
}
