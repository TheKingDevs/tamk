package cli

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/usecase"
)

// termuxFixture simulates a Termux tree without a JDK: empty PATH
// (plus a fake pkg), no JAVA_HOME, $PREFIX with no JVM in it.
type termuxFixture struct {
	uc       *usecase.CreateProjectUseCase
	prefix   string
	projects string
	pkgLog   string
}

func newTermuxFixture(t *testing.T, pkgScript string) *termuxFixture {
	t.Helper()
	root := t.TempDir()
	prefix := filepath.Join(root, "usr")
	home := filepath.Join(root, "home")
	fakeBin := filepath.Join(root, "fakebin")
	for _, dir := range []string{prefix, home, fakeBin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pkgLog := filepath.Join(root, "pkg.log")
	if pkgScript != "" {
		script := "#!/bin/sh\necho \"$@\" >> " + pkgLog + "\n" + pkgScript + "\n"
		if err := os.WriteFile(filepath.Join(fakeBin, "pkg"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", fakeBin)
	t.Setenv("JAVA_HOME", "")
	t.Setenv("PREFIX", prefix)
	t.Setenv("TERMUX_VERSION", "test")
	t.Setenv("HOME", home)
	t.Setenv("TAMK_HOME", filepath.Join(home, ".tamk"))

	cfg := config.New()
	cfg.TAMKHome = filepath.Join(home, ".tamk")
	cfg.ToolsDir = filepath.Join(cfg.TAMKHome, "tools", "android")
	cfg.ProjectDir = filepath.Join(root, "projects")
	uc := usecase.NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg))
	return &termuxFixture{uc: uc, prefix: prefix, projects: cfg.ProjectDir, pkgLog: pkgLog}
}

func answerWizard(t *testing.T, input string, tty bool) {
	t.Helper()
	oldReader, oldTTY := stdinReader, stdinIsTerminal
	stdinReader = bufio.NewReader(strings.NewReader(input))
	stdinIsTerminal = func() bool { return tty }
	t.Cleanup(func() { stdinReader, stdinIsTerminal = oldReader, oldTTY })
}

// Accepting the offer runs `pkg install -y openjdk-21` (fake pkg
// here, which drops a keytool into the JVM tree like the real
// package) and the preflight then passes in the same process.
func TestEnsureKeytoolInstallOfferAccepted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Termux pkg offer: the fake pkg is a POSIX shell script and Windows has no Termux/pkg")
	}
	install := "/bin/mkdir -p \"$PREFIX/lib/jvm/java-21-openjdk/bin\" && " +
		"printf '#!/bin/sh\\n' > \"$PREFIX/lib/jvm/java-21-openjdk/bin/keytool\" && " +
		"/bin/chmod +x \"$PREFIX/lib/jvm/java-21-openjdk/bin/keytool\""
	f := newTermuxFixture(t, install)
	answerWizard(t, "y\n", true)

	if err := ensureKeytool(context.Background(), f.uc, true); err != nil {
		t.Fatalf("ensureKeytool() error = %v", err)
	}
	log, err := os.ReadFile(f.pkgLog)
	if err != nil || strings.TrimSpace(string(log)) != "install -y openjdk-21" {
		t.Errorf("pkg argv = %q, %v; want exactly 'install -y openjdk-21'", log, err)
	}
	if _, err := f.uc.PreflightKeystore(); err != nil {
		t.Errorf("keytool still not resolvable after install: %v", err)
	}
}

// Declining (including just pressing Enter) installs nothing and
// stops with the exact command to run by hand.
func TestEnsureKeytoolInstallOfferDeclined(t *testing.T) {
	for _, answer := range []string{"n\n", "\n"} {
		f := newTermuxFixture(t, "exit 0")
		answerWizard(t, answer, true)
		err := ensureKeytool(context.Background(), f.uc, true)
		if err == nil || !strings.Contains(err.Error(), "pkg install -y openjdk-21") {
			t.Errorf("answer %q: error = %v, want guidance with pkg install command", answer, err)
		}
		if _, statErr := os.Stat(f.pkgLog); !os.IsNotExist(statErr) {
			t.Errorf("answer %q: pkg ran despite declining", answer)
		}
	}
}

// Without a TTY there is no offer and no install, only guidance.
func TestEnsureKeytoolNoTTYNoInstall(t *testing.T) {
	f := newTermuxFixture(t, "exit 0")
	answerWizard(t, "y\n", false)
	err := ensureKeytool(context.Background(), f.uc, true)
	if err == nil || !strings.Contains(err.Error(), "pkg install -y openjdk-21") {
		t.Errorf("error = %v, want Termux guidance", err)
	}
	if _, statErr := os.Stat(f.pkgLog); !os.IsNotExist(statErr) {
		t.Error("pkg ran without a TTY")
	}
}

