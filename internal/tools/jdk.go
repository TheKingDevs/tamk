package tools

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
)

// TermuxJDKPackage is the Termux package that provides the JDK 21
// tools (java, javac, keytool, ...). The package installs the JDK
// under $PREFIX/lib/jvm/java-21-openjdk and registers the binaries in
// $PREFIX/bin through update-alternatives.
const TermuxJDKPackage = "openjdk-21"

// ErrJDKToolNotFound matches every *MissingJDKToolError.
var ErrJDKToolNotFound = errors.New("JDK tool not found")

// MissingJDKToolError reports a JDK tool (keytool, java, javac) that
// could not be resolved anywhere tamk looks. Guidance carries the
// exact install command for the current platform so callers can show
// it before asking the user for anything else (a keystore password,
// a long build) instead of failing late with a bare exec error.
type MissingJDKToolError struct {
	Tool     string
	Guidance string
}

func (e *MissingJDKToolError) Error() string {
	return fmt.Sprintf("%s not found: %s", e.Tool, e.Guidance)
}

func (e *MissingJDKToolError) Is(target error) bool {
	return target == ErrJDKToolNotFound
}

// JDKInstallGuidance returns the exact command that installs a JDK 21
// (which ships keytool) on the current platform.
func JDKInstallGuidance() string {
	return jdkInstallGuidance(runtime.GOOS, config.IsTermuxEnv())
}

func jdkInstallGuidance(goos string, termux bool) string {
	if termux {
		return "install a JDK 21 (keytool ships with the JDK, not with android-tools): " +
			"pkg install -y " + TermuxJDKPackage +
			" (tamk then finds keytool under $PREFIX/lib/jvm/java-21-openjdk/bin even when it is not on the PATH)"
	}
	switch goos {
	case "windows":
		return "install a JDK 21 (keytool ships with the JDK): " +
			"winget install --exact --id Microsoft.OpenJDK.21" +
			", then open a new terminal so the PATH/JAVA_HOME update takes effect"
	case "darwin":
		return "install a JDK 21 (keytool ships with the JDK): " +
			"brew install openjdk@21" +
			" (if keytool is still not on the PATH, set JAVA_HOME to \"$(brew --prefix openjdk@21)/libexec/openjdk.jdk/Contents/Home\")"
	case "android":
		return "install a JDK 21 (keytool ships with the JDK): " +
			"pkg install -y " + TermuxJDKPackage
	default:
		return "install a JDK 21 (keytool ships with the JDK, not a JRE): " +
			"Debian/Ubuntu: sudo apt install openjdk-21-jdk; " +
			"Fedora: sudo dnf install java-21-openjdk-devel; " +
			"Arch: sudo pacman -S jdk21-openjdk" +
			" — or set JAVA_HOME to an existing JDK 21"
	}
}

// IsJDKTool reports whether name is a tool that ships with the JDK and
// must therefore resolve through the JDK locations, not only the PATH.
func IsJDKTool(name string) bool {
	switch strings.TrimSuffix(name, ".exe") {
	case toolJava, toolKeytool, toolJavac, "jarsigner":
		return true
	}
	return false
}

// jdkResolver resolves one JDK tool. Every external signal is a field
// so precedence can be tested without touching the real environment.
type jdkResolver struct {
	lookPath     func(string) (string, error)
	getenv       func(string) string
	stat         func(string) (os.FileInfo, error)
	readDir      func(string) ([]os.DirEntry, error)
	goos         string
	termux       bool
	termuxPrefix string
	toolsDir     string
	home         string
}

func newJDKResolver(toolsDir string) jdkResolver {
	return jdkResolver{
		lookPath:     exec.LookPath,
		getenv:       os.Getenv,
		stat:         os.Stat,
		readDir:      os.ReadDir,
		goos:         runtime.GOOS,
		termux:       config.IsTermuxEnv(),
		termuxPrefix: config.TermuxPrefix(),
		toolsDir:     toolsDir,
		home:         config.HomeDir(),
	}
}

