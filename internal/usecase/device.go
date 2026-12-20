package usecase

import (
	"fmt"
	"net"
	"runtime"
	"strconv"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
)

// Device connection: `tamk device`, shared by `tamk install` and
// `tamk logs`.
//
// There is no single way to reach an Android device, and the right
// way depends on where tamk itself is running:
//
//   - usb: adb over a cable. Desktop only; a phone cannot USB-debug
//     itself, so Termux has no usb method.
//   - wifi: adb over Wi-Fi. On Android 11+ this is wireless
//     debugging: pair once with the pairing code the phone shows,
//     then connect to the (different) connect address. Older
//     devices that already listen for adb over TCP connect the same
//     way, without pairing. Works from a computer and from Termux
//     on the same phone, which makes it the Termux path for logs.
//   - emulator: an emulator the desktop adb already sees
//     (emulator-5554 and friends). Desktop only.
//   - lan: the `tamk install` HTTP page with a QR code. Install
//     only: it is a download the phone opens, not a connection, so
//     it cannot show logs. Works everywhere, including Termux.
//   - local: tamk running in Termux on the same phone it installs
//     to. Install opens the lan page on that same phone; logs can
//     only read the app's own log file when Android lets this
//     process read it (scoped storage usually blocks it), so wifi
//     stays the reliable logs path on the phone.
//
// A method that does not exist on the current system is reported as
// such, with the method to use instead and the recommended one for
// the system. Nothing pretends to support what it cannot do, and
// nothing is downloaded in silence when adb is missing: the command
// names the package to install on that system.
//
// The pairing code is only ever read at a masked prompt and handed
// to adb on its stdin: never in argv (visible in process lists),
// never logged, never persisted. The state kept is the registry of
// known devices in $TAMK_HOME/devices.json: each device gets a
// short stable id (1, 2, ...) so `tamk device --list`,
// `tamk device --remove <id>` and `tamk install --device <id>`
// never need the full serial or address retyped, and the selected
// default feeds `tamk logs` and `tamk install --adb`. The last
// pairing endpoint (host:port only, never the code) is remembered
// briefly so connecting to the pairing port by mistake is caught
// and explained instead of refused by the phone.

// DevicePlatform is where tamk is running, for method support.
type DevicePlatform string

const (
	PlatformLinux   DevicePlatform = "linux"
	PlatformMacOS   DevicePlatform = "darwin"
	PlatformWindows DevicePlatform = "windows"
	PlatformTermux  DevicePlatform = "termux"
	PlatformUnknown DevicePlatform = "unknown"
)

func (p DevicePlatform) Label() string {
	switch p {
	case PlatformLinux:
		return "Linux"
	case PlatformMacOS:
		return "macOS"
	case PlatformWindows:
		return "Windows"
	case PlatformTermux:
		return "Termux (Android)"
	default:
		return "this system"
	}
}

// DetectDevicePlatform resolves the platform from the config and
// the runtime. A linux/arm64 build inside Termux is Termux, not
// desktop Linux: the method matrix differs completely there.
func DetectDevicePlatform(cfg *config.Config) DevicePlatform {
	if (cfg != nil && cfg.IsTermux()) || config.IsTermuxEnv() || runtime.GOOS == "android" {
		return PlatformTermux
	}
	switch runtime.GOOS {
	case "linux":
		return PlatformLinux
	case "darwin":
		return PlatformMacOS
	case "windows":
		return PlatformWindows
	default:
		return PlatformUnknown
	}
}

// DeviceMethod is one way to reach a device.
type DeviceMethod string

const (
	MethodUSB      DeviceMethod = "usb"
	MethodWiFi     DeviceMethod = "wifi"
	MethodEmulator DeviceMethod = "emulator"
	MethodLAN      DeviceMethod = "lan"
	MethodLocal    DeviceMethod = "local"
)

// DeviceMethods lists every method, in display order.
var DeviceMethods = []DeviceMethod{MethodUSB, MethodWiFi, MethodEmulator, MethodLAN, MethodLocal}

// DevicePlatforms lists every platform in the matrix, in display
// order.
var DevicePlatforms = []DevicePlatform{PlatformLinux, PlatformMacOS, PlatformWindows, PlatformTermux}

