package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/TheKingDevs/tamk/internal/usecase"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Rendering for `tamk device`, `tamk device --list` and
// `tamk device methods`. One rule throughout: aligned columns when
// they fit the terminal, stacked labeled blocks when they do not
// (a phone terminal can be 44 columns), instructions on their own
// lines below the data, never glued onto a device row, and no
// color in a pipe.

// deviceStateLabel is the state as the user reads it: adb's raw
// "device" state is "ready" everywhere else in tamk.
func deviceStateLabel(d usecase.DeviceInfo) string {
	if d.Ready() {
		return "ready"
	}
	return d.State
}

// methodShortLabel is the method as a table cell.
func methodShortLabel(m usecase.DeviceMethod) string {
	switch m {
	case usecase.MethodUSB:
		return "USB"
	case usecase.MethodWiFi:
		return "WiFi"
	case usecase.MethodEmulator:
		return "Emulator"
	case usecase.MethodLAN:
		return "LAN"
	case usecase.MethodLocal:
		return "Local"
	default:
		return string(m)
	}
}

// wrapText word-wraps s to width, prefixing every line with
// indent. A single word longer than the line is left whole: a
// command or address split mid-token helps nobody.
func wrapText(s string, width int, indent string) []string {
	if width < 20 {
		width = 20
	}
	avail := width - len(indent)
	if avail < 10 {
		avail = 10
	}
	var lines []string
	line := ""
	for _, word := range wrapTokens(s) {
		switch {
		case line == "":
			line = word
		case len(line)+1+len(word) <= avail:
			line += " " + word
		default:
			lines = append(lines, indent+line)
			line = word
		}
	}
	if line != "" {
		lines = append(lines, indent+line)
	}
	return lines
}

// wrapTokens splits s into words, keeping a single-quoted span
// (a command like 'tamk device --connect') as one token so it is
// never split across lines.
func wrapTokens(s string) []string {
	var tokens []string
	rest := s
	for {
		rest = strings.TrimLeft(rest, " ")
		if rest == "" {
			return tokens
		}
		if rest[0] == '\'' {
			if end := strings.Index(rest[1:], "'"); end >= 0 {
				token := rest[:end+2]
				rest = rest[end+2:]
				// Punctuation right after the quote belongs to
				// the token, not to a line of its own.
				if tail, _, _ := strings.Cut(rest, " "); tail != "" && !strings.ContainsAny(tail, "'") {
					token += tail
					rest = rest[len(tail):]
				}
				tokens = append(tokens, token)
				continue
			}
		}
		word, tail, _ := strings.Cut(rest, " ")
		tokens = append(tokens, word)
		rest = tail
	}
}

func printWrapped(out io.Writer, s string, width int, indent string) {
	for _, line := range wrapText(s, width, indent) {
		fmt.Fprintln(out, line)
	}
}

// labeledLine prints "Label:  value" with the value wrapped under
// itself when it does not fit.
func labeledLine(out io.Writer, label, value string, width int) {
	prefix := fmt.Sprintf("  %-12s ", label+":")
	lines := wrapText(value, width, strings.Repeat(" ", len(prefix)))
	for i, line := range lines {
		if i == 0 {
			fmt.Fprintln(out, prefix+strings.TrimPrefix(line, strings.Repeat(" ", len(prefix))))
		} else {
			fmt.Fprintln(out, line)
		}
	}
}

