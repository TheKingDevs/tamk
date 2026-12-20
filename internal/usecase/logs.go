package usecase

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// App logs for the installed app: `tamk logs`.
//
// What Android allows without root, and what this implements:
//
//   - adb (USB, emulator, or Wi-Fi including wireless debugging to
//     the same phone): full logcat. Lines are filtered to the app
//     by pid (learned from pidof, ActivityManager start lines and
//     the TamkLog ready line), so the stream follows restarts and
//     keeps the AndroidRuntime crash block, whose pid is already
//     dead when the stack prints.
//   - The app's own log file (logs/app.log in its external files
//     directory, written by the generated TamkLog): read through
//     adb, or directly when the platform lets this process read it.
//   - Same phone, Termux, no adb: Android isolates logcat by uid
//     since 4.1, so a Termux process can only read its own logs,
//     never the app's, and scoped storage normally blocks reading
//     another app's Android/data directory too. When neither path
//     works the command says so and names the way that does:
//     wireless debugging paired to the same phone, then
//     `tamk device pair`/`connect`, after which plain `tamk logs`
//     reuses the remembered connection.

type LogLevel int

const (
	LogVerbose LogLevel = iota
	LogDebug
	LogInfo
	LogWarn
	LogError
	LogFatal
)

func (l LogLevel) Char() byte {
	switch l {
	case LogVerbose:
		return 'V'
	case LogDebug:
		return 'D'
	case LogInfo:
		return 'I'
	case LogWarn:
		return 'W'
	case LogError:
		return 'E'
	default:
		return 'F'
	}
}

func ParseLogLevel(s string) (LogLevel, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "v", "verbose":
		return LogVerbose, nil
	case "d", "debug":
		return LogDebug, nil
	case "i", "info", "":
		return LogInfo, nil
	case "w", "warn", "warning":
		return LogWarn, nil
	case "e", "error":
		return LogError, nil
	case "f", "fatal":
		return LogFatal, nil
	default:
		return LogInfo, fmt.Errorf("unknown log level %q (valid: v, d, i, w, e)", s)
	}
}

// LogEntry is one parsed logcat threadtime line.
type LogEntry struct {
	Time    string // HH:MM:SS.mmm
	PID     int
	TID     int
	Level   LogLevel
	Tag     string
	Message string
	Raw     string
}

// threadtime: "12-19 14:02:11.123  1234  1234 I tamk: [app] started"
// Tag may contain spaces; the first ": " after the level ends it.
var logcatLineRe = regexp.MustCompile(
	`^\d{2}-\d{2} (\d{2}:\d{2}:\d{2}\.\d{3})\s+(\d+)\s+(\d+) ([VDIWEF]) (.*?): (.*)$`)

func ParseLogcatLine(line string) (LogEntry, bool) {
	m := logcatLineRe.FindStringSubmatch(line)
	if m == nil {
		return LogEntry{}, false
	}
	pid, _ := strconv.Atoi(m[2])
	tid, _ := strconv.Atoi(m[3])
	level, _ := ParseLogLevel(m[4])
	return LogEntry{
		Time: m[1], PID: pid, TID: tid, Level: level,
		Tag: strings.TrimSpace(m[5]), Message: m[6], Raw: line,
	}, true
}

// TamkLog file lines: "2026-12-19 14:02:11.123 I [app] started"
var logFileLineRe = regexp.MustCompile(
	`^\d{4}-\d{2}-\d{2} (\d{2}:\d{2}:\d{2}\.\d{3}) ([VDIWEF]) (.*)$`)

func ParseLogFileLine(line string) (LogEntry, bool) {
	m := logFileLineRe.FindStringSubmatch(line)
	if m == nil {
		return LogEntry{}, false
	}
	level, _ := ParseLogLevel(m[2])
	return LogEntry{
		Time: m[1], Level: level, Tag: "tamk", Message: m[3], Raw: line,
	}, true
}

var (
	startProcRe = regexp.MustCompile(`Start proc (\d+):([A-Za-z0-9_.]+)`)
	procDiedRe  = regexp.MustCompile(`Process ([A-Za-z0-9_.]+) \(pid (\d+)\) has died`)
	crashProcRe = regexp.MustCompile(`^Process: ([A-Za-z0-9_.]+), PID: (\d+)`)
)

