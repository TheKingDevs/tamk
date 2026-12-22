package usecase

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
)

// fakeADB records every invocation (argv and stdin separately, so
// tests can prove the pairing code never reaches argv) and answers
// through a handler.
type fakeADB struct {
	calls   []fakeCall
	handler func(args []string, stdin string) (string, error)
}

type fakeCall struct {
	args  []string
	stdin string
}

func (f *fakeADB) run(_ context.Context, _ string, stdin string, args ...string) (string, error) {
	f.calls = append(f.calls, fakeCall{args: append([]string(nil), args...), stdin: stdin})
	if f.handler == nil {
		return "", nil
	}
	return f.handler(args, stdin)
}

func (f *fakeADB) count(verb string) int {
	n := 0
	for _, c := range f.calls {
		for _, arg := range c.args {
			if arg == verb {
				n++
				break
			}
		}
	}
	return n
}

func testDeviceUC(t *testing.T, platform DevicePlatform, fake *fakeADB) *DeviceUseCase {
	t.Helper()
	cfg := &config.Config{TAMKHome: t.TempDir()}
	uc := NewDeviceUseCase(cfg)
	uc.platform = platform
	uc.findADB = func() string { return "/fake/adb" }
	uc.run = fake.run
	uc.sleep = func(context.Context, time.Duration) error { return nil }
	return uc
}

func devicesHandler(listing string) func([]string, string) (string, error) {
	return func(args []string, _ string) (string, error) {
		if len(args) > 0 && args[0] == "devices" {
			return listing, nil
		}
		return "", nil
	}
}

