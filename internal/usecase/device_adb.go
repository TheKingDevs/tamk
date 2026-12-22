package usecase

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// The adb side of device connection: finding adb, listing,
// pairing, connecting with bounded retries, disconnecting, the
// remembered selection, and installing an APK to the resolved
// device. Every adb invocation goes through one runner so tests
// drive a fake adb and the pairing code can be proven to travel on
// stdin only.

// adbRunFunc runs adb once. stdin carries the pairing code for
// `adb pair` and is empty otherwise; it is never part of argv.
type adbRunFunc func(ctx context.Context, adb, stdin string, args ...string) (string, error)

func execADB(ctx context.Context, adb, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, adb, args...) // #nosec G204 -- adb resolved by findADBPath, fixed argv shapes
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// DeviceUseCase owns device connection for one tamk invocation.
type DeviceUseCase struct {
	cfg      *config.Config
	platform DevicePlatform

	// Seams for tests; production values come from NewDeviceUseCase.
	findADB func() string
	run     adbRunFunc
	sleep   func(ctx context.Context, d time.Duration) error
	// backoff is the wait before the second connect attempt; it
	// doubles per attempt, capped, so retries stay bounded.
	backoff time.Duration
	// mdnsProbeTimeout and enableCodeTimeout bound the optional
	// pairing-code shortcut (device_enable_code.go): the raw
	// command waits for a device forever, so it never runs
	// unbounded.
	mdnsProbeTimeout  time.Duration
	enableCodeTimeout time.Duration
}

func NewDeviceUseCase(cfg *config.Config) *DeviceUseCase {
	uc := &DeviceUseCase{
		cfg:               cfg,
		platform:          DetectDevicePlatform(cfg),
		run:               execADB,
		backoff:           time.Second,
		mdnsProbeTimeout:  defaultMDNSProbeTimeout,
		enableCodeTimeout: defaultEnableCodeTimeout,
		sleep: func(ctx context.Context, d time.Duration) error {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		},
	}
	uc.findADB = func() string { return findADBPath(cfg, uc.platform) }
	return uc
}

// Platform is where tamk is running.
func (uc *DeviceUseCase) Platform() DevicePlatform { return uc.platform }

// CheckMethod reports the unsupported-method error for this
// system, or nil when the method exists here.
func (uc *DeviceUseCase) CheckMethod(method DeviceMethod, purpose DevicePurpose) error {
	return checkMethod(uc.platform, method, purpose)
}

// findADBPath locates adb: $TAMK_ADB first (an explicit user
// choice), then PATH, then the Termux prefix, then the usual SDK
// locations, then the tamk tools directory.
func findADBPath(cfg *config.Config, platform DevicePlatform) string {
	if override := os.Getenv("TAMK_ADB"); override != "" {
		if isExecutableFile(override) {
			return override
		}
		return ""
	}
	name := "adb"
	if platform == PlatformWindows || runtime.GOOS == "windows" {
		name = "adb.exe"
	}
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	var candidates []string
	if prefix := config.TermuxPrefix(); prefix != "" {
		candidates = append(candidates, filepath.Join(prefix, "bin", name))
	}
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(env); v != "" {
			roots = append(roots, v)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots,
			filepath.Join(home, "Android", "Sdk"),
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "AppData", "Local", "Android", "Sdk"),
		)
	}
	if cfg != nil && cfg.ToolsDir != "" {
		roots = append(roots, cfg.ToolsDir)
	}
	for _, root := range roots {
		candidates = append(candidates,
			filepath.Join(root, "platform-tools", name),
			filepath.Join(root, name),
		)
	}
	for _, candidate := range candidates {
		if isExecutableFile(candidate) {
			return candidate
		}
	}
	return ""
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path) // #nosec G703 -- candidate paths from the user environment, stat only
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

// ADBPath is the resolved adb, or "" when it is not installed.
func (uc *DeviceUseCase) ADBPath() string { return uc.findADB() }

// ADBInstallGuidance names the exact install step for this
// system. tamk never downloads adb in silence.
func (uc *DeviceUseCase) ADBInstallGuidance() string {
	var install string
	switch uc.platform {
	case PlatformTermux:
		install = "install it with 'pkg install android-tools', then retry"
	case PlatformMacOS:
		install = "install the Android platform-tools (for example 'brew install android-platform-tools'), or set ANDROID_HOME to an SDK that has them, then retry"
	case PlatformWindows:
		install = "install the Android platform-tools (Android Studio's SDK Manager, or the platform-tools download), put adb on the PATH or set ANDROID_HOME, then retry"
	case PlatformLinux:
		switch {
		case uc.cfg != nil && (uc.cfg.Env == config.EnvDebian || uc.cfg.Env == config.EnvUbuntu):
			install = "install it with 'sudo apt install adb', or set ANDROID_HOME to an SDK that has the platform-tools, then retry"
		case uc.cfg != nil && uc.cfg.Env == config.EnvArch:
			install = "install it with 'sudo pacman -S android-tools', or set ANDROID_HOME to an SDK that has the platform-tools, then retry"
		case uc.cfg != nil && uc.cfg.Env == config.EnvFedora:
			install = "install it with 'sudo dnf install android-tools', or set ANDROID_HOME to an SDK that has the platform-tools, then retry"
		default:
			install = "install your distribution's adb package (Debian/Ubuntu: 'sudo apt install adb'; Arch: 'sudo pacman -S android-tools'; Fedora: 'sudo dnf install android-tools'), or set ANDROID_HOME to an SDK that has the platform-tools, then retry"
		}
	default:
		install = "install the Android platform-tools and put adb on the PATH, then retry"
	}
	return install
}

