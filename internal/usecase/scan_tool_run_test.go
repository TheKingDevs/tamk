package usecase

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestScanToolEnvAllowlist(t *testing.T) {
	t.Setenv("TAMK_KEYSTORE_PASSWORD", "must-not-leak")
	t.Setenv("PATH", "/usr/bin")
	scratch := t.TempDir()
	env := scanToolEnv(scratch)
	for _, entry := range env {
		if strings.Contains(entry, "must-not-leak") || strings.HasPrefix(entry, "TAMK_") {
			t.Fatalf("secret leaked into scan tool env: %s", entry)
		}
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "HOME="+scanToolScratchHome(scratch)) {
		t.Fatalf("scratch home missing from env: %s", joined)
	}
	if !strings.Contains(joined, "PATH=/usr/bin") {
		t.Fatalf("PATH missing from env: %s", joined)
	}
}

func TestScanToolArgvJVMScratch(t *testing.T) {
	scratch := t.TempDir()
	argv := scanToolArgv([]string{"/opt/jdk/bin/java", "-jar", "/tools/apktool.jar", "d"}, scratch)
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "-Duser.home="+scanToolScratchHome(scratch)) {
		t.Fatalf("user.home not redirected: %s", joined)
	}
	if !strings.Contains(joined, "-Djava.io.tmpdir=") {
		t.Fatalf("tmpdir not redirected: %s", joined)
	}
	plain := scanToolArgv([]string{"/usr/bin/jadx", "--version"}, scratch)
	if len(plain) != 2 {
		t.Fatalf("non-JVM argv changed: %v", plain)
	}
}

// The official line cannot confine the child yet (the Landlock
// SysProcAttr fields arrive with Go 1.28); on Linux the report
// note must name the unconfined run instead of implying a
// barrier, and other platforms make no claim at all.
func TestPrepareScanToolNote(t *testing.T) {
	scratch := t.TempDir()
	cmd := exec.Command("/usr/bin/cat", "x")
	note := prepareScanTool(cmd, []string{"/usr/bin/cat", "x"}, "", scratch)
	if len(cmd.Env) == 0 {
		t.Fatal("allowlisted env not applied")
	}
	if runtime.GOOS == "linux" {
		if !strings.Contains(note, "ran unconfined") {
			t.Fatalf("linux note must name the unconfined run: %q", note)
		}
	} else if note != "" {
		t.Fatalf("non-linux note must make no claim: %q", note)
	}
}