// ResolveJDKTool finds a JDK tool (keytool, java, javac) in this
// order: PATH, $JAVA_HOME/bin, the Termux JVM under $PREFIX
// (lib/jvm/java-21-openjdk first, then other installed JVMs, then
// $PREFIX/bin where update-alternatives links them), the tamk managed
// tools directory, and finally the usual desktop JDK locations. A
// missing tool returns *MissingJDKToolError with the install command
// for this platform.
func ResolveJDKTool(name, toolsDir string) (string, error) {
	return newJDKResolver(toolsDir).resolve(name)
}

// ResolveKeytool resolves keytool; see ResolveJDKTool.
func ResolveKeytool(toolsDir string) (string, error) {
	return ResolveJDKTool(toolKeytool, toolsDir)
}

// ResolveJava resolves java; see ResolveJDKTool.
func ResolveJava(toolsDir string) (string, error) {
	return ResolveJDKTool(toolJava, toolsDir)
}

// ResolveJavac resolves javac; see ResolveJDKTool.
func ResolveJavac(toolsDir string) (string, error) {
	return ResolveJDKTool(toolJavac, toolsDir)
}

func (r jdkResolver) resolve(name string) (string, error) {
	base := strings.TrimSuffix(name, ".exe")

	// 1. PATH. On Windows the executable carries the .exe suffix;
	// LookPath applies PATHEXT, but try both spellings explicitly so
	// a plain "java" request still finds java.exe.
	for _, candidate := range r.exeNames(base) {
		if path, err := r.lookPath(candidate); err == nil && path != "" {
			return path, nil
		}
	}

	// 2. JAVA_HOME.
	if javaHome := r.getenv("JAVA_HOME"); javaHome != "" {
		if path, ok := r.executableIn(filepath.Join(javaHome, "bin"), base); ok {
			return path, nil
		}
	}

	// 3. Termux JVM under $PREFIX. The JDK package installs to
	// lib/jvm/java-21-openjdk and links $PREFIX/bin through
	// update-alternatives; a scrubbed PATH (or an alternatives entry
	// pointing at another version) must not hide the JDK 21 copy.
	if prefix := r.prefix(); prefix != "" {
		for _, binDir := range r.termuxJVMBinDirs(prefix) {
			if path, ok := r.executableIn(binDir, base); ok {
				return path, nil
			}
		}
		if path, ok := r.executableIn(filepath.Join(prefix, "bin"), base); ok {
			return path, nil
		}
	}

	// 4. Managed tools directory (tamk setup output or a JDK dropped
	// there by hand).
	if r.toolsDir != "" {
		for _, binDir := range []string{
			filepath.Join(r.toolsDir, "bin"),
			r.toolsDir,
			filepath.Join(r.toolsDir, "jdk", "bin"),
			filepath.Join(r.toolsDir, "openjdk-21", "bin"),
			filepath.Join(r.toolsDir, "java-21-openjdk", "bin"),
		} {
			if path, ok := r.executableIn(binDir, base); ok {
				return path, nil
			}
		}
		for _, binDir := range r.globBinDirs(filepath.Join(r.toolsDir, "lib", "jvm"), "") {
			if path, ok := r.executableIn(binDir, base); ok {
				return path, nil
			}
		}
	}

	// 5. Usual desktop locations, for JDKs installed but not put on
	// the PATH (Homebrew's keg-only openjdk@21 is the common case).
	// Skipped inside Termux: those paths do not exist there, and a
	// linux build running in Termux must not "find" a desktop JDK
	// that cannot run.
	if r.termux {
		return "", &MissingJDKToolError{
			Tool:     base,
			Guidance: jdkInstallGuidance(r.goos, r.termux),
		}
	}
	for _, binDir := range r.desktopBinDirs() {
		if path, ok := r.executableIn(binDir, base); ok {
			return path, nil
		}
	}

	return "", &MissingJDKToolError{
		Tool:     base,
		Guidance: jdkInstallGuidance(r.goos, r.termux),
	}
}

func (r jdkResolver) prefix() string {
	if r.termuxPrefix != "" {
		return r.termuxPrefix
	}
	// $PREFIX is a Termux convention; honor it even when the other
	// Termux signals were scrubbed from the environment.
	return r.getenv("PREFIX")
}

func (r jdkResolver) exeNames(base string) []string {
	if r.goos == "windows" {
		return []string{base + ".exe", base}
	}
	return []string{base}
}