// adbMissingError is the device-command form of the guidance.
func (uc *DeviceUseCase) adbMissingError() error {
	recommended := RecommendedDeviceMethod(uc.platform, PurposeConnect)
	return fmt.Errorf("adb was not found on %s, so no device can be reached over USB, Wi-Fi or emulator: %s.\nWithout adb, installing still works over the local network: 'tamk install' serves the APK page with a QR code.\nRecommended on %s once adb exists: %s",
		uc.platform.Label(), uc.ADBInstallGuidance(), uc.platform.Label(), recommended.Label())
}

// requireADB resolves adb or returns the install guidance.
func (uc *DeviceUseCase) requireADB() (string, error) {
	if adb := uc.findADB(); adb != "" {
		return adb, nil
	}
	return "", uc.adbMissingError()
}

// adbOutput runs adb and keeps the raw output behind verbose: the
// normal log stays clean, -V/--verbose shows what adb said.
func (uc *DeviceUseCase) adbOutput(ctx context.Context, adb, stdin string, args ...string) (string, error) {
	out, err := uc.run(ctx, adb, stdin, args...)
	if logger.Verbose() {
		logger.Debug(fmt.Sprintf("adb %s -> %s", strings.Join(args, " "), strings.TrimSpace(scrubSecret(out, stdin))))
	}
	return out, err
}

// scrubSecret removes a secret (the pairing code on stdin) from
// any text before it can be logged or shown, in case a tool ever
// echoes its input.
func scrubSecret(text, secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "***")
}

// List returns every known device with its registry id and the
// state adb reports right now; live devices become known, known
// devices adb does not see are disconnected. This is the
// `tamk device --list` view.
func (uc *DeviceUseCase) List(ctx context.Context) ([]DeviceInfo, error) {
	return uc.KnownDevices(ctx)
}

func (uc *DeviceUseCase) list(ctx context.Context, adb string) ([]DeviceInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := uc.adbOutput(ctx, adb, "", "devices", "-l")
	if err != nil {
		return nil, fmt.Errorf("could not list devices: adb did not answer. Check that no other adb version is fighting over the connection, then run 'tamk device --list' again%s", verboseDetail(out))
	}
	devices := ParseADBDevices(out)
	if selected, ok := uc.Selected(); ok {
		for i := range devices {
			if devices[i].Serial == selected {
				devices[i].Selected = true
			}
		}
	}
	return devices, nil
}

// verboseDetail appends raw tool output only in verbose mode.
func verboseDetail(out string) string {
	if !logger.Verbose() {
		return " (run with -V/--verbose for the detail)"
	}
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return ""
	}
	return ": " + trimmed
}

