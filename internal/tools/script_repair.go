//go:build !windows

package tools

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Managed script repair for Termux.
//
// The pinned archives tamk downloads ship shell scripts written for a
// desktop layout: the Kotlin compiler launcher starts with
// "#!/usr/bin/env bash". Termux has no /usr at all — everything lives
// under $PREFIX — so the kernel refuses to exec that script
// (ENOENT, no output) when tamk starts it directly. An interactive
// Termux shell masks the problem because termux-exec rewrites such
// paths through LD_PRELOAD, but that rewrite does not apply to a
// child process tamk execs itself, so the managed copy looked
// installed, resolved first, and then failed every build with an
// empty cause while the working package copy sat unused.
//
// The repair is deliberately narrow and only ever runs inside
// Termux: a managed script whose interpreter does not exist (or
// whose env program cannot be found, or that lost its executable
// bit) gets its shebang rewritten to the same interpreter under
// $PREFIX — "#!$PREFIX/bin/bash", or "#!$PREFIX/bin/env bash" when
// the program is not in $PREFIX/bin — and scripts under a bin/
// directory are made executable. Nothing outside the managed tools
// directory is touched, no file content beyond the first line
// changes, and outside Termux extraction stays verbatim.

// repairNoticeOnce keeps the plain-language repair notice to one
// line per process, whichever path repaired first: setup's repair
// pass, the setup preflight resolving tools, or a build resolving
// the managed copy.
var repairNoticeOnce sync.Once

func noticeRepair() {
	repairNoticeOnce.Do(func() {
		logger.Info("Repaired the downloaded build tools for this device")
	})
}

// termuxRepairPrefix returns the prefix scripts must point at, or ""
// when this is not Termux and nothing may be rewritten.
func termuxRepairPrefix() string {
	if !config.IsTermuxEnv() {
		return ""
	}
	return config.TermuxPrefix()
}

// shebangProgram parses a "#!" line into the program that would run
// and its arguments. The env form ("#!/usr/bin/env bash",
// "#!/usr/bin/env -S bash -e") reports the program env would look
// up; a direct form ("#!/bin/sh -e") reports the interpreter base
// name. ok is false when the line is not a usable shebang.
func shebangProgram(line string) (interp, program string, args []string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimRight(line, "\r\n"), "#!")
	if !found {
		return "", "", nil, false
	}
	fields := strings.Fields(strings.TrimSpace(rest))
	if len(fields) == 0 {
		return "", "", nil, false
	}
	interp = fields[0]
	if filepath.Base(interp) != "env" {
		return interp, filepath.Base(interp), fields[1:], true
	}
	// env form: skip env's own options (-S, -i, VAR=value, ...) to
	// reach the program it would execute.
	for i := 1; i < len(fields); i++ {
		field := fields[i]
		if strings.HasPrefix(field, "-") || strings.Contains(field, "=") {
			continue
		}
		return interp, filepath.Base(field), fields[i+1:], true
	}
	return "", "", nil, false
}

// readShebangLine returns the first line of path when it is a
// script, without reading a whole jar or binary into memory.
func readShebangLine(path string) (string, bool) {
	f, err := os.Open(path) // #nosec G304 -- managed tool path inside the tools directory
	if err != nil {
		return "", false
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, 1024))
	if err != nil || !bytes.HasPrefix(head, []byte("#!")) {
		return "", false
	}
	line, _, _ := strings.Cut(string(head), "\n")
	return line, true
}

