package usecase

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The exact mistyped shapes from real use are refused with the
// problem named, before adb: an extra digit in the IP, a user@
// prefix, and the address without its port.
func TestParseDeviceEndpointExplainsMistakes(t *testing.T) {
	cases := []struct {
		in    string
		wants []string
	}{
		{"192.1682.1.154:42169", []string{"1682", "0 and 255", "extra digit"}},
		{"192.168.1.999:43017", []string{"999", "0 and 255"}},
		{"192.168.1:43017", []string{"four numbers", "3 part"}},
		{"192.168.1.154.7:43017", []string{"four numbers", "5 part"}},
		{"u0_a248@localhost", []string{"no user name", "host:port"}},
		{"user@192.168.1.154:43017", []string{"no user name"}},
		{"192.168.1.154", []string{"port is missing", "pairing port and the connect port are different"}},
		{"192.168.01.154:43017", []string{"leading zero"}},
	}
	for _, c := range cases {
		_, err := ParseDeviceEndpoint(c.in)
		if err == nil {
			t.Errorf("ParseDeviceEndpoint(%q) succeeded, want refusal", c.in)
			continue
		}
		for _, want := range c.wants {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("ParseDeviceEndpoint(%q) error %q missing %q", c.in, err, want)
			}
		}
	}

	// And through Connect: a mistyped address never reaches adb,
	// not even a device listing.
	fake := &fakeADB{}
	uc := testDeviceUC(t, PlatformTermux, fake)
	for _, target := range []string{"192.1682.1.154:42169", "u0_a248@localhost", "192.168.1.154"} {
		if _, err := uc.Connect(context.Background(), ConnectOptions{Target: target}); err == nil {
			t.Errorf("connect %q succeeded", target)
		}
	}
	if len(fake.calls) != 0 {
		t.Errorf("mistyped addresses reached adb: %v", fake.calls)
	}
}

// Known devices get short stable ids, live states merge with the
// registry, and a known device adb no longer sees is disconnected,
// not gone.
func TestRegistryIDsAndStates(t *testing.T) {
	live := "List of devices attached\n" +
		"emulator-5554\tdevice model:sdk_gphone64\n" +
		"192.168.1.154:43017\tdevice model:realme\n" +
		"R58M123\tunauthorized\n"
	fake := &fakeADB{handler: devicesHandler(live)}
	uc := testDeviceUC(t, PlatformLinux, fake)

	devices, err := uc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 3 {
		t.Fatalf("devices = %+v, want 3", devices)
	}
	wantIDs := []string{"1", "2", "3"}
	for i, d := range devices {
		if d.ID != wantIDs[i] || !d.Known {
			t.Errorf("device %d id/known = %q/%v, want %s/true", i, d.ID, d.Known, wantIDs[i])
		}
	}
	if !devices[0].Ready() || devices[2].State != "unauthorized" {
		t.Errorf("states = %+v", devices)
	}

	// The Wi-Fi device vanishes from adb: still known, same id,
	// state disconnected. The others keep their ids too.
	fake.handler = devicesHandler("List of devices attached\nemulator-5554\tdevice model:sdk_gphone64\n")
	devices, err = uc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 3 {
		t.Fatalf("devices after vanish = %+v, want 3 known", devices)
	}
	if devices[1].ID != "2" || devices[1].State != "disconnected" || devices[1].Ready() {
		t.Errorf("vanished device = %+v, want id 2 disconnected", devices[1])
	}
	if !strings.Contains(devices[1].StateHint(), "--remove") {
		t.Errorf("disconnected hint = %q", devices[1].StateHint())
	}

	// The same phone returns on a new Wi-Fi port: same id, new
	// address, ready again.
	fake.handler = devicesHandler("List of devices attached\n192.168.1.154:45555\tdevice model:realme\n")
	devices, err = uc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var phone *DeviceInfo
	for i := range devices {
		if devices[i].Serial == "192.168.1.154:45555" {
			phone = &devices[i]
		}
	}
	if phone == nil || phone.ID != "2" || !phone.Ready() {
		t.Errorf("phone on new port = %+v, want id 2 ready", phone)
	}
}