// validSerial is the shape a serial or endpoint may have before it
// is stored or handed back to adb: no spaces, no shell or control
// characters, bounded length.
func validSerial(serial string) bool {
	if serial == "" || len(serial) > 255 {
		return false
	}
	for _, r := range serial {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return !strings.ContainsAny(serial, ";|&$`\"'\\<>(){}")
}

// --- pairing ---------------------------------------------------------

// Pair pairs with the wireless-debugging pairing address using the
// code the phone shows. The code travels on adb's stdin only.
func (uc *DeviceUseCase) Pair(ctx context.Context, endpoint, code string) error {
	if err := uc.CheckMethod(MethodWiFi, PurposeConnect); err != nil {
		return err
	}
	normalized, err := ParseDeviceEndpoint(endpoint)
	if err != nil {
		return err
	}
	cleaned, err := ValidatePairingCode(code)
	if err != nil {
		return err
	}
	adb, err := uc.requireADB()
	if err != nil {
		return err
	}
	pairCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, runErr := uc.adbOutput(pairCtx, adb, cleaned+"\n", "pair", normalized)
	if strings.Contains(out, "Successfully paired") {
		// Remember the pairing endpoint (never the code) so a
		// connect to that same address is caught and explained:
		// the pairing port refuses connections by design.
		uc.recordPairing(normalized)
		return nil
	}
	return fmt.Errorf("pairing with %s did not complete: %s.\nOn the phone open Settings > Developer options > Wireless debugging > Pair device with pairing code, and use the address and code on that screen (the pairing port differs from the connect port, and the code changes every time the screen opens). Both devices must be on the same Wi-Fi network. Then run 'tamk device pair %s' again%s",
		normalized, pairFailureReason(out, runErr), normalized, verboseDetail(scrubSecret(out, cleaned)))
}

func pairFailureReason(out string, runErr error) string {
	lower := strings.ToLower(out)
	switch {
	case strings.Contains(lower, "protocol fault"):
		return "the phone answered but not as a pairing endpoint, so that address is probably the connect address (or another service), not the pairing address"
	case strings.Contains(lower, "connection refused"):
		return "the phone refused the connection, so wireless debugging is off, the pairing screen closed, or that is not the pairing address"
	case strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout"):
		return "the phone did not answer in time"
	case strings.Contains(lower, "failed to authenticate") || strings.Contains(lower, "authentication"):
		return "the phone rejected the pairing, so the code was wrong or had already changed"
	case runErr != nil && strings.TrimSpace(out) == "":
		return "adb could not reach the phone"
	default:
		return "the phone did not accept the pairing"
	}
}

// --- connecting ------------------------------------------------------

// ConnectOptions is one `tamk device --connect` invocation.
type ConnectOptions struct {
	// Method may be empty: it is inferred from the target
	// (host:port is wifi, emulator-* is emulator, a serial is usb).
	Method DeviceMethod
	// Target is a host:port (wifi) or a serial (usb/emulator).
	// Empty with usb/emulator means "the one connected device of
	// that kind".
	Target string
	// PairEndpoint, when set, pairs first (with PairCode) before
	// connecting: the one-command wireless-debugging flow.
	PairEndpoint string
	PairCode     string
	// Attempts bounds Wi-Fi connect retries (1-5, default 3).
	Attempts int
	// NoSelect skips remembering the device as the default.
	NoSelect bool
	// Out receives the clean attempt/retry lines.
	Out io.Writer
}

const (
	defaultConnectAttempts = 3
	maxConnectAttempts     = 5
)

// Connect reaches a device by the chosen method and, on success,
// remembers it as the default for `tamk logs` and
// `tamk install --adb`.
func (uc *DeviceUseCase) Connect(ctx context.Context, opts ConnectOptions) (DeviceInfo, error) {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	// A registry id resolves to its serial first, so --connect 1,
	// --device 1 and connect 1 all reach the same known device.
	// An unknown id fails here listing the known devices.
	fromID := false
	if opts.Target != "" {
		serial, isID, err := uc.resolveTarget(opts.Target)
		if err != nil {
			return DeviceInfo{}, err
		}
		opts.Target, fromID = serial, isID
	}
	method := opts.Method
	if method == "" {
		method = inferMethod(opts.Target)
	}
	if method == "" {
		return DeviceInfo{}, fmt.Errorf("which device? Run 'tamk device --connect' for the guided Wi-Fi flow, pass a Wi-Fi address ('tamk device --connect 192.168.0.10:37123'), a known id from 'tamk device --list', or a method ('tamk device --connect --method usb'). Recommended on %s: %s. Run 'tamk device methods' for every method on this system",
			uc.platform.Label(), RecommendedDeviceMethod(uc.platform, PurposeConnect).Label())
	}
	if err := uc.CheckMethod(method, PurposeConnect); err != nil {
		return DeviceInfo{}, err
	}
	if opts.PairEndpoint != "" && method != MethodWiFi {
		return DeviceInfo{}, fmt.Errorf("pairing belongs to the wifi method; drop --pair or use --method wifi")
	}
	// Address shape is validated before adb is even looked for: a
	// mistyped address is the user's to fix, whatever adb's state,
	// and it must never reach adb as a protocol fault.
	if method == MethodWiFi {
		if _, err := ParseDeviceEndpoint(opts.Target); err != nil {
			return DeviceInfo{}, err
		}
	}
	if opts.PairEndpoint != "" {
		pairEndpoint, err := ParseDeviceEndpoint(opts.PairEndpoint)
		if err != nil {
			return DeviceInfo{}, err
		}
		// Connecting to the pairing address itself is the classic
		// wireless-debugging mistake: refuse it before pairing,
		// while the pairing screen (and its code) is still open.
		if connectEndpoint, err := ParseDeviceEndpoint(opts.Target); err == nil && connectEndpoint == pairEndpoint {
			return DeviceInfo{}, pairingPortError(pairEndpoint)
		}
	}
	adb, err := uc.requireADB()
	if err != nil {
		return DeviceInfo{}, err
	}

	var dev DeviceInfo
	switch method {
	case MethodWiFi:
		if opts.PairEndpoint != "" {
			if err := uc.Pair(ctx, opts.PairEndpoint, opts.PairCode); err != nil {
				return DeviceInfo{}, err
			}
			fmt.Fprintf(opts.Out, "Paired. Connecting to %s...\n", opts.Target)
		}
		dev, err = uc.connectWiFi(ctx, adb, opts)
	case MethodUSB, MethodEmulator:
		dev, err = uc.connectAttached(ctx, adb, method, opts.Target)
	default:
		// lan/local already failed the support check for connect.
		return DeviceInfo{}, unsupportedMethodError(uc.platform, method, PurposeConnect)
	}
	if err != nil {
		if fromID && method == MethodWiFi {
			return DeviceInfo{}, fmt.Errorf("%w\nThat was the remembered address of a known device: Wi-Fi ports change when wireless debugging restarts, so the address may simply be stale. Open the phone's Wireless debugging screen and reconnect with the address shown there ('tamk device --connect' walks through it); the device keeps its id", err)
		}
		return DeviceInfo{}, err
	}
	// A connected device becomes known (it gets an id) whether or
	// not it also becomes the remembered default.
	reg := uc.loadRegistry()
	entry := reg.upsert(dev.Serial, dev.Model)
	dev.ID = entry.ID
	dev.Known = true
	if !opts.NoSelect {
		reg.Selected = dev.Serial
		dev.Selected = true
	}
	if err := uc.saveRegistry(reg); err != nil {
		return dev, err
	}
	return dev, nil
}

func inferMethod(target string) DeviceMethod {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if looksLikeEndpoint(target) {
		// Valid or mistyped, an address-shaped target is Wi-Fi:
		// validation then names the exact problem instead of the
		// target being mistaken for a USB serial.
		return MethodWiFi
	}
	return classifySerial(target)
}

// connectWiFi connects to a host:port with bounded retries. adb
// reports most connect failures in its output with exit code 0, so
// success is decided by the output and then verified against
// `adb devices`: the state shown to the user is the real one.
func (uc *DeviceUseCase) connectWiFi(ctx context.Context, adb string, opts ConnectOptions) (DeviceInfo, error) {
	endpoint, err := ParseDeviceEndpoint(opts.Target)
	if err != nil {
		return DeviceInfo{}, err
	}
	attempts := opts.Attempts
	if attempts <= 0 {
		attempts = defaultConnectAttempts
	}
	if attempts > maxConnectAttempts {
		attempts = maxConnectAttempts
	}

	// Already connected and ready: say so instead of reconnecting.
	if devices, listErr := uc.list(ctx, adb); listErr == nil {
		for _, d := range devices {
			if d.Serial == endpoint && d.Ready() {
				fmt.Fprintf(opts.Out, "%s is already connected and ready.\n", endpoint)
				return d, nil
			}
		}
	}

	// The pairing port refuses connections by design. When this
	// endpoint is the one that just paired, say so now instead of
	// retrying against a port that will never accept.
	if opts.PairEndpoint == "" && uc.isRecentPairingEndpoint(endpoint) {
		return DeviceInfo{}, pairingPortError(endpoint)
	}

	// The full reason prints once, on the first failure. Later
	// attempts are one short line each (a changed reason prints
	// in full again), and the final error carries the checklist
	// without repeating a reason already shown: three copies of
	// the same long explanation help nobody.
	var lastReason, shownReason string
	wait := uc.backoff
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			fmt.Fprintf(opts.Out, "Retrying in %s (attempt %d of %d)...\n", wait.Round(time.Second), attempt, attempts)
			if err := uc.sleep(ctx, wait); err != nil {
				return DeviceInfo{}, fmt.Errorf("connecting to %s was canceled", endpoint)
			}
			wait *= 2
			if wait > 8*time.Second {
				wait = 8 * time.Second
			}
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, runErr := uc.adbOutput(attemptCtx, adb, "", "connect", endpoint)
		cancel()

		if connectSucceeded(out) {
			dev, stateErr := uc.verifyConnected(ctx, adb, endpoint)
			if stateErr == nil {
				return dev, nil
			}
			lastReason = stateErr.Error()
		} else {
			lastReason = connectFailureReason(endpoint, out, runErr)
		}
		if attempt < attempts {
			if lastReason != shownReason {
				fmt.Fprintf(opts.Out, "Attempt %d of %d could not connect to %s: %s.\n", attempt, attempts, endpoint, lastReason)
				shownReason = lastReason
			} else {
				fmt.Fprintf(opts.Out, "Attempt %d of %d failed too.\n", attempt, attempts)
			}
		}
	}
	reason := ""
	if lastReason != shownReason {
		reason = ": " + lastReason
	}
	return DeviceInfo{}, fmt.Errorf("could not connect to %s after %d attempt(s)%s.\nCheck, in order: the phone is on a Wi-Fi network reachable from here (the same network, or this same phone in Termux); wireless debugging is on (Settings > Developer options > Wireless debugging); the address is the connect address on that screen, not the pairing address (the ports differ); and this device was paired once ('tamk device pair <pairing-host:port>'). Android older than 11 has no pairing: its adb-over-TCP endpoint connects directly once enabled over USB",
		endpoint, attempts, reason)
}