func TestParseDeviceEndpoint(t *testing.T) {
	valid := map[string]string{
		"192.168.0.10:37123":   "192.168.0.10:37123",
		" 10.0.0.5:5555 ":      "10.0.0.5:5555",
		"phone.local:37123":    "phone.local:37123",
		"PHONE:37123":          "phone:37123",
		"[fe80::1]:37123":      "[fe80::1]:37123",
		"localhost:5555":       "localhost:5555",
		"my-phone-2.lan:40231": "my-phone-2.lan:40231",
	}
	for in, want := range valid {
		got, err := ParseDeviceEndpoint(in)
		if err != nil || got != want {
			t.Errorf("ParseDeviceEndpoint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	invalid := []string{
		"", "192.168.0.10", "192.168.0.10:", ":37123",
		"192.168.0.10:0", "192.168.0.10:65536", "192.168.0.10:abc",
		"http://192.168.0.10:37123", "192.168.0.10:37123/path",
		"user@192.168.0.10:37123", "192.168.0.999:37123",
		"0.0.0.0:37123", "bad_host:37123", "-bad:37123",
		"192.168.0.10:37123 extra", "fe80::1:37123",
		// Real mistypes from the phone: a part over 255, and a
		// letter inside what is meant as an IP address. An IP is
		// only numbers and dots; the letter form must not pass
		// as a hostname and advance the flow.
		"192.168.1182.18:30207", "192.1y81.18:28189",
		"192.168.1a.18:28189", "192.168.1.18x:28189",
		"phone.123:37123", "192.168.0.10:+37123",
		"192.168.0.10:-1", "192.168.0.10:37a23",
	}
	for _, in := range invalid {
		if got, err := ParseDeviceEndpoint(in); err == nil {
			t.Errorf("ParseDeviceEndpoint(%q) = %q, want error", in, got)
		}
	}
}

func TestValidatePairingCode(t *testing.T) {
	if got, err := ValidatePairingCode("123456"); err != nil || got != "123456" {
		t.Errorf("valid code = %q, %v", got, err)
	}
	for _, bad := range []string{"", "12345", "1234567", "12a456", "abcdef", "123 456", " 123456", "123456 ", "12 3456"} {
		_, err := ValidatePairingCode(bad)
		if err == nil {
			t.Errorf("ValidatePairingCode(%q) succeeded, want error", bad)
			continue
		}
		if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("error echoes the code %q: %v", bad, err)
		}
	}
}

// The matrix is the contract: every method on every system, per
// purpose, with the recommended method named.
func TestDeviceMethodMatrix(t *testing.T) {
	type cell struct {
		platform DevicePlatform
		method   DeviceMethod
		purpose  DevicePurpose
		want     bool
	}
	cells := []cell{
		{PlatformLinux, MethodUSB, PurposeConnect, true},
		{PlatformMacOS, MethodUSB, PurposeLogs, true},
		{PlatformWindows, MethodUSB, PurposeInstall, true},
		{PlatformTermux, MethodUSB, PurposeConnect, false},
		{PlatformTermux, MethodUSB, PurposeInstall, false},
		{PlatformTermux, MethodUSB, PurposeLogs, false},
		{PlatformLinux, MethodWiFi, PurposeConnect, true},
		{PlatformMacOS, MethodWiFi, PurposeLogs, true},
		{PlatformWindows, MethodWiFi, PurposeInstall, true},
		{PlatformTermux, MethodWiFi, PurposeConnect, true},
		{PlatformTermux, MethodWiFi, PurposeLogs, true},
		{PlatformLinux, MethodEmulator, PurposeConnect, true},
		{PlatformMacOS, MethodEmulator, PurposeLogs, true},
		{PlatformWindows, MethodEmulator, PurposeInstall, true},
		{PlatformTermux, MethodEmulator, PurposeConnect, false},
		{PlatformLinux, MethodLAN, PurposeInstall, true},
		{PlatformMacOS, MethodLAN, PurposeInstall, true},
		{PlatformWindows, MethodLAN, PurposeInstall, true},
		{PlatformTermux, MethodLAN, PurposeInstall, true},
		{PlatformLinux, MethodLAN, PurposeLogs, false},
		{PlatformTermux, MethodLAN, PurposeConnect, false},
		{PlatformTermux, MethodLocal, PurposeInstall, true},
		{PlatformTermux, MethodLocal, PurposeConnect, false},
		{PlatformTermux, MethodLocal, PurposeLogs, true},
		{PlatformLinux, MethodLocal, PurposeInstall, false},
		{PlatformMacOS, MethodLocal, PurposeLogs, false},
		{PlatformWindows, MethodLocal, PurposeConnect, false},
	}
	for _, c := range cells {
		if got := DeviceMethodSupport(c.platform, c.method, c.purpose).Supported; got != c.want {
			t.Errorf("support(%s, %s, %s) = %v, want %v", c.platform, c.method, c.purpose, got, c.want)
		}
	}
	recommended := map[DevicePlatform]map[DevicePurpose]DeviceMethod{
		PlatformLinux:   {PurposeConnect: MethodUSB, PurposeLogs: MethodUSB, PurposeInstall: MethodUSB},
		PlatformMacOS:   {PurposeConnect: MethodUSB, PurposeLogs: MethodUSB, PurposeInstall: MethodUSB},
		PlatformWindows: {PurposeConnect: MethodUSB, PurposeLogs: MethodUSB, PurposeInstall: MethodUSB},
		PlatformTermux:  {PurposeConnect: MethodWiFi, PurposeLogs: MethodWiFi, PurposeInstall: MethodLocal},
	}
	for platform, byPurpose := range recommended {
		for purpose, want := range byPurpose {
			if got := RecommendedDeviceMethod(platform, purpose); got != want {
				t.Errorf("recommended(%s, %s) = %s, want %s", platform, purpose, got, want)
			}
			if !DeviceMethodSupport(platform, want, purpose).Supported {
				t.Errorf("recommended %s on %s for %s is not supported", want, platform, purpose)
			}
		}
	}
}

// An unsupported method names the system, the alternative and the
// recommended method, and never reaches adb.
func TestUnsupportedMethodError(t *testing.T) {
	fake := &fakeADB{}
	uc := testDeviceUC(t, PlatformTermux, fake)
	_, err := uc.Connect(context.Background(), ConnectOptions{Method: MethodUSB})
	if err == nil {
		t.Fatal("usb connect in Termux succeeded")
	}
	for _, want := range []string{"usb", "not supported", "Termux", "wifi", "Recommended"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	if len(fake.calls) != 0 {
		t.Errorf("unsupported method reached adb: %v", fake.calls)
	}

	desktop := testDeviceUC(t, PlatformLinux, &fakeADB{})
	_, err = desktop.Connect(context.Background(), ConnectOptions{Method: MethodLocal})
	if err == nil || !strings.Contains(err.Error(), "not supported") ||
		!strings.Contains(err.Error(), "usb") {
		t.Errorf("local connect on Linux error = %v", err)
	}
	if err := desktop.CheckMethod(MethodLAN, PurposeLogs); err == nil ||
		!strings.Contains(err.Error(), "not supported") ||
		!strings.Contains(err.Error(), "Recommended") {
		t.Errorf("lan logs error = %v", err)
	}
}

func TestParseADBDevicesStatesAndKinds(t *testing.T) {
	out := "List of devices attached\n" +
		"emulator-5554\tdevice product:sdk_gphone64 model:sdk_gphone64_arm64 device:emu64 transport_id:1\n" +
		"192.168.0.10:37123\tdevice product:phone model:Pixel_8 transport_id:2\n" +
		"R58M123ABC\tunauthorized transport_id:3\n" +
		"ZX1G22\toffline transport_id:4\n" +
		"adb-XYZ._adb-tls-connect._tcp\tdevice transport_id:5\n" +
		"????????????\tno permissions (user in plugdev group; are your udev rules wrong?)\n" +
		"* daemon started successfully\n\n"
	devices := ParseADBDevices(out)
	if len(devices) != 6 {
		t.Fatalf("devices = %+v, want 6", devices)
	}
	want := []struct {
		kind  DeviceMethod
		state string
	}{
		{MethodEmulator, "device"},
		{MethodWiFi, "device"},
		{MethodUSB, "unauthorized"},
		{MethodUSB, "offline"},
		{MethodWiFi, "device"},
		{MethodUSB, "no permissions"},
	}
	for i, w := range want {
		if devices[i].Kind != w.kind || devices[i].State != w.state {
			t.Errorf("device %d = %s/%s, want %s/%s", i, devices[i].Kind, devices[i].State, w.kind, w.state)
		}
	}
	if devices[1].Model != "Pixel 8" {
		t.Errorf("model = %q, want Pixel 8", devices[1].Model)
	}
	if !devices[0].Ready() || devices[2].Ready() {
		t.Error("Ready() wrong for device/unauthorized")
	}
	if !strings.Contains(devices[2].StateHint(), "Allow USB debugging") {
		t.Errorf("unauthorized hint = %q", devices[2].StateHint())
	}
	if !strings.Contains(devices[5].StateHint(), "plugdev") {
		t.Errorf("no-permissions hint = %q", devices[5].StateHint())
	}
}

// The pairing code travels on stdin only: not in argv, not in the
// error, not in the state file.
func TestPairCodeOnlyOnStdin(t *testing.T) {
	fake := &fakeADB{handler: func(args []string, stdin string) (string, error) {
		return "Successfully paired to 192.168.0.10:40231 [guid=adb-XYZ]", nil
	}}
	uc := testDeviceUC(t, PlatformTermux, fake)
	if err := uc.Pair(context.Background(), "192.168.0.10:40231", "654321"); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls = %v", fake.calls)
	}
	call := fake.calls[0]
	if strings.Join(call.args, " ") != "pair 192.168.0.10:40231" {
		t.Errorf("pair argv = %v, code must not be there", call.args)
	}
	if call.stdin != "654321\n" {
		t.Errorf("pair stdin = %q, want the code", call.stdin)
	}

	// Failure: even if adb echoed the code, the error scrubs it.
	fake.handler = func(args []string, stdin string) (string, error) {
		return "error: failed to authenticate with code 654321", fmt.Errorf("exit 1")
	}
	err := uc.Pair(context.Background(), "192.168.0.10:40231", "654321")
	if err == nil {
		t.Fatal("failed pairing succeeded")
	}
	if strings.Contains(err.Error(), "654321") {
		t.Errorf("error leaks the pairing code: %v", err)
	}
	if !strings.Contains(err.Error(), "Pair device with pairing code") {
		t.Errorf("error lacks the phone steps: %v", err)
	}

	// Invalid input never reaches adb.
	calls := len(fake.calls)
	if err := uc.Pair(context.Background(), "not-an-address", "654321"); err == nil {
		t.Error("pair with invalid address succeeded")
	}
	if err := uc.Pair(context.Background(), "192.168.0.10:40231", "123"); err == nil {
		t.Error("pair with short code succeeded")
	}
	if len(fake.calls) != calls {
		t.Error("invalid pairing reached adb")
	}
}

func TestConnectWiFiRetriesThenSucceeds(t *testing.T) {
	endpoint := "192.168.0.10:37123"
	connected := false
	connects := 0
	fake := &fakeADB{handler: func(args []string, _ string) (string, error) {
		switch args[0] {
		case "devices":
			if connected {
				return "List of devices attached\n" + endpoint + "\tdevice model:Pixel_8\n", nil
			}
			return "List of devices attached\n\n", nil
		case "connect":
			connects++
			if connects < 3 {
				return "failed to connect to '" + endpoint + "': Connection refused", nil
			}
			connected = true
			return "connected to " + endpoint, nil
		}
		return "", nil
	}}
	uc := testDeviceUC(t, PlatformLinux, fake)
	var out bytes.Buffer
	dev, err := uc.Connect(context.Background(), ConnectOptions{Target: endpoint, Attempts: 3, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if dev.Serial != endpoint || dev.Kind != MethodWiFi || !dev.Ready() {
		t.Errorf("dev = %+v", dev)
	}
	if connects != 3 {
		t.Errorf("connect calls = %d, want 3 (bounded retry)", connects)
	}
	for _, want := range []string{"Attempt 1 of 3", "refused", "Retrying", "attempt 3 of 3", "Attempt 2 of 3 failed too"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q missing %q", out.String(), want)
		}
	}
	// The long reason prints once, not once per attempt.
	if got := strings.Count(out.String(), "wireless debugging is off"); got != 1 {
		t.Errorf("long retry reason printed %d times, want 1:\n%s", got, out.String())
	}
	// Remembered for logs/install, without any code.
	selected, ok := uc.Selected()
	if !ok || selected != endpoint {
		t.Errorf("selected = %q, %v", selected, ok)
	}
	data, err := os.ReadFile(filepath.Join(uc.cfg.TAMKHome, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), endpoint) || !strings.Contains(string(data), `"id": "1"`) {
		t.Errorf("devices.json = %s", data)
	}
	info, err := os.Stat(filepath.Join(uc.cfg.TAMKHome, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no Unix mode bits (it reports 0666); the 0600
	// restriction is a Unix/Termux guarantee.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("devices.json perms = %v, want 0600", info.Mode().Perm())
	}
	if dev.ID != "1" || !dev.Known {
		t.Errorf("connected device id/known = %q/%v, want 1/true", dev.ID, dev.Known)
	}
}

func TestConnectWiFiInvalidHostBoundedRetry(t *testing.T) {
	fake := &fakeADB{handler: func(args []string, _ string) (string, error) {
		if args[0] == "devices" {
			return "List of devices attached\n\n", nil
		}
		return "failed to connect to no-such-phone.invalid:37123", nil
	}}
	uc := testDeviceUC(t, PlatformLinux, fake)
	var out bytes.Buffer
	_, err := uc.Connect(context.Background(), ConnectOptions{
		Target: "no-such-phone.invalid:37123", Attempts: 2, Out: &out,
	})
	if err == nil {
		t.Fatal("connect to invalid host succeeded")
	}
	if got := fake.count("connect"); got != 2 {
		t.Errorf("connect calls = %d, want exactly 2 attempts", got)
	}
	for _, want := range []string{"could not connect", "after 2 attempt", "Wi-Fi network", "pairing"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	if !strings.Contains(out.String(), "Attempt 1 of 2") ||
		!strings.Contains(out.String(), "Retrying") {
		t.Errorf("retry not shown: %q", out.String())
	}
	// The final error carries the checklist without repeating the
	// reason the attempt line already showed.
	if got := strings.Count(out.String()+err.Error(), "did not accept the connection"); got != 1 {
		t.Errorf("long retry reason printed %d times across output+error, want 1", got)
	}
	if _, ok := uc.Selected(); ok {
		t.Error("failed connect must not be remembered")
	}
}

func TestConnectAlreadyConnected(t *testing.T) {
	endpoint := "192.168.0.10:37123"
	fake := &fakeADB{handler: devicesHandler(
		"List of devices attached\n" + endpoint + "\tdevice\n")}
	uc := testDeviceUC(t, PlatformLinux, fake)
	var out bytes.Buffer
	dev, err := uc.Connect(context.Background(), ConnectOptions{Target: endpoint, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if dev.Serial != endpoint || fake.count("connect") != 0 {
		t.Errorf("dev = %+v, connect calls = %d", dev, fake.count("connect"))
	}
	if !strings.Contains(out.String(), "already connected") {
		t.Errorf("output = %q", out.String())
	}
}

func TestConnectAttachedStates(t *testing.T) {
	// Unauthorized USB: real state and the fix, no fake success.
	fake := &fakeADB{handler: devicesHandler("List of devices attached\nR58M123\tunauthorized\n")}
	uc := testDeviceUC(t, PlatformLinux, fake)
	_, err := uc.Connect(context.Background(), ConnectOptions{Method: MethodUSB})
	if err == nil || !strings.Contains(err.Error(), "unauthorized") ||
		!strings.Contains(err.Error(), "Allow USB debugging") {
		t.Errorf("unauthorized error = %v", err)
	}

	// No USB device: cable steps plus the Wi-Fi alternative.
	fake.handler = devicesHandler("List of devices attached\n\n")
	_, err = uc.Connect(context.Background(), ConnectOptions{Method: MethodUSB})
	if err == nil || !strings.Contains(err.Error(), "no USB device") ||
		!strings.Contains(err.Error(), "Wi-Fi") {
		t.Errorf("no-usb error = %v", err)
	}

	// No emulator: start one, or connect a phone.
	_, err = uc.Connect(context.Background(), ConnectOptions{Method: MethodEmulator})
	if err == nil || !strings.Contains(err.Error(), "no emulator is running") {
		t.Errorf("no-emulator error = %v", err)
	}

	// Emulator ready: selected and remembered.
	fake.handler = devicesHandler("List of devices attached\nemulator-5554\tdevice model:sdk_gphone64\n")
	dev, err := uc.Connect(context.Background(), ConnectOptions{Method: MethodEmulator})
	if err != nil || dev.Serial != "emulator-5554" {
		t.Errorf("emulator connect = %+v, %v", dev, err)
	}
}

func TestDisconnect(t *testing.T) {
	endpoint := "192.168.0.10:37123"
	fake := &fakeADB{handler: func(args []string, _ string) (string, error) {
		return "disconnected " + endpoint, nil
	}}
	uc := testDeviceUC(t, PlatformLinux, fake)
	if err := uc.Select(endpoint); err != nil {
		t.Fatal(err)
	}
	if err := uc.Disconnect(context.Background(), endpoint, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := uc.Selected(); ok {
		t.Error("disconnect must forget the remembered Wi-Fi device")
	}
	// USB cannot be disconnected through adb; say what to do.
	err := uc.Disconnect(context.Background(), "R58M123", false)
	if err == nil || !strings.Contains(err.Error(), "unplug") {
		t.Errorf("usb disconnect error = %v", err)
	}
	err = uc.Disconnect(context.Background(), "emulator-5554", false)
	if err == nil || !strings.Contains(err.Error(), "stop the emulator") {
		t.Errorf("emulator disconnect error = %v", err)
	}
	if err := uc.Disconnect(context.Background(), "", false); err == nil {
		t.Error("disconnect with no target succeeded")
	}
}

func TestResolveRememberedAndAlternatives(t *testing.T) {
	endpoint := "192.168.0.10:37123"
	connected := false
	fake := &fakeADB{handler: func(args []string, _ string) (string, error) {
		switch args[0] {
		case "devices":
			if connected {
				return "List of devices attached\n" + endpoint + "\tdevice\n", nil
			}
			return "List of devices attached\nemulator-5554\tdevice\n", nil
		case "connect":
			connected = true
			return "connected to " + endpoint, nil
		}
		return "", nil
	}}
	uc := testDeviceUC(t, PlatformLinux, fake)
	if err := uc.Select(endpoint); err != nil {
		t.Fatal(err)
	}
	// Remembered Wi-Fi device is reconnected automatically.
	serial, err := uc.Resolve(context.Background(), "", "", PurposeLogs, nil)
	if err != nil || serial != endpoint {
		t.Errorf("resolve remembered = %q, %v", serial, err)
	}

	// Remembered device unreachable, another ready: name the
	// alternative instead of silently switching phones.
	connected = false
	fake.handler = func(args []string, _ string) (string, error) {
		if args[0] == "devices" {
			return "List of devices attached\nemulator-5554\tdevice\n", nil
		}
		return "failed to connect to '" + endpoint + "': Connection refused", nil
	}
	uc.backoff = time.Millisecond
	_, err = uc.Resolve(context.Background(), "", "", PurposeLogs, nil)
	if err == nil || !strings.Contains(err.Error(), "remembered device") ||
		!strings.Contains(err.Error(), "emulator-5554") ||
		!strings.Contains(err.Error(), "device use --clear") {
		t.Errorf("resolve unreachable remembered error = %v", err)
	}

	// No selection, two ready: ask to pick.
	if err := uc.ClearSelection(); err != nil {
		t.Fatal(err)
	}
	fake.handler = devicesHandler("List of devices attached\nemulator-5554\tdevice\nR58M123\tdevice\n")
	_, err = uc.Resolve(context.Background(), "", "", PurposeLogs, nil)
	if err == nil || !strings.Contains(err.Error(), "more than one device") {
		t.Errorf("resolve multiple error = %v", err)
	}

	// No selection, none ready: the per-system no-device error.
	fake.handler = devicesHandler("List of devices attached\nR58M123\toffline\n")
	_, err = uc.Resolve(context.Background(), "", "", PurposeLogs, nil)
	var noDevice *NoDeviceError
	if err == nil || !strings.Contains(err.Error(), "no device or emulator") ||
		!strings.Contains(err.Error(), "offline") {
		t.Errorf("resolve none error = %v (%T)", err, err)
	}
	_ = noDevice

	// Method/target mismatch is named, not ignored.
	_, err = uc.Resolve(context.Background(), "emulator-5554", MethodUSB, PurposeLogs, nil)
	if err == nil || !strings.Contains(err.Error(), "emulator") {
		t.Errorf("resolve mismatch error = %v", err)
	}
}

func TestInstallAPKOutcomes(t *testing.T) {
	fake := &fakeADB{handler: func(args []string, _ string) (string, error) {
		if args[0] == "devices" {
			return "List of devices attached\nemulator-5554\tdevice\n", nil
		}
		return "Performing Streamed Install\nSuccess\n", nil
	}}
	uc := testDeviceUC(t, PlatformLinux, fake)
	serial, err := uc.InstallAPK(context.Background(), "/tmp/app.apk", "", "", nil)
	if err != nil || serial != "emulator-5554" {
		t.Errorf("install = %q, %v", serial, err)
	}
	found := false
	for _, c := range fake.calls {
		if strings.Join(c.args, " ") == "-s emulator-5554 install -r /tmp/app.apk" {
			found = true
		}
	}
	if !found {
		t.Errorf("install argv not found in %v", fake.calls)
	}

	failures := map[string]string{
		"Failure [INSTALL_FAILED_VERSION_DOWNGRADE]":    "newer version",
		"Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE]":  "different key",
		"Failure [INSTALL_FAILED_INSUFFICIENT_STORAGE]": "free storage",
		"Failure [INSTALL_FAILED_OLDER_SDK]":            "newer Android",
		"cmd: Can't find service: package":              "still booting",
	}
	for output, want := range failures {
		fake.handler = func(args []string, _ string) (string, error) {
			if args[0] == "devices" {
				return "List of devices attached\nemulator-5554\tdevice\n", nil
			}
			return output, fmt.Errorf("exit 1")
		}
		_, err := uc.InstallAPK(context.Background(), "/tmp/app.apk", "", "", nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("install failure %q error = %v, want %q", output, err, want)
		}
		// Clean by default: the raw failure code stays behind -V.
		if strings.Contains(err.Error(), "INSTALL_FAILED") {
			t.Errorf("clean error leaks raw adb code: %v", err)
		}
	}
}

// Missing adb: exact install step per system, nothing downloaded.
func TestADBMissingGuidancePerPlatform(t *testing.T) {
	cases := []struct {
		platform DevicePlatform
		env      config.Environment
		want     string
	}{
		{PlatformTermux, config.EnvTermux, "pkg install android-tools"},
		{PlatformMacOS, config.EnvUnknown, "brew install android-platform-tools"},
		{PlatformWindows, config.EnvUnknown, "platform-tools"},
		{PlatformLinux, config.EnvDebian, "sudo apt install adb"},
		{PlatformLinux, config.EnvArch, "sudo pacman -S android-tools"},
		{PlatformLinux, config.EnvFedora, "sudo dnf install android-tools"},
	}
	for _, c := range cases {
		uc := testDeviceUC(t, c.platform, &fakeADB{})
		uc.cfg.Env = c.env
		uc.findADB = func() string { return "" }
		_, err := uc.List(context.Background())
		if err == nil || !strings.Contains(err.Error(), "adb was not found") ||
			!strings.Contains(err.Error(), c.want) {
			t.Errorf("platform %s/%s error = %v, want %q", c.platform, c.env, err, c.want)
		}
		if !strings.Contains(err.Error(), "tamk install") {
			t.Errorf("platform %s error lacks the no-adb install path: %v", c.platform, err)
		}
		status := uc.Status(context.Background())
		if status.ADBFound {
			t.Errorf("platform %s status claims adb found", c.platform)
		}
	}
}

func TestSelectionPersistenceGuards(t *testing.T) {
	uc := testDeviceUC(t, PlatformLinux, &fakeADB{})
	if err := uc.Select("bad;rm -rf"); err == nil {
		t.Error("selecting a shell-shaped serial succeeded")
	}
	if err := uc.Select("emulator-5554"); err != nil {
		t.Fatal(err)
	}
	if selected, ok := uc.Selected(); !ok || selected != "emulator-5554" {
		t.Errorf("selected = %q, %v", selected, ok)
	}
	// A corrupt state file is "no selection", not a crash.
	path := filepath.Join(uc.cfg.TAMKHome, "devices.json")
	if err := os.WriteFile(path, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := uc.Selected(); ok {
		t.Error("corrupt devices.json produced a selection")
	}
	if err := uc.ClearSelection(); err != nil {
		t.Fatal(err)
	}
	if err := uc.ClearSelection(); err != nil {
		t.Errorf("clearing twice = %v, want nil", err)
	}
}

// Logs method handling: lan cannot log, local is Termux-only and
// file-only, both naming the recommended alternative.
func TestLogsMethodHandling(t *testing.T) {
	cfg := &config.Config{TAMKHome: t.TempDir()}
	uc := NewLogsUseCase(cfg)
	uc.devices.platform = PlatformLinux
	uc.devices.findADB = func() string { return "/fake/adb" }

	err := uc.Run(context.Background(), LogsOptions{Package: "com.example.app", Method: "lan"})
	if err == nil || !strings.Contains(err.Error(), "not supported") ||
		!strings.Contains(err.Error(), "Recommended") {
		t.Errorf("logs --method lan error = %v", err)
	}
	err = uc.Run(context.Background(), LogsOptions{Package: "com.example.app", Method: "local"})
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("logs --method local on Linux error = %v", err)
	}
	err = uc.Run(context.Background(), LogsOptions{Package: "com.example.app", Method: "bogus"})
	if err == nil || !strings.Contains(err.Error(), "unknown device method") {
		t.Errorf("logs --method bogus error = %v", err)
	}

	// Termux local with no readable file points at Wi-Fi.
	uc.devices.platform = PlatformTermux
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EXTERNAL_STORAGE", "")
	err = uc.Run(context.Background(), LogsOptions{Package: "com.example.app", Method: "local"})
	if err == nil || !strings.Contains(err.Error(), "Wi-Fi") ||
		!strings.Contains(err.Error(), "device pair") {
		t.Errorf("logs --method local in Termux error = %v", err)
	}
	err = uc.Run(context.Background(), LogsOptions{Package: "com.example.app", Method: "local", Source: "logcat"})
	if err == nil || !strings.Contains(err.Error(), "cannot read logcat") {
		t.Errorf("logs --method local --source logcat error = %v", err)
	}
}

// Install method handling mirrors logs: unsupported first, before
// any APK lookup.
func TestInstallMethodHandling(t *testing.T) {
	cfg := &config.Config{TAMKHome: t.TempDir()}
	uc := NewInstallUseCase(cfg)
	uc.devices.platform = PlatformTermux
	_, err := uc.InstallOnDevice(context.Background(), t.TempDir(), "", MethodUSB, nil)
	if err == nil || !strings.Contains(err.Error(), "not supported") ||
		!strings.Contains(err.Error(), "wifi") {
		t.Errorf("install --method usb in Termux error = %v", err)
	}
	uc.devices.platform = PlatformLinux
	_, err = uc.InstallOnDevice(context.Background(), t.TempDir(), "", MethodLocal, nil)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("install --method local on Linux error = %v", err)
	}
}
