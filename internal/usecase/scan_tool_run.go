package usecase

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Deep-scan tools parse an untrusted package, so they run with the
// smallest environment and home that still lets them work: an
// allowlisted environment (never the caller's tokens or keystore
// password) and HOME plus the JVM temp directory inside the scan
// scratch.
//
// Filesystem confinement of the child itself needs the Landlock
// fields Go 1.28 adds to syscall.SysProcAttr on Linux
// (UseLandlock/LandlockFD/LandlockFlags plus NoNewPrivs); the
// official line builds with Go 1.26, which does not have them, so
// here the tool still runs unconfined and the report note says
// so on Linux. The experimental Gecko line, whose standard
// library already carries the fields from its go1.28rc1 pin,
// confines the same tools today. Even there, Landlock's TCP
// rights do not cover MPTCP, so no network barrier is promised.

func scanToolScratchHome(scratch string) string {
	return filepath.Join(scratch, "home")
}

// scanToolEnv is the allowlisted environment for one deep-scan
// tool run. Everything not listed, including any secret the
// caller exported for tamk itself, stays out of the child.
func scanToolEnv(scratch string) []string {
	home := scanToolScratchHome(scratch)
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

// scanToolArgv points a JVM tool at the scratch home and temp
// directory. The JVM reads user.home from the password database,
// not from $HOME, so the environment alone cannot move jadx's
// config or apktool's framework cache into the scratch.
func scanToolArgv(argv []string, scratch string) []string {
	if len(argv) == 0 {
		return argv
	}
	base := strings.ToLower(filepath.Base(argv[0]))
	if base != "java" && base != "java.exe" {
		return argv
	}
	out := []string{
		argv[0],
		"-Duser.home=" + scanToolScratchHome(scratch),
		"-Djava.io.tmpdir=" + filepath.Join(scratch, "tmp"),
	}
	return append(out, argv[1:]...)
}

// prepareScanTool applies the environment allowlist to one
// deep-scan tool command and returns the confinement note for
// the report detail. argv must already have passed through
// scanToolArgv.
func prepareScanTool(cmd *exec.Cmd, argv []string, apkPath, scratch string) string {
	cmd.Env = scanToolEnv(scratch)
	if runtime.GOOS == "linux" {
		return "; Landlock confinement needs the Go 1.28 SysProcAttr fields, so the tool ran unconfined on this line"
	}
	return ""
}