func connectSucceeded(out string) bool {
	return strings.Contains(out, "connected to") || strings.Contains(out, "already connected")
}

// verifyConnected confirms the endpoint is present and ready after
// a connect adb called successful.
func (uc *DeviceUseCase) verifyConnected(ctx context.Context, adb, endpoint string) (DeviceInfo, error) {
	devices, err := uc.list(ctx, adb)
	if err != nil {
		return DeviceInfo{}, err
	}
	for _, d := range devices {
		if d.Serial != endpoint {
			continue
		}
		if d.Ready() {
			return d, nil
		}
		return DeviceInfo{}, fmt.Errorf("the device answered but is %s: %s", d.State, d.StateHint())
	}
	return DeviceInfo{}, fmt.Errorf("adb reported a connection but %s does not appear in the device list", endpoint)
}

func connectFailureReason(endpoint, out string, runErr error) string {
	lower := strings.ToLower(out)
	switch {
	case strings.Contains(lower, "protocol fault"):
		return "the phone answered but not as a connect endpoint, so that is probably the pairing port (which only accepts the pairing code) or the address changed; use the connect address on the main Wireless debugging screen"
	case strings.Contains(lower, "connection refused"):
		return "the phone refused the connection, so wireless debugging is off, the port is the pairing port instead of the connect port, or the address changed"
	case strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout"):
		return "the phone did not answer in time, so the address is probably wrong or the devices are on different networks"
	case strings.Contains(lower, "no route to host") || strings.Contains(lower, "network is unreachable"):
		return "there is no network route to the phone; both devices must be on the same Wi-Fi network"
	case strings.Contains(lower, "unknown host") || strings.Contains(lower, "name or service not known") || strings.Contains(lower, "cannot resolve"):
		return "the host name could not be resolved; use the phone's IP address as shown on its wireless debugging screen"
	case strings.Contains(lower, "failed to authenticate") || strings.Contains(lower, "authentication"):
		return "the phone does not trust this device yet; pair first with 'tamk device pair <pairing-host:port>'"
	case runErr != nil && strings.TrimSpace(out) == "":
		return "adb could not reach the phone"
	default:
		return "the phone did not accept the connection (check the connect address on its wireless debugging screen, and pair first if this device never paired)"
	}
}

