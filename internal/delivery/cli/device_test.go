package cli

import (
	"bytes"
	"context"
	"path/filepath"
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
	err := cmd.ExecuteContext(context.Background())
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
	out, err := runTamk(t, "device", "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"System:", "Recommended method", "adb: not found", "tamk install"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output missing %q:\n%s", want, out)
		}
	}
	// list, unlike status, cannot fulfill its job without adb.
	if _, err := runTamk(t, "device", "list"); err == nil ||
		!strings.Contains(err.Error(), "adb was not found") {
		t.Errorf("device list without adb error = %v", err)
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
	_, err := runTamk(t, "device", "connect", "--method", "local")
	if err == nil || !strings.Contains(err.Error(), "not supported") ||
		!strings.Contains(err.Error(), "Recommended") {
		t.Errorf("connect --method local error = %v", err)
	}
	_, err = runTamk(t, "device", "connect", "--method", "lan")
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
	_, err := runTamk(t, "device", "connect", "192.168.0.999:37123")
	if err == nil {
		t.Fatal("connect to invalid endpoint succeeded")
	}
	if !strings.Contains(err.Error(), "adb was not found") &&
		!strings.Contains(err.Error(), "invalid") {
		t.Errorf("connect invalid endpoint error = %v", err)
	}
}
