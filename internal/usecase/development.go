package usecase

import (
	"context"
	"fmt"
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

	password      string
	projectPath   string
	assetsDir     string
	mu            sync.Mutex
	buildCooldown atomic.Int64

	devBridgeInjected bool
	backupPath        string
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

func (uc *DevModeUseCase) Start(ctx context.Context, projectPath, password string) error {
	uc.mu.Lock()
	uc.projectPath = projectPath
	uc.password = password
	uc.mu.Unlock()

	if !uc.projRepo.Exists(ctx, projectPath) {
		return fmt.Errorf("no project found at %s: %w", projectPath, errors.ErrProjectNotFound)
	}

	project, err := uc.projRepo.Load(ctx, projectPath)
	if err != nil {
		return fmt.Errorf("failed to load project: %w", err)
	}

	if project.Type != "webapp" {
		return fmt.Errorf("dev mode only supports WebApp projects: %w", errors.ErrNotAWebAppProject)
	}

	uc.mu.Lock()
	uc.assetsDir = filepath.Join(projectPath, "src", "main", "assets")
	uc.mu.Unlock()
	if _, err := os.Stat(uc.assetsDir); os.IsNotExist(err) {
		return fmt.Errorf("assets directory not found: %w", errors.ErrBuildFailed)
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
			logger.Warn("HMR port 8765 busy, using an ephemeral port")
		}
	}
	if err != nil {
		logger.Warn(fmt.Sprintf("HMR WebSocket server failed to start: %v", err))
		uc.hmrPort = 8765
	} else if addr, ok := listener.Addr().(*net.TCPAddr); ok {
		uc.hmrPort = addr.Port
	} else {
		uc.hmrPort = 8765
	}

	if err := uc.injectDevBridge(); err != nil {
		if listener != nil {
			_ = listener.Close()
		}
		return fmt.Errorf("failed to inject dev bridge: %w", err)
	}

	uc.watcher = watcher.New(uc.onFileChanged, 500*time.Millisecond)
	if err := uc.watcher.Start(uc.assetsDir); err != nil {
		uc.restoreBackup()
		if listener != nil {
			_ = listener.Close()
		}
		return fmt.Errorf("failed to start file watcher: %w", err)
	}

	uc.hmr = NewHMRServer(uc.assetsDir)
	mux := http.NewServeMux()
	mux.HandleFunc("/", uc.hmr.HandleWebSocket)
	if listener != nil {
		uc.hmrSrv = &http.Server{
			Handler:           mux,
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    1 << 20,
		}
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Error(fmt.Sprintf("HMR server panicked: %v", r))
				}
			}()
			if err := uc.hmrSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
				logger.Debug(fmt.Sprintf("HMR server stopped: %v", err))
			}
		}()
		logger.Success(fmt.Sprintf("HMR server started on port %d", uc.hmrPort))
	}

	logger.Success("Dev mode started")
	logger.Info(fmt.Sprintf("Watching for changes in %s", uc.assetsDir))
	logger.Info("Press Ctrl+C to stop")

	return nil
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
	logger.Info("Dev mode stopped")
}

func (uc *DevModeUseCase) onFileChanged(path string) {
	ext := strings.ToLower(filepath.Ext(path))

	if uc.hmr != nil && uc.hmr.ClientCount() > 0 {
		uc.hmr.OnFileChanged(path)
		logger.Info(fmt.Sprintf("%s changed, HMR push sent to %d clients", ext, uc.hmr.ClientCount()))
		return
	}

	switch ext {
	case ".css", ".js":
		logger.Info(fmt.Sprintf("%s changed (no HMR clients, connect browser)", ext))
	default:
		logger.Info(fmt.Sprintf("File changed, triggering rebuild: %s", path))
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

	logger.Step("Rebuilding assets...")

	uc.mu.Lock()
	projPath := uc.projectPath
	pass := uc.password
	uc.mu.Unlock()

	result, err := uc.buildUC.AssetsOnlyBuild(ctx, BuildInput{
		ProjectPath: projPath,
		Password:    pass,
	})
	if err != nil {
		logger.Error(fmt.Sprintf("Rebuild failed: %v", err))
		return
	}

	if result.Success {
		logger.Success(fmt.Sprintf("Assets rebuilt: %s", config.DisplayPath(result.APKPath)))
	}
}

//lint:ignore U1000 kept for a future auto-install toggle; removal needs owner approval
func (uc *DevModeUseCase) installAPK() {
	uc.mu.Lock()
	p := uc.projectPath
	uc.mu.Unlock()

	apkPath := uc.findAPK(p)
	if apkPath == "" {
		logger.Error("No APK found to install")
		return
	}

	cmd := exec.Command("adb", "install", "-r", apkPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		logger.Error(fmt.Sprintf("Install failed: %s", string(out)))
	} else {
		logger.Success("APK installed")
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
	data, err := os.ReadFile(indexPath)
	if err != nil {
		return fmt.Errorf("index.html not found: %w", err)
	}

	if strings.Contains(string(data), "tamk-hmr-bridge") || strings.Contains(string(data), "ws://localhost:8765") {
		// Bridge already injected (previous run died before restoring).
		// Keep the existing backup untouched so restore still works.
		uc.backupPath = indexPath + ".tamk_backup"
		uc.devBridgeInjected = true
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

	return nil
}

func (uc *DevModeUseCase) restoreBackup() {
	uc.mu.Lock()
	inj := uc.devBridgeInjected
	backup := uc.backupPath
	assets := uc.assetsDir
	uc.mu.Unlock()

	if !inj {
		return
	}

	if _, err := os.Stat(backup); err == nil {
		indexPath := filepath.Join(assets, "index.html")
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
		_ = os.Remove(backup)
		uc.mu.Lock()
		uc.devBridgeInjected = false
		uc.mu.Unlock()
		logger.Info("Index.html restored from backup")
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
	if uc.hmr != nil {
		status["hmr_clients"] = uc.hmr.ClientCount()
		status["hmr_port"] = uc.hmrPort
	}
	return status
}