// connectAttached selects an already-attached USB or emulator
// device, explaining the real state when it is not ready.
func (uc *DeviceUseCase) connectAttached(ctx context.Context, adb string, method DeviceMethod, target string) (DeviceInfo, error) {
	devices, err := uc.list(ctx, adb)
	if err != nil {
		return DeviceInfo{}, err
	}
	var matches []DeviceInfo
	for _, d := range devices {
		if d.Kind != method {
			continue
		}
		if target == "" || d.Serial == target {
			matches = append(matches, d)
		}
	}
	if target != "" && len(matches) == 0 {
		// The serial exists but under another method: name it
		// instead of pretending it is absent.
		for _, d := range devices {
			if d.Serial == target {
				return DeviceInfo{}, fmt.Errorf("%s is a %s device, not %s; connect it with 'tamk device --connect %s'%s",
					target, d.Kind, method, target, stateSuffix(d))
			}
		}
	}
	switch {
	case len(matches) == 1 && matches[0].Ready():
		return matches[0], nil
	case len(matches) == 1:
		d := matches[0]
		return DeviceInfo{}, fmt.Errorf("%s is connected but %s: %s", d.Serial, d.State, d.StateHint())
	case len(matches) > 1:
		ready := filterReady(matches)
		if len(ready) == 1 {
			return ready[0], nil
		}
		return DeviceInfo{}, fmt.Errorf("more than one %s device is connected (%s); pick one: 'tamk device --connect <serial>', or remember it with 'tamk device use <serial>'",
			method, deviceListText(matches))
	default:
		return DeviceInfo{}, uc.noAttachedError(method)
	}
}

func stateSuffix(d DeviceInfo) string {
	if d.Ready() {
		return ""
	}
	return " (currently " + d.State + ": " + d.StateHint() + ")"
}

func filterReady(devices []DeviceInfo) []DeviceInfo {
	var ready []DeviceInfo
	for _, d := range devices {
		if d.Ready() {
			ready = append(ready, d)
		}
	}
	return ready
}

func (uc *DeviceUseCase) noAttachedError(method DeviceMethod) error {
	if method == MethodEmulator {
		return fmt.Errorf("no emulator is running: start one, wait for Android to boot, then 'tamk device --connect --method emulator'. Without an emulator, connect a phone instead: %s. Recommended on %s: %s",
			methodCommand(MethodWiFi, PurposeConnect), uc.platform.Label(), RecommendedDeviceMethod(uc.platform, PurposeConnect).Label())
	}
	return fmt.Errorf("no USB device is connected: plug the phone in, turn on USB debugging (Settings > Developer options), unlock it and accept the prompt, then 'tamk device --connect --method usb'. Check the cable and port if it still does not appear in 'tamk device --list'. Without a cable, use Wi-Fi: %s",
		methodCommand(MethodWiFi, PurposeConnect))
}

// --- disconnecting ---------------------------------------------------

// Disconnect drops a Wi-Fi connection. USB and emulator devices
// cannot be disconnected through adb; the command says what to do
// instead of pretending.
func (uc *DeviceUseCase) Disconnect(ctx context.Context, target string, all bool) error {
	if target != "" {
		serial, _, err := uc.resolveTarget(target)
		if err != nil {
			return err
		}
		target = serial
	}
	adb, err := uc.requireADB()
	if err != nil {
		return err
	}
	if all {
		out, runErr := uc.adbOutput(ctx, adb, "", "disconnect")
		if runErr != nil && !strings.Contains(out, "disconnected") {
			return fmt.Errorf("could not disconnect the Wi-Fi devices%s", verboseDetail(out))
		}
		if selected, ok := uc.Selected(); ok && classifySerial(selected) == MethodWiFi {
			_ = uc.ClearSelection()
		}
		return nil
	}
	if strings.TrimSpace(target) == "" {
		return fmt.Errorf("which device? Pass its id or address ('tamk device disconnect 1', 'tamk device disconnect 192.168.0.10:37123'), or --all for every Wi-Fi connection")
	}
	// A host:port is a Wi-Fi endpoint; validate it before adb.
	if strings.Contains(target, ":") {
		endpoint, err := ParseDeviceEndpoint(target)
		if err != nil {
			return err
		}
		target = endpoint
	}
	if classifySerial(target) != MethodWiFi {
		kind := classifySerial(target)
		if err := uc.CheckMethod(kind, PurposeConnect); err != nil {
			return err
		}
		what := "unplug the cable"
		if kind == MethodEmulator {
			what = "stop the emulator"
		}
		return fmt.Errorf("%s is a %s device: adb cannot disconnect it from here. To stop using it, %s, or forget it as the default with 'tamk device use --clear'", target, kind, what)
	}
	out, runErr := uc.adbOutput(ctx, adb, "", "disconnect", target)
	if runErr != nil && !strings.Contains(out, "disconnected") {
		return fmt.Errorf("could not disconnect %s: it may already be disconnected (check 'tamk device --list')%s", target, verboseDetail(out))
	}
	if selected, ok := uc.Selected(); ok && selected == target {
		_ = uc.ClearSelection()
	}
	return nil
}