// renderDeviceList prints the devices as a table when the columns
// fit width and as stacked blocks when they do not. footer adds
// the id-usage lines (the overview replaces them with its own
// next steps).
func renderDeviceList(out io.Writer, devices []usecase.DeviceInfo, platform usecase.DevicePlatform, width int, footer bool) {
	if len(devices) == 0 {
		fmt.Fprintln(out, "Devices: none known or connected")
		fmt.Fprintln(out)
		printWrapped(out, fmt.Sprintf("Recommended on %s: %s.",
			platform.Label(),
			usecase.RecommendedDeviceMethod(platform, usecase.PurposeConnect).Label()), width, "  ")
		if platform == usecase.PlatformTermux {
			printWrapped(out, "Connect this same phone over Wi-Fi: 'tamk device --connect' walks through pairing and connecting.", width, "  ")
		} else {
			printWrapped(out, "Connect by USB ('tamk device --connect --method usb'), start an emulator, or use Wi-Fi ('tamk device --connect' for the guided flow).", width, "  ")
		}
		return
	}
	fmt.Fprintln(out, "Devices:")
	fmt.Fprintln(out)
	if deviceTableFits(devices, width) {
		renderDeviceTable(out, devices, width)
	} else {
		renderDeviceBlocks(out, devices, width)
	}
	if footer {
		fmt.Fprintln(out)
		printWrapped(out, "Use an id anywhere a device is asked for:", width, "")
		fmt.Fprintln(out, "  tamk install --device <id>")
		fmt.Fprintln(out, "  tamk logs --device <id>")
		fmt.Fprintln(out, "  tamk device --remove <id>")
		for _, d := range devices {
			if d.Selected {
				printWrapped(out, "* = default device for 'tamk logs' and 'tamk install --adb'", width, "")
				break
			}
		}
	}
}

// deviceColumns is one device as table cells.
func deviceColumns(d usecase.DeviceInfo) []string {
	marker := " "
	if d.Selected {
		marker = "*"
	}
	id := d.ID
	if id == "" {
		id = "-"
	}
	return []string{marker + " " + id, d.Serial, methodShortLabel(d.Kind), deviceStateLabel(d), d.Model}
}

var deviceHeaders = []string{"ID", "ADDRESS", "METHOD", "STATUS", "NAME"}

