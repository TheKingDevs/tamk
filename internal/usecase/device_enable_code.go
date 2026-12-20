package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Asking an already connected, trusted device to enable its
// wireless pairing code (`adb mdns enable-code`, platform-tools
// 37.0.4 and newer; that release was still a canary when this was
// written, so most adb installs do not have it yet).
//
// What it is for: the phone is already reachable over a trusted
// connection (USB, or Wi-Fi it paired with before) and the user
// wants a pairing code without opening the pairing screen by hand
// first — pairing this host over Wi-Fi while the cable is plugged
// in, letting a second host pair, or re-enabling pairing after
// wireless debugging restarted.
//
// What it is not: a first pairing. A host the phone does not trust
// yet has no connection to ask through, so the first pairing still
// starts on the phone's 'Pair device with pairing code' screen.
// And enabling the code is all it does: the code itself appears on
// the phone, tamk cannot read it, nothing is paired by this step,
// and the pairing address and code still have to be typed in. The
// UX says exactly that and never promises automatic pairing.
//
// Safety rules, because the raw command waits for a device
// forever when none is connected:
//
//   - It only ever runs against a serial adb currently lists as
//     ready. No ready device, no invocation.
//   - Capability is probed first with `adb mdns check` (quick, no
//     device needed): an adb built without mDNS answers that mDNS
//     is not supported, and that is reported cleanly with the
//     manual pairing screen as the fallback, never as a raw adb
//     error. An adb with mDNS but without enable-code (older than
//     37.0.4) is caught from the attempt itself the same way.
//   - The attempt runs under a short timeout, so a device that
//     stops answering cannot hang the command.
//   - The raw output is never shown or logged, not even under
//     -V/--verbose: if a future adb prints the pairing code, it
//     must not land in a log. Only the outcome is reported.

var (
	// ErrEnablePairingCodeUnsupported marks an adb that cannot do
	// this at all (no mDNS, or older than the command). Callers
	// fall back to the manual pairing screen.
	ErrEnablePairingCodeUnsupported = errors.New("enable pairing code unsupported")
	// ErrEnablePairingCodeTimeout marks a device that did not
	// answer in time. Callers fall back the same way.
	ErrEnablePairingCodeTimeout = errors.New("enable pairing code timed out")
	// ErrNoReadyDeviceForPairingCode marks "nothing trusted is
	// connected to ask", the first-pairing case.
	ErrNoReadyDeviceForPairingCode = errors.New("no ready device for pairing code")
)

// enablePairingCodeError carries one of the sentinels above for
// errors.Is without appending the sentinel's own text to the
// message the user reads.
type enablePairingCodeError struct {
	kind error
	msg  string
}

func (e *enablePairingCodeError) Error() string { return e.msg }
func (e *enablePairingCodeError) Is(target error) bool {
	return target == e.kind
}
func (e *enablePairingCodeError) Unwrap() error { return e.kind }

func enableCodeError(kind error, format string, args ...any) error {
	return &enablePairingCodeError{kind: kind, msg: fmt.Sprintf(format, args...)}
}

const (
	defaultMDNSProbeTimeout   = 5 * time.Second
	defaultEnableCodeTimeout  = 10 * time.Second
	enableCodeManualFallback  = "Open 'Pair device with pairing code' on the phone instead (Settings > Developer options > Wireless debugging), or run 'tamk device --connect' for the guided flow"
	enableCodeVersionHint     = "it needs platform-tools 37.0.4 or newer"
	enableCodeUnsupportedText = "this adb cannot ask a connected device to enable its wireless pairing code (" + enableCodeVersionHint + "). " + enableCodeManualFallback
)

// ReadyTrustedDevice returns the one ready USB/Wi-Fi device a
// pairing code could be asked from, when there is exactly one.
// Emulators have no wireless pairing screen, so they never count.
// Any doubt (no adb, listing failed, none or several ready) is
// "no offer": the guided flow simply proceeds by hand.
func (uc *DeviceUseCase) ReadyTrustedDevice(ctx context.Context) (DeviceInfo, bool) {
	adb := uc.findADB()
	if adb == "" {
		return DeviceInfo{}, false
	}
	devices, err := uc.list(ctx, adb)
	if err != nil {
		return DeviceInfo{}, false
	}
	ready := trustedReady(devices)
	if len(ready) != 1 {
		return DeviceInfo{}, false
	}
	return uc.withRegistryID(ready[0]), true
}

