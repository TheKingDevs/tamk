package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func runTamk(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := executeCommand(context.Background(), cmd)
	return out.String(), err
}

func TestDeviceMethodsMatrixOutput(t *testing.T) {
	out, err := runTamk(t, "device", "methods")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Linux", "macOS", "Windows", "Termux (Android)",
		"usb", "wifi", "emulator", "lan", "local",
		"recommended", "pairing port",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("methods output missing %q:\n%s", want, out)
		}
	}
}

// Status reports instead of failing when adb is missing, with the
// install step for this system and the no-adb install path.
func TestDeviceStatusWithoutADB(t *testing.T) {
	t.Setenv("TAMK_ADB", filepath.Join(t.TempDir(), "no-adb-here"))
	t.Setenv("TAMK_HOME", t.TempDir())
	out, err := runTamk(t, "device")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Device status", "System:", "Recommended:", "adb:", "not found", "Next steps:", "tamk install"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output missing %q:\n%s", want, out)
		}
	}
	// --list, unlike plain device, cannot fulfill its job without adb.
	if _, err := runTamk(t, "device", "--list"); err == nil ||
		!strings.Contains(err.Error(), "adb was not found") {
		t.Errorf("device --list without adb error = %v", err)
	}
}

// A method that does not exist on this system is refused with the
// alternative named. (The test host is not Termux, so local is the
// unsupported one here; usb-in-Termux is covered in the use case
// tests where the platform is injected.)
func TestDeviceConnectUnsupportedMethod(t *testing.T) {
	if stdinIsTerminal() {
		t.Skip("interactive terminal")
	}
	_, err := runTamk(t, "device", "--connect", "--method", "local")
	if err == nil || !strings.Contains(err.Error(), "not supported") ||
		!strings.Contains(err.Error(), "Recommended") {
		t.Errorf("connect --method local error = %v", err)
	}
	_, err = runTamk(t, "device", "--connect", "--method", "lan")
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("connect --method lan error = %v", err)
	}
}

// There is deliberately no flag for the pairing code: it must not
// land in shell history or the process list.
func TestDevicePairHasNoCodeFlag(t *testing.T) {
	_, err := runTamk(t, "device", "pair", "192.168.0.10:40231", "--code", "123456")
	if err == nil {
		t.Fatal("pair accepted a --code flag")
	}
	if strings.Contains(err.Error(), "123456") {
		t.Errorf("error echoes the code: %v", err)
	}
	// An invalid pairing address fails before any code prompt.
	_, err = runTamk(t, "device", "pair", "not-an-address")
	if err == nil || !strings.Contains(err.Error(), "host:port") {
		t.Errorf("pair invalid address error = %v", err)
	}
}

func TestDeviceConnectInvalidEndpoint(t *testing.T) {
	t.Setenv("TAMK_ADB", filepath.Join(t.TempDir(), "no-adb-here"))
	// Endpoint validation happens in the use case after the method
	// check; with adb missing the guidance comes first, which is
	// also a clean, actionable error. Either way: no raw failure.
	_, err := runTamk(t, "device", "--connect", "192.168.0.999:37123")
	if err == nil {
		t.Fatal("connect to invalid endpoint succeeded")
	}
	if !strings.Contains(err.Error(), "adb was not found") &&
		!strings.Contains(err.Error(), "invalid") {
		t.Errorf("connect invalid endpoint error = %v", err)
	}
}

// fakeADBScript installs a scripted adb via TAMK_ADB and a fresh
// TAMK_HOME, returning the log of adb argv lines it received. Its
// mdns answers are the capable ones: the probe succeeds and
// enable-code (the -s form) succeeds silently.
func fakeADBScript(t *testing.T) string {
	t.Helper()
	return fakeADBScriptMDNS(t, "echo 'mdns daemon version [adb discovery 0.0.0]'", ":")
}

