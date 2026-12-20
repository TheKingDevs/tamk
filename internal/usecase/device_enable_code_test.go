package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// enableCodeHandler builds a fake adb for the pairing-code
// shortcut: a device listing, an mdns probe answer and an
// enable-code answer.
func enableCodeHandler(listing, probeOut string, probeErr error, enableOut string, enableErr error) func([]string, string) (string, error) {
	return func(args []string, _ string) (string, error) {
		joined := strings.Join(args, " ")
		switch {
		case len(args) > 0 && args[0] == "devices":
			return listing, nil
		case joined == "mdns check":
			return probeOut, probeErr
		case strings.Contains(joined, "mdns enable-code"):
			return enableOut, enableErr
		}
		return "", nil
	}
}

func enableCodeCalls(fake *fakeADB) int {
	return fake.count("enable-code")
}

const oneReadyUSB = "List of devices attached\nR58M123ABC\tdevice model:Pixel_8\n"

// Capability present: the attempt runs once, against the ready
// serial, with nothing on stdin, and success means only "asked".
func TestEnablePairingCodeFromConnectedDevice(t *testing.T) {
	fake := &fakeADB{handler: enableCodeHandler(oneReadyUSB,
		"mdns daemon version [adb discovery 0.0.0]", nil, "", nil)}
	uc := testDeviceUC(t, PlatformLinux, fake)
	dev, err := uc.EnablePairingCode(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if dev.Serial != "R58M123ABC" || dev.Kind != MethodUSB {
		t.Errorf("dev = %+v", dev)
	}
	if enableCodeCalls(fake) != 1 {
		t.Fatalf("enable-code calls = %d, calls = %v", enableCodeCalls(fake), fake.calls)
	}
	for _, c := range fake.calls {
		if strings.Contains(strings.Join(c.args, " "), "enable-code") {
			if strings.Join(c.args, " ") != "-s R58M123ABC mdns enable-code" {
				t.Errorf("enable-code argv = %v", c.args)
			}
			if c.stdin != "" {
				t.Errorf("enable-code stdin = %q, want empty", c.stdin)
			}
		}
	}
	// The guided-flow offer sees the same single trusted device.
	if offered, ok := uc.ReadyTrustedDevice(context.Background()); !ok || offered.Serial != "R58M123ABC" {
		t.Errorf("ReadyTrustedDevice = %+v, %v", offered, ok)
	}
}

// The exact answer of an adb built without mDNS (Termux
// android-tools): detected by the probe, reported cleanly with
// the version hint and the manual fallback, and enable-code is
// never invoked.
func TestEnablePairingCodeUnsupportedADB(t *testing.T) {
	fake := &fakeADB{handler: enableCodeHandler(oneReadyUSB,
		"adb: mdns is not supported by this version of adb.\n", fmt.Errorf("exit status 1"), "", nil)}
	uc := testDeviceUC(t, PlatformTermux, fake)
	_, err := uc.EnablePairingCode(context.Background(), "")
	if !errors.Is(err, ErrEnablePairingCodeUnsupported) {
		t.Fatalf("err = %v, want unsupported", err)
	}
	for _, want := range []string{"37.0.4", "Pair device with pairing code", "tamk device --connect"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "mdns is not supported by this version") {
		t.Errorf("raw adb error leaked: %v", err)
	}
	if strings.Contains(err.Error(), ErrEnablePairingCodeUnsupported.Error()) {
		t.Errorf("sentinel text leaked into the message: %v", err)
	}
	if enableCodeCalls(fake) != 0 {
		t.Errorf("enable-code ran despite the probe: %v", fake.calls)
	}
}

// An adb with mDNS but older than enable-code: the probe passes
// and the attempt's unknown-subcommand answer is classified the
// same clean way.
func TestEnablePairingCodeOlderADBWithMDNS(t *testing.T) {
	for _, enableOut := range []string{
		"adb: unknown command enable-code",
		"usage: adb mdns [check|services]",
	} {
		fake := &fakeADB{handler: enableCodeHandler(oneReadyUSB,
			"mdns daemon version [adb discovery 0.0.0]", nil, enableOut, fmt.Errorf("exit status 1"))}
		uc := testDeviceUC(t, PlatformLinux, fake)
		_, err := uc.EnablePairingCode(context.Background(), "")
		if !errors.Is(err, ErrEnablePairingCodeUnsupported) {
			t.Errorf("enable output %q: err = %v, want unsupported", enableOut, err)
		}
		if strings.Contains(err.Error(), "unknown command") || strings.Contains(err.Error(), "usage:") {
			t.Errorf("raw adb output leaked: %v", err)
		}
	}
}

// A device that stops answering cannot hang the command: the
// attempt is bounded and the timeout falls back cleanly.
func TestEnablePairingCodeTimeout(t *testing.T) {
	fake := &fakeADB{handler: enableCodeHandler(oneReadyUSB,
		"mdns daemon version [adb discovery 0.0.0]", nil, "", nil)}
	uc := testDeviceUC(t, PlatformLinux, fake)
	uc.enableCodeTimeout = 50 * time.Millisecond
	uc.run = func(ctx context.Context, adb, stdin string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "enable-code") {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return fake.run(ctx, adb, stdin, args...)
	}
	start := time.Now()
	_, err := uc.EnablePairingCode(context.Background(), "")
	if !errors.Is(err, ErrEnablePairingCodeTimeout) {
		t.Fatalf("err = %v, want timeout", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("timeout took %s, want bounded", elapsed)
	}
	if !strings.Contains(err.Error(), "Pair device with pairing code") {
		t.Errorf("timeout error lacks the fallback: %v", err)
	}
}

// No ready device: refused before enable-code is invoked (the raw
// command would wait forever), naming the first-pairing limit.
func TestEnablePairingCodeNoReadyDevice(t *testing.T) {
	fake := &fakeADB{handler: enableCodeHandler("List of devices attached\n\n",
		"mdns daemon version [adb discovery 0.0.0]", nil, "", nil)}
	uc := testDeviceUC(t, PlatformLinux, fake)
	_, err := uc.EnablePairingCode(context.Background(), "")
	if !errors.Is(err, ErrNoReadyDeviceForPairingCode) {
		t.Fatalf("err = %v, want no-ready-device", err)
	}
	for _, want := range []string{"no ready device", "first pairing", "tamk device --connect"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	if enableCodeCalls(fake) != 0 {
		t.Errorf("enable-code ran with no device: %v", fake.calls)
	}
	if _, ok := uc.ReadyTrustedDevice(context.Background()); ok {
		t.Error("ReadyTrustedDevice offered with no device")
	}
}

// Named targets are checked against the real listing: not ready,
// emulator and absent are refused without invoking enable-code;
// several ready devices need a name, and naming one works.
func TestEnablePairingCodeTargetSelection(t *testing.T) {
	listing := "List of devices attached\n" +
		"R58M123ABC\tdevice model:Pixel_8\n" +
		"192.168.0.10:37123\tdevice model:Pixel_8\n" +
		"emulator-5554\tdevice\n" +
		"ZX1G22\tunauthorized\n"
	fake := &fakeADB{handler: enableCodeHandler(listing,
		"mdns daemon version [adb discovery 0.0.0]", nil, "", nil)}
	uc := testDeviceUC(t, PlatformLinux, fake)

	if _, err := uc.EnablePairingCode(context.Background(), ""); err == nil ||
		!strings.Contains(err.Error(), "more than one ready device") ||
		!strings.Contains(err.Error(), "--from-connected") {
		t.Errorf("several ready, unnamed error = %v", err)
	}
	if _, ok := uc.ReadyTrustedDevice(context.Background()); ok {
		t.Error("ReadyTrustedDevice offered with several ready devices")
	}
	if _, err := uc.EnablePairingCode(context.Background(), "emulator-5554"); err == nil ||
		!strings.Contains(err.Error(), "emulator") {
		t.Errorf("emulator target error = %v", err)
	}
	if _, err := uc.EnablePairingCode(context.Background(), "ZX1G22"); err == nil ||
		!strings.Contains(err.Error(), "unauthorized") {
		t.Errorf("unauthorized target error = %v", err)
	}
	if _, err := uc.EnablePairingCode(context.Background(), "192.168.0.99:37123"); !errors.Is(err, ErrNoReadyDeviceForPairingCode) {
		t.Errorf("absent target error = %v", err)
	}
	if enableCodeCalls(fake) != 0 {
		t.Fatalf("enable-code ran for a refused target: %v", fake.calls)
	}
	dev, err := uc.EnablePairingCode(context.Background(), "192.168.0.10:37123")
	if err != nil || dev.Kind != MethodWiFi {
		t.Errorf("named Wi-Fi device = %+v, %v", dev, err)
	}
	if enableCodeCalls(fake) != 1 {
		t.Errorf("enable-code calls = %d, want 1", enableCodeCalls(fake))
	}

	// An unknown registry id fails before adb is touched at all.
	calls := len(fake.calls)
	if _, err := uc.EnablePairingCode(context.Background(), "9"); err == nil ||
		!strings.Contains(err.Error(), "no known device with id 9") {
		t.Errorf("unknown id error = %v", err)
	}
	if len(fake.calls) != calls {
		t.Error("unknown id reached adb")
	}
}

// A failure reported in output with a zero exit is still a
// failure, and the raw output (which could one day carry the
// code) never reaches the error.
func TestEnablePairingCodeFailureOutputNotLeaked(t *testing.T) {
	fake := &fakeADB{handler: enableCodeHandler(oneReadyUSB,
		"mdns daemon version [adb discovery 0.0.0]", nil,
		"error: could not enable, code 123456", nil)}
	uc := testDeviceUC(t, PlatformLinux, fake)
	_, err := uc.EnablePairingCode(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "could not ask") {
		t.Fatalf("err = %v, want clean failure", err)
	}
	if strings.Contains(err.Error(), "123456") {
		t.Errorf("raw adb output leaked into the error: %v", err)
	}
}
