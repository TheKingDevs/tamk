package usecase

import (
	"strings"
	"testing"
)

func entry(t *testing.T, line string) LogEntry {
	t.Helper()
	e, ok := ParseLogcatLine(line)
	if !ok {
		t.Fatalf("ParseLogcatLine(%q) failed", line)
	}
	return e
}

func TestParseLogcatLine(t *testing.T) {
	e := entry(t, "12-19 14:02:11.123  1234  1250 I tamk: [app] started")
	if e.Time != "14:02:11.123" || e.PID != 1234 || e.TID != 1250 ||
		e.Level != LogInfo || e.Tag != "tamk" || e.Message != "[app] started" {
		t.Errorf("entry = %+v", e)
	}
	// Tags with spaces and messages with colons survive.
	e = entry(t, "12-19 14:02:11.123  999  999 E AndroidRuntime: FATAL EXCEPTION: main")
	if e.Tag != "AndroidRuntime" || e.Message != "FATAL EXCEPTION: main" {
		t.Errorf("entry = %+v", e)
	}
	if _, ok := ParseLogcatLine("--------- beginning of main"); ok {
		t.Error("buffer banner must not parse as an entry")
	}
	if _, ok := ParseLogcatLine(""); ok {
		t.Error("empty line must not parse")
	}
}

func TestParseLogFileLine(t *testing.T) {
	e, ok := ParseLogFileLine("2026-12-19 14:02:11.123 W [web] load error https://example.com/x: net::ERR")
	if !ok || e.Level != LogWarn || e.Tag != "tamk" ||
		!strings.HasPrefix(e.Message, "[web] load error") {
		t.Errorf("entry = %+v ok=%v", e, ok)
	}
	if _, ok := ParseLogFileLine("garbage"); ok {
		t.Error("garbage must not parse")
	}
}

func TestLogFilterByPIDAndLevel(t *testing.T) {
	// Default is app-only: system lines about the package teach
	// the filter the pid but do not show; the app's own lines do.
	f := NewLogFilter("com.example.app", LogInfo, "")
	if got := f.Accept(entry(t, "12-19 14:02:10.000  1000  1000 I ActivityManager: Start proc 4242:com.example.app/u0a123 for activity")); len(got) != 0 {
		t.Fatalf("start line shown by default = %v, want 0 (system noise)", got)
	}
	if got := f.Accept(entry(t, "12-19 14:02:10.100  4242  4242 I tamk: [app] log capture ready (com.example.app)")); len(got) != 1 {
		t.Errorf("ready line shown = %v, want 1", got)
	}
	if got := f.Accept(entry(t, "12-19 14:02:10.200  4242  4242 I tamk: [app] started")); len(got) != 1 {
		t.Errorf("app line shown = %v, want 1", got)
	}
	// Framework chatter from the app's own process is noise too.
	if got := f.Accept(entry(t, "12-19 14:02:10.250  4242  4242 I ViewRootImpl: Relayout returned: viewVisibility=0")); len(got) != 0 {
		t.Errorf("framework line shown by default = %v, want 0", got)
	}
	// Another app's tamk tag and pid stay out.
	if got := f.Accept(entry(t, "12-19 14:02:10.300  5555  5555 I tamk: [app] started")); len(got) != 0 {
		t.Errorf("foreign tamk line shown = %v, want 0", got)
	}
	// Below the level floor stays out even from the app pid.
	if got := f.Accept(entry(t, "12-19 14:02:10.400  4242  4242 D tamk: [app] debug detail")); len(got) != 0 {
		t.Errorf("debug line at info floor shown = %v, want 0", got)
	}
	// Death line: hidden by default, but the pid stays known.
	if got := f.Accept(entry(t, "12-19 14:02:11.000  1000  1000 W ActivityManager: Process com.example.app (pid 4242) has died: fg TOP")); len(got) != 0 {
		t.Errorf("death line shown by default = %v, want 0", got)
	}
	// Restart with a new pid is learned again.
	f.Accept(entry(t, "12-19 14:02:12.000  1000  1000 I ActivityManager: Start proc 6000:com.example.app/u0a123 for activity"))
	if got := f.Accept(entry(t, "12-19 14:02:12.100  6000  6000 E tamk: [js] boom (https://example.com/app.js:3)")); len(got) != 1 {
		t.Errorf("restarted app line shown = %v, want 1", got)
	}

	// --all widens to the whole process plus system lines that
	// name the package: start, framework and death lines show,
	// foreign lines still do not.
	all := NewLogFilter("com.example.app", LogInfo, "")
	all.All = true
	if got := all.Accept(entry(t, "12-19 14:02:10.000  1000  1000 I ActivityManager: Start proc 4242:com.example.app/u0a123 for activity")); len(got) != 1 {
		t.Fatalf("--all start line shown = %v, want 1", got)
	}
	if got := all.Accept(entry(t, "12-19 14:02:10.250  4242  4242 I ViewRootImpl: Relayout returned: viewVisibility=0")); len(got) != 1 {
		t.Errorf("--all framework line shown = %v, want 1", got)
	}
	if got := all.Accept(entry(t, "12-19 14:02:11.000  1000  1000 W ActivityManager: Process com.example.app (pid 4242) has died: fg TOP")); len(got) != 1 {
		t.Errorf("--all death line shown = %v, want 1", got)
	}
	if got := all.Accept(entry(t, "12-19 14:02:11.100  1000  1000 I ActivityManager: Start proc 7777:com.other.app/u0a124 for activity")); len(got) != 0 {
		t.Errorf("--all foreign start line shown = %v, want 0", got)
	}
	if got := all.Accept(entry(t, "12-19 14:02:11.200  9999  9999 I SomeSystemTag: unrelated")); len(got) != 0 {
		t.Errorf("--all unrelated system line shown = %v, want 0", got)
	}
}