func trustedReady(devices []DeviceInfo) []DeviceInfo {
	var ready []DeviceInfo
	for _, d := range devices {
		if d.Ready() && d.Kind != MethodEmulator {
			ready = append(ready, d)
		}
	}
	return ready
}

func (uc *DeviceUseCase) withRegistryID(dev DeviceInfo) DeviceInfo {
	if entry := uc.loadRegistry().bySerial(dev.Serial); entry != nil {
		dev.ID = entry.ID
		dev.Known = true
	}
	return dev
}

// EnablePairingCode asks a ready, trusted device to enable its
// wireless pairing code. Target is a known id, a serial or a
// connected Wi-Fi address; empty means "the one ready device".
// It returns the device that was asked. Success means only that
// the phone was asked to show a code: pairing still needs the
// pairing address and the code read from the phone.
func (uc *DeviceUseCase) EnablePairingCode(ctx context.Context, target string) (DeviceInfo, error) {
	if err := uc.CheckMethod(MethodWiFi, PurposeConnect); err != nil {
		return DeviceInfo{}, err
	}
	target = strings.TrimSpace(target)
	if target != "" {
		serial, _, err := uc.resolveTarget(target)
		if err != nil {
			return DeviceInfo{}, err
		}
		target = serial
		if !validSerial(target) {
			return DeviceInfo{}, fmt.Errorf("invalid device %q: use an id or serial from 'tamk device --list'", target)
		}
	}
	adb, err := uc.requireADB()
	if err != nil {
		return DeviceInfo{}, err
	}

	// Capability first: an adb without mDNS says so immediately,
	// with no device involved, and the manual screen is the
	// fallback. Any other probe outcome (including a probe
	// timeout) proves nothing either way, so the attempt itself
	// decides below.
	if uc.mdnsUnsupported(ctx, adb) {
		return DeviceInfo{}, enableCodeError(ErrEnablePairingCodeUnsupported, "%s", enableCodeUnsupportedText)
	}

	devices, err := uc.list(ctx, adb)
	if err != nil {
		return DeviceInfo{}, err
	}
	dev, err := pickTrustedDevice(devices, target)
	if err != nil {
		return DeviceInfo{}, err
	}
	dev = uc.withRegistryID(dev)

	timeout := uc.enableCodeTimeout
	if timeout <= 0 {
		timeout = defaultEnableCodeTimeout
	}
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	out, runErr := uc.run(attemptCtx, adb, "", "-s", dev.Serial, "mdns", "enable-code")
	attemptErr := attemptCtx.Err()
	cancel()
	if logger.Verbose() {
		// Outcome only, never the raw output: it could carry the
		// pairing code one day, and codes are never logged.
		logger.Debug(fmt.Sprintf("adb -s %s mdns enable-code -> err=%v", dev.Serial, runErr))
	}
	switch {
	case attemptErr != nil && ctx.Err() == nil:
		return DeviceInfo{}, enableCodeError(ErrEnablePairingCodeTimeout, "asking %s to enable its wireless pairing code did not answer within %s, so nothing was enabled. Check the connection ('tamk device --list' shows the real state), or skip the shortcut: %s",
			dev.Serial, timeout.Round(time.Second), enableCodeManualFallback)
	case ctx.Err() != nil:
		return DeviceInfo{}, fmt.Errorf("asking %s to enable its wireless pairing code was canceled; nothing was enabled", dev.Serial)
	case mdnsUnsupportedOutput(out):
		return DeviceInfo{}, enableCodeError(ErrEnablePairingCodeUnsupported, "%s", enableCodeUnsupportedText)
	case runErr != nil || enableCodeFailedOutput(out):
		return DeviceInfo{}, fmt.Errorf("could not ask %s to enable its wireless pairing code: the device may have dropped, or wireless debugging is off on the phone. Check 'tamk device --list' and the phone, or skip the shortcut: %s",
			dev.Serial, enableCodeManualFallback)
	default:
		return dev, nil
	}
}

