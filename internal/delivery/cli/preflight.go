package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/term"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/internal/usecase"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// Seams for tests: the install offer only exists on a real Termux
// terminal, so tests substitute the TTY check and put a fake pkg on
// the PATH instead of installing anything.
var (
	stdinIsTerminal = func() bool {
		return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	}
	// runTermuxJDKInstall runs the package manager with a fixed argv
	// (no shell) and inherited stdio so the user sees the install.
	runTermuxJDKInstall = func(ctx context.Context) error {
		cmd := exec.CommandContext(ctx, "pkg", "install", "-y", tools.TermuxJDKPackage) // #nosec G204 -- fixed argv, package name is a constant
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
)

// ensureKeytool is the wizard/CLI keystore preflight. It runs as soon
// as the project type is known to need a keystore — before the
// framework questions and before the password prompt — so a missing
// JDK fails in seconds with the exact install command instead of
// after the whole wizard.
//
// On an interactive Termux terminal it offers to install the JDK
// package right there, with explicit consent. Everywhere else (no
// TTY, not Termux, flags instead of the wizard) it never installs
// anything: it only reports how.
func ensureKeytool(ctx context.Context, uc *usecase.CreateProjectUseCase, interactive bool) error {
	if _, err := uc.PreflightKeystore(); err == nil {
		return nil
	} else if !interactive || !config.IsTermuxEnv() || !stdinIsTerminal() {
		return err
	}

	fmt.Println()
	fmt.Println("  " + logger.AnsiYellow + logger.AnsiBold + "⚠ keytool not found" + logger.AnsiReset)
	fmt.Println("    " + logger.AnsiGray + "Android/WebApp projects need a JDK 21 to generate the signing keystore." + logger.AnsiReset)
	if _, err := exec.LookPath("pkg"); err != nil {
		_, resolveErr := uc.PreflightKeystore()
		return resolveErr
	}
	answer := ask("Install it now with 'pkg install -y "+tools.TermuxJDKPackage+"'?", "y/N")
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes", "s", "sim":
	default:
		_, resolveErr := uc.PreflightKeystore()
		return fmt.Errorf("keystore cannot be generated without a JDK 21; no project was created: %w", resolveErr)
	}

	fmt.Println()
	if err := runTermuxJDKInstall(ctx); err != nil {
		_, resolveErr := uc.PreflightKeystore()
		return fmt.Errorf("installing %s failed (%v); no project was created: %w", tools.TermuxJDKPackage, err, resolveErr)
	}
	if _, err := uc.PreflightKeystore(); err != nil {
		return fmt.Errorf("%s was installed but keytool is still not resolvable; no project was created: %w", tools.TermuxJDKPackage, err)
	}
	logger.Success("JDK 21 ready (keytool found)")
	fmt.Println()
	return nil
}
