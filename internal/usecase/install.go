package usecase

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/bundled"
	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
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

	page := installPageData(projectPath, apkPath, apkName, token)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("t")), []byte(token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/":
			renderInstallPage(w, page)
		case "/assets/install.css":
			serveInstallAsset(w, r, installPageCSS, "text/css; charset=utf-8")
		case "/assets/install.js":
			serveInstallAsset(w, r, installPageJS, "text/javascript; charset=utf-8")
		case "/" + apkName:
			// The APK bytes are served exactly as built; only the
			// transport headers are ours.
			setInstallHeaders(w)
			w.Header().Set("Content-Type", "application/vnd.android.package-archive")
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": apkName}))
			http.ServeFile(w, r, apkPath)
		default:
			http.NotFound(w, r)
		}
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

// The install page lives as real files under internal/bundled/pages/
// install/ (index.html.tmpl + install.css + install.js), embedded in
// the binary like the project templates. It is not a template: no
// TAMK_HOME override, because the page carries the session token and
// is served on the LAN. A missing or unparsable page is a broken
// build, so loading panics at startup instead of failing per request.
var (
	installPageTemplate = template.Must(template.New("install").Parse(string(mustInstallPageFile("install/index.html.tmpl"))))
	installPageCSS      = mustInstallPageFile("install/install.css")
	installPageJS       = mustInstallPageFile("install/install.js")
)

func mustInstallPageFile(name string) []byte {
	data, err := bundled.Page(name)
	if err != nil {
		panic(fmt.Sprintf("bundled install page unreadable: %v", err))
	}
	return data
}

type installPage struct {
	AppName     string
	Version     string // empty when the project config does not say
	Size        string
	FileName    string
	DownloadURL string
	Token       string
}

// installPageData collects what the page shows. Name and version come
// from tamk.config when install runs in a project folder (the normal
// flow) and are validated like any other config read, because a
// cloned project's config is untrusted input; otherwise the name
// falls back to the APK file name and the version row is omitted
// rather than invented. No filesystem path reaches the page.
func installPageData(projectPath, apkPath, apkName, token string) installPage {
	page := installPage{
		AppName:     strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(apkName, ".apk"), "-release"), "-dev"),
		FileName:    apkName,
		DownloadURL: "/" + url.PathEscape(apkName) + "?t=" + token,
		Token:       token,
	}
	if info, err := os.Stat(apkPath); err == nil {
		page.Size = formatInstallSize(info.Size())
	}
	data, err := os.ReadFile(filepath.Join(projectPath, "tamk.config")) // #nosec G304 -- the project folder the user pointed install at
	if err != nil {
		return page
	}
	var cfg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return page
	}
	if _, err := valueobject.NewProjectName(cfg.Name); err == nil {
		page.AppName = cfg.Name
	}
	if _, err := valueobject.ParseVersion(cfg.Version); err == nil {
		page.Version = cfg.Version
	}
	return page
}

// formatInstallSize renders a byte count the way the page's pt-BR
// reader expects: 812 B, 940 KB, 12,4 MB.
func formatInstallSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	value, suffix := float64(size), "KB"
	for _, s := range []string{"KB", "MB", "GB"} {
		value /= unit
		suffix = s
		if value < unit {
			break
		}
	}
	text := strconv.FormatFloat(value, 'f', 1, 64)
	text = strings.TrimSuffix(strings.Replace(text, ".", ",", 1), ",0")
	return text + " " + suffix
}

// setInstallHeaders locks every install response down: the page and
// its two assets are same-origin only (no external network, fonts or
// scripts), nothing is cached (URLs carry the session token), and
// the token cannot leak through a Referer header.
func setInstallHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
}

func renderInstallPage(w http.ResponseWriter, page installPage) {
	var body bytes.Buffer
	if err := installPageTemplate.Execute(&body, page); err != nil {
		logger.Debug(fmt.Sprintf("Install page render failed: %v", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	setInstallHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	_, _ = w.Write(body.Bytes())
}

func serveInstallAsset(w http.ResponseWriter, r *http.Request, data []byte, contentType string) {
	setInstallHeaders(w)
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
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