func (m DeviceMethod) Label() string {
	switch m {
	case MethodUSB:
		return "USB (adb cable)"
	case MethodWiFi:
		return "Wi-Fi (adb, wireless debugging)"
	case MethodEmulator:
		return "emulator (adb)"
	case MethodLAN:
		return "local network (install page + QR code)"
	case MethodLocal:
		return "same phone (Termux on the device itself)"
	default:
		return string(m)
	}
}

// ParseDeviceMethod accepts the method names and their obvious
// aliases, so --method wi-fi and --method wireless mean wifi.
func ParseDeviceMethod(s string) (DeviceMethod, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "usb", "cable":
		return MethodUSB, nil
	case "wifi", "wi-fi", "wireless", "tcp", "tcpip":
		return MethodWiFi, nil
	case "emulator", "emu", "avd":
		return MethodEmulator, nil
	case "lan", "qr", "http", "network":
		return MethodLAN, nil
	case "local", "same-device", "same", "termux":
		return MethodLocal, nil
	case "":
		return "", nil
	default:
		return "", fmt.Errorf("unknown device method %q (valid: usb, wifi, emulator, lan, local)", s)
	}
}

// DevicePurpose is what the user wants the connection for. Support
// depends on it: lan installs but cannot log, local logs only
// through the app's file.
type DevicePurpose string

const (
	PurposeConnect DevicePurpose = "connect"
	PurposeInstall DevicePurpose = "install"
	PurposeLogs    DevicePurpose = "logs"
)

// MethodSupport is one cell of the method x platform matrix.
type MethodSupport struct {
	Supported bool
	// Note explains a limit or why the method does not exist here.
	Note string
}

// DeviceMethodSupport is the matrix: which methods exist on which
// system, per purpose.
func DeviceMethodSupport(platform DevicePlatform, method DeviceMethod, purpose DevicePurpose) MethodSupport {
	desktop := platform == PlatformLinux || platform == PlatformMacOS || platform == PlatformWindows
	switch method {
	case MethodUSB:
		if desktop {
			return MethodSupport{Supported: true}
		}
		if platform == PlatformTermux {
			return MethodSupport{Note: "a phone cannot USB-debug itself, and Termux has no USB host access to another phone's adb"}
		}
		return MethodSupport{Note: "USB adb is supported on Linux, macOS and Windows"}
	case MethodWiFi:
		if desktop || platform == PlatformTermux {
			return MethodSupport{Supported: true, Note: "Android 11+ pairs once with a code; the connect address is a different port"}
		}
		return MethodSupport{Note: "Wi-Fi adb is supported on Linux, macOS, Windows and Termux"}
	case MethodEmulator:
		if desktop {
			return MethodSupport{Supported: true}
		}
		if platform == PlatformTermux {
			return MethodSupport{Note: "there is no Android emulator inside Termux on the phone"}
		}
		return MethodSupport{Note: "emulators are supported on Linux, macOS and Windows"}
	case MethodLAN:
		if purpose == PurposeInstall {
			return MethodSupport{Supported: true, Note: "the phone downloads the APK from the install page; no adb needed"}
		}
		return MethodSupport{Note: "the install page is a download the phone opens, not a connection tamk can log through"}
	case MethodLocal:
		if platform != PlatformTermux {
			return MethodSupport{Note: "same-phone mode is Termux running on the phone it installs to"}
		}
		if purpose == PurposeConnect {
			return MethodSupport{Note: "there is no connection to make to the phone tamk already runs on; install opens the page here, and logs over adb use Wi-Fi to this same phone"}
		}
		if purpose == PurposeLogs {
			return MethodSupport{Supported: true, Note: "only the app's own log file, and only when Android lets Termux read it; Wi-Fi is the reliable logs path"}
		}
		return MethodSupport{Supported: true, Note: "open the install page on this same phone"}
	default:
		return MethodSupport{Note: "unknown method"}
	}
}

// RecommendedDeviceMethod is the method to reach for first on a
// platform, per purpose. Desktop: the cable is the most reliable
// connection. Termux: Wi-Fi to the same phone for anything adb,
// the local install page when all that is needed is installing.
func RecommendedDeviceMethod(platform DevicePlatform, purpose DevicePurpose) DeviceMethod {
	if platform == PlatformTermux {
		if purpose == PurposeInstall {
			return MethodLocal
		}
		return MethodWiFi
	}
	if platform == PlatformUnknown && purpose == PurposeInstall {
		return MethodLAN
	}
	return MethodUSB
}

