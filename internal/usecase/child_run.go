package usecase

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Subprocesses that handle untrusted input or execute project code
// (deep-scan tools parsing a package, the downloaded update binary
// probed before install, the JVM running project tests) run with
// the smallest environment and home that still lets them work: an
// allowlisted environment (never the caller's tokens or keystore
// password) and HOME plus the JVM temp directory inside a scratch
// directory the caller owns.
//
// Filesystem confinement of the child itself needs the Landlock
// fields Go 1.28 adds to syscall.SysProcAttr on Linux
// (UseLandlock/LandlockFD/LandlockFlags plus NoNewPrivs); the
// official line builds with Go 1.26, which does not have them, so
// here the child still runs unconfined and the note says so on
// Linux. The experimental Gecko line, whose standard library
// already carries the fields from its go1.28rc1 pin, confines the
// same children today. Even there, Landlock's TCP rights do not
// cover MPTCP, so no network barrier is promised.

func childScratchHome(scratch string) string {
	return filepath.Join(scratch, "home")
}

// childEnv is the allowlisted environment for one child run.
// Everything not listed, including any secret the caller exported
// for tamk itself, stays out of the child.
func childEnv(scratch string) []string {
	home := childScratchHome(scratch)
	tmp := filepath.Join(scratch, "tmp")
	_ = os.MkdirAll(home, 0o700)
	_ = os.MkdirAll(tmp, 0o700)
	env := []string{
		"HOME=" + home,
		"TMPDIR=" + tmp,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
	}
	for _, name := range []string{"PATH", "LANG", "LC_ALL", "JAVA_HOME"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// jvmScratchArgv points a JVM child at the scratch home and temp
// directory. The JVM reads user.home from the password database,
// not from $HOME, so the environment alone cannot move tool config
// or framework caches into the scratch.
func jvmScratchArgv(argv []string, scratch string) []string {
	if len(argv) == 0 {
		return argv
	}
	base := strings.ToLower(filepath.Base(argv[0]))
	if base != "java" && base != "java.exe" {
		return argv
	}
	out := []string{
		argv[0],
		"-Duser.home=" + childScratchHome(scratch),
		"-Djava.io.tmpdir=" + filepath.Join(scratch, "tmp"),
	}
	return append(out, argv[1:]...)
}

// childSpec describes one child process that should run confined
// where the platform supports it. argv is the final command line
// (already through jvmScratchArgv for JVM children); readPaths are
// the files and directories the child may read besides the system
// and tool directories; scratch is the only writable directory;
// subject names the child in the confinement note ("the tool",
// "the downloaded binary", "the test JVM").
type childSpec struct {
	argv      []string
	readPaths []string
	scratch   string
	subject   string
}

// prepareChild applies the environment allowlist to one child
// command and returns the confinement note for the report or log.
// On this line the note names the unconfined run on Linux instead
// of implying a barrier; other platforms make no claim.
func prepareChild(cmd *exec.Cmd, spec childSpec) string {
	cmd.Env = childEnv(spec.scratch)
	if runtime.GOOS == "linux" {
		return "; Landlock confinement needs the Go 1.28 SysProcAttr fields, so " + spec.subject + " ran unconfined on this line"
	}
	return ""
}

// prepareScanTool is the deep-scan spelling of prepareChild.
func prepareScanTool(cmd *exec.Cmd, argv []string, apkPath, scratch string) string {
	spec := childSpec{argv: argv, scratch: scratch, subject: "the tool"}
	if apkPath != "" {
		spec.readPaths = []string{apkPath}
	}
	return prepareChild(cmd, spec)
}