// --remove by id: disconnects a connected Wi-Fi device, clears
// the default, and an unknown id lists the known devices.
func TestRemoveByID(t *testing.T) {
	endpoint := "192.168.1.154:43017"
	fake := &fakeADB{handler: func(args []string, _ string) (string, error) {
		switch args[0] {
		case "devices":
			return "List of devices attached\n" + endpoint + "\tdevice model:realme\nemulator-5554\tdevice\n", nil
		case "disconnect":
			return "disconnected " + args[1], nil
		}
		return "", nil
	}}
	uc := testDeviceUC(t, PlatformLinux, fake)
	if _, err := uc.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := uc.Select(endpoint); err != nil {
		t.Fatal(err)
	}

	// Unknown id: the error names the valid ones.
	if _, err := uc.Remove(context.Background(), "9"); err == nil ||
		!strings.Contains(err.Error(), "1 = "+endpoint) ||
		!strings.Contains(err.Error(), "2 = emulator-5554") {
		t.Errorf("remove unknown id error = %v", err)
	}

	result, err := uc.Remove(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Disconnected || result.Device.Serial != endpoint || !result.Device.Selected {
		t.Errorf("remove result = %+v, want disconnected selected wifi device", result)
	}
	if fake.count("disconnect") != 1 {
		t.Errorf("disconnect calls = %d, want 1", fake.count("disconnect"))
	}
	if _, ok := uc.Selected(); ok {
		t.Error("removing the default must clear the selection")
	}
	// The id is not reused for the next device.
	reg := uc.loadRegistry()
	if reg.byID("1") != nil {
		t.Error("removed id still in registry")
	}
	entry := reg.upsert("R58M999", "")
	if entry.ID == "1" {
		t.Error("removed id was reused for a different device")
	}

	// Removing a disconnected known device needs no adb call.
	uc2 := testDeviceUC(t, PlatformLinux, &fakeADB{handler: devicesHandler("List of devices attached\n\n")})
	if err := uc2.Select("192.168.0.10:37123"); err != nil {
		t.Fatal(err)
	}
	result, err = uc2.Remove(context.Background(), "1")
	if err != nil || result.Disconnected {
		t.Errorf("remove disconnected = %+v, %v", result, err)
	}
}

// Connecting to the pairing address is caught and explained: in
// the same command (--pair equal to the target, before pairing),
// and after a pairing, when the target is the address that just
// paired. Neither reaches an adb connect.
func TestConnectToPairingPortRefused(t *testing.T) {
	pairing := "192.168.1.154:42169"
	connect := "192.168.1.154:43017"
	fake := &fakeADB{handler: func(args []string, _ string) (string, error) {
		switch args[0] {
		case "devices":
			return "List of devices attached\n\n", nil
		case "pair":
			return "Successfully paired to " + pairing + " [guid=adb-XYZ]", nil
		case "connect":
			return "connected to " + args[1], nil
		}
		return "", nil
	}}
	uc := testDeviceUC(t, PlatformTermux, fake)

	// Same address for pairing and connecting: refused before
	// the code is spent.
	_, err := uc.Connect(context.Background(), ConnectOptions{
		Target: pairing, PairEndpoint: pairing, PairCode: "123456",
	})
	if err == nil || !strings.Contains(err.Error(), "pairing address, not the connect address") {
		t.Errorf("connect==pair error = %v", err)
	}
	if len(fake.calls) != 0 {
		t.Errorf("pairing-port connect reached adb: %v", fake.calls)
	}

	// Pair for real, then try to connect to the pairing address:
	// explained on the spot, no adb connect attempted.
	if err := uc.Pair(context.Background(), pairing, "123456"); err != nil {
		t.Fatal(err)
	}
	_, err = uc.Connect(context.Background(), ConnectOptions{Target: pairing, Attempts: 1})
	if err == nil || !strings.Contains(err.Error(), "pairing address") ||
		!strings.Contains(err.Error(), "main Wireless debugging screen") {
		t.Errorf("connect to pairing port error = %v", err)
	}
	if fake.count("connect") != 0 {
		t.Errorf("adb connect attempted to the pairing port: %v", fake.calls)
	}
	// The pairing code is nowhere in the persisted registry.
	data, err := os.ReadFile(filepath.Join(uc.cfg.TAMKHome, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "123456") {
		t.Errorf("registry contains the pairing code: %s", data)
	}
	if !strings.Contains(string(data), pairing) {
		t.Errorf("registry should remember the pairing endpoint: %s", data)
	}

	// The real connect address still connects.
	fake.handler = func(args []string, _ string) (string, error) {
		if args[0] == "devices" {
			return "List of devices attached\n" + connect + "\tdevice\n", nil
		}
		return "connected to " + connect, nil
	}
	dev, err := uc.Connect(context.Background(), ConnectOptions{Target: connect})
	if err != nil || dev.Serial != connect || dev.ID != "1" {
		t.Errorf("connect after pairing = %+v, %v", dev, err)
	}
}

// Install and resolve by registry id, with the real state verified
// first; an unknown id lists the known devices.
func TestInstallByID(t *testing.T) {
	fake := &fakeADB{handler: func(args []string, _ string) (string, error) {
		if args[0] == "devices" {
			return "List of devices attached\nemulator-5554\tdevice\n192.168.1.154:43017\tdevice\n", nil
		}
		return "Performing Streamed Install\nSuccess\n", nil
	}}
	uc := testDeviceUC(t, PlatformLinux, fake)
	if _, err := uc.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	serial, err := uc.InstallAPK(context.Background(), "/tmp/app.apk", "2", "", nil)
	if err != nil || serial != "192.168.1.154:43017" {
		t.Errorf("install --device 2 = %q, %v", serial, err)
	}
	found := false
	for _, c := range fake.calls {
		if strings.Join(c.args, " ") == "-s 192.168.1.154:43017 install -r /tmp/app.apk" {
			found = true
		}
	}
	if !found {
		t.Errorf("install argv for id 2 not found in %v", fake.calls)
	}
	if _, err := uc.InstallAPK(context.Background(), "/tmp/app.apk", "7", "", nil); err == nil ||
		!strings.Contains(err.Error(), "no known device with id 7") ||
		!strings.Contains(err.Error(), "1 = emulator-5554") {
		t.Errorf("install unknown id error = %v", err)
	}
	// A known but unauthorized device is refused with its state,
	// not installed to.
	fake.handler = func(args []string, _ string) (string, error) {
		if args[0] == "devices" {
			return "List of devices attached\nemulator-5554\tunauthorized\n", nil
		}
		return "Success\n", nil
	}
	if _, err := uc.InstallAPK(context.Background(), "/tmp/app.apk", "1", "", nil); err == nil ||
		!strings.Contains(err.Error(), "unauthorized") {
		t.Errorf("install to unauthorized id error = %v", err)
	}
}

// The legacy device.json selection migrates into the registry as
// known device 1 and the default, and is removed on save.
func TestLegacySelectionMigration(t *testing.T) {
	uc := testDeviceUC(t, PlatformLinux, &fakeADB{})
	legacy := filepath.Join(uc.cfg.TAMKHome, "device.json")
	if err := os.MkdirAll(uc.cfg.TAMKHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(`{"serial":"192.168.1.154:43017","kind":"wifi","updated_at":"2026-12-20T00:00:00Z"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if selected, ok := uc.Selected(); !ok || selected != "192.168.1.154:43017" {
		t.Fatalf("migrated selection = %q, %v", selected, ok)
	}
	devices := uc.mergeKnown(nil)
	if len(devices) != 1 || devices[0].ID != "1" || !devices[0].Selected ||
		devices[0].State != "disconnected" {
		t.Errorf("migrated devices = %+v", devices)
	}
	if err := uc.Select("192.168.1.154:43017"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Error("legacy device.json should be removed after migration save")
	}
	if _, err := os.Stat(filepath.Join(uc.cfg.TAMKHome, "devices.json")); err != nil {
		t.Errorf("devices.json missing after save: %v", err)
	}
}

// Shown log lines are sanitized in either mode: bearer tokens,
// secret assignments and URL queries never reach the terminal.
func TestLogSanitization(t *testing.T) {
	line := FormatLogEntry(LogEntry{
		Time: "14:02:11.123", Level: LogInfo, Tag: "tamk",
		Message: "GET https://example.com/x?token=abc123 Authorization: Bearer secrettoken password=hunter2",
	}, false)
	for _, leaked := range []string{"abc123", "secrettoken", "hunter2", "?token"} {
		if strings.Contains(line, leaked) {
			t.Errorf("formatted line leaks %q: %s", leaked, line)
		}
	}
	if !strings.Contains(line, "***") {
		t.Errorf("formatted line has no redaction marker: %s", line)
	}
}