// Use validates and remembers a device as the default, connecting
// first when it is a Wi-Fi address that is not connected yet.
func (uc *DeviceUseCase) Use(ctx context.Context, target string, out io.Writer) (DeviceInfo, error) {
	return uc.Connect(ctx, ConnectOptions{Target: target, Out: out})
}

// --- resolving for install/logs --------------------------------------

// Resolve returns the ready device serial for install or logs:
// the explicit target when given (connecting a Wi-Fi address
// first), else the remembered selection, else the only ready
// device. A remembered device that is gone is reported with the
// ready alternatives named, never silently swapped for another
// phone.
func (uc *DeviceUseCase) Resolve(ctx context.Context, target string, method DeviceMethod, purpose DevicePurpose, out io.Writer) (string, error) {
	if out == nil {
		out = io.Discard
	}
	if method != "" {
		if err := uc.CheckMethod(method, purpose); err != nil {
			return "", err
		}
	}
	adb, err := uc.requireADB()
	if err != nil {
		return "", err
	}

	if target != "" {
		serial, _, err := uc.resolveTarget(target)
		if err != nil {
			return "", err
		}
		target = serial
		if !validSerial(target) {
			return "", fmt.Errorf("invalid device %q: use an id or serial from 'tamk device --list', or a Wi-Fi host:port", target)
		}
		if method != "" && inferMethod(target) != method {
			return "", fmt.Errorf("device %q is reached by %s, not %s; drop --method or pass a %s device", target, inferMethod(target), method, method)
		}
		dev, err := uc.Connect(ctx, ConnectOptions{Method: method, Target: target, Out: out})
		if err != nil {
			return "", err
		}
		return dev.Serial, nil
	}

	if method == MethodUSB || method == MethodEmulator {
		dev, err := uc.connectAttached(ctx, adb, method, "")
		if err != nil {
			return "", err
		}
		// An explicit method is a connection choice, like an
		// explicit --device: remember it. The implicit
		// only-ready-device path below does not.
		if err := uc.Select(dev.Serial); err != nil {
			return "", err
		}
		return dev.Serial, nil
	}
	if method == MethodWiFi {
		// Wi-Fi without an address means the remembered Wi-Fi
		// device; there is nothing else to connect to.
		if selected, ok := uc.Selected(); ok && classifySerial(selected) == MethodWiFi {
			dev, err := uc.Connect(ctx, ConnectOptions{Method: MethodWiFi, Target: selected, Out: out})
			if err != nil {
				return "", err
			}
			return dev.Serial, nil
		}
		return "", fmt.Errorf("no Wi-Fi device address given and none remembered: connect once with 'tamk device --connect <host:port>' (pairing first if needed), then this command reuses it")
	}

	if selected, ok := uc.Selected(); ok {
		dev, err := uc.Connect(ctx, ConnectOptions{Target: selected, Out: out, NoSelect: true})
		if err == nil {
			return dev.Serial, nil
		}
		// Name the ready alternatives so the next command is
		// obvious; do not silently log/install to another phone.
		alternatives := ""
		if devices, listErr := uc.list(ctx, adb); listErr == nil {
			if ready := filterReady(devices); len(ready) > 0 {
				alternatives = fmt.Sprintf("\nReady now: %s. Use one with --device <serial>, remember it with 'tamk device use <serial>', or forget the old one with 'tamk device use --clear'", deviceListText(ready))
			}
		}
		return "", fmt.Errorf("the remembered device %s could not be reached: %w%s", selected, err, alternatives)
	}

	devices, err := uc.list(ctx, adb)
	if err != nil {
		return "", err
	}
	ready := filterReady(devices)
	switch len(ready) {
	case 1:
		return ready[0].Serial, nil
	case 0:
		return "", &NoDeviceError{Platform: uc.platform, Devices: devices, ADBFound: true}
	default:
		return "", fmt.Errorf("more than one device is connected (%s); pick one with --device <serial>, or remember one with 'tamk device use <serial>'", deviceListText(ready))
	}
}

// NoDeviceError is the "nothing connected" failure, worded per
// system with the recommended way in.
type NoDeviceError struct {
	Platform DevicePlatform
	Devices  []DeviceInfo
	ADBFound bool
	// Package names the app logs were asked for, when known.
	Package string
}