// mdnsUnsupported probes `adb mdns check` under a short timeout
// and reports only the explicit "mDNS is not supported" answer.
// Everything else is inconclusive and returns false.
func (uc *DeviceUseCase) mdnsUnsupported(ctx context.Context, adb string) bool {
	timeout := uc.mdnsProbeTimeout
	if timeout <= 0 {
		timeout = defaultMDNSProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	out, _ := uc.run(probeCtx, adb, "", "mdns", "check")
	cancel()
	if logger.Verbose() {
		logger.Debug(fmt.Sprintf("adb mdns check -> unsupported=%v", mdnsUnsupportedOutput(out)))
	}
	return mdnsUnsupportedOutput(out)
}

// mdnsUnsupportedOutput recognizes an adb that cannot do this:
// built without mDNS, or with mDNS but older than enable-code
// (unknown subcommand / usage). The raw text is only matched,
// never shown to the user.
func mdnsUnsupportedOutput(out string) bool {
	lower := strings.ToLower(out)
	for _, marker := range []string{
		"mdns is not supported",
		"not supported by this version of adb",
		"unknown command",
		"unknown mdns",
		"unrecognized command",
		"invalid command",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	// An adb that knows mdns but not enable-code prints the mdns
	// usage. Require both words so an unrelated usage text (or a
	// success line mentioning the command) is not misread.
	return strings.Contains(lower, "usage") && strings.Contains(lower, "mdns")
}

// enableCodeFailedOutput catches an adb that reports failure in
// its output while still exiting zero, the way `adb connect`
// does. Success output is not assumed to have any particular
// shape; only failure words are matched.
func enableCodeFailedOutput(out string) bool {
	lower := strings.ToLower(out)
	for _, marker := range []string{
		"error", "failed", "failure", "waiting for device",
		"device offline", "device not found", "unauthorized",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// pickTrustedDevice selects the ready device to ask, refusing —
// before adb is ever invoked with enable-code — when there is
// none, when the named one is not ready, or when several are
// ready and none was named.
func pickTrustedDevice(devices []DeviceInfo, target string) (DeviceInfo, error) {
	if target != "" {
		for _, d := range devices {
			if d.Serial != target {
				continue
			}
			if d.Kind == MethodEmulator {
				return DeviceInfo{}, fmt.Errorf("%s is an emulator: it has no wireless pairing screen to enable a code on. Ask a connected phone instead ('tamk device pair --from-connected <id>', ids from 'tamk device --list'), or pair by hand: %s",
					target, enableCodeManualFallback)
			}
			if !d.Ready() {
				return DeviceInfo{}, fmt.Errorf("%s is connected but %s: %s. A pairing code can only be asked from a ready device; fix that first, or pair by hand: %s",
					target, d.State, d.StateHint(), enableCodeManualFallback)
			}
			return d, nil
		}
		return DeviceInfo{}, enableCodeError(ErrNoReadyDeviceForPairingCode, "%s is not connected now, so there is no trusted connection to ask for a pairing code through. Connect it first ('tamk device --connect <host:port>' for Wi-Fi, 'tamk device --connect --method usb' for a cable), or pair by hand: %s",
			target, enableCodeManualFallback)
	}
	ready := trustedReady(devices)
	switch len(ready) {
	case 1:
		return ready[0], nil
	case 0:
		seen := ""
		if len(devices) > 0 {
			seen = fmt.Sprintf(" adb sees %s, none of them a ready phone.", deviceListText(devices))
		}
		return DeviceInfo{}, enableCodeError(ErrNoReadyDeviceForPairingCode, "no ready device is connected, so there is no trusted connection to ask for a pairing code through.%s This shortcut cannot do a first pairing: connect the phone by USB or pair it once by hand first. %s",
			seen, enableCodeManualFallback)
	default:
		return DeviceInfo{}, fmt.Errorf("more than one ready device is connected (%s); name the one to ask: 'tamk device pair --from-connected <id or serial>' (ids from 'tamk device --list')",
			deviceListText(ready))
	}
}
