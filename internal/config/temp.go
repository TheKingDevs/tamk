package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// IsTermuxEnv reports whether the process is running inside Termux.
// No single signal is reliable on its own: TERMUX_VERSION is exported by
// recent Termux, PREFIX survives most environment scrubbing, the package
// directory exists on every install, and an android/arm64 build of tamk
// only ever targets Termux. A linux/arm64 build running inside Termux
// (proot, manual cross-compile) is covered by the environment signals.
func IsTermuxEnv() bool {
	if os.Getenv("TERMUX_VERSION") != "" {
		return true
	}
	if strings.Contains(os.Getenv("PREFIX"), "com.termux") {
		return true
	}
	if _, err := os.Stat("/data/data/com.termux"); err == nil {
		return true
	}
	return runtime.GOOS == "android"
}

// TermuxPrefix returns the Termux prefix directory ($PREFIX), falling
// back to the standard package location when the variable was scrubbed
// from the environment. It returns "" outside Termux.
func TermuxPrefix() string {
	if prefix := os.Getenv("PREFIX"); prefix != "" {
		return prefix
	}
	if IsTermuxEnv() {
		return "/data/data/com.termux/files/usr"
	}
	return ""
}

// TempDir resolves a writable temporary directory without assuming the
// desktop-Linux layout. Termux has no usable /tmp at the standard path:
// its temporary directory is $PREFIX/tmp and TMPDIR points there only
// when the environment is intact. A scrubbed environment (env -i, cron,
// shortcuts, subprocesses that drop variables) leaves TMPDIR unset and
// os.TempDir falls back to /tmp, which does not exist there.
//
// Preference order, first writable candidate wins:
//  1. $TMPDIR, when set and writable;
//  2. $PREFIX/tmp inside Termux;
//  3. $TAMK_HOME/tmp, next to the rest of tamk's state;
//  4. $HOME/.cache/tamk/tmp;
//  5. os.TempDir(), only when it is not the bare /tmp inside Termux.
//
// Directories tamk creates for itself are made with 0o700. Candidates
// owned by the system (TMPDIR, $PREFIX/tmp) are created if missing but
// never chmodded.
func TempDir() (string, error) {
	type candidate struct {
		path string
		own  bool // tamk-owned: create with restricted permissions
	}
	var candidates []candidate
	if tmp := os.Getenv("TMPDIR"); tmp != "" {
		candidates = append(candidates, candidate{tmp, false})
	}
	if prefix := TermuxPrefix(); prefix != "" {
		candidates = append(candidates, candidate{filepath.Join(prefix, "tmp"), false})
	}
	if home := os.Getenv("TAMK_HOME"); home != "" {
		candidates = append(candidates, candidate{filepath.Join(home, "tmp"), true})
	}
	if home := HomeDir(); home != "" {
		candidates = append(candidates, candidate{filepath.Join(home, ".cache", "tamk", "tmp"), true})
	}
	if sys := os.TempDir(); sys != "" && (!IsTermuxEnv() || sys != "/tmp") {
		candidates = append(candidates, candidate{sys, false})
	}

	var lastErr error
	for _, c := range candidates {
		if err := probeTempDir(c.path, c.own); err != nil {
			lastErr = err
			continue
		}
		return c.path, nil
	}
	return "", fmt.Errorf("no writable temporary directory found: %w", lastErr)
}

// probeTempDir makes sure dir exists and accepts a new file. The probe
// file is removed immediately; nothing is left behind.
func probeTempDir(dir string, own bool) error {
	if own {
		if err := os.MkdirAll(dir, 0o700); err != nil { // #nosec G703 -- dir comes from the user's own environment (TMPDIR/PREFIX/TAMK_HOME/HOME), not from untrusted input
			return err
		}
		// MkdirAll does not tighten an existing directory.
		_ = os.Chmod(dir, 0o700) // #nosec G703,G302 -- tightening a tamk-owned directory to owner-only
	} else if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G703,G301 -- system temp dir (TMPDIR/$PREFIX/tmp) keeps its platform permissions; tamk only ensures it exists
		return err
	}
	f, err := os.CreateTemp(dir, ".tamk-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name) // #nosec G703 -- name is the probe file CreateTemp just created in dir
}

// MkdirTemp is os.MkdirTemp rooted at TempDir instead of os.TempDir.
func MkdirTemp(pattern string) (string, error) {
	base, err := TempDir()
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(base, pattern)
}

// EnsureTempEnv exports a working TMPDIR when the inherited one is
// missing or unwritable, so child processes (kotlinc, java, keytool and
// their shell wrappers, which resolve their own temporary directory
// from TMPDIR) do not fall back to a nonexistent /tmp inside Termux.
// A valid inherited TMPDIR is left untouched.
func EnsureTempEnv() {
	if tmp := os.Getenv("TMPDIR"); tmp != "" {
		if err := probeTempDir(tmp, false); err == nil {
			return
		}
	}
	if dir, err := TempDir(); err == nil {
		_ = os.Setenv("TMPDIR", dir)
	}
}
