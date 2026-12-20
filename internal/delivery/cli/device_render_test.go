package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/usecase"
)

func renderFixtureDevices() []usecase.DeviceInfo {
	return []usecase.DeviceInfo{
		{ID: "1", Serial: "192.168.1.154:43017", Kind: usecase.MethodWiFi,
			State: "disconnected", Model: "RMX3938", Selected: true, Known: true},
		{ID: "2", Serial: "emulator-5554", Kind: usecase.MethodEmulator,
			State: "device", Model: "sdk gphone64", Known: true},
	}
}

func assertLinesFit(t *testing.T, out string, width int) {
	t.Helper()
	if strings.Contains(out, "\x1b[") {
		t.Errorf("output carries ANSI color:\n%q", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if len(line) > width {
			t.Errorf("line wider than %d columns (%d): %q\nfull output:\n%s", width, len(line), line, out)
		}
	}
}

// Wide terminal: one aligned table with header and separator, the
// hint and the id instructions on their own lines below.
func TestRenderDeviceListTable(t *testing.T) {
	var buf bytes.Buffer
	renderDeviceList(&buf, renderFixtureDevices(), usecase.PlatformTermux, 100, true)
	out := buf.String()
	for _, want := range []string{
		"Devices:", "ID", "ADDRESS", "METHOD", "STATUS", "NAME",
		"* 1", "192.168.1.154:43017", "WiFi", "disconnected", "RMX3938",
		"Reconnect: tamk device --connect",
		"Remove:    tamk device --remove 1",
		"tamk install --device <id>", "* = default device",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("table output missing %q:\n%s", want, out)
		}
	}
	// The instruction must not be glued onto the device row.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "192.168.1.154") && strings.Contains(line, "reconnect") {
			t.Errorf("hint glued to device row: %q", line)
		}
	}
	assertLinesFit(t, out, 100)
}

// Phone-width terminal (44 columns): stacked labeled blocks with
// a separator between devices, nothing wider than the screen.
func TestRenderDeviceListNarrow(t *testing.T) {
	var buf bytes.Buffer
	renderDeviceList(&buf, renderFixtureDevices(), usecase.PlatformTermux, 44, true)
	out := buf.String()
	for _, want := range []string{
		"* 1  RMX3938", "Address:", "192.168.1.154:43017",
		"Method:", "WiFi", "Status:", "disconnected", "---",
		"2  sdk gphone64", "ready",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("narrow output missing %q:\n%s", want, out)
		}
	}
	assertLinesFit(t, out, 44)
}

func TestRenderDeviceListEmpty(t *testing.T) {
	var buf bytes.Buffer
	renderDeviceList(&buf, nil, usecase.PlatformTermux, 44, true)
	out := buf.String()
	if !strings.Contains(out, "none known") || !strings.Contains(out, "tamk device --connect") {
		t.Errorf("empty output:\n%s", out)
	}
	assertLinesFit(t, out, 44)
}

// The overview is spaced blocks: system, devices, default, next
// steps, scannable at phone width.
func TestRenderDeviceOverviewNarrow(t *testing.T) {
	status := usecase.DeviceStatus{
		Platform:    usecase.PlatformTermux,
		ADBFound:    true,
		Devices:     renderFixtureDevices(),
		Selected:    "192.168.1.154:43017",
		Recommended: usecase.MethodWiFi,
	}
	var buf bytes.Buffer
	renderDeviceOverview(&buf, status, "", 44)
	out := buf.String()
	for _, want := range []string{
		"Device status", "System:", "Termux (Android)",
		"Recommended:", "adb:", "found",
		"Devices:", "Default device:", "Next steps:",
		"tamk device methods",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("overview missing %q:\n%s", want, out)
		}
	}
	assertLinesFit(t, out, 44)
}

func TestRenderDeviceMethodsNarrow(t *testing.T) {
	var buf bytes.Buffer
	renderDeviceMethods(&buf, usecase.PlatformTermux, 44)
	out := buf.String()
	for _, want := range []string{"METHOD", "Linux", "Termux", "wifi", "yes*", "recommended"} {
		if !strings.Contains(out, want) {
			t.Errorf("methods output missing %q:\n%s", want, out)
		}
	}
	assertLinesFit(t, out, 44)
}