// LogFilter decides which logcat lines belong to the app. It learns
// pids as the app starts and restarts, and keeps the whole
// AndroidRuntime crash block for the package even though the pid is
// dead by the time the stack prints.
//
// By default only the app's own lines show: the structured "tamk"
// tag the templates and runtime emit, plus the crash block. The
// app process also carries framework noise (view, window and
// graphics chatter at info level) and the system logs about the
// package from other processes; mixing those in buries the app's
// lines, so they appear only with All (--all), which widens the
// filter to every line from the app's pid plus system lines that
// name the package. An explicit Tag always shows that tag from the
// app's pid, in either mode.
type LogFilter struct {
	Package  string
	MinLevel LogLevel
	Tag      string
	All      bool

	mu sync.Mutex
	// pids this app has run as; kept after death so the crash
	// block and death lines still attribute correctly.
	pids map[int]bool
	// Crash blocks are tracked by pid, not by position: logcat
	// interleaves other processes' lines inside a stack trace,
	// and a position-based state machine loses the rest of the
	// block at the first foreign line.
	pendingCrash map[int]LogEntry // FATAL header waiting for its Process line
	crashPIDs    map[int]bool     // pids inside this app's crash block
	foreignPIDs  map[int]bool     // pids inside another app's crash block
}

func NewLogFilter(packageName string, minLevel LogLevel, tag string) *LogFilter {
	return &LogFilter{
		Package: packageName, MinLevel: minLevel, Tag: tag,
		pids:         map[int]bool{},
		pendingCrash: map[int]LogEntry{},
		crashPIDs:    map[int]bool{},
		foreignPIDs:  map[int]bool{},
	}
}

func (f *LogFilter) AddPID(pid int) {
	if pid <= 0 {
		return
	}
	f.mu.Lock()
	f.pids[pid] = true
	f.mu.Unlock()
}

// Accept returns the entries to print for one input line: usually
// zero or one, two when a buffered crash header is confirmed as
// this app's.
func (f *LogFilter) Accept(e LogEntry) []LogEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.learnPID(e)

	if e.Tag == "AndroidRuntime" {
		return f.acceptCrashLine(e)
	}
	// Non-runtime lines do not end a crash block: logcat
	// interleaves them inside stack traces.

	if e.Level < f.MinLevel {
		return nil
	}
	if f.Tag != "" && e.Tag != f.Tag {
		return nil
	}
	// The TamkLog ready line names the package; learnPID already
	// recorded its pid, so it passes the pid check below on the
	// next line. This line itself must show too, in either mode.
	if e.Tag == "tamk" && strings.Contains(e.Message, "("+f.Package+")") {
		return []LogEntry{e}
	}
	if !f.All && f.Tag == "" {
		// App-only default: the app's own structured lines. The
		// crash block is handled above; everything else from the
		// process or the system is noise until --all asks for it.
		if e.Tag == "tamk" && f.pids[e.PID] {
			return []LogEntry{e}
		}
		return nil
	}
	if f.pids[e.PID] {
		return []LogEntry{e}
	}
	if !f.All {
		return nil
	}
	// System lines about the app: start, death, ANR, tombstone.
	switch e.Tag {
	case "ActivityManager", "ActivityTaskManager", "DEBUG", "libc":
		if strings.Contains(e.Message, f.Package) {
			return []LogEntry{e}
		}
	}
	return nil
}

func (f *LogFilter) learnPID(e LogEntry) {
	if m := startProcRe.FindStringSubmatch(e.Message); m != nil && m[2] == f.Package {
		if pid, err := strconv.Atoi(m[1]); err == nil {
			f.pids[pid] = true
		}
	}
	if m := procDiedRe.FindStringSubmatch(e.Message); m != nil && m[1] == f.Package {
		if pid, err := strconv.Atoi(m[2]); err == nil {
			f.pids[pid] = true
		}
	}
	if e.Tag == "tamk" && strings.Contains(e.Message, "("+f.Package+")") {
		f.pids[e.PID] = true
	}
}

