// Package tools provides a platform-agnostic tool manager for build dependencies.
// It implements a "Setup Once, Run Forever" pattern:
// - First run: Extract embedded tools to persistent directory
// - Subsequent runs: Use extracted tools directly (instant)
// - Version tracking: Re-extract only when TAMK version changes
package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/TheKingDevs/tamk/internal/config"
)

// ToolInspection is a read-only snapshot of one tool: where it is,
// how a build would invoke it, and whether that copy is the managed
// pinned one. Inspecting never downloads, extracts, repairs or
// writes anything; it is what `tamk doctor` stands on, so a doctor
// run before `tamk setup` reports the machine as it is instead of
// silently provisioning it first.
type ToolInspection struct {
	Name string
	// Present reports whether any copy was found.
	Present bool
	// Path is the file the tool lives in (the jar for jar tools).
	Path string
	// Reference is the invocation a build would use: a plain path,
	// or the "<java> -jar <jar>" / "<java> -cp <jar> <class>" forms.
	// It equals Path when no java is available to run a jar tool.
	Reference string
	// Managed reports whether Path is inside the managed tools
	// directory (the pinned copy setup provisioned).
	Managed bool
}

// ToolManager resolves paths to build tools (aapt2, kotlinc, d8, etc.).
type ToolManager interface {
	// Inspect reports one catalog tool without side effects: no
	// download, no extraction, no script repair, no writes.
	Inspect(name string) ToolInspection

	// Setup extracts tools to persistent directory if needed.
	Setup() error

	// IsSetup returns true if tools are already extracted and valid.
	IsSetup() bool

	// AAPT2 returns path to the aapt2 binary.
	AAPT2(ctx context.Context) (string, error)

	// ApkSigner returns path to the apksigner script or binary.
	ApkSigner(ctx context.Context) (string, error)

	// Zipalign returns path to the zipalign binary.
	Zipalign(ctx context.Context) (string, error)

	// D8 returns path to the d8.jar or d8 binary.
	D8(ctx context.Context) (string, error)

	// R8 returns path to the r8.jar binary (for optimized builds).
	R8(ctx context.Context) (string, error)

	// KotlinCompiler returns path to the kotlinc script or binary.
	KotlinCompiler(ctx context.Context) (string, error)

	// Bundletool returns path to bundletool binary or jar.
	Bundletool(ctx context.Context) (string, error)

	// Keytool returns path to the JDK keytool binary.
	Keytool(ctx context.Context) (string, error)

	// Java returns path to the JDK java binary.
	Java(ctx context.Context) (string, error)

	// SDKJar returns path to android.jar.
	SDKJar() (string, error)

	// ToolsDir returns the path to the extracted tools directory.
	ToolsDir() string

	// DownloadMissingTools downloads the named tools that tamk can
	// fetch into the managed tools directory (multi-platform jars
	// everywhere; native tools only where the official binaries run).
	// Tools that cannot be downloaded here — the JDK, and aapt2/
	// zipalign on Termux — are left missing and reported through
	// CheckMissing/MissingGuidance, never silently faked.
	DownloadMissingTools(ctx context.Context, names []string) error
}

// Config holds tool manager configuration.
type Config struct {
	// DevDir is the development directory (e.g., $TAMK_HOME/development).
	// It only locates the legacy android.jar copy setup used to
	// download there, so it can be migrated away; the debug
	// keystore that also lives under it is never touched.
	DevDir string

	// DevDirExplicit records that the user pointed DevDir
	// themselves (TAMK_DEV_DIR). Nothing under it is migrated.
	DevDirExplicit bool

	// SDKPath is the base android.jar: by default the managed
	// copy at ToolsDir/android.jar, or the file the user pointed
	// at with TAMK_SDK_PATH / TAMK_DEV_DIR.
	SDKPath string

	// SDKPathExplicit records that TAMK_SDK_PATH pointed SDKPath
	// at a user-chosen file, which is never created, overwritten
	// or removed.
	SDKPathExplicit bool

	// ToolsDir is the persistent directory for extracted and
	// downloaded tools. Callers derive it from config.Config
	// (cfg.ToolsDir, under TAMKHome); the manager never re-derives a
	// state root of its own, so tools and the rest of the state can
	// never end up in two different places.
	ToolsDir string

	// UseEmbedded forces use of embedded tools even if system tools exist.
	UseEmbedded bool
}

