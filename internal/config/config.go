// Package config resolves the runtime environment and paths.
package config

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var (
	// Version is injected at build time via -ldflags -X. Release
	// tooling stamps it without a leading "v" (for example "1.0.0" or
	// "1.0.0-55-g7f7cdd3"); DisplayVersion tolerates a stray prefix so
	// a build that stamps "v1.0.0" never renders as "vv1.0.0".
	Version = "1.0.0"
	Commit  = "unknown"
	Date    = ""

	once     sync.Once
	instance *Config
)

// DisplayVersion returns Version normalized for display and for values
// written into generated projects: exactly one leading "v" is the
// caller's to add, never part of the stored version.
func DisplayVersion() string {
	return strings.TrimPrefix(Version, "v")
}

// Get returns a singleton Config instance.
// Use this in CLI entry points where a fresh config is not needed.
func Get() *Config {
	once.Do(func() {
		instance = New()
	})
	return instance
}

type Environment string

const (
	EnvTermux  Environment = "termux"
	EnvDebian  Environment = "debian"
	EnvUbuntu  Environment = "ubuntu"
	EnvArch    Environment = "arch"
	EnvFedora  Environment = "fedora"
	EnvUnknown Environment = "unknown"
)

type Config struct {
	Version string
	Env     Environment
	// TAMKHome is the per-user state directory: downloaded tools,
	// installed libraries, caches, keystores and optional template or
	// catalog overrides. It never holds assets the binary needs in
	// order to run; those are embedded (internal/bundled).
	TAMKHome string
	// DevDir holds the debug signing key (secret/debug.keystore).
	// It no longer holds the Android platform jar: that has one
	// canonical home with the managed tools (see SDKPath).
	DevDir string
	// DevDirExplicit records that TAMK_DEV_DIR pointed DevDir at a
	// directory the user chose. Nothing under it is migrated or
	// removed automatically.
	DevDirExplicit bool
	ToolsDir       string
	// SDKPath is the base android.jar builds compile against. By
	// default it is the single managed copy extracted from the
	// binary at ToolsDir/android.jar; TAMK_SDK_PATH (or a jar
	// placed under an explicit TAMK_DEV_DIR) overrides it.
	SDKPath string
	// SDKPathExplicit records that TAMK_SDK_PATH pointed SDKPath
	// at a file the user chose. That file is never created,
	// overwritten or removed by tamk.
	SDKPathExplicit bool
	Keystore        string
	ProjectDir      string
}

func New() *Config {
	cfg := &Config{
		Version: DisplayVersion(),
	}
	cfg.detectEnvironment()
	cfg.resolvePaths()

	// Environment overrides for individual state paths. TAMK_HOME is
	// the single source for the state root; these only relocate parts
	// of it (for example a shared SDK) without splitting the root.
	if devDir := os.Getenv("TAMK_DEV_DIR"); devDir != "" {
		cfg.DevDir = devDir
		cfg.DevDirExplicit = true
		// A jar the user placed under their own development
		// directory keeps winning, exactly as before; when none
		// is there the managed copy is used and nothing is
		// written into the user's directory.
		cfg.SDKPath = filepath.Join(devDir, "sdk", "android.jar")
		cfg.Keystore = filepath.Join(devDir, "secret", "debug.keystore")
	}
	if sdk := os.Getenv("TAMK_SDK_PATH"); sdk != "" {
		cfg.SDKPath = sdk
		cfg.SDKPathExplicit = true
	}
	if ks := os.Getenv("TAMK_KEYSTORE"); ks != "" {
		cfg.Keystore = ks
	}
	if projDir := os.Getenv("TAMK_PROJECT_DIR"); projDir != "" {
		cfg.ProjectDir = projDir
	}

	return cfg
}

func (c *Config) detectEnvironment() {
	if IsTermuxEnv() {
		c.Env = EnvTermux
		return
	}

	f, err := os.Open("/etc/os-release")
	if err != nil {
		c.Env = EnvUnknown
		return
	}
	defer f.Close()

	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := scan.Text()
		switch {
		case strings.Contains(line, "ID=debian"):
			c.Env = EnvDebian
		case strings.Contains(line, "ID=ubuntu"):
			c.Env = EnvUbuntu
		case strings.Contains(line, "ID=arch") || strings.Contains(line, "ID=manjaro"):
			c.Env = EnvArch
		case strings.Contains(line, "ID=fedora"):
			c.Env = EnvFedora
		}
	}

	if c.Env == "" {
		// Unknown environment: do not guess a distro. Guessing
		// here silently misrouted Termux installs whose detection
		// had failed.
		c.Env = EnvUnknown
	}
}

// resolvePaths derives every state path from one root. The default
// root is $HOME/.tamk regardless of where the executable lives: the
// binary is installed globally ($PREFIX/bin on Termux, ~/.local/bin
// on Linux/macOS) and its location must not move the state. Deriving
// the root from the executable path only ever worked for a binary
// sitting in ~/.tamk/bin and silently pointed state at $PREFIX or
// /usr/local everywhere else.
func (c *Config) resolvePaths() {
	if home := os.Getenv("TAMK_HOME"); validStateRoot(home) {
		c.TAMKHome = filepath.Clean(home)
	} else if home := HomeDir(); home != "" {
		c.TAMKHome = filepath.Join(home, ".tamk")
	}

	c.DevDir = filepath.Join(c.TAMKHome, "development")
	c.Keystore = filepath.Join(c.DevDir, "secret", "debug.keystore")
	c.ToolsDir = filepath.Join(c.TAMKHome, "tools", runtime.GOOS)
	// One canonical base android.jar, with the other managed
	// tools, extracted from the binary. Setup used to download a
	// second, byte-identical copy into development/sdk/; that
	// duplicate (and its platform archive download) is gone, and
	// the tools layer migrates the old copy away when it is
	// provably the same file. Newer platform jars a library
	// requires live separately under cache/sdk/ and are untouched.
	c.SDKPath = filepath.Join(c.ToolsDir, "android.jar")
}