func (f *LogFilter) acceptCrashLine(e LogEntry) []LogEntry {
	// --tag names one tag only; the crash block is AndroidRuntime
	// and obeys the same rule as every other line.
	tagOK := f.Tag == "" || f.Tag == "AndroidRuntime"
	if strings.HasPrefix(e.Message, "FATAL EXCEPTION") {
		f.pendingCrash[e.PID] = e
		delete(f.crashPIDs, e.PID)
		delete(f.foreignPIDs, e.PID)
		return nil
	}
	if m := crashProcRe.FindStringSubmatch(e.Message); m != nil {
		header, hadHeader := f.pendingCrash[e.PID]
		delete(f.pendingCrash, e.PID)
		if m[1] == f.Package {
			if pid, err := strconv.Atoi(m[2]); err == nil {
				f.pids[pid] = true
			}
			f.crashPIDs[e.PID] = true
			delete(f.foreignPIDs, e.PID)
			if !tagOK || e.Level < f.MinLevel {
				return nil
			}
			if hadHeader {
				return []LogEntry{header, e}
			}
			return []LogEntry{e}
		}
		f.foreignPIDs[e.PID] = true
		delete(f.crashPIDs, e.PID)
		return nil
	}
	if f.crashPIDs[e.PID] {
		if !tagOK || e.Level < f.MinLevel {
			return nil
		}
		return []LogEntry{e}
	}
	if f.foreignPIDs[e.PID] {
		return nil
	}
	// Runtime lines outside a crash block (VM shutdown notices and
	// the like) belong to the app only by pid, and are system
	// noise in the app-only default unless --all or an explicit
	// --tag AndroidRuntime asks for them.
	if f.pids[e.PID] && e.Level >= f.MinLevel && (f.All || f.Tag == "AndroidRuntime") {
		return []LogEntry{e}
	}
	return nil
}

