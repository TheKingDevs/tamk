package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Tool version policy.
//
// Resolution prefers the managed pinned copy whenever one is
// present in the tools directory, over the PATH and over Termux
// package locations: the pin is the combination tamk was tested
// with, and the same sources must not produce a different app
// because a device happens to carry an older (or alpha) tool. The
// preference is by location only — resolving never probes versions
// and never downloads, so builds stay fast and offline, and a
// machine with only PATH tools keeps building with them.
//
// `tamk setup` is the one place that downloads: it provisions the
// pinned copy when a downloadable tool is missing everywhere, when
// the copy that would run is older than the minimum below, or when
// that copy does not run at all (its version probe comes back
// unknown, or a managed copy reports a version other than the
// pin). A PATH tool at or above the minimum is left alone — no
// download without need. Before downloading anything, setup
// repairs a managed script Termux cannot exec (see
// script_repair.go), and after provisioning it probes every
// downloadable tool again: setup only reports ready when each one
// actually runs, never on path resolution alone. Builds never
// download silently; when a probed version is below the minimum,
// or a managed copy does not report a version at all, they warn in
// plain language and point at `tamk setup`, with the detail behind
// --verbose.
//
// The one benign unknown is zipalign from the PATH: it has no
// version flag and Termux packages ship no source.properties next
// to it, so an unknown version there is not evidence of old or
// broken. Its 16 KB capability is a different question and is
// never guessed from the version: ZipalignSupports16K probes the
// "-P" option itself (Build-Tools 35.0.0+), and a copy without it
// is below the supported floor however it was installed.
const (
	PinnedBuildToolsVersion = "37.0.0"
	PinnedKotlinVersion     = "2.5.0"
	PinnedBundletoolVersion = "1.18.3"
	PinnedJadxVersion       = "1.5.7"
	PinnedApktoolVersion    = "3.0.3"
)

// minimumToolVersions is the oldest version of each tool tamk
// supports. The floors are where behavior tamk relies on appeared,
// not merely the current pin: R8/D8 9.2 emits the build metadata
// the store reads (older jars build without it), the Kotlin floor
// is the compiler the bundled libraries and Compose support are
// paired with, and the JDK floor is the documented requirement.
var minimumToolVersions = map[string]string{
	toolJava:       "21",
	toolKeytool:    "21",
	toolJavac:      "21",
	toolAAPT2:      "2.19",
	toolZipalign:   "35.0.0",
	toolKotlinc:    PinnedKotlinVersion,
	toolApkSigner:  "0.9",
	toolD8:         "9.2.0",
	toolR8:         "9.2.0",
	toolBundletool: "1.18.0",
	ToolJadx:       "1.5.0",
	ToolApktool:    "3.0.0",
}

// pinnedToolVersion returns the exact version a managed copy of
// the tool must report, for the tools whose own version scheme is
// the pin. The build-tools archive pin is not the version its
// contents report (aapt2, apksigner and the dexer each carry their
// own scheme), so those managed copies are held to "runs and is
// not below the minimum" instead; zipalign is the exception
// because its source.properties carries the archive revision.
func pinnedToolVersion(name string) (string, bool) {
	switch name {
	case toolKotlinc:
		return PinnedKotlinVersion, true
	case toolBundletool:
		return PinnedBundletoolVersion, true
	case ToolJadx:
		return PinnedJadxVersion, true
	case ToolApktool:
		return PinnedApktoolVersion, true
	case toolZipalign:
		return PinnedBuildToolsVersion, true
	}
	return "", false
}

// MinimumVersion returns the oldest supported version of a tool.
func MinimumVersion(name string) (string, bool) {
	version, ok := minimumToolVersions[name]
	return version, ok
}

// BelowMinimum reports whether version is known and older than the
// tool's minimum. Unknown or unparseable versions are not below.
func BelowMinimum(name, version string) bool {
	minimum, ok := MinimumVersion(name)
	if !ok {
		return false
	}
	cmp, known := CompareVersions(version, minimum)
	return known && cmp < 0
}

