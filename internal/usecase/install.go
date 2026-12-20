package usecase

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/qrcode"
)

type InstallOutput struct {
	URL      string
	Port     int
	APKPath  string
	ServeDir string
}

// InstallUseCase installs the built APK one of two ways: the
// local-network page with a QR code (Serve, the default, no adb
// needed on any system), or straight to a connected device over
// adb (InstallOnDevice: USB, emulator, or Wi-Fi including wireless
// debugging to the same phone from Termux).
type InstallUseCase struct {
	cfg     *config.Config
	devices *DeviceUseCase
}

func NewInstallUseCase(cfg *config.Config) *InstallUseCase {
	return &InstallUseCase{cfg: cfg, devices: NewDeviceUseCase(cfg)}
}

// Devices exposes the shared device resolver (method matrix,
// remembered selection) for the CLI's install flags.
func (uc *InstallUseCase) Devices() *DeviceUseCase { return uc.devices }

// InstallOnDevice installs the project's APK to a device over adb:
// the explicit target (a Wi-Fi host:port is connected first, with
// bounded retries), else the remembered device, else the only
// ready one. It returns the serial installed to.
func (uc *InstallUseCase) InstallOnDevice(ctx context.Context, projectPath, target string, method DeviceMethod, out io.Writer) (string, error) {
	if err := uc.devices.CheckMethod(method, PurposeInstall); err != nil {
		return "", err
	}
	apkPath, err := FindAPKInDir(projectPath)
	if err != nil {
		return "", err
	}
	return uc.devices.InstallAPK(ctx, apkPath, target, method, out)
}

func (uc *InstallUseCase) Serve(ctx context.Context, projectPath string, port int) (*InstallOutput, error) {
	apkPath, err := FindAPKInDir(projectPath)
	if err != nil {
		return nil, err
	}

	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port)) // #nosec G102 -- LAN bind is the feature (phone downloads the APK); every request needs the session token
	if err != nil {
		logger.Warn(fmt.Sprintf("Port %d unavailable (%v), using a random port", port, err))
		listener, err = net.Listen("tcp", ":0") // #nosec G102 -- same LAN install server as above, token-gated
		if err != nil {
			return nil, fmt.Errorf("failed to listen: %w", err)
		}
	}

	// The server binds the LAN so the phone can reach it, so the QR code
	// carries a random token and every request must present it. Without
	// this, anyone on the network could download the APK.
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, fmt.Errorf("failed to generate install token: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)

	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		listener.Close()
		return nil, fmt.Errorf("unexpected listener address %v", listener.Addr())
	}
	actualPort := tcpAddr.Port
	serveDir := filepath.Dir(apkPath)
	apkName := filepath.Base(apkPath)

	localIP := getLocalIP()
	url := fmt.Sprintf("http://localhost:%d/?t=%s", actualPort, token)
	if localIP != "" {
		url = fmt.Sprintf("http://%s:%d/?t=%s", localIP, actualPort, token)
	}

	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("t")), []byte(token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/" {
			renderInstallPage(w, apkName, url, token)
			return
		}
		if r.URL.Path == "/"+apkName {
			w.Header().Set("Content-Type", "application/vnd.android.package-archive")
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": apkName}))
			http.ServeFile(w, r, apkPath)
			return
		}
		http.NotFound(w, r)
	})

	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	go func() { // #nosec G118 -- shutdown watcher must outlive the canceled serve context
		defer func() {
			if r := recover(); r != nil {
				logger.Error(fmt.Sprintf("Install shutdown panicked: %v", r))
			}
		}()
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // #nosec G118 -- shutdown must outlive the canceled serve context
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error(fmt.Sprintf("Install server panicked: %v", r))
			}
		}()
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			logger.Error(fmt.Sprintf("The install server stopped: %v", err))
		}
	}()

	fmt.Println()
	if logger.ColorEnabled() {
		fmt.Printf("  %sApp:%s %s\n", logger.AnsiBold+logger.AnsiCyan, logger.AnsiReset, apkPath)
		fmt.Printf("  %sURL:%s %s\n", logger.AnsiBold+logger.AnsiCyan, logger.AnsiReset, url)
	} else {
		fmt.Printf("  App: %s\n", apkPath)
		fmt.Printf("  URL: %s\n", url)
	}
	fmt.Println()
	fmt.Println("  Scan the QR code below with your phone")
	fmt.Println("  to download and install the app.")
	fmt.Println()

	if err := qrcode.PrintTerminal(url); err != nil {
		logger.Warn("The QR code could not be shown; open the URL above on your phone")
		logger.Debug(fmt.Sprintf("QR code display failed: %v", err))
	}

	fmt.Println()
	fmt.Println("  Press Ctrl+C to stop.")
	fmt.Println()

	return &InstallOutput{
		URL:      url,
		Port:     actualPort,
		APKPath:  apkPath,
		ServeDir: serveDir,
	}, nil
}

var installPageTemplate = template.Must(template.New("install").Parse(installPageHTML))

const installPageHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>T.A.M.K — APK Download</title>
<style>
  * { margin: 0; padding: 0; box-sizing: border-box; }
  body {
    font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
    background: #0d1117; color: #c9d1d9;
    display: flex; flex-direction: column; align-items: center;
    justify-content: center; min-height: 100vh; padding: 2rem;
  }
  .card {
    background: #161b22; border: 1px solid #30363d;
    border-radius: 12px; padding: 3rem; max-width: 520px;
    text-align: center;
  }
  h1 { font-size: 1.5rem; margin-bottom: 0.5rem; color: #58a6ff; }
  p { color: #8b949e; margin-bottom: 1.5rem; word-break: break-all; }
  .apk-icon { font-size: 4rem; margin-bottom: 1rem; }
  a.button {
    display: inline-block; padding: 0.875rem 2rem;
    background: #238636; color: #fff; text-decoration: none;
    border-radius: 8px; font-size: 1.1rem; font-weight: 600;
    transition: background 0.2s;
  }
  a.button:hover { background: #2ea043; }
  .url { margin-top: 1.5rem; font-size: 0.85rem; color: #8b949e; }
  .url code { color: #58a6ff; font-size: 0.9rem; word-break: break-all; }
  .port { font-family: monospace; color: #484f58; }
</style>
</head>
<body>
<div class="card">
  <div class="apk-icon">📦</div>
  <h1>APK Ready</h1>
  <p>{{.APK}}</p>
  <a class="button" href="/{{.APK}}?t={{.Token}}" download>Download</a>
  <div class="url">
    or open this URL on your device:<br>
    <code>{{.URL}}</code>
  </div>
</div>
</body>
</html>`

func renderInstallPage(w http.ResponseWriter, apkName, url, token string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := installPageTemplate.Execute(w, map[string]any{"APK": apkName, "URL": url, "Token": token}); err != nil {
		logger.Debug(fmt.Sprintf("Install page render failed: %v", err))
	}
}

func getLocalIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	// Prefer a private LAN address; VPN/Docker bridges also expose
	// private addresses, so this is a heuristic, and the URL is always
	// printed for manual correction.
	fallback := ""
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() || ipnet.IP.To4() == nil {
			continue
		}
		if ipnet.IP.IsPrivate() {
			return ipnet.IP.String()
		}
		if fallback == "" && !ipnet.IP.IsLinkLocalUnicast() {
			fallback = ipnet.IP.String()
		}
	}
	return fallback
}