// methodCommand is the exact command that uses a method, for error
// messages that must tell the user what to run instead.
func methodCommand(method DeviceMethod, purpose DevicePurpose) string {
	switch method {
	case MethodUSB:
		return "plug the phone in with USB debugging on, then 'tamk device --connect --method usb'"
	case MethodWiFi:
		return "'tamk device --connect' for the guided flow (pairing address and code first, then the connect address), or 'tamk device pair <host:port>' once and 'tamk device --connect <host:port>' with the connect address"
	case MethodEmulator:
		return "start the emulator, then 'tamk device --connect --method emulator'"
	case MethodLAN:
		return "'tamk install' and scan the QR code with the phone"
	case MethodLocal:
		if purpose == PurposeLogs {
			return "'tamk logs --source file' for the app's log file, or Wi-Fi for full logs"
		}
		return "'tamk install' and open the printed URL on this same phone"
	default:
		return "'tamk device methods'"
	}
}

// unsupportedMethodError reports a method that does not exist on
// this system, what to use instead, and the recommended method.
// It is the only way an unsupported method fails: never a raw adb
// error, never a pretend success.
func unsupportedMethodError(platform DevicePlatform, method DeviceMethod, purpose DevicePurpose) error {
	support := DeviceMethodSupport(platform, method, purpose)
	recommended := RecommendedDeviceMethod(platform, purpose)
	msg := fmt.Sprintf("the %s method is not supported on %s for %s", method, platform.Label(), purpose)
	if support.Note != "" {
		msg += ": " + support.Note
	}
	var supported []string
	for _, candidate := range DeviceMethods {
		if DeviceMethodSupport(platform, candidate, purpose).Supported {
			supported = append(supported, string(candidate))
		}
	}
	msg += fmt.Sprintf(".\nUse %s instead: %s.\nSupported on %s for %s: %s. Recommended: %s. Run 'tamk device methods' for the full matrix",
		recommended, methodCommand(recommended, purpose), platform.Label(), purpose,
		strings.Join(supported, ", "), recommended.Label())
	return fmt.Errorf("%s", msg)
}

// checkMethod returns the unsupported-method error when the method
// does not exist here for the purpose, nil when it does.
func checkMethod(platform DevicePlatform, method DeviceMethod, purpose DevicePurpose) error {
	if method == "" {
		return nil
	}
	if DeviceMethodSupport(platform, method, purpose).Supported {
		return nil
	}
	return unsupportedMethodError(platform, method, purpose)
}

