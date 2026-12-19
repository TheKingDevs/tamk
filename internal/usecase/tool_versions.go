package usecase

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Tool version reporting.
//
// The effective tool versions used to vary by machine with no trace
// in the build log: an R8 from the PATH (9.6.0-alpha15) and the
// pinned managed R8 (8.6.2-dev) produce different DEX from the same
// sources, and nothing said which one ran. Every build now logs one
// compact line with the resolved version and origin of each tool.
// Probes run in parallel with a short timeout and never fail the
// build: an unprobeable tool reports "unknown", not a guess.

// toolOrigin labels where a resolved tool came from: the managed
// tools directory (downloaded by `tamk setup`, pinned) or the PATH.
func toolOrigin(tool, toolsDir, tamkHome string) string {
	path := tool
	// Jar form: "<java> -cp <jar> <class>" / "-jar <jar>".
	for _, marker := range []string{" -cp ", " -classpath ", " -jar "} {
		if _, rest, ok := strings.Cut(tool, marker); ok {
			path = rest
			if i := strings.LastIndex(rest, " "); i >= 0 && marker != " -jar " {
				path = rest[:i]
			}
			break
		}
	}
	for _, root := range []string{toolsDir, tamkHome} {
		if root == "" {
			continue
		}
		if rel, err := filepath.Rel(root, path); err == nil &&
			rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return "managed"
		}
	}
	return "PATH"
}

var versionNumber = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?(?:[-+][0-9A-Za-z.-]+)?`)

// probeToolVersion runs argv and extracts the first version-looking
// token from its combined output.
func probeToolVersion(ctx context.Context, argv []string) string {
	if len(argv) == 0 || argv[0] == "" {
		return "unknown"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput() // #nosec G204 -- argv is a resolved build tool plus a fixed version flag
	if match := versionNumber.FindString(string(out)); match != "" {
		return match
	}
	return "unknown"
}

// zipalignVersion reads Pkg.Revision from the source.properties next
// to the zipalign binary; zipalign itself has no version flag.
func zipalignVersion(zipalignPath string) string {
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

// r8MetadataSupported probes whether the resolved R8 accepts
// --build-metadata-output (the r8.json stats Play reads). Older R8
// (the previous 35.0.1 pin, 8.6.2-dev) rejects the option; the
// probe doubles as the R8 version probe so it costs one JVM start.
func probeR8(ctx context.Context, r8Tool, probePath string) (version string, metadataSupported bool) {
	argv := append(toolArgv(r8Tool), "--build-metadata-output", probePath, "--version")
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput() // #nosec G204 -- resolved R8 plus fixed probe flags
	version = versionNumber.FindString(string(out))
	if version == "" {
		version = "unknown"
	}
	return version, err == nil
}

// logToolVersions probes every resolved tool in parallel, logs the
// one-line summary at debug level (tool names and versions are
// backstage detail, shown only with -V/--verbose) and reports
// whether R8 can emit build metadata.
func (uc *BuildProjectUseCase) logToolVersions(ctx context.Context, resolved buildTools, debug bool, probePath string) bool {
	type entry struct {
		label string
		tool  string
		probe func() string
	}
	entries := []entry{
		{"kotlinc", resolved.kotlinc, func() string {
			return probeToolVersion(ctx, []string{resolved.kotlinc, "-version"})
		}},
		{"aapt2", resolved.aapt2, func() string {
			return probeToolVersion(ctx, []string{resolved.aapt2, "version"})
		}},
	}
	r8Metadata := false
	if debug {
		entries = append(entries, entry{"D8", resolved.d8, func() string {
			return probeToolVersion(ctx, append(toolArgv(resolved.d8), "--version"))
		}})
	} else {
		entries = append(entries, entry{"R8", resolved.r8, func() string {
			version, supported := probeR8(ctx, resolved.r8, probePath)
			r8Metadata = supported
			return version
		}})
	}
	entries = append(entries,
		entry{"apksigner", resolved.apksigner, func() string {
			return probeToolVersion(ctx, append(apksignerArgv(resolved.apksigner), "version"))
		}},
	)
	if resolved.zipalign != "" {
		entries = append(entries, entry{"zipalign", resolved.zipalign, func() string {
			return zipalignVersion(resolved.zipalign)
		}})
	}
	if javaPath, err := tools.ResolveJava(uc.cfg.ToolsDir); err == nil {
		entries = append(entries, entry{"JDK", javaPath, func() string {
			return probeToolVersion(ctx, []string{javaPath, "-version"})
		}})
	}

	versions := make([]string, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Add(1)
		go func(i int, e entry) {
			defer wg.Done()
			versions[i] = e.probe()
		}(i, e)
	}
	wg.Wait()

	parts := make([]string, len(entries))
	for i, e := range entries {
		origin := toolOrigin(e.tool, uc.cfg.ToolsDir, uc.cfg.TAMKHome)
		if e.label == "JDK" && os.Getenv("JAVA_HOME") != "" &&
			strings.HasPrefix(e.tool, os.Getenv("JAVA_HOME")) {
			origin = "JAVA_HOME"
		}
		parts[i] = fmt.Sprintf("%s %s (%s)", e.label, versions[i], origin)
	}
	logger.Debug("Tools: " + strings.Join(parts, " · "))
	return r8Metadata
}

// apksignerArgv is toolArgv plus -XX:TieredStopAtLevel=1 for the
// jar form: apksigner sign/verify are short-lived JVM runs where
// C2 compilation never pays for itself (measured ~0.8s saved on
// sign). Only apksigner gets it — R8/D8/bundletool run long enough
// to want the full JIT. The flag changes no signing semantics.
func apksignerArgv(tool string) []string {
	argv := toolArgv(tool)
	if len(argv) > 1 {
		// argv[0] is java, argv[1] the heap cap; the tiered flag
		// must precede -jar/-cp.
		return append([]string{argv[0], argv[1], "-XX:TieredStopAtLevel=1"}, argv[2:]...)
	}
	return argv
}