func (e *NoDeviceError) Error() string {
	target := "the app"
	if e.Package != "" {
		target = e.Package
	}
	if e.Platform == PlatformTermux {
		adbHint := ""
		if !e.ADBFound {
			adbHint = " (needs the android-tools package for adb in Termux: 'pkg install android-tools')"
		}
		return fmt.Sprintf("no device is connected to show logs for %s, and Android does not let this process read another app's logs directly: logcat is isolated by uid, so Termux only sees its own logs, and scoped storage blocks the app's log file too.\n", target) +
			"The path that works on this same phone is wireless debugging: Settings > Developer options > Wireless debugging, pair once with 'tamk device pair <host:port>', then 'tamk device --connect <host:port>' with the connect address shown there" + adbHint + ". After that, 'tamk logs' reuses the connection.\n" +
			"From a computer or emulator, connect USB or start the emulator and retry"
	}
	seen := ""
	if len(e.Devices) > 0 {
		seen = fmt.Sprintf(" adb sees %s, none ready.", deviceListText(e.Devices))
	}
	return fmt.Sprintf("no device or emulator is connected and ready to show logs for %s.%s Connect the phone by USB with USB debugging on ('tamk device --connect --method usb'), start an emulator, or use Wi-Fi ('tamk device --connect <host:port>' after pairing wireless debugging on the phone). 'tamk device --list' shows the real state of each device",
		target, seen)
}

// InstallAPK installs an APK to the resolved device and explains
// the common failures in plain language.
func (uc *DeviceUseCase) InstallAPK(ctx context.Context, apkPath, target string, method DeviceMethod, out io.Writer) (string, error) {
	if out == nil {
		out = io.Discard
	}
	serial, err := uc.Resolve(ctx, target, method, PurposeInstall, out)
	if err != nil {
		return "", err
	}
	return uc.InstallAPKToSerial(ctx, apkPath, serial, out)
}

// InstallAPKToSerial installs to an already-resolved serial, so a
// caller that resolved the device once (launch) installs to exactly
// that device instead of resolving again.
func (uc *DeviceUseCase) InstallAPKToSerial(ctx context.Context, apkPath, serial string, out io.Writer) (string, error) {
	if out == nil {
		out = io.Discard
	}
	adb, err := uc.requireADB()
	if err != nil {
		return "", err
	}
	fmt.Fprintf(out, "Installing %s on %s...\n", filepath.Base(apkPath), serial)
	// No short timeout: a large APK over Wi-Fi legitimately takes
	// minutes. Ctrl+C (the caller's context) stops it.
	result, runErr := uc.adbOutput(ctx, adb, "", "-s", serial, "install", "-r", apkPath)
	if strings.Contains(result, "Success") {
		return serial, nil
	}
	return "", fmt.Errorf("installing on %s failed: %s%s", serial, installFailureReason(result, runErr), verboseDetail(result))
}

func installFailureReason(out string, runErr error) string {
	switch {
	case strings.Contains(out, "INSTALL_FAILED_VERSION_DOWNGRADE"):
		return "the phone already has a newer version of the app; raise the project version or uninstall the app first"
	case strings.Contains(out, "INSTALL_FAILED_UPDATE_INCOMPATIBLE") || strings.Contains(out, "signatures do not match"):
		return "the installed app was signed with a different key; uninstall it on the phone first, then install again"
	case strings.Contains(out, "INSTALL_FAILED_INSUFFICIENT_STORAGE"):
		return "the phone does not have enough free storage"
	case strings.Contains(out, "INSTALL_FAILED_OLDER_SDK"):
		return "the app needs a newer Android version than this device runs"
	case strings.Contains(out, "INSTALL_FAILED_NO_MATCHING_ABIS"):
		return "the app has no native code for this device's processor"
	case strings.Contains(out, "INSTALL_PARSE_FAILED"):
		return "Android could not parse the APK; rebuild it with 'tamk build' and retry"
	case strings.Contains(out, "Can't find service: package") || strings.Contains(out, "Failure calling service package"):
		return "the device is still booting (its package service is not up yet); wait for Android to finish starting, then retry"
	case strings.Contains(out, "device offline") || strings.Contains(out, "device not found"):
		return "the device disconnected during the install; reconnect it ('tamk device --list' shows the state) and retry"
	case runErr != nil && strings.TrimSpace(out) == "":
		return "adb could not complete the install"
	default:
		if failure := installFailureCode(out); failure != "" {
			return "Android refused the install (" + failure + ")"
		}
		return "Android refused the install"
	}
}