// validStateRoot rejects TAMK_HOME values that would scatter state
// across a filesystem root or shared storage. An invalid value is
// ignored in favor of the default instead of being honored literally.
func validStateRoot(p string) bool {
	if p == "" {
		return false
	}
	clean := filepath.Clean(p)
	if clean == string(os.PathSeparator) || clean == "." {
		return false
	}
	if TermuxPrefix() != "" && (clean == "/sdcard" || strings.HasPrefix(clean, "/sdcard/")) {
		return false
	}
	return true
}

func (c *Config) GetProjectDir(name string) string {
	base := c.ProjectDir
	if base == "" {
		cwd, err := os.Getwd()
		if err == nil {
			base = cwd
		} else {
			base = c.TAMKHome
		}
	}
	return filepath.Join(base, name)
}

func (c *Config) IsTermux() bool {
	return c.Env == EnvTermux
}

func (c *Config) DetectPackageName(company, name string) string {
	return "com." + packageSegment(company, "dev") + "." + packageSegment(name, "app")
}

// packageSegment reduces a free-form string to a valid package segment:
// lowercase ASCII letters/digits only, starting with a letter.
func packageSegment(s, fallback string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	seg := b.String()
	if seg == "" {
		return fallback
	}
	if seg[0] >= '0' && seg[0] <= '9' {
		seg = "a" + seg
	}
	return seg
}

// DisplayPath renders a path the way a person reads it on a narrow
// terminal: relative to the current directory when the target lives
// there ("./MyApp", "./MyApp/app.apk"), "~"-shortened when it lives
// under the home directory, and absolute only when neither applies.
// The absolute form is what made the success screen wrap mid-path on
// a phone ("/data/data/com.termux/files/home/projects/..."), burying
// the one part the user actually needs: where, relative to here.
func DisplayPath(path string) string {
	if path == "" {
		return path
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return filepath.ToSlash(clean)
	}
	if cwd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(cwd, clean); err == nil {
			switch {
			case rel == ".":
				return "."
			case rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)):
				return "./" + filepath.ToSlash(rel)
			case !strings.HasPrefix(rel, ".."+string(os.PathSeparator)+".."):
				// One level up is still short and unambiguous
				// ("../MyApp"); deeper climbs read worse than "~".
				return filepath.ToSlash(rel)
			}
		}
	}
	if home := HomeDir(); home != "" {
		if clean == home {
			return "~"
		}
		if strings.HasPrefix(clean, home+string(os.PathSeparator)) {
			return "~/" + filepath.ToSlash(strings.TrimPrefix(clean, home+string(os.PathSeparator)))
		}
	}
	return filepath.ToSlash(clean)
}

func SecurePath(base string, parts ...string) string {
	elem := append([]string{base}, parts...)
	p := filepath.Join(elem...)
	p = filepath.Clean(p)

	cleanBase := filepath.Clean(base)
	if p != cleanBase && !strings.HasPrefix(p, cleanBase+string(os.PathSeparator)) {
		return cleanBase
	}
	return p
}

// HomeDir resolves the user's home directory without desktop
// assumptions. The old fallback returned /root on Linux and /tmp
// elsewhere; neither is writable inside Termux (there is no usable
// /tmp at the standard path there), so every path derived from it
// broke when HOME was scrubbed from the environment.
//
// A candidate is only accepted when it can actually hold private,
// executable state: never empty, never the filesystem root, and never
// shared storage (/sdcard) inside Termux, where files cannot be made
// executable and symlinks do not work. os.UserHomeDir on Android
// falls back to /sdcard when HOME is unset, which is exactly the
// value that must not be trusted there; the Termux home is instead
// reconstructed from $PREFIX (.../files/usr -> .../files/home).
func HomeDir() string {
	if home, err := os.UserHomeDir(); err == nil && validHome(home) {
		return home
	}
	if home := os.Getenv("HOME"); validHome(home) {
		return home
	}
	if prefix := TermuxPrefix(); prefix != "" {
		return filepath.Join(filepath.Dir(prefix), "home")
	}
	if home := os.Getenv("TAMK_HOME"); validStateRoot(home) {
		if parent := filepath.Dir(filepath.Clean(home)); validHome(parent) {
			return parent
		}
	}
	// Last resort only: no home signal at all. State then lives under
	// the working directory instead of failing every command; this
	// path is unreachable on Termux, Linux, macOS and Windows with an
	// intact environment.
	if cwd, err := os.Getwd(); err == nil && validHome(cwd) {
		return cwd
	}
	return ""
}

func validHome(home string) bool {
	if home == "" {
		return false
	}
	clean := filepath.Clean(home)
	if clean == string(os.PathSeparator) || clean == "." {
		return false
	}
	if TermuxPrefix() != "" && (clean == "/sdcard" || strings.HasPrefix(clean, "/sdcard/")) {
		return false
	}
	return true
}