// fakeADBScriptMDNS is fakeADBScript with scripted mdns answers:
// probe is the shell for `adb mdns check`, enable the shell for
// `adb -s <serial> mdns enable-code`.
func fakeADBScriptMDNS(t *testing.T, probe, enable string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("scripted adb needs a POSIX shell")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\n" +
		"echo \"adb $*\" >> " + log + "\n" +
		"case \"$1\" in\n" +
		" devices) printf 'List of devices attached\\nemulator-5554\\tdevice model:sdk_gphone64\\n192.168.1.154:43017\\tdevice model:realme\\n\\n' ;;\n" +
		" pair) read code; echo \"Successfully paired to $2 [guid=adb-XYZ]\" ;;\n" +
		" connect) echo \"connected to $2\" ;;\n" +
		" disconnect) echo \"disconnected $2\" ;;\n" +
		" mdns) " + probe + " ;;\n" +
		" -s) " + enable + " ;;\n" +
		" *) echo Success ;;\n" +
		"esac\n"
	adb := filepath.Join(dir, "adb")
	if err := os.WriteFile(adb, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAMK_ADB", adb)
	t.Setenv("TAMK_HOME", filepath.Join(dir, "home"))
	return log
}

func adbCalls(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		return ""
	}
	return string(data)
}

// The literal flag forms from the owner's request: --list shows
// ids and states, --connect takes an address or an id (space and
// = forms), --remove forgets by id and disconnects Wi-Fi.
func TestDeviceLiteralFlags(t *testing.T) {
	log := fakeADBScript(t)

	out, err := runTamk(t, "device", "--list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1", "emulator-5554", "ready", "2", "192.168.1.154:43017", "WiFi", "ADDRESS", "STATUS", "--device <id>"} {
		if !strings.Contains(out, want) {
			t.Errorf("--list output missing %q:\n%s", want, out)
		}
	}

	// Space form and id form.
	out, err = runTamk(t, "device", "--connect", "2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[id 2]") || !strings.Contains(out, "install --device 2") {
		t.Errorf("--connect 2 output:\n%s", out)
	}
	// Equals form with the address.
	if _, err := runTamk(t, "device", "--connect=192.168.1.154:43017"); err != nil {
		t.Fatal(err)
	}
	// The old subcommand spelling answers with the canonical form.
	if _, err := runTamk(t, "device", "list"); err == nil ||
		!strings.Contains(err.Error(), "tamk device --list") {
		t.Errorf("device list migration error = %v", err)
	}

	// Mistyped address: explained, and adb never sees a connect.
	_, err = runTamk(t, "device", "--connect", "192.1682.1.154:42169")
	if err == nil || !strings.Contains(err.Error(), "1682") ||
		!strings.Contains(err.Error(), "0 and 255") {
		t.Errorf("--connect invalid IP error = %v", err)
	}
	if strings.Contains(adbCalls(t, log), "connect 192.1682") {
		t.Errorf("invalid IP reached adb:\n%s", adbCalls(t, log))
	}

	// Unknown remove id lists the known devices.
	_, err = runTamk(t, "device", "--remove", "9")
	if err == nil || !strings.Contains(err.Error(), "1 = emulator-5554") {
		t.Errorf("--remove 9 error = %v", err)
	}
	// Remove the Wi-Fi device: disconnected through adb.
	out, err = runTamk(t, "device", "--remove", "2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Removed device 2") || !strings.Contains(out, "disconnected") {
		t.Errorf("--remove 2 output:\n%s", out)
	}
	if !strings.Contains(adbCalls(t, log), "disconnect 192.168.1.154:43017") {
		t.Errorf("remove did not disconnect:\n%s", adbCalls(t, log))
	}
	// Two actions at once are refused.
	if _, err := runTamk(t, "device", "--list", "--remove", "1"); err == nil {
		t.Error("--list with --remove succeeded")
	}
}