// ConfigFor wires the tool manager from the resolved config. It is
// the one place that mapping lives, so a new config field (such as
// which paths the user pinned explicitly) cannot reach one caller
// and silently miss another.
func ConfigFor(cfg *config.Config) Config {
	return Config{
		DevDir:          cfg.DevDir,
		DevDirExplicit:  cfg.DevDirExplicit,
		SDKPath:         cfg.SDKPath,
		SDKPathExplicit: cfg.SDKPathExplicit,
		ToolsDir:        cfg.ToolsDir,
	}
}

// New creates a new ToolManager for the current platform.
func New(cfg Config) ToolManager {
	if cfg.ToolsDir == "" {
		panic("tools.New: ToolsDir is required; pass config.Config.ToolsDir so tool state shares the TAMKHome root")
	}

	if runtime.GOOS == "windows" || cfg.UseEmbedded {
		return newEmbeddedManager(cfg)
	}
	return newSystemManager(cfg)
}

// findTool searches for a tool in PATH and common locations. JDK
// tools (java, keytool, javac) go through the single JDK resolver so
// every caller sees the same PATH -> JAVA_HOME -> Termux JVM ->
// managed tools precedence and the same install guidance on failure.
func findTool(name string) (string, error) {
	if IsJDKTool(name) {
		return ResolveJDKTool(name, "")
	}
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}

	home := config.HomeDir()
	var candidates []string
	// Inside Termux the prefix is where pkg installs tools; the desktop
	// locations below do not exist there, and a linux/arm64 build running
	// in Termux must find them just like the android/arm64 build does.
	if prefix := config.TermuxPrefix(); prefix != "" {
		// Where the Termux packages actually install: wrappers and
		// native binaries in bin/, the Kotlin distribution under
		// opt/kotlin, and the apksigner/d8 jars in share/java.
		candidates = append(candidates,
			filepath.Join(prefix, "bin", name),
			filepath.Join(prefix, "opt", "kotlin", "bin", name),
			filepath.Join(prefix, "share", "java", name),
		)
	}
	candidates = append(candidates,
		filepath.Join(home, ".local", "bin", name),
		filepath.Join("/usr", "local", "bin", name),
	)

	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}

	return "", fmt.Errorf("%s not found in PATH or common locations", name)
}

// versionMarker returns the path to the version marker file.
func versionMarker(toolsDir string) string {
	return filepath.Join(toolsDir, ".version")
}

// readVersion reads the version from the marker file.
func readVersion(toolsDir string) string {
	data, err := os.ReadFile(versionMarker(toolsDir))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// writeVersion writes the version to the marker file.
func writeVersion(toolsDir, version string) error {
	return os.WriteFile(versionMarker(toolsDir), []byte(version), 0o644)
}

// setExecutable sets the executable permission on a file.
//
//lint:ignore U1000 kept for the embedded-tools setup path; removal needs owner approval
func setExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode()&0o111 != 0 {
		return nil
	}
	return os.Chmod(path, info.Mode()|0o111)
}

// cachedTool provides thread-safe caching for resolved tool paths.
type cachedTool struct {
	mu    sync.RWMutex
	paths map[string]string
}

func newCachedTool() *cachedTool {
	return &cachedTool{paths: make(map[string]string)}
}

func (c *cachedTool) Get(name string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.paths[name]
	return p, ok
}

func (c *cachedTool) Set(name, path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paths[name] = path
}

// Clear drops every cached resolution, so tools downloaded during
// this process (setup, the build preflight offer) are re-resolved
// and the managed pinned copy wins over a PATH copy cached earlier.
func (c *cachedTool) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paths = make(map[string]string)
}