func (r jdkResolver) executableIn(dir, base string) (string, bool) {
	for _, name := range r.exeNames(base) {
		path := filepath.Join(dir, name)
		info, err := r.stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		if r.goos != "windows" && info.Mode()&0o111 == 0 {
			continue
		}
		return path, true
	}
	return "", false
}

// termuxJVMBinDirs lists $PREFIX/lib/jvm/*/bin with java-21-openjdk
// first and the remaining JVMs newest-first by numeric version, so
// an older JDK still works when 21 is absent but never shadows it.
func (r jdkResolver) termuxJVMBinDirs(prefix string) []string {
	jvmRoot := filepath.Join(prefix, "lib", "jvm")
	dirs := []string{filepath.Join(jvmRoot, "java-21-openjdk", "bin")}
	for _, dir := range r.globBinDirs(jvmRoot, "") {
		if dir != dirs[0] {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// globBinDirs returns <root>/<entry><suffix>/bin for every directory
// entry under root, newest JDK first. The order is numeric per
// version component, never lexicographic: as text "java-9-openjdk"
// sorts after "java-17-openjdk" and "21.0.2" after "21.0.10", which
// would let the older JDK shadow the newer one.
func (r jdkResolver) globBinDirs(root, suffix string) []string {
	entries, err := r.readDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool {
		return jdkDirSortsBefore(names[i], names[j])
	})
	dirs := make([]string, 0, len(names))
	for _, name := range names {
		dirs = append(dirs, filepath.Join(root, name+suffix, "bin"))
	}
	return dirs
}

// jdkDirSortsBefore reports whether JVM directory a is tried before
// b: the higher numeric version first, a versioned name before an
// unversioned one ("default-java"), and descending name order as
// the deterministic tie-break.
func jdkDirSortsBefore(a, b string) bool {
	versionA, okA := jdkDirVersion(a)
	versionB, okB := jdkDirVersion(b)
	if okA && okB {
		if cmp, known := CompareVersions(versionA, versionB); known && cmp != 0 {
			return cmp > 0
		}
	} else if okA != okB {
		return okA
	}
	return a > b
}

// jdkDirVersion extracts the first dotted numeric version in a JVM
// directory name ("java-21.0.10-openjdk" -> "21.0.10",
// "java-1.8.0-openjdk-amd64" -> "1.8.0", "temurin-21.jdk" -> "21").
// Only that first token counts, so trailing architecture numbers
// ("-amd64") never pose as a version component.
func jdkDirVersion(name string) (string, bool) {
	start := -1
	for i := 0; i < len(name); i++ {
		if name[i] >= '0' && name[i] <= '9' {
			start = i
			break
		}
	}
	if start < 0 {
		return "", false
	}
	end := start
	for end < len(name) && ((name[end] >= '0' && name[end] <= '9') || name[end] == '.') {
		end++
	}
	version := strings.TrimRight(name[start:end], ".")
	return version, version != ""
}

func (r jdkResolver) desktopBinDirs() []string {
	var dirs []string
	if r.home != "" {
		dirs = append(dirs, filepath.Join(r.home, ".local", "bin"))
	}
	dirs = append(dirs, filepath.Join("/usr", "local", "bin"))
	switch r.goos {
	case "darwin":
		dirs = append(dirs,
			"/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home/bin",
			"/opt/homebrew/opt/openjdk@21/bin",
			"/usr/local/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home/bin",
			"/usr/local/opt/openjdk@21/bin",
		)
		dirs = append(dirs, r.globBinDirs("/Library/Java/JavaVirtualMachines", "/Contents/Home")...)
	case "linux":
		dirs = append(dirs, r.globBinDirs("/usr/lib/jvm", "")...)
	}
	return dirs
}

// JDKHome returns the home directory of the resolved JDK (the parent
// of bin/java), or "" when java cannot be resolved or does not live
// in a bin directory. Child tools that locate Java through JAVA_HOME
// (the kotlinc script) need it when java only exists in the Termux
// JVM tree and the PATH was scrubbed.
func JDKHome(toolsDir string) string {
	java, err := ResolveJava(toolsDir)
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(java); err == nil {
		java = resolved
	}
	binDir := filepath.Dir(java)
	if filepath.Base(binDir) != "bin" {
		return ""
	}
	return filepath.Dir(binDir)
}