// The guided flow separates the two ports: pairing address and
// code first, then the connect address; typing the pairing
// address at the connect step is warned about and asked again,
// and a mistyped IP is explained and asked again.
func TestDeviceGuidedConnectFlow(t *testing.T) {
	log := fakeADBScript(t)
	// Not paired yet, decline the pairing-code shortcut offered
	// for the already connected Wi-Fi device, then the two ports.
	answerWizard(t, "n\n"+
		"n\n"+
		"192.168.1.154:42169\n"+
		"123456\n"+
		"192.168.1.154:42169\n"+
		"192.1682.1.154:43017\n"+
		"192.168.1.154:43017\n", true)
	out, err := runTamk(t, "device", "--connect")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"two different addresses",
		"already connected and ready",
		"enable its wireless pairing code",
		"Step 1 of 2",
		"Pair device with pairing code",
		"Paired. Pairing alone does not connect",
		"Step 2 of 2",
		"main Wireless debugging screen",
		"That is the pairing address",
		"1682",
		"Connected to 192.168.1.154:43017",
		"[id 1]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("guided output missing %q:\n%s", want, out)
		}
	}
	calls := adbCalls(t, log)
	if !strings.Contains(calls, "pair 192.168.1.154:42169") {
		t.Errorf("pair call missing:\n%s", calls)
	}
	if strings.Contains(calls, "123456") {
		t.Errorf("pairing code reached adb argv:\n%s", calls)
	}
	if strings.Contains(calls, "connect 192.168.1.154:42169") {
		t.Errorf("adb connect attempted to the pairing port:\n%s", calls)
	}
	if strings.Contains(calls, "enable-code") {
		t.Errorf("declined shortcut still ran enable-code:\n%s", calls)
	}

	// After pairing, connecting to the pairing address directly
	// is refused with the explanation, before adb.
	_, err = runTamk(t, "device", "--connect", "192.168.1.154:42169")
	if err == nil || !strings.Contains(err.Error(), "pairing address, not the connect address") {
		t.Errorf("connect to pairing port error = %v", err)
	}
}

// Help shows one canonical form per action: the flag forms, then
// the subcommands that have no flag form. The removed alias
// spellings appear nowhere in it.
func TestDeviceHelpShowsCanonicalSurface(t *testing.T) {
	out, err := runTamk(t, "device", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"tamk device --list",
		"tamk device --connect",
		"tamk device --remove 1",
		"tamk device --connect --method usb",
		"tamk device disconnect",
		"tamk device use",
		"tamk device methods",
		"tamk device pair",
		"tamk device pair --from-connected 1",
		"37.0.4",
		"TWO different addresses",
		"pairing port only accepts the code",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("device help missing %q:\n%s", want, out)
		}
	}
	for _, gone := range []string{"tamk device list", "tamk device connect ", "tamk device remove", "tamk device status", "aliases"} {
		if strings.Contains(out, gone) {
			t.Errorf("device help still shows removed form %q:\n%s", gone, out)
		}
	}
	out, err = runTamk(t, "logs", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--all", "app's own lines", "--device"} {
		if !strings.Contains(out, want) {
			t.Errorf("logs help missing %q:\n%s", want, out)
		}
	}
	out, err = runTamk(t, "install", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "tamk install --device 1") {
		t.Errorf("install help missing the id form:\n%s", out)
	}
}

// The explicit shortcut: ask the connected device to enable its
// pairing code, say honestly what remains by hand, pair nothing.
func TestDevicePairFromConnected(t *testing.T) {
	log := fakeADBScript(t)
	out, err := runTamk(t, "device", "pair", "--from-connected")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Asked 192.168.1.154:43017",
		"enable its wireless pairing code",
		"tamk cannot read the code",
		"nothing is paired yet",
		"tamk device pair <pairing-host:port>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("--from-connected output missing %q:\n%s", want, out)
		}
	}
	calls := adbCalls(t, log)
	if !strings.Contains(calls, "adb -s 192.168.1.154:43017 mdns enable-code") {
		t.Errorf("enable-code call missing:\n%s", calls)
	}
	if strings.Contains(calls, "adb pair") {
		t.Errorf("shortcut paired by itself:\n%s", calls)
	}
	// Help states the prerequisite and the first-pairing limit.
	out, err = runTamk(t, "device", "pair", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--from-connected", "37.0.4", "first pairing", "read on the phone"} {
		if !strings.Contains(out, want) {
			t.Errorf("pair help missing %q:\n%s", want, out)
		}
	}
}

