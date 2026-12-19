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
// pinned copy when a downloadable tool is missing everywhere, or
// when the copy that would run is older than the minimum below.
// A PATH tool at or above the minimum is left alone — no download
// without need. Builds never download silently; when a probed
// version is below the minimum they warn in plain language and
// point at `tamk setup`, with the detail behind --verbose.
//
// An unknown version (zipalign has no version flag and Termux
// packages ship no source.properties next to it) is neither warned
// about nor downloaded over: unknown is not evidence of old.
const (
	PinnedBuildToolsVersion = "37.0.0"
	PinnedKotlinVersion     = "2.5.0"
	PinnedBundletoolVersion = "1.18.3"
)

// minimumToolVersions is the oldest version of each tool tamk
// supports. The floors are where behavior tamk relies on appeared,
// not merely the current pin: R8/D8 9.2 emits the build metadata
// the store reads (older jars build without it), the Kotlin floor
// is the compiler the bundled libraries and Compose support are
// paired with, and the JDK floor is the documented requirement.
var minimumToolVersions = map[string]string{
	"java":        "21",
	"keytool":     "21",
	"javac":       "21",
	toolAAPT2:     "2.19",
	toolZipalign:  "35.0.0",
	"kotlinc":     PinnedKotlinVersion,
	toolApkSigner: "0.9",
	"d8":          "9.2.0",
	"r8":          "9.2.0",
	"bundletool":  "1.18.0",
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
// ("unknown", "").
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

// ProbeVersion runs argv with a short timeout and extracts the
// first version-looking token from its output, or "unknown". It
// never fails the caller: an unprobeable tool is unknown, not old.
func ProbeVersion(ctx context.Context, argv []string) string {
	if len(argv) == 0 || argv[0] == "" {
		return "unknown"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput() // #nosec G204 -- argv is a resolved build tool plus a fixed version flag
	if match := versionToken.FindString(string(out)); match != "" {
		return match
	}
	return "unknown"
}

// ZipalignVersion reads Pkg.Revision from the source.properties
// next to the zipalign binary; zipalign itself has no version flag,
// and packages without that file report "unknown".
func ZipalignVersion(zipalignPath string) string {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(zipalignPath), "source.properties")) // #nosec G304 -- sibling of the resolved zipalign binary
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "Pkg.Revision="); ok {
			return strings.TrimSpace(value)
		}
	}
	return "unknown"
}
