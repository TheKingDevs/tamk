package cli

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	f := newTermuxFixture(t, "exit 1")
	answerWizard(t, "y\n", true)
	err := ensureKeytool(context.Background(), f.uc, true)
	if err == nil || !strings.Contains(err.Error(), "installing openjdk-21 failed") ||
		!strings.Contains(err.Error(), "pkg install -y openjdk-21") {
		t.Errorf("error = %v, want install-failed guidance", err)
	}
}

// The full wizard in a JDK-less Termux tree stops right after the
// engine choice — before framework/password questions — and creates
// no partial project.
func TestWizardPreflightStopsEarlyNoPartialProject(t *testing.T) {
	f := newTermuxFixture(t, "exit 0")
	answerWizard(t, "MyApp\nDev\n1.0.0\n2\n", false)
	err := createProjectInteractive(context.Background(), f.uc)
	if err == nil || !strings.Contains(err.Error(), "pkg install -y openjdk-21") {
		t.Fatalf("wizard error = %v, want keytool guidance", err)
	}
	if _, statErr := os.Stat(filepath.Join(f.projects, "MyApp")); !os.IsNotExist(statErr) {
		t.Error("partial project directory was created")
	}
}