func TestLogFilterCrashBlock(t *testing.T) {
	f := NewLogFilter("com.example.app", LogInfo, "")
	lines := []string{
		"12-19 14:03:00.000  4242  4242 E AndroidRuntime: FATAL EXCEPTION: main",
		"12-19 14:03:00.001  4242  4242 E AndroidRuntime: Process: com.example.app, PID: 4242",
		"12-19 14:03:00.002  4242  4242 E AndroidRuntime: java.lang.RuntimeException: boom",
		"12-19 14:03:00.003  4242  4242 E AndroidRuntime: \tat com.example.app.MainActivity.onCreate(MainActivity.kt:20)",
		"12-19 14:03:00.004  4242  4242 E AndroidRuntime: Caused by: java.lang.IllegalStateException: bad",
		"12-19 14:03:01.000  1000  1000 W ActivityManager: Process com.example.app (pid 4242) has died: fg TOP",
	}
	var shown []LogEntry
	for _, line := range lines {
		shown = append(shown, f.Accept(entry(t, line))...)
	}
	// The whole crash block shows by default; the system death
	// line after it is noise until --all.
	if len(shown) != len(lines)-1 {
		t.Fatalf("crash block shown %d lines, want %d: %v", len(shown), len(lines)-1, shown)
	}
	if !strings.Contains(shown[0].Message, "FATAL EXCEPTION") ||
		!strings.Contains(shown[3].Message, "MainActivity.onCreate") {
		t.Errorf("crash block out of order: %v", shown)
	}

	// Another app's crash is suppressed whole, header included.
	foreign := []string{
		"12-19 14:04:00.000  7777  7777 E AndroidRuntime: FATAL EXCEPTION: main",
		"12-19 14:04:00.001  7777  7777 E AndroidRuntime: Process: com.other.app, PID: 7777",
		"12-19 14:04:00.002  7777  7777 E AndroidRuntime: java.lang.RuntimeException: nope",
	}
	for _, line := range foreign {
		if got := f.Accept(entry(t, line)); len(got) != 0 {
			t.Errorf("foreign crash line shown: %v", got)
		}
	}
}