// A failed install stops the wizard with guidance, not a half setup.
func TestEnsureKeytoolInstallFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Termux pkg offer: the fake pkg is a POSIX shell script and Windows has no Termux/pkg")
	}
	f := newTermuxFixture(t, "exit 1")
	answerWizard(t, "y\n", true)
	err := ensureKeytool(context.Background(), f.uc, true)
	if err == nil || !strings.Contains(err.Error(), "installing openjdk-21 failed") ||
		!strings.Contains(err.Error(), "pkg install -y openjdk-21") {
		t.Errorf("error = %v, want install-failed guidance", err)
	}
}

// The full wizard in a JDK-less Termux tree stops right after the
// template choice — before name/framework/password questions — and
// creates no partial project.
func TestWizardPreflightStopsEarlyNoPartialProject(t *testing.T) {
	f := newTermuxFixture(t, "exit 0")
	answerWizard(t, "1\n", false)
	err := createProjectInteractive(context.Background(), f.uc)
	if err == nil || !strings.Contains(err.Error(), "pkg install -y openjdk-21") {
		t.Fatalf("wizard error = %v, want keytool guidance", err)
	}
	if _, statErr := os.Stat(filepath.Join(f.projects, "notify")); !os.IsNotExist(statErr) {
		t.Error("partial project directory was created")
	}
}

// The offer block breathes: blank line before the title, blank
// lines around the explanation and command, explanation wrapped to
// the terminal width without ever splitting a word (the screenshot
// bug: "keyst/ore"), and no escape codes when color is off.
func TestRenderInstallOfferSpacingAndWrap(t *testing.T) {
	offer := installOffer{
		title: "JDK 21 not found",
		explanation: "Android and WebApp projects need a JDK 21 to create " +
			"the signing key for your app.",
		command:  "pkg install -y openjdk-21",
		question: "Install it now?",
		loading:  "Installing JDK 21",
	}
	for _, width := range []int{44, 58, 80, 120} {
		block := renderInstallOffer(offer, width)
		if strings.Contains(block, "\033") {
			t.Errorf("width %d: escape codes with color off: %q", width, block)
		}
		if !strings.HasPrefix(block, "\n  ⚠  JDK 21 not found\n\n") {
			t.Errorf("width %d: block does not open with air + title: %q", width, block)
		}
		if !strings.HasSuffix(block, "pkg install -y openjdk-21\n\n") {
			t.Errorf("width %d: command not highlighted with air after: %q", width, block)
		}
		for _, line := range strings.Split(block, "\n") {
			if len([]rune(line)) > width && !strings.Contains(line, "pkg install") {
				t.Errorf("width %d: line overflows: %q", width, line)
			}
		}
		if !strings.Contains(strings.ReplaceAll(block, "\n", " "), "signing") {
			t.Errorf("width %d: word split across lines: %q", width, block)
		}
	}
}

// A failing install hides the package manager's history behind the
// loading line, then shows the tail of the captured log and where
// the full log lives — the error is never swallowed.
func TestEnsureKeytoolInstallFailureShowsLogTail(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Termux pkg offer: the fake pkg is a POSIX shell script and Windows has no Termux/pkg")
	}
	script := "echo 'Get:1 https://mirror.example stable InRelease'\n" +
		"echo 'E: Unable to locate package openjdk-21' >&2\n" +
		"exit 1"
	f := newTermuxFixture(t, script)
	answerWizard(t, "y\n", true)
	out := captureStdout(t, func() {
		err := ensureKeytool(context.Background(), f.uc, true)
		if err == nil || !strings.Contains(err.Error(), "installing openjdk-21 failed") {
			t.Errorf("error = %v, want install-failed", err)
		}
	})
	if !strings.Contains(out, "E: Unable to locate package openjdk-21") {
		t.Errorf("log tail not shown:\n%s", out)
	}
	if !strings.Contains(out, "Full install log: ") || !strings.Contains(out, "tamk-install-openjdk-21.log") {
		t.Errorf("log path not shown:\n%s", out)
	}
	if !strings.Contains(out, "✗ Installing JDK 21 failed") {
		t.Errorf("loading failure line missing:\n%s", out)
	}
}

// Ctrl+C (context cancellation) during the install stops cleanly
// and says how to resume, instead of a raw signal death.
func TestEnsureKeytoolInstallInterrupted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Termux pkg offer: the fake pkg is a POSIX shell script and Windows has no Termux/pkg")
	}
	f := newTermuxFixture(t, "/bin/sleep 30")
	answerWizard(t, "y\n", true)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		// Let the fake pkg start, then interrupt like Ctrl+C.
		for {
			if _, err := os.Stat(f.pkgLog); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	out := captureStdout(t, func() {
		err := ensureKeytool(ctx, f.uc, true)
		if err == nil || !strings.Contains(err.Error(), "interrupted") {
			t.Errorf("error = %v, want interrupted", err)
		}
	})
	if !strings.Contains(out, "Installation interrupted") ||
		!strings.Contains(out, "dpkg --configure -a") {
		t.Errorf("resume guidance missing:\n%s", out)
	}
}

// captureStdout swaps os.Stdout for a pipe while fn runs. The
// wizard prints to os.Stdout directly, so this is how its rendered
// blocks are asserted.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	fn()
	_ = w.Close()
	os.Stdout = old
	return <-done
}