// ParseDeviceEndpoint validates a host:port target (the Wi-Fi
// connect or pairing address). It returns the normalized endpoint
// as adb should receive it. Every mistyped shape is refused here,
// in plain language naming the exact problem, before adb ever sees
// it: adb's own answer to a bad address is a cryptic protocol
// fault that tells the user nothing.
func ParseDeviceEndpoint(s string) (string, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return "", fmt.Errorf("missing address: use host:port, for example 192.168.0.10:37123 (the address the phone shows on its wireless debugging screen)")
	}
	if strings.Contains(raw, "@") {
		return "", fmt.Errorf("invalid address %q: adb takes no user name, so drop everything up to the @ and use plain host:port, for example 192.168.0.10:37123", s)
	}
	if strings.Contains(raw, "://") || strings.ContainsAny(raw, "/\\?# \t") {
		return "", fmt.Errorf("invalid address %q: use plain host:port, for example 192.168.0.10:37123, with no scheme, path or spaces", s)
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		// The common case is the address without its port. The
		// port is not optional and cannot be guessed: the pairing
		// screen and the connect screen show different ones.
		if !strings.Contains(raw, ":") {
			return "", fmt.Errorf("invalid address %q: the port is missing. Use host:port with the port the phone shows, for example 192.168.0.10:37123; the pairing port and the connect port are different, so copy the one from the screen you are using", s)
		}
		return "", fmt.Errorf("invalid address %q: use host:port, for example 192.168.0.10:37123", s)
	}
	// The port is digits only: no sign, letter or space may ride
	// along into adb, and the normalized form drops leading zeros.
	if !isAllDigits(portText) {
		return "", fmt.Errorf("invalid port in %q: the port after the colon is digits only, a number between 1 and 65535, as shown on the phone", s)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("invalid port in %q: the port after the colon is a number between 1 and 65535, as shown on the phone", s)
	}
	portText = strconv.Itoa(port)
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return "", fmt.Errorf("invalid address %q: the host before the port is empty; use the phone's IP address, for example 192.168.0.10:37123", s)
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsUnspecified() {
			return "", fmt.Errorf("invalid address %q: %s is not a device address; use the phone's own IP address", s, host)
		}
		return net.JoinHostPort(ip.String(), portText), nil
	}
	// A host that starts with a digit and contains a dot is meant
	// as an IP address, and an IP address is only numbers and
	// dots: a letter anywhere in it (192.1y81.18) is a typo, not
	// a hostname, and is refused here instead of advancing the
	// flow to the pairing code. A dotted all-numeric host is the
	// same case with the exact problem named (wrong part count,
	// a part over 255, a leading zero).
	if strings.Contains(host, ".") && host[0] >= '0' && host[0] <= '9' {
		for _, r := range host {
			if (r < '0' || r > '9') && r != '.' {
				return "", fmt.Errorf("invalid IP address in %q: an IP address is only numbers and dots, but %q contains %q; copy the address exactly as the phone shows it, for example 192.168.1.154", s, host, string(r))
			}
		}
		return "", invalidIPv4Error(s, host)
	}
	// A hostname never ends in an all-numeric label either, so
	// phone.123 is a mistyped address, not a name to resolve.
	if labels := strings.Split(host, "."); len(labels) > 1 && isAllDigits(labels[len(labels)-1]) {
		return "", fmt.Errorf("invalid host in %q: %q ends in a number, so it reads as a mistyped IP address; use the phone's IP address (four numbers separated by dots, for example 192.168.0.10) or a hostname ending in letters, for example phone.local", s, host)
	}
	if !validHostname(host) {
		return "", fmt.Errorf("invalid host in %q: use the phone's IP address (four numbers separated by dots, for example 192.168.0.10) or a plain hostname with letters, digits and hyphens", s)
	}
	return net.JoinHostPort(host, portText), nil
}

// invalidIPv4Error explains why a dotted numeric host is not an
// IPv4 address, pointing at the offending part.
func invalidIPv4Error(original, host string) error {
	parts := strings.Split(host, ".")
	if len(parts) != 4 {
		return fmt.Errorf("invalid IP address in %q: an IP address has four numbers separated by dots, for example 192.168.1.154, but %q has %d part(s); copy the address exactly as the phone shows it", original, host, len(parts))
	}
	for _, part := range parts {
		if part == "" {
			return fmt.Errorf("invalid IP address in %q: one of the four numbers is empty (a doubled or trailing dot?); copy the address exactly as the phone shows it, for example 192.168.1.154", original)
		}
		n, err := strconv.Atoi(part)
		if err != nil || n > 255 {
			return fmt.Errorf("invalid IP address in %q: %s is not a valid part of an IP address; each of the four numbers is between 0 and 255, so check for an extra digit and copy the address exactly as the phone shows it", original, part)
		}
		if len(part) > 1 && part[0] == '0' {
			return fmt.Errorf("invalid IP address in %q: the part %q has a leading zero; copy the address exactly as the phone shows it, for example 192.168.1.154", original, part)
		}
	}
	return fmt.Errorf("invalid IP address in %q: check the four numbers against the address the phone shows", original)
}

// looksLikeEndpoint reports whether a target was meant as a
// host:port address (valid or mistyped), as opposed to a USB or
// emulator serial. A mistyped address must fail address
// validation, never be mistaken for a serial.
func looksLikeEndpoint(target string) bool {
	target = strings.TrimSpace(target)
	if strings.Contains(target, ":") || strings.Contains(target, "@") {
		return true
	}
	// A bare host that starts with a digit and contains a dot is
	// an address missing its port, letter typo included.
	return strings.Contains(target, ".") && target[0] >= '0' && target[0] <= '9'
}

// pairingPortError is the refusal for connecting to the pairing
// address: that port only pairs, it never accepts a connection,
// and the phone would just refuse. Name both screens so the next
// step is obvious.
func pairingPortError(endpoint string) error {
	return fmt.Errorf("%s is the pairing address, not the connect address: the pairing port only accepts the pairing code and refuses connections. Go back to the phone's main Wireless debugging screen (Settings > Developer options > Wireless debugging) and use the address shown there; its port is different from the pairing port. Then run 'tamk device --connect <that host:port>'", endpoint)
}