func TestLogFilterTagAndLevelFloor(t *testing.T) {
	f := NewLogFilter("com.example.app", LogError, "tamk")
	f.AddPID(4242)
	if got := f.Accept(entry(t, "12-19 14:02:10.000  4242  4242 W tamk: [web] load error")); len(got) != 0 {
		t.Errorf("warn at error floor shown = %v", got)
	}
	if got := f.Accept(entry(t, "12-19 14:02:10.000  4242  4242 E chromium: [ERROR] gpu")); len(got) != 0 {
		t.Errorf("foreign tag shown = %v", got)
	}
	if got := f.Accept(entry(t, "12-19 14:02:10.000  4242  4242 E tamk: [crash] boom")); len(got) != 1 {
		t.Errorf("matching line shown = %v, want 1", got)
	}
}

func TestParseADBDevices(t *testing.T) {
	out := "List of devices attached\nemulator-5554\tdevice\n192.168.0.10:37123\tdevice\nR58M123\toffline\n\n"
	devices := ParseADBDevices(out)
	if len(devices) != 3 || devices[0].Serial != "emulator-5554" ||
		devices[1].Serial != "192.168.0.10:37123" || devices[2].State != "offline" {
		t.Errorf("devices = %+v", devices)
	}
}

func TestAppLogSource(t *testing.T) {
	src := appLogSource("com.example.app")
	for _, want := range []string{
		"package com.example.app",
		"object TamkLog",
		`private const val TAG: String = "tamk"`,
		"getExternalFilesDir(\"logs\")",
		"app.log",
		"setDefaultUncaughtExceptionHandler",
		"log capture ready",
		"fun console(",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("app log source missing %q", want)
		}
	}
	// Sanitization is part of the contract: URL queries dropped,
	// secret assignments and Bearer tokens redacted.
	for _, want := range []string{"urlQuery", "urlUserInfo", "secretAssignment", "bearerToken", "***"} {
		if !strings.Contains(src, want) {
			t.Errorf("app log source missing sanitizer %q", want)
		}
	}
	// Order matters: "Authorization: Bearer <token>" must lose
	// the token. Running the assignment rule first redacts the
	// word Bearer and leaves the token behind.
	bearer := strings.Index(src, "bearerToken.matcher(raw)")
	assignment := strings.Index(src, "secretAssignment.matcher(text)")
	if bearer < 0 || assignment < 0 || bearer > assignment {
		t.Error("sanitize must redact Bearer tokens before secret assignments")
	}
	// The crash stack reaches logcat sanitized, never raw.
	if strings.Contains(src, "Log.e(TAG, stack)") {
		t.Error("crash stack must not reach logcat unsanitized")
	}
}

func TestLogFilterCrashInterleaved(t *testing.T) {
	// Real logcat interleaves other processes inside a stack
	// trace; the block must survive foreign lines, and a foreign
	// crash interleaved with ours stays suppressed.
	f := NewLogFilter("com.example.app", LogInfo, "")
	lines := []string{
		"12-19 14:03:00.000  4242  4242 E AndroidRuntime: FATAL EXCEPTION: main",
		"12-19 14:03:00.001  7777  7777 E AndroidRuntime: FATAL EXCEPTION: main",
		"12-19 14:03:00.002  4242  4242 E AndroidRuntime: Process: com.example.app, PID: 4242",
		"12-19 14:03:00.003  7777  7777 E AndroidRuntime: Process: com.other.app, PID: 7777",
		"12-19 14:03:00.004  1000  1000 I ActivityManager: unrelated system line",
		"12-19 14:03:00.005  4242  4242 E AndroidRuntime: java.lang.RuntimeException: boom",
		"12-19 14:03:00.006  7777  7777 E AndroidRuntime: java.lang.RuntimeException: nope",
		"12-19 14:03:00.007  4242  4242 E AndroidRuntime: \tat com.example.app.MainActivity.onCreate(MainActivity.kt:20)",
	}
	var shown []LogEntry
	for _, line := range lines {
		shown = append(shown, f.Accept(entry(t, line))...)
	}
	if len(shown) != 4 {
		t.Fatalf("interleaved crash shown %d lines, want 4: %v", len(shown), shown)
	}
	for _, e := range shown {
		if e.PID != 4242 {
			t.Errorf("foreign crash line shown: %v", e)
		}
	}
	// --tag names one tag only: the AndroidRuntime block obeys it.
	tagged := NewLogFilter("com.example.app", LogInfo, "tamk")
	for _, line := range lines {
		if got := tagged.Accept(entry(t, line)); len(got) != 0 {
			t.Errorf("crash block shown under --tag tamk: %v", got)
		}
	}
}