var (
	logBearerRe   = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+`)
	logSecretRe   = regexp.MustCompile(`(?i)(password|passwd|pwd|token|secret|api[-_]?key|authorization|cookie)(\s*[:=]\s*)\S+`)
	logURLQueryRe = regexp.MustCompile(`(https?://[^\s?#]+)[?#]\S*`)
)

// sanitizeLogMessage redacts secrets from a line before it is
// shown. The app's own logger already sanitizes its lines; this
// covers the rest (--all system lines, crash stacks, other tags),
// so a token never reaches the terminal just because the filter
// widened.
func sanitizeLogMessage(message string) string {
	message = logBearerRe.ReplaceAllString(message, "${1}***")
	message = logSecretRe.ReplaceAllString(message, "${1}${2}***")
	message = logURLQueryRe.ReplaceAllString(message, "${1}")
	return message
}

// FormatLogEntry renders one entry for the terminal:
// "14:02:11.123 I tamk         [app] started"
func FormatLogEntry(e LogEntry, color bool) string {
	tag := e.Tag
	if len(tag) > 16 {
		tag = tag[:16]
	}
	line := fmt.Sprintf("%s %c %-16s %s", e.Time, e.Level.Char(), tag, sanitizeLogMessage(e.Message))
	if !color {
		return line
	}
	code := ""
	switch e.Level {
	case LogError, LogFatal:
		code = "\x1b[31m"
	case LogWarn:
		code = "\x1b[33m"
	case LogInfo:
		code = "\x1b[32m"
	default:
		code = "\x1b[90m"
	}
	return code + line + "\x1b[0m"
}

// LogsOptions is one `tamk logs` invocation.
type LogsOptions struct {
	Package string
	// Device is a known-device id, an adb serial or a Wi-Fi
	// host:port. Empty means the
	// remembered device ('tamk device --connect' / 'use'), else the
	// only ready device.
	Device string
	// Method optionally pins how the device is reached: usb, wifi,
	// emulator, or local (same phone, log file only). lan cannot
	// log and is reported as such, with the recommended method.
	Method   string
	Source   string // auto, logcat, file
	MinLevel LogLevel
	Tag      string
	All      bool // widen beyond the app's own lines to the whole process and system lines about the package
	Lines    int  // recent lines to show first; 0 = none
	Follow   bool // keep streaming until interrupted
	Clear    bool // clear the buffer/file first
	Out      io.Writer
	Color    bool
}

type LogsUseCase struct {
	cfg     *config.Config
	devices *DeviceUseCase
}

func NewLogsUseCase(cfg *config.Config) *LogsUseCase {
	return &LogsUseCase{cfg: cfg, devices: NewDeviceUseCase(cfg)}
}

// appLogFileDevicePath is where the generated logger writes on the
// device. The file name is neutral: the distribution package and
// the app's external files directory must not label the tool.
func appLogFileDevicePath(packageName string) string {
	return "/sdcard/Android/data/" + packageName + "/files/logs/app.log"
}

// legacyAppLogFileDevicePath is the pre-rename log file location,
// still read so logs from an installed older build stay reachable.
func legacyAppLogFileDevicePath(packageName string) string {
	return "/sdcard/Android/data/" + packageName + "/files/logs/tamk.log"
}

// appLogFileLocalPaths are the same file seen from a process on the
// phone itself (Termux), when scoped storage lets it be read.
func appLogFileLocalPaths(packageName string) []string {
	var paths []string
	// Current name first, legacy name after: an installed older
	// build's log file stays readable until the app is rebuilt.
	for _, name := range []string{"app.log", "tamk.log"} {
		rel := filepath.Join("Android", "data", packageName, "files", "logs", name)
		paths = append(paths, filepath.Join("/storage/emulated/0", rel))
		if ext := os.Getenv("EXTERNAL_STORAGE"); ext != "" {
			paths = append(paths, filepath.Join(ext, rel))
		}
		if home, err := os.UserHomeDir(); err == nil {
			paths = append(paths, filepath.Join(home, "storage", "shared", rel))
		}
	}
	return paths
}

func (uc *LogsUseCase) onAndroid() bool {
	return uc.devices.Platform() == PlatformTermux || os.Getenv("ANDROID_ROOT") != ""
}

func (uc *LogsUseCase) adbOutput(ctx context.Context, adb, serial string, args ...string) (string, error) {
	full := []string{}
	if serial != "" {
		full = append(full, "-s", serial)
	}
	full = append(full, args...)
	out, err := exec.CommandContext(ctx, adb, full...).CombinedOutput() // #nosec G204 -- adb resolved by the device resolver, fixed argv
	return string(out), err
}

// logPackageRe is the shell-safe package shape: the name reaches
// `adb shell` command lines (pm path, pidof, the log file path),
// where adb joins argv into one shell string, so anything outside
// a plain dotted identifier is refused before it can break out.
var logPackageRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)*$`)

// Run executes the logs command.
func (uc *LogsUseCase) Run(ctx context.Context, opts LogsOptions) error {
	if !logPackageRe.MatchString(opts.Package) {
		return fmt.Errorf("invalid package name %q", opts.Package)
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	source := opts.Source
	if source == "" {
		source = "auto"
	}
	method, err := ParseDeviceMethod(opts.Method)
	if err != nil {
		return err
	}
	// A method that cannot log here fails before anything else,
	// naming the method to use and the recommended one. local is
	// the same-phone log file; lan is install-only.
	if err := uc.devices.CheckMethod(method, PurposeLogs); err != nil {
		return err
	}
	if method == MethodLocal {
		if opts.Device != "" {
			return fmt.Errorf("--method local reads the log file on this same phone and takes no --device; drop one of them (for a connected device use --method wifi, usb or emulator)")
		}
		if source == "logcat" {
			return fmt.Errorf("--method local cannot read logcat: Android isolates it by uid, so this process only sees its own logs. Use --source file for the app's log file, or Wi-Fi ('tamk device --connect <host:port>' after pairing) for full logs")
		}
		if path := readableLocalLogFile(opts.Package); path != "" {
			return uc.runLocalFile(ctx, opts, path)
		}
		return fmt.Errorf("the log file of %s is not readable from here (%s): scoped storage normally blocks another app's files. The reliable path on this same phone is Wi-Fi: pair once with 'tamk device pair <host:port>', connect with 'tamk device --connect <host:port>', then 'tamk logs' reuses that connection",
			opts.Package, strings.Join(appLogFileLocalPaths(opts.Package), ", "))
	}

	adb := uc.devices.ADBPath()
	if adb == "" {
		if source == "file" || source == "auto" {
			if path := readableLocalLogFile(opts.Package); path != "" {
				return uc.runLocalFile(ctx, opts, path)
			}
		}
		if source == "file" {
			return fmt.Errorf("could not read the log file of %s: none of the local paths is readable from here (%s), and adb was not found to read it from the device either. On the same phone, scoped storage normally blocks another app's files; pair wireless debugging once ('tamk device pair <host:port>'), connect ('tamk device --connect <host:port>'), or drop --source file to read logcat. To get adb on %s: %s",
				opts.Package, strings.Join(appLogFileLocalPaths(opts.Package), ", "), uc.devices.Platform().Label(), uc.devices.ADBInstallGuidance())
		}
		if uc.onAndroid() {
			return fmt.Errorf("adb was not found and the log file of %s is not readable from here: Android isolates logcat by uid, so Termux cannot read the app's logs directly.\nInstall adb in Termux ('pkg install android-tools'), pair wireless debugging to this same phone once ('tamk device pair <host:port>'), then 'tamk device --connect <host:port>' and 'tamk logs'", opts.Package)
		}
		return fmt.Errorf("adb was not found, so there is no way to reach %s from %s: %s. Then connect a device ('tamk device --connect --method usb', or Wi-Fi with 'tamk device --connect <host:port>') or start an emulator",
			opts.Package, uc.devices.Platform().Label(), uc.devices.ADBInstallGuidance())
	}

	// One resolver for every command: explicit --device (connecting
	// a Wi-Fi address first, with bounded retries), else the
	// remembered device, else the only ready one.
	serial, err := uc.devices.Resolve(ctx, opts.Device, method, PurposeLogs, opts.Out)
	if err != nil {
		// Same-phone fallback, only when the user did not name a
		// device or method: the log file may be readable even with
		// no adb target, on older Android or with storage access
		// granted. An explicit target that failed is reported, not
		// silently swapped for a local file.
		if source != "logcat" && opts.Device == "" && method == "" {
			if path := readableLocalLogFile(opts.Package); path != "" {
				return uc.runLocalFile(ctx, opts, path)
			}
		}
		var noDevice *NoDeviceError
		if errors.As(err, &noDevice) {
			noDevice.Package = opts.Package
		}
		if source == "file" {
			return fmt.Errorf("could not read the log file of %s: it is not readable locally (%s) and no device could be reached to read %s from it: %w", opts.Package, strings.Join(appLogFileLocalPaths(opts.Package), ", "), appLogFileDevicePath(opts.Package), err)
		}
		return err
	}

	// The app must be installed; an empty stream with no
	// explanation is the failure mode this check exists to avoid.
	if out, err := uc.adbOutput(ctx, adb, serial, "shell", "pm", "path", opts.Package); err != nil || !strings.Contains(out, "package:") {
		return fmt.Errorf("%s is not installed on %s: build and install it first ('tamk build', then 'tamk install --adb' or the QR page from 'tamk install'), then run 'tamk logs' again", opts.Package, serial)
	}

	if source == "file" {
		return uc.runDeviceFile(ctx, opts, adb, serial)
	}
	return uc.runLogcat(ctx, opts, adb, serial)
}

func readableLocalLogFile(packageName string) string {
	for _, path := range appLogFileLocalPaths(packageName) {
		if f, err := os.Open(path); err == nil { // #nosec G304 -- fixed app log path derived from the package name
			_ = f.Close() // readability probe, nothing written
			return path
		}
	}
	return ""
}

func (uc *LogsUseCase) runLogcat(ctx context.Context, opts LogsOptions, adb, serial string) error {
	filter := NewLogFilter(opts.Package, opts.MinLevel, opts.Tag)
	filter.All = opts.All
	if pid := uc.appPID(ctx, adb, serial, opts.Package); pid > 0 {
		filter.AddPID(pid)
	} else if opts.Follow {
		logger.Info(fmt.Sprintf("%s is not running on %s yet; waiting for its logs (open the app)", opts.Package, serial))
	}

	if opts.Clear {
		if _, err := uc.adbOutput(ctx, adb, serial, "logcat", "-b", "all", "-c"); err != nil {
			return fmt.Errorf("clearing the log buffer failed: %w", err)
		}
		logger.Info("Log buffer cleared")
		if !opts.Follow {
			return nil
		}
	} else if opts.Lines > 0 {
		uc.dumpRecent(ctx, opts, adb, serial, filter)
	}

	if !opts.Follow {
		return nil
	}
	logger.Info(fmt.Sprintf("Following %s on %s (Ctrl+C to stop)", opts.Package, serial))

	// Keep learning pids: the app may start or restart while we
	// follow, and its first lines can race the ActivityManager
	// start line the filter learns from.
	pidCtx, stopPIDs := context.WithCancel(ctx)
	defer stopPIDs()
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pidCtx.Done():
				return
			case <-ticker.C:
				if pid := uc.appPID(pidCtx, adb, serial, opts.Package); pid > 0 {
					filter.AddPID(pid)
				}
			}
		}
	}()

	return uc.stream(ctx, opts, adb, serial,
		[]string{"logcat", "-v", "threadtime", "-T", "1"},
		func(line string) {
			entry, ok := ParseLogcatLine(line)
			if !ok {
				return
			}
			for _, show := range filter.Accept(entry) {
				fmt.Fprintln(opts.Out, FormatLogEntry(show, opts.Color))
			}
		})
}

func (uc *LogsUseCase) dumpRecent(ctx context.Context, opts LogsOptions, adb, serial string, filter *LogFilter) {
	out, err := uc.adbOutput(ctx, adb, serial, "logcat", "-d", "-v", "threadtime", "-t", "4000")
	if err != nil {
		return
	}
	var shown []LogEntry
	for _, line := range strings.Split(out, "\n") {
		entry, ok := ParseLogcatLine(line)
		if !ok {
			continue
		}
		shown = append(shown, filter.Accept(entry)...)
	}
	if len(shown) > opts.Lines {
		shown = shown[len(shown)-opts.Lines:]
	}
	for _, entry := range shown {
		fmt.Fprintln(opts.Out, FormatLogEntry(entry, opts.Color))
	}
	if len(shown) == 0 {
		logger.Info(fmt.Sprintf("No recent logs for %s in the buffer", opts.Package))
	}
}

func (uc *LogsUseCase) appPID(ctx context.Context, adb, serial, packageName string) int {
	out, err := uc.adbOutput(ctx, adb, serial, "shell", "pidof", packageName)
	if err != nil {
		return 0
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) == 0 {
		return 0
	}
	pid, _ := strconv.Atoi(fields[0])
	return pid
}

func (uc *LogsUseCase) runDeviceFile(ctx context.Context, opts LogsOptions, adb, serial string) error {
	path := appLogFileDevicePath(opts.Package)
	if opts.Clear {
		// Truncate through the device shell; the app appends.
		if _, err := uc.adbOutput(ctx, adb, serial, "shell", ": > "+path); err != nil {
			return fmt.Errorf("clearing %s failed: %w", path, err)
		}
		logger.Info("App log file cleared")
		if !opts.Follow {
			return nil
		}
	}
	if out, err := uc.adbOutput(ctx, adb, serial, "shell", "ls", path); err != nil || !strings.Contains(out, "app.log") {
		cause := strings.TrimSpace(out)
		if err != nil && cause == "" {
			cause = err.Error()
		}
		legacy := legacyAppLogFileDevicePath(opts.Package)
		if out, err := uc.adbOutput(ctx, adb, serial, "shell", "ls", legacy); err == nil && strings.Contains(out, "tamk.log") {
			path = legacy
		} else {
			legacyCause := strings.TrimSpace(out)
			if err != nil && legacyCause == "" {
				legacyCause = err.Error()
			}
			return fmt.Errorf("no log file for %s on %s: tried %s (%s) and the legacy %s (%s). Open the app once (built with the current tamk) so it creates the file, then retry; 'tamk logs' without --source file reads logcat instead", opts.Package, serial, path, cause, legacy, legacyCause)
		}
	}
	printLine := func(line string) {
		entry, ok := ParseLogFileLine(line)
		if !ok || entry.Level < opts.MinLevel {
			return
		}
		if opts.Tag != "" && !strings.Contains(entry.Message, "["+opts.Tag+"]") {
			return
		}
		fmt.Fprintln(opts.Out, FormatLogEntry(entry, opts.Color))
	}
	if opts.Lines > 0 && !opts.Clear {
		out, err := uc.adbOutput(ctx, adb, serial, "shell", "tail", "-n", strconv.Itoa(opts.Lines), path)
		if err == nil {
			for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
				if line != "" {
					printLine(line)
				}
			}
		}
	}
	if !opts.Follow {
		return nil
	}
	logger.Info(fmt.Sprintf("Following %s log file on %s (Ctrl+C to stop)", opts.Package, serial))
	return uc.stream(ctx, opts, adb, serial,
		[]string{"shell", "tail", "-F", "-n", "0", path}, printLine)
}

// stream runs one adb command and feeds its stdout lines to handle
// until the context ends (Ctrl+C) or the command exits.
func (uc *LogsUseCase) stream(ctx context.Context, opts LogsOptions, adb, serial string, args []string, handle func(string)) error {
	full := append([]string{"-s", serial}, args...)
	cmd := exec.CommandContext(ctx, adb, full...) // #nosec G204 -- adb resolved by the device resolver, fixed argv
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting adb %s failed: %w", strings.Join(args, " "), err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		handle(scanner.Text())
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil // interrupted by the user: a clean stop
	}
	if err != nil {
		return fmt.Errorf("adb %s ended: %w (device disconnected?)", strings.Join(args, " "), err)
	}
	return nil
}

func (uc *LogsUseCase) runLocalFile(ctx context.Context, opts LogsOptions, path string) error {
	if opts.Clear {
		if err := os.Truncate(path, 0); err != nil {
			return fmt.Errorf("clearing %s failed: %w", path, err)
		}
		logger.Info("App log file cleared")
		if !opts.Follow {
			return nil
		}
	}
	printLine := func(line string) {
		entry, ok := ParseLogFileLine(line)
		if !ok || entry.Level < opts.MinLevel {
			return
		}
		if opts.Tag != "" && !strings.Contains(entry.Message, "["+opts.Tag+"]") {
			return
		}
		fmt.Fprintln(opts.Out, FormatLogEntry(entry, opts.Color))
	}
	data, err := os.ReadFile(path) // #nosec G304 -- fixed app log path derived from the package name
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if opts.Lines > 0 && len(lines) > opts.Lines {
		lines = lines[len(lines)-opts.Lines:]
	}
	offset := int64(len(data))
	if !opts.Clear {
		for _, line := range lines {
			if line != "" {
				printLine(line)
			}
		}
	}
	if !opts.Follow {
		return nil
	}
	logger.Info(fmt.Sprintf("Following %s log file (Ctrl+C to stop)", opts.Package))
	var partial string
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(500 * time.Millisecond):
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.Size() < offset {
			offset = 0 // rotated or truncated: start over
			partial = ""
		}
		if info.Size() == offset {
			continue
		}
		f, err := os.Open(path) // #nosec G304 -- fixed app log path derived from the package name
		if err != nil {
			continue
		}
		if _, err := f.Seek(offset, io.SeekStart); err == nil {
			chunk, _ := io.ReadAll(f)
			offset += int64(len(chunk))
			text := partial + string(chunk)
			parts := strings.Split(text, "\n")
			partial = parts[len(parts)-1]
			for _, line := range parts[:len(parts)-1] {
				if line != "" {
					printLine(line)
				}
			}
		}
		_ = f.Close() // read-only tail, close error is not actionable
	}
}