func installFailureCode(out string) string {
	start := strings.Index(out, "Failure [")
	if start < 0 {
		return ""
	}
	rest := out[start+len("Failure ["):]
	end := strings.IndexAny(rest, "] ")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// DeviceStatus is everything plain `tamk device` reports.
type DeviceStatus struct {
	Platform    DevicePlatform
	ADBFound    bool
	ADBPath     string
	ADBVersion  string
	Devices     []DeviceInfo
	Selected    string
	Recommended DeviceMethod
	// ListError is set when adb exists but listing failed; status
	// still reports the rest instead of failing whole.
	ListError error
}

// Status collects the status without failing on a missing adb: the
// report itself (platform, recommended method, install guidance)
// is the useful output then.
func (uc *DeviceUseCase) Status(ctx context.Context) DeviceStatus {
	status := DeviceStatus{
		Platform:    uc.platform,
		Recommended: RecommendedDeviceMethod(uc.platform, PurposeConnect),
	}
	if selected, ok := uc.Selected(); ok {
		status.Selected = selected
	}
	adb := uc.findADB()
	if adb == "" {
		status.Devices = uc.mergeKnown(nil)
		return status
	}
	status.ADBFound = true
	status.ADBPath = adb
	if logger.Verbose() {
		if out, err := uc.adbOutput(ctx, adb, "", "version"); err == nil {
			status.ADBVersion = strings.TrimSpace(strings.Split(out, "\n")[0])
		}
	}
	devices, err := uc.list(ctx, adb)
	if err != nil {
		status.ListError = err
		status.Devices = uc.mergeKnown(nil)
		return status
	}
	status.Devices = uc.mergeKnown(devices)
	return status
}

// shellOn runs one fixed adb shell command on a resolved serial.
func (uc *DeviceUseCase) shellOn(ctx context.Context, serial string, args ...string) (string, error) {
	adb, err := uc.requireADB()
	if err != nil {
		return "", err
	}
	full := append([]string{"-s", serial, "shell"}, args...)
	return uc.adbOutput(ctx, adb, "", full...)
}

// ClearLogcat clears every log buffer on the device, so a launch
// shows only the new run's lines.
func (uc *DeviceUseCase) ClearLogcat(ctx context.Context, serial string) error {
	adb, err := uc.requireADB()
	if err != nil {
		return err
	}
	_, err = uc.adbOutput(ctx, adb, "", "-s", serial, "logcat", "-b", "all", "-c")
	return err
}

// ForceStop stops the app so the next start is a cold start.
func (uc *DeviceUseCase) ForceStop(ctx context.Context, serial, packageName string) error {
	if !logPackageRe.MatchString(packageName) {
		return fmt.Errorf("invalid package name %q", packageName)
	}
	_, err := uc.shellOn(ctx, serial, "am", "force-stop", packageName)
	return err
}

// LauncherComponent asks the device which activity launches the
// app. The answer comes from the installed package, so it stays
// correct when a distribution build renames components to
// illegible names: the source manifest name would be wrong there.
func (uc *DeviceUseCase) LauncherComponent(ctx context.Context, serial, packageName string) (string, error) {
	if !logPackageRe.MatchString(packageName) {
		return "", fmt.Errorf("invalid package name %q", packageName)
	}
	out, err := uc.shellOn(ctx, serial,
		"cmd", "package", "resolve-activity", "--brief",
		"-a", "android.intent.action.MAIN",
		"-c", "android.intent.category.LAUNCHER",
		packageName)
	if err == nil {
		if component := parseLauncherComponent(out, packageName); component != "" {
			return component, nil
		}
	}
	// Older Android versions answer through dumpsys instead.
	out, dumpErr := uc.shellOn(ctx, serial, "dumpsys", "package", packageName)
	if dumpErr == nil {
		if component := parseLauncherComponent(out, packageName); component != "" {
			return component, nil
		}
	}
	return "", fmt.Errorf("could not find the launcher activity of %s on %s; open the app by hand, then read its logs with 'tamk logs --package %s'", packageName, serial, packageName)
}

// parseLauncherComponent extracts "package/activity" from
// resolve-activity --brief output (the component is the last
// slash-bearing line) or from a dumpsys package dump.
func parseLauncherComponent(out, packageName string) string {
	component := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		// dumpsys lines look like "com.example.app/.MainActivity"
		// possibly followed by filter details.
		for _, field := range strings.Fields(line) {
			field = strings.Trim(field, "{}")
			if strings.HasPrefix(field, packageName+"/") && len(field) > len(packageName)+1 {
				component = field
			}
		}
	}
	return component
}

// StartActivity starts one component and waits for the start to
// complete, returning the device's own report.
func (uc *DeviceUseCase) StartActivity(ctx context.Context, serial, component string) (string, error) {
	packageName, _, found := strings.Cut(component, "/")
	if !found || !logPackageRe.MatchString(packageName) {
		return "", fmt.Errorf("invalid launcher component %q", component)
	}
	out, err := uc.shellOn(ctx, serial, "am", "start", "-W", "-n", component)
	if err != nil && strings.TrimSpace(out) == "" {
		return "", fmt.Errorf("starting %s on %s failed: %w", component, serial, err)
	}
	if strings.Contains(out, "Error:") || strings.Contains(out, "Exception") {
		return out, fmt.Errorf("starting %s on %s failed: %s", component, serial, firstLine(out))
	}
	return out, nil
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(line)
}

// AppPID returns the running process id of the app, or 0.
func (uc *DeviceUseCase) AppPID(ctx context.Context, serial, packageName string) int {
	if !logPackageRe.MatchString(packageName) {
		return 0
	}
	out, err := uc.shellOn(ctx, serial, "pidof", packageName)
	if err != nil {
		return 0
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) == 0 {
		return 0
	}
	pid := 0
	for _, r := range fields[0] {
		if r < '0' || r > '9' {
			return 0
		}
		pid = pid*10 + int(r-'0')
	}
	return pid
}