func TestLogPackageValidation(t *testing.T) {
	for _, bad := range []string{"", "com.example;rm", "com.example$(id)", "com..example", "1com.example", "com.example/x"} {
		if logPackageRe.MatchString(bad) {
			t.Errorf("package %q must be refused", bad)
		}
	}
	for _, good := range []string{"com.example.app", "com.example.my_app2", "android"} {
		if !logPackageRe.MatchString(good) {
			t.Errorf("package %q must be accepted", good)
		}
	}
}

func TestWireConsoleLogging(t *testing.T) {
	old := "class MainActivity : Activity() {\n" +
		"    val a = TamkWebRuntime.WEB_URL\n" +
		"    fun x(msg: ConsoleMessage?) { msg?.let { Log.d(TAG, \"JS: ${it.message()}\") } }\n" +
		"    fun y(failingUrl: String?, description: String?) { Log.e(TAG, \"Error loading $failingUrl: $description\") }\n" +
		"}\n"
	patched := wireConsoleLogging(old)
	if !strings.Contains(patched, "TamkWebRuntime.logConsole(msg)") ||
		!strings.Contains(patched, "TamkWebRuntime.logWebError(failingUrl, description)") {
		t.Errorf("console wiring missing:\n%s", patched)
	}
	if strings.Contains(patched, "Log.d(TAG") || strings.Contains(patched, "Error loading $failingUrl") {
		t.Errorf("old console logging survived:\n%s", patched)
	}
	if wireConsoleLogging(patched) != patched {
		t.Error("wireConsoleLogging must be idempotent")
	}
}

// The no-device error names the app whose logs were asked for, and
// only suggests installing android-tools when adb itself is missing:
// on the phone adb usually already exists and the missing piece is
// the wireless-debugging connection.
func TestErrNoDeviceNamesTargetAndOmitsAndroidToolsWhenAdbExists(t *testing.T) {
	withAdb := (&NoDeviceError{Platform: PlatformTermux, Package: "com.example.notify", ADBFound: true}).Error()
	if !strings.Contains(withAdb, "com.example.notify") {
		t.Errorf("error does not name the target package: %q", withAdb)
	}
	if strings.Contains(withAdb, "android-tools") {
		t.Errorf("error suggests android-tools although adb exists: %q", withAdb)
	}
	withoutAdb := (&NoDeviceError{Platform: PlatformTermux, Package: "com.example.notify"}).Error()
	if !strings.Contains(withoutAdb, "android-tools") {
		t.Errorf("error without adb should keep the android-tools hint: %q", withoutAdb)
	}
	desktop := (&NoDeviceError{Platform: PlatformLinux, Package: "com.example.notify", ADBFound: true}).Error()
	if !strings.Contains(desktop, "com.example.notify") {
		t.Errorf("desktop error does not name the target package: %q", desktop)
	}
}

// --source file with no adb and no readable local file names the
// package, the local paths that were tried, and why they failed.
func TestLogsSourceFileNoAdbNamesTriedPaths(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("TAMK_ADB", "")
	t.Setenv("EXTERNAL_STORAGE", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	uc := NewLogsUseCase(nil)
	err := uc.Run(t.Context(), LogsOptions{Package: "com.example.notify", Source: "file"})
	if err == nil {
		t.Fatal("Run succeeded without adb or a readable log file")
	}
	for _, want := range []string{"com.example.notify", "app.log", "adb was not found"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}