// An adb without mDNS (the exact Termux answer): off a terminal
// the shortcut is a clean error with the manual path, the raw adb
// text never shows, and enable-code never runs.
func TestDevicePairFromConnectedUnsupportedADB(t *testing.T) {
	log := fakeADBScriptMDNS(t,
		"echo 'adb: mdns is not supported by this version of adb.'; exit 1", ":")
	answerWizard(t, "", false)
	_, err := runTamk(t, "device", "pair", "--from-connected")
	if err == nil {
		t.Fatal("--from-connected with an adb without mDNS succeeded")
	}
	for _, want := range []string{"37.0.4", "Pair device with pairing code", "tamk device --connect"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "mdns is not supported by this version") {
		t.Errorf("raw adb error leaked: %v", err)
	}
	calls := adbCalls(t, log)
	if !strings.Contains(calls, "adb mdns check") || strings.Contains(calls, "enable-code") {
		t.Errorf("probe/enable-code calls wrong:\n%s", calls)
	}
}

// On a terminal the same unsupported adb falls back to pairing by
// hand instead of failing the command.
func TestDevicePairFromConnectedFallsBackToManual(t *testing.T) {
	log := fakeADBScriptMDNS(t,
		"echo 'adb: mdns is not supported by this version of adb.'; exit 1", ":")
	answerWizard(t, "192.168.1.154:42169\n123456\n192.168.1.154:43017\n", true)
	out, err := runTamk(t, "device", "pair", "--from-connected")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"That shortcut did not work",
		"37.0.4",
		"Falling back to pairing by hand",
		"Paired. Pairing alone does not connect",
		"Connected to 192.168.1.154:43017",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("fallback output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "mdns is not supported by this version") {
		t.Errorf("raw adb error leaked:\n%s", out)
	}
	calls := adbCalls(t, log)
	if strings.Contains(calls, "enable-code") || strings.Contains(calls, "123456") {
		t.Errorf("fallback calls wrong:\n%s", calls)
	}
}

// Accepting the shortcut inside the guided flow asks the device,
// states the code is still read on the phone, and continues with
// the manual steps; an unsupported adb there falls back the same
// way instead of breaking the guide.
func TestDeviceGuidedPairingCodeShortcut(t *testing.T) {
	log := fakeADBScript(t)
	answerWizard(t, "n\ny\n192.168.1.154:42169\n123456\n192.168.1.154:43017\n", true)
	out, err := runTamk(t, "device", "--connect")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Asked 192.168.1.154:43017",
		"tamk cannot read the code",
		"nothing is paired yet",
		"Step 1 of 2",
		"Paired. Pairing alone does not connect",
		"Step 2 of 2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("guided shortcut output missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(adbCalls(t, log), "adb -s 192.168.1.154:43017 mdns enable-code") {
		t.Errorf("enable-code call missing:\n%s", adbCalls(t, log))
	}

	log = fakeADBScriptMDNS(t,
		"echo 'adb: mdns is not supported by this version of adb.'; exit 1", ":")
	answerWizard(t, "n\ny\n192.168.1.154:42169\n123456\n192.168.1.154:43017\n", true)
	out, err = runTamk(t, "device", "--connect")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"That shortcut did not work",
		"Continuing with pairing by hand below",
		"Step 1 of 2",
		"Paired. Pairing alone does not connect",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("guided fallback output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(adbCalls(t, log), "enable-code") {
		t.Errorf("enable-code ran despite the probe:\n%s", adbCalls(t, log))
	}
}