// CompareVersions compares dotted numeric versions by their numeric
// core, ignoring any suffix ("2.4.0-release", "9.6.0-alpha15",
// "2.19-12874835" compare as 2.4.0, 9.6.0 and 2.19). It returns
// -1, 0 or 1, and known=false when either side has no numeric core
// (unknownVersion, "").
func CompareVersions(a, b string) (int, bool) {
	pa, okA := versionCore(a)
	pb, okB := versionCore(b)
	if !okA || !okB {
		return 0, false
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func versionCore(version string) ([]int, bool) {
	version = strings.TrimSpace(version)
	if i := strings.IndexAny(version, "-+_ "); i >= 0 {
		version = version[:i]
	}
	if version == "" {
		return nil, false
	}
	parts := strings.Split(version, ".")
	core := make([]int, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		core = append(core, n)
	}
	return core, true
}

var versionToken = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?(?:[-+][0-9A-Za-z.-]+)?`)

// namedVersionToken matches the version a tool names as its own:
// on the same line as the tool name or the word "version". Tool
// output is not always just the version — on Termux the Kotlin
// launcher first prints a native-library warning carrying that
// library's version (jansi-2.4.0-...), and taking the first
// version-looking token in the output reported the compiler as
// 2.4.0, below the minimum, sending setup off to re-download a
// healthy pinned copy.
var namedVersionToken = regexp.MustCompile(
	`(?i)(?:kotlinc-jvm|openjdk|aapt2?|apksigner|bundletool|d8|r8|version)[^\d\n]*(\d+\.\d+(?:\.\d+)?(?:[-+][0-9A-Za-z.-]+)?)`)

// ExtractVersion pulls a tool's version out of its version-probe
// output: the version it names as its own when there is one, else
// the first version-looking token, else "".
func ExtractVersion(output string) string {
	if match := namedVersionToken.FindStringSubmatch(output); match != nil {
		return match[1]
	}
	return versionToken.FindString(output)
}

// probeTimeout bounds one version probe. It is generous because
// a JVM tool's first start on a phone is measured in seconds
// (the Kotlin launcher alone takes ~6s there even tuned): a
// tight timeout misreports a slow-but-healthy tool as broken and
// sends setup off to re-download it.
const probeTimeout = 45 * time.Second

// ProbeVersion runs argv with a bounded timeout and extracts the
// first version-looking token from its output, or unknownVersion. It
// never fails the caller: an unprobeable tool is unknown, not old.
// The probe runs with the environment a build would give the tool
// (see probeEnv), so a tool that only runs with JAVA_HOME set or
// with the Termux prefix on the PATH is not misreported as broken;
// the failure detail goes to the debug log instead of being
// discarded, so --verbose shows why a version is unknown.
func ProbeVersion(ctx context.Context, argv []string) string {
	return probeVersion(ctx, argv, "")
}

func probeVersion(ctx context.Context, argv []string, toolsDir string) string {
	if len(argv) == 0 || argv[0] == "" {
		return unknownVersion
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	argv = probeArgv(argv)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) // #nosec G204 -- argv is a resolved build tool plus a fixed version flag
	cmd.Env = probeEnv(toolsDir)
	out, err := cmd.CombinedOutput()
	if match := ExtractVersion(string(out)); match != "" {
		return match
	}
	cause := strings.TrimSpace(string(out))
	if cause == "" && err != nil {
		cause = err.Error()
	}
	logger.Debug("Version probe for " + argv[0] + " reported no version: " + cause)
	return unknownVersion
}

// probeArgv tunes a direct java invocation for a version probe:
// a small heap and C1-only JIT, which together roughly halve JVM
// startup on a phone and keep parallel probes from thrashing
// memory. Script launchers get the same tuning through JAVA_OPTS
// in probeEnv. A heap the caller already chose is left alone.
func probeArgv(argv []string) []string {
	if filepath.Base(argv[0]) != toolJava && filepath.Base(argv[0]) != "java.exe" {
		return argv
	}
	for _, arg := range argv[1:] {
		if strings.HasPrefix(arg, "-Xmx") {
			return argv
		}
	}
	return append([]string{argv[0], "-Xmx256m", "-XX:TieredStopAtLevel=1"}, argv[1:]...)
}

// probeEnv is the environment a version probe runs with: the
// inherited one, plus what the build itself guarantees the tool —
// JAVA_HOME pointing at the resolved JDK when it was not set (the
// Kotlin launcher and the jar wrappers look java up through it or
// through the PATH), and the JDK bin directory and the Termux
// prefix bin directory on the PATH when they were scrubbed out.
func probeEnv(toolsDir string) []string {
	env := os.Environ()
	if os.Getenv("JAVA_OPTS") == "" {
		// Same startup tuning as probeArgv, for script
		// launchers that start java themselves.
		env = append(env, "JAVA_OPTS=-Xmx256m -XX:TieredStopAtLevel=1")
	}
	var prepend []string
	if home := JDKHome(toolsDir); home != "" {
		if os.Getenv("JAVA_HOME") == "" {
			env = append(env, "JAVA_HOME="+home)
		}
		prepend = append(prepend, filepath.Join(home, "bin"))
	}
	if prefix := config.TermuxPrefix(); prefix != "" {
		prepend = append(prepend, filepath.Join(prefix, "bin"))
	}
	if len(prepend) == 0 {
		return env
	}
	path := os.Getenv("PATH")
	for _, dir := range prepend {
		if path == dir || strings.HasPrefix(path, dir+string(os.PathListSeparator)) ||
			strings.Contains(path, string(os.PathListSeparator)+dir+string(os.PathListSeparator)) ||
			strings.HasSuffix(path, string(os.PathListSeparator)+dir) {
			continue
		}
		if path == "" {
			path = dir
		} else {
			path = dir + string(os.PathListSeparator) + path
		}
	}
	// Replace the inherited PATH entry instead of appending a
	// second one, whose winner depends on the exec implementation.
	out := env[:0]
	for _, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "PATH="+path)
}

// ZipalignVersion reads Pkg.Revision from the source.properties
// next to the zipalign binary; zipalign itself has no version flag,
// and packages without that file report unknownVersion.
func ZipalignVersion(zipalignPath string) string {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(zipalignPath), "source.properties")) // #nosec G304 -- sibling of the resolved zipalign binary
	if err != nil {
		return unknownVersion
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "Pkg.Revision="); ok {
			return strings.TrimSpace(value)
		}
	}
	return unknownVersion
}

// ZipalignSupports16K reports whether this zipalign can align and
// verify native libraries on 16 KB page boundaries: the "-P"
// option that arrived in Android SDK Build-Tools 35.0.0. The probe
// runs the tool with no arguments and reads its usage, because the
// version is often unknowable (no version flag, no
// source.properties in Termux packages) while the capability is
// exactly what the build depends on. A tool that cannot run, or
// whose usage does not name the option, does not support it: an
// unverifiable alignment is a failed check, never a pass.
func ZipalignSupports16K(ctx context.Context, zipalignPath string) bool {
	if zipalignPath == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, zipalignPath).CombinedOutput() // #nosec G204 -- resolved packaging tool, fixed empty argv, usage probe
	text := string(out)
	return strings.Contains(text, "-P <pagesize_kb>") ||
		strings.Contains(text, "-P <pagesize") ||
		(strings.Contains(text, "-P") && strings.Contains(text, "page size"))
}