// scriptRuns reports whether the kernel could exec the file at
// path: it must carry an executable bit and, when it is a script,
// its interpreter must exist and (for the env form) the program env
// would look up must be findable. A non-script executable (a native
// binary, a jar run through java) runs as far as this check can
// tell; actually probing its version is the setup validation's job.
func scriptRuns(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	line, isScript := readShebangLine(path)
	if !isScript {
		// A jar is run through java and needs no executable
		// bit; a native binary is exec'd directly and does.
		return strings.HasSuffix(path, ".jar") || info.Mode()&0o111 != 0
	}
	if info.Mode()&0o111 == 0 {
		return false
	}
	interp, program, _, ok := shebangProgram(line)
	if !ok {
		return false
	}
	if prefix := termuxRepairPrefix(); prefix != "" {
		// Inside Termux an interpreter outside the prefix
		// (/usr/bin/env, /bin/sh) does not exist on the device,
		// whatever a desktop test host happens to have at that
		// path: the desktop layout is exactly what is broken.
		if rel, err := filepath.Rel(prefix, interp); err != nil ||
			rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return false
		}
	}
	if _, err := os.Stat(interp); err != nil {
		return false
	}
	if filepath.Base(interp) == "env" {
		// env looks the program up on the PATH the build
		// inherits; when that PATH cannot find it (scrubbed
		// environment), the script does not run and the repair
		// points the shebang straight at the interpreter,
		// which needs no PATH at all.
		if _, err := exec.LookPath(program); err != nil {
			return false
		}
	}
	return true
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// repairedShebang renders the replacement first line for a script
// that named program under a layout Termux does not have. The
// interpreter under $PREFIX/bin is preferred directly — the kernel
// execs it with no PATH lookup in between — and the env form is
// kept only when the program is not installed in the prefix.
func repairedShebang(prefix, program string, args []string) string {
	line := "#!" + filepath.Join(prefix, "bin", "env") + " " + program
	if fileExists(filepath.Join(prefix, "bin", program)) {
		line = "#!" + filepath.Join(prefix, "bin", program)
	}
	if len(args) > 0 {
		line += " " + strings.Join(args, " ")
	}
	return line
}

// repairManagedScript fixes one managed file in place when it is a
// script Termux cannot exec, or a bin/ entry that lost its
// executable bit. It reports whether anything changed. Outside
// Termux it is always a no-op: desktop extraction stays verbatim.
func repairManagedScript(path string) (bool, error) {
	prefix := termuxRepairPrefix()
	if prefix == "" {
		return false, nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false, nil
	}
	inBin := filepath.Base(filepath.Dir(path)) == "bin"
	// Native tools sit directly in build-tools/ with no extension
	// (aapt2, zipalign, dexdump); the text files beside them
	// (NOTICE.txt, source.properties) must not gain an exec bit.
	nativeTool := filepath.Base(filepath.Dir(path)) == "build-tools" &&
		!strings.Contains(filepath.Base(path), ".")
	line, isScript := readShebangLine(path)
	needsExec := (isScript || inBin || nativeTool) && info.Mode()&0o111 == 0
	if !isScript {
		if needsExec {
			if err := os.Chmod(path, 0o755); err != nil { // #nosec G302 -- a managed bin/ entry must be executable to run at all
				return false, err
			}
			noticeRepair()
			return true, nil
		}
		return false, nil
	}
	if scriptRuns(path) && !needsExec {
		return false, nil
	}
	_, program, args, ok := shebangProgram(line)
	if !ok {
		// An unparseable shebang is not something to guess at;
		// the version probe will report the tool as not
		// running and setup will say so instead of guessing.
		if needsExec {
			if err := os.Chmod(path, 0o755); err != nil { // #nosec G302 -- see above
				return false, err
			}
			noticeRepair()
			return true, nil
		}
		return false, nil
	}
	data, err := os.ReadFile(path) // #nosec G304 -- managed tool path inside the tools directory
	if err != nil {
		return false, err
	}
	_, rest, _ := strings.Cut(string(data), "\n")
	content := repairedShebang(prefix, program, args) + "\n" + rest
	if err := writeFileAtomic(path, []byte(content), 0o755); err != nil {
		return false, err
	}
	logger.Debug(fmt.Sprintf("Repaired managed script %s for this device", path))
	noticeRepair()
	return true, nil
}

// writeFileAtomic replaces path through a sibling temp file so an
// interrupted repair never leaves a half-written launcher behind.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tamk-repair-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// repairManagedScripts walks a managed tools tree and repairs every
// script Termux cannot exec, returning the paths it changed. It is
// the in-place fix for an installation downloaded before the
// extraction repair existed: no re-download, nothing deleted. A
// missing tree is not an error (nothing downloaded yet).
func repairManagedScripts(root string) ([]string, error) {
	if termuxRepairPrefix() == "" {
		return nil, nil
	}
	var repaired []string
	var failures []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if path == root {
				return nil
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		changed, repairErr := repairManagedScript(path)
		if repairErr != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", path, repairErr))
			return nil
		}
		if changed {
			repaired = append(repaired, path)
		}
		return nil
	})
	if err != nil {
		return repaired, err
	}
	if len(failures) > 0 {
		return repaired, fmt.Errorf("could not repair every downloaded build tool: %s", strings.Join(failures, "; "))
	}
	return repaired, nil
}