// isAllDigits reports whether s is one or more ASCII digits and
// nothing else: no sign, space or letter.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func validHostname(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

// ValidatePairingCode checks the wireless-debugging pairing code
// shape: exactly six digits and nothing else, as the phone shows
// it. A letter, a space or the wrong length is refused here,
// before any pairing attempt is spent. The code itself is never
// echoed back in an error.
func ValidatePairingCode(code string) (string, error) {
	if len(code) != 6 || !isAllDigits(code) {
		return "", fmt.Errorf("the pairing code is exactly the 6 digits on the phone's 'Pair device with pairing code' screen, with no letters or spaces; check it and try again (the code changes every time that screen opens)")
	}
	return code, nil
}

// DeviceInfo is one device adb knows about.
type DeviceInfo struct {
	// ID is the short stable registry id ("1", "2", ...) used by
	// --list, --remove <id> and --device <id>. Empty only for a
	// device seen live before any registry exists to record it.
	ID      string
	Serial  string
	State   string // device, unauthorized, offline, ...
	Kind    DeviceMethod
	Model   string
	Product string
	// Selected marks the remembered default device.
	Selected bool
	// Known marks a registry device; combined with State it tells
	// "known but disconnected" apart from a live device.
	Known bool
}

// Ready reports whether adb can install to and log from it now.
func (d DeviceInfo) Ready() bool { return d.State == "device" }

// StateHint explains a non-ready state in plain language.
func (d DeviceInfo) StateHint() string {
	switch d.State {
	case "device":
		return "ready"
	case "unauthorized":
		return "unlock the phone and accept the 'Allow USB debugging?' prompt, then retry"
	case "offline":
		return "the connection dropped: check the cable or Wi-Fi, toggle wireless debugging off and on, then reconnect"
	case "no permissions":
		return "the system refused USB access: on Linux add your user to the plugdev group (or install the android udev rules), replug the phone, then retry"
	case "recovery", "sideload", "bootloader":
		return "the device is in " + d.State + " mode, which cannot install or log apps; boot Android normally first"
	case "disconnected":
		return "known device, not connected now: reconnect it with 'tamk device --connect <host:port>' (Wi-Fi ports change when wireless debugging restarts), or remove it with 'tamk device --remove <id>'"
	case "connecting", "authorizing":
		return "still connecting; wait a moment and check 'tamk device --list' again"
	default:
		return "not ready (state: " + d.State + "); check the phone and retry"
	}
}

// classifySerial decides which method a serial belongs to.
func classifySerial(serial string) DeviceMethod {
	if strings.HasPrefix(serial, "emulator-") {
		return MethodEmulator
	}
	if _, err := ParseDeviceEndpoint(serial); err == nil {
		return MethodWiFi
	}
	// Wireless debugging also advertises mDNS names such as
	// adb-XXXX._adb-tls-connect._tcp.
	if strings.Contains(serial, "_adb") || strings.HasSuffix(serial, "._tcp") {
		return MethodWiFi
	}
	return MethodUSB
}

// ParseADBDevices parses `adb devices` and `adb devices -l` output.
func ParseADBDevices(output string) []DeviceInfo {
	var devices []DeviceInfo
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices") || strings.HasPrefix(line, "*") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		dev := DeviceInfo{Serial: fields[0]}
		rest := fields[1:]
		if len(rest) >= 2 && rest[0] == "no" && rest[1] == "permissions" {
			dev.State = "no permissions"
			rest = rest[2:]
		} else {
			dev.State = rest[0]
			rest = rest[1:]
		}
		for _, field := range rest {
			key, value, ok := strings.Cut(field, ":")
			if !ok {
				continue
			}
			switch key {
			case "model":
				dev.Model = strings.ReplaceAll(value, "_", " ")
			case "product":
				dev.Product = value
			}
		}
		dev.Kind = classifySerial(dev.Serial)
		devices = append(devices, dev)
	}
	return devices
}

func deviceListText(devices []DeviceInfo) string {
	if len(devices) == 0 {
		return "none"
	}
	parts := make([]string, len(devices))
	for i, d := range devices {
		parts[i] = d.Serial + " (" + string(d.Kind) + ", " + d.State + ")"
	}
	return strings.Join(parts, ", ")
}
