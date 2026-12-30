package usecase

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Tool version reporting.
//
// The effective tool versions used to vary by machine with no trace
// in the build log: an R8 from the PATH and the pinned managed R8
// produce different DEX from the same sources, and nothing said
// which one ran. Resolution now prefers the managed pinned copy
// (see the tools version policy); every build still probes the
// resolved versions in parallel, logs them behind --verbose, and
// warns once in plain language when a tool is older than the
// supported minimum or a managed copy does not report a version
// at all (it is present but does not run — the state that once
// failed builds with an empty cause and no warning). Probes never
// fail the build: an unprobeable tool reports "unknown", not a
// guess. The one silent unknown is a PATH zipalign, which has no
// version flag and no source.properties in its Termux package.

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

// probeToolVersion is tools.ProbeVersion, kept under the local name
// the call sites already use.
func probeToolVersion(ctx context.Context, argv []string) string {
	return tools.ProbeVersion(ctx, argv)
}

// r8MetadataSupported probes whether the resolved R8 accepts
// --build-metadata-output (the r8.json stats Play reads). Older R8
// (the previous 35.0.1 pin, 8.6.2-dev) rejects the option; the
// probe doubles as the R8 version probe so it costs one JVM start.
func probeR8(ctx context.Context, r8Tool, probePath string) (version string, metadataSupported bool) {
	argv := append(toolArgv(r8Tool), "--build-metadata-output", probePath, "--version")
	// Generous bound: a JVM first start on a phone takes seconds,
	// and a tight timeout misreports a healthy tool as unknown.
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput() // #nosec G204 -- resolved R8 plus fixed probe flags
	version = tools.ExtractVersion(string(out))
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
	entries := []toolVersionEntry{}
	if resolved.kotlinc != "" {
		entries = append(entries, toolVersionEntry{toolKotlinc, resolved.kotlinc, func() string {
			return probeToolVersion(ctx, []string{resolved.kotlinc, "-version"})
		}})
	}
	if resolved.javac != "" {
		entries = append(entries, toolVersionEntry{toolJavac, resolved.javac, func() string {
			return probeToolVersion(ctx, []string{resolved.javac, "-version"})
		}})
	}
	entries = append(entries, toolVersionEntry{toolAAPT2, resolved.aapt2, func() string {
		return probeToolVersion(ctx, []string{resolved.aapt2, "version"})
	}})
	r8Metadata := false
	if debug {
		entries = append(entries, toolVersionEntry{toolD8, resolved.d8, func() string {
			return probeToolVersion(ctx, append(toolArgv(resolved.d8), "--version"))
		}})
	} else {
		entries = append(entries, toolVersionEntry{toolR8, resolved.r8, func() string {
			version, supported := probeR8(ctx, resolved.r8, probePath)
			r8Metadata = supported
			return version
		}})
	}
	entries = append(entries,
		toolVersionEntry{toolApkSigner, resolved.apksigner, func() string {
			return probeToolVersion(ctx, append(apksignerArgv(resolved.apksigner), "version"))
		}},
	)
	if resolved.zipalign != "" {
		entries = append(entries, toolVersionEntry{toolZipalign, resolved.zipalign, func() string {
			return tools.ZipalignVersion(resolved.zipalign)
		}})
	}
	if javaPath, err := tools.ResolveJava(uc.cfg.ToolsDir); err == nil {
		entries = append(entries, toolVersionEntry{toolJava, javaPath, func() string {
			return probeToolVersion(ctx, []string{javaPath, "-version"})
		}})
	}

	// Probes run two at a time: most are JVM starts, and five at
	// once on a phone thrash CPU and memory until healthy tools
	// time out and report unknown.
	versions := make([]string, len(entries))
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Add(1)
		go func(i int, e toolVersionEntry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			versions[i] = e.probe()
		}(i, e)
	}
	wg.Wait()

	parts := make([]string, len(entries))
	origins := make([]string, len(entries))
	for i, e := range entries {
		origin := toolOrigin(e.tool, uc.cfg.ToolsDir, uc.cfg.TAMKHome)
		if e.label == toolJava && os.Getenv("JAVA_HOME") != "" &&
			strings.HasPrefix(e.tool, os.Getenv("JAVA_HOME")) {
			origin = "JAVA_HOME"
		}
		origins[i] = origin
		parts[i] = fmt.Sprintf("%s %s (%s)", displayToolLabel(e.label), versions[i], origin)
	}
	logger.Debug("Tools: " + strings.Join(parts, " · "))
	warnToolVersions(entries, versions, origins)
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

func displayToolLabel(name string) string {
	switch name {
	case toolD8:
		return "D8"
	case toolR8:
		return "R8"
	case toolJava:
		return "JDK"
	default:
		return name
	}
}

// warnToolVersions is the plain-language warning for tools older
// than the supported minimum and for managed copies that do not
// report a version at all: what it means and the command that
// fixes it, with names and versions only in the debug detail. A
// PATH tool reporting unknown is not warned about here (the stage
// that runs it reports the real cause if it truly cannot run),
// and neither is a PATH zipalign, whose unknown is benign. The
// build itself never downloads over a present tool.
type toolVersionEntry struct {
	label string
	tool  string
	probe func() string
}

func warnToolVersions(entries []toolVersionEntry, versions, origins []string) {
	var outdated, notRunning []string
	for i, e := range entries {
		switch {
		case tools.BelowMinimum(e.label, versions[i]):
			minimum, _ := tools.MinimumVersion(e.label)
			outdated = append(outdated, fmt.Sprintf("%s %s (minimum %s)", e.label, versions[i], minimum))
		case versions[i] == "unknown" && origins[i] == "managed":
			notRunning = append(notRunning, e.label)
		}
	}
	if len(outdated) > 0 {
		logger.Warn("Some build tools on this device are older than tamk supports, which can change or break the result. Run 'tamk setup' to update them.")
		logger.Debug("Outdated tools: " + strings.Join(outdated, ", "))
	}
	if len(notRunning) > 0 {
		logger.Warn("A build tool copy downloaded by tamk does not run on this device, which will break the build. Run 'tamk setup' to repair it.")
		logger.Debug("Managed tools not reporting a version: " + strings.Join(notRunning, ", "))
	}
}