func deviceColumnWidths(devices []usecase.DeviceInfo) []int {
	widths := make([]int, len(deviceHeaders))
	for i, h := range deviceHeaders {
		widths[i] = len(h)
	}
	for _, d := range devices {
		for i, cell := range deviceColumns(d) {
			if len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}
	return widths
}

func deviceTableFits(devices []usecase.DeviceInfo, width int) bool {
	total := 2 // leading indent
	for _, w := range deviceColumnWidths(devices) {
		total += w + 2
	}
	return total-2 <= width
}

func renderDeviceTable(out io.Writer, devices []usecase.DeviceInfo, width int) {
	widths := deviceColumnWidths(devices)
	printRow := func(cells []string) {
		var b strings.Builder
		b.WriteString("  ")
		for i, cell := range cells {
			if i == len(cells)-1 {
				b.WriteString(cell)
			} else {
				fmt.Fprintf(&b, "%-*s  ", widths[i], cell)
			}
		}
		fmt.Fprintln(out, strings.TrimRight(b.String(), " "))
	}
	printRow(deviceHeaders)
	sep := make([]string, len(widths))
	for i, w := range widths {
		sep[i] = strings.Repeat("-", w)
	}
	printRow(sep)
	for _, d := range devices {
		printRow(deviceColumns(d))
	}
	// What to do about a device that is not ready goes below the
	// table, one short block per device, never on its row.
	for _, d := range devices {
		if d.Ready() {
			continue
		}
		fmt.Fprintln(out)
		renderDeviceHint(out, d, width)
	}
}

func renderDeviceBlocks(out io.Writer, devices []usecase.DeviceInfo, width int) {
	for i, d := range devices {
		if i > 0 {
			fmt.Fprintln(out, "---")
		}
		marker := " "
		if d.Selected {
			marker = "*"
		}
		id := d.ID
		if id == "" {
			id = "-"
		}
		title := d.Model
		if title == "" {
			title = "device"
		}
		fmt.Fprintf(out, "%s %s  %s\n", marker, id, title)
		labeledLine(out, "Address", d.Serial, width)
		labeledLine(out, "Method", methodShortLabel(d.Kind), width)
		labeledLine(out, "Status", deviceStateLabel(d), width)
		if !d.Ready() {
			renderDeviceHint(out, d, width)
		}
	}
}

// renderDeviceHint is the short next step for a device that is not
// ready, as its own lines.
func renderDeviceHint(out io.Writer, d usecase.DeviceInfo, width int) {
	id := d.ID
	if id == "" {
		id = "-"
	}
	if d.State == "disconnected" {
		printWrapped(out, fmt.Sprintf("%s is known but not connected now (Wi-Fi ports change when wireless debugging restarts).", id), width, "  ")
		fmt.Fprintln(out, "  Reconnect: tamk device --connect")
		fmt.Fprintf(out, "  Remove:    tamk device --remove %s\n", id)
		return
	}
	printWrapped(out, fmt.Sprintf("%s: %s", id, d.StateHint()), width, "  ")
}

// renderDeviceOverview is `tamk device`: system, devices, default
// and next steps as spaced blocks the eye can scan.
func renderDeviceOverview(out io.Writer, status usecase.DeviceStatus, guidance string, width int) {
	fmt.Fprintln(out, "Device status")
	fmt.Fprintln(out)
	labeledLine(out, "System", status.Platform.Label(), width)
	labeledLine(out, "Recommended", status.Recommended.Label(), width)
	if status.ADBFound {
		labeledLine(out, "adb", "found", width)
		if logger.Verbose() && status.ADBPath != "" {
			labeledLine(out, "adb path", status.ADBPath, width)
			if status.ADBVersion != "" {
				printWrapped(out, status.ADBVersion, width, "  ")
			}
		}
	} else {
		labeledLine(out, "adb", "not found", width)
		printWrapped(out, capitalize(guidance)+".", width, "  ")
		printWrapped(out, "Installing still works without adb: 'tamk install' serves the QR page on the local network.", width, "  ")
	}
	fmt.Fprintln(out)
	switch {
	case !status.ADBFound && len(status.Devices) == 0:
		fmt.Fprintln(out, "Devices: none known (state cannot be checked without adb)")
	case !status.ADBFound:
		fmt.Fprintln(out, "Known devices (state unverified without adb):")
		fmt.Fprintln(out)
		if deviceTableFits(status.Devices, width) {
			renderDeviceTable(out, status.Devices, width)
		} else {
			renderDeviceBlocks(out, status.Devices, width)
		}
	case status.ListError != nil:
		printWrapped(out, fmt.Sprintf("Devices: could not list (%v)", status.ListError), width, "")
	default:
		renderDeviceList(out, status.Devices, status.Platform, width, false)
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Default device:")
	if status.Selected == "" {
		printWrapped(out, "none yet (connect once and tamk remembers it)", width, "  ")
	} else {
		label := status.Selected
		for _, d := range status.Devices {
			if d.Serial == status.Selected && d.ID != "" {
				label = fmt.Sprintf("%s  %s", d.ID, d.Serial)
				if d.Model != "" {
					label += "  " + d.Model
				}
			}
		}
		printWrapped(out, label, width, "  ")
		printWrapped(out, "Used by 'tamk logs' and 'tamk install --adb'. Forget it with 'tamk device use --clear'.", width, "  ")
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Next steps:")
	for i, step := range deviceNextSteps(status) {
		first := fmt.Sprintf("  %d. ", i+1)
		lines := wrapText(step, width, strings.Repeat(" ", len(first)))
		for j, line := range lines {
			if j == 0 {
				fmt.Fprintln(out, first+strings.TrimPrefix(line, strings.Repeat(" ", len(first))))
			} else {
				fmt.Fprintln(out, line)
			}
		}
	}
}

// deviceNextSteps is the short numbered path from the current
// state, most useful first.
func deviceNextSteps(status usecase.DeviceStatus) []string {
	var steps []string
	readyID := ""
	for _, d := range status.Devices {
		if d.Ready() && d.ID != "" {
			readyID = d.ID
			break
		}
	}
	switch {
	case readyID != "":
		steps = append(steps,
			fmt.Sprintf("Install to it: 'tamk install --device %s'", readyID),
			fmt.Sprintf("See its logs: 'tamk logs --device %s'", readyID))
	case len(status.Devices) > 0:
		steps = append(steps, "Reconnect it: 'tamk device --connect'")
	default:
		if status.Platform == usecase.PlatformTermux {
			steps = append(steps, "Connect this phone: 'tamk device --connect'")
		} else {
			steps = append(steps, "Connect a device: 'tamk device --connect --method usb'")
		}
	}
	steps = append(steps, "All methods on every system: 'tamk device methods'")
	return steps
}

// renderDeviceMethods is the method x system matrix, sized to fit
// a phone terminal: short platform names, yes/no/install cells,
// the recommended method marked with *.
func renderDeviceMethods(out io.Writer, current usecase.DevicePlatform, width int) {
	printWrapped(out, fmt.Sprintf("Connection methods by system (you are on %s):", current.Label()), width, "")
	fmt.Fprintln(out)
	platforms := usecase.DevicePlatforms
	short := map[usecase.DevicePlatform]string{
		usecase.PlatformLinux:   "Linux",
		usecase.PlatformMacOS:   "macOS",
		usecase.PlatformWindows: "Windows",
		usecase.PlatformTermux:  "Termux",
	}
	header := []string{"METHOD"}
	for _, p := range platforms {
		header = append(header, short[p])
	}
	rows := [][]string{header}
	for _, method := range usecase.DeviceMethods {
		row := []string{string(method)}
		for _, platform := range platforms {
			cell := "no"
			if usecase.DeviceMethodSupport(platform, method, usecase.PurposeConnect).Supported {
				cell = "yes"
			} else if usecase.DeviceMethodSupport(platform, method, usecase.PurposeInstall).Supported {
				cell = "install"
			}
			if usecase.RecommendedDeviceMethod(platform, usecase.PurposeConnect) == method {
				cell += "*"
			}
			row = append(row, cell)
		}
		rows = append(rows, row)
	}
	widths := make([]int, len(header))
	for _, row := range rows {
		for i, cell := range row {
			if len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}
	gap := "  "
	total := 2
	for _, w := range widths {
		total += w + len(gap)
	}
	if total-len(gap) > width {
		gap = " "
	}
	for r, row := range rows {
		var b strings.Builder
		b.WriteString("  ")
		for i, cell := range row {
			if i == len(row)-1 {
				b.WriteString(cell)
			} else {
				fmt.Fprintf(&b, "%-*s%s", widths[i], cell, gap)
			}
		}
		fmt.Fprintln(out, strings.TrimRight(b.String(), " "))
		if r == 0 {
			sep := make([]string, len(widths))
			for i, w := range widths {
				sep[i] = strings.Repeat("-", w)
			}
			var sb strings.Builder
			sb.WriteString("  ")
			for i, s := range sep {
				if i == len(sep)-1 {
					sb.WriteString(s)
				} else {
					fmt.Fprintf(&sb, "%-*s%s", widths[i], s, gap)
				}
			}
			fmt.Fprintln(out, strings.TrimRight(sb.String(), " "))
		}
	}
	fmt.Fprintln(out)
	printWrapped(out, "* = recommended on that system. install = installs without a connection. The Termux column is Termux (Android), on the phone itself.", width, "  ")
	fmt.Fprintln(out)
	for _, method := range usecase.DeviceMethods {
		labeledLine(out, string(method), method.Label(), width)
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Notes:")
	printWrapped(out, "- lan and local install without a connection ('tamk install' QR page; local opens it on the same phone in Termux). Neither can show logs: logs need usb, wifi, emulator, or the app's log file (--method local --source file).", width, "  ")
	printWrapped(out, "- wifi pairs once on Android 11+ (wireless debugging); the pairing port and the connect port differ.", width, "  ")
	printWrapped(out, fmt.Sprintf("- Recommended on %s: connect/logs by %s, install by %s.",
		current.Label(),
		usecase.RecommendedDeviceMethod(current, usecase.PurposeConnect),
		usecase.RecommendedDeviceMethod(current, usecase.PurposeInstall)), width, "  ")
}
