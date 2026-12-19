package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/internal/usecase"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

// Seams for tests: the install offer only exists on a real Termux
// terminal, so tests substitute the TTY check and put a fake pkg on
// the PATH instead of installing anything.
var (
	stdinIsTerminal = func() bool {
		return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	}
	// runTermuxPkgInstall runs the package manager with a fixed argv
	// (no shell; package names come from the tools catalog, never
	// from user input). Its output goes to logPath, never to the
	// terminal: the caller shows a loading spinner instead of the
	// package manager's raw history, and the log stays on disk so a
	// failure can show its tail and point at the full record. Stdin
	// is the null device — with -y the install needs no answers, and
	// an unexpected prompt fails fast into the log instead of
	// hanging behind the spinner.
	runTermuxPkgInstall = func(ctx context.Context, logPath string, packages []string) error {
		logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- logPath is resolved by tamk's own temp resolver
		if err != nil {
			return err
		}
		defer logFile.Close()
		argv := append([]string{"install", "-y"}, packages...)
		cmd := exec.CommandContext(ctx, "pkg", argv...) // #nosec G204 -- fixed argv, package names are catalog constants
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		return cmd.Run()
	}
)

// installOffer is everything the missing-dependency block needs to
// present one installable requirement. The presentation is shared
// so any future offer (another package, another platform) gets the
// same breathing room, wrapping and loading behavior instead of a
// new ad-hoc print.
type installOffer struct {
	title       string // e.g. "JDK 21 not found"
	explanation string // one short paragraph, wrapped by the renderer
	command     string // exact command, shown highlighted
	question    string // e.g. "Install it now?"
	loading     string // spinner label, e.g. "Installing openjdk-21"
}

// renderInstallOffer prints the offer block: blank line before and
// after, a warning title, the explanation word-wrapped to the real
// terminal width (never breaking a word in the middle), and the
// exact command on its own highlighted line. The question itself is
// asked by the caller right after, so the block and the prompt read
// as one unit with air around them instead of glued to the previous
// wizard answers.
func renderInstallOffer(offer installOffer, width int) string {
	if width <= 0 {
		width = termWidth()
	}
	// Prose stays in a readable column even on wide terminals; the
	// command line may use the full width.
	textWidth := width - 5 // indent below
	if textWidth > 64 {
		textWidth = 64
	}
	if textWidth < 24 {
		textWidth = 24
	}
	color := logger.ColorEnabled()
	paint := func(code, text string) string {
		if !color {
			return text
		}
		return code + text + logger.AnsiReset
	}

	var b strings.Builder
	b.WriteString("\n")
	b.WriteString("  " + paint(logger.AnsiYellow+logger.AnsiBold, "⚠  "+offer.title) + "\n\n")
	for _, line := range progress.WrapText(offer.explanation, textWidth) {
		b.WriteString("     " + paint(logger.AnsiGray, line) + "\n")
	}
	b.WriteString("\n")
	b.WriteString("     " + paint(logger.AnsiGray, "Install command:") + "\n")
	b.WriteString("       " + paint(logger.AnsiCyan+logger.AnsiBold, offer.command) + "\n\n")
	return b.String()
}

// logTail returns the last n non-empty lines of a captured install
// log, for showing the relevant end of a failure without dumping
// the whole history. Missing or unreadable logs yield no lines.
func logTail(logPath string, n int) []string {
	data, err := os.ReadFile(logPath) // #nosec G304 -- logPath is tamk's own captured install log
	if err != nil {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		// Package managers emit carriage-return progress rewrites;
		// keep only the final state of each line.
		if i := strings.LastIndex(line, "\r"); i >= 0 {
			line = line[i+1:]
		}
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimRight(line, " \t"))
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// installLogPath resolves where the captured package-manager output
// lives: the tamk temp root (Termux-safe), never a bare /tmp.
func installLogPath() string {
	return installLogPathFor(tools.TermuxJDKPackage)
}

func installLogPathFor(name string) string {
	dir, err := config.TempDir()
	if err != nil {
		dir = config.HomeDir()
	}
	return filepath.Join(dir, "tamk-install-"+name+".log")
}

// installTermuxPackages installs packages behind the loading
// spinner with the package manager output captured to a log. On
// failure it prints the log tail and where the full log lives, and
// returns the raw install error; the caller adds its own context
// (what was not created/built) and guidance.
func installTermuxPackages(ctx context.Context, packages []string, loading, logName string) error {
	fmt.Println()
	logPath := installLogPathFor(logName)
	spinner := progress.Start(os.Stdout, loading, progress.WithIndent("  "))
	installErr := runTermuxPkgInstall(ctx, logPath, packages)
	if installErr == nil {
		spinner.DoneMsg(loading + " — done")
		fmt.Println()
		return nil
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(installErr, context.Canceled) {
		spinner.Stop()
		fmt.Println("  Installation interrupted.")
		fmt.Println("  If pkg was stopped mid-configuration, finish it first: dpkg --configure -a")
		fmt.Println()
		return installErr
	}
	spinner.FailMsg(loading + " failed")
	if tail := logTail(logPath, 8); len(tail) > 0 {
		fmt.Println()
		for _, line := range tail {
			fmt.Println("    " + line)
		}
	}
	fmt.Println()
	fmt.Println("  Full install log: " + logPath)
	fmt.Println()
	return installErr
}

// ensureKeytool is the wizard/CLI keystore preflight. It runs as soon
// as the project type is known to need a keystore — before the
// framework questions and before the password prompt — so a missing
// JDK fails in seconds with the exact install command instead of
// after the whole wizard.
//
// On an interactive Termux terminal it offers to install the JDK
// package right there, with explicit consent, behind a loading
// spinner (the package manager's output is captured to a log, not
// dumped on the terminal). Everywhere else (no TTY, not Termux,
// flags instead of the wizard) it never installs anything: it only
// reports how.
func ensureKeytool(ctx context.Context, uc *usecase.CreateProjectUseCase, interactive bool) error {
	if _, err := uc.PreflightKeystore(); err == nil {
		return nil
	} else if !interactive || !config.IsTermuxEnv() || !stdinIsTerminal() {
		return err
	}

	offer := installOffer{
		title: "JDK 21 not found",
		explanation: "Android and WebApp projects need a JDK 21 to generate the " +
			"signing keystore. keytool comes with the JDK — the android-tools " +
			"package does not include it.",
		command:  "pkg install -y " + tools.TermuxJDKPackage,
		question: "Install it now?",
		loading:  "Installing " + tools.TermuxJDKPackage,
	}
	fmt.Print(renderInstallOffer(offer, termWidth()))
	if _, err := exec.LookPath("pkg"); err != nil {
		_, resolveErr := uc.PreflightKeystore()
		return resolveErr
	}
	answer := askOrDefault(offer.question, "y/N")
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes", "s", "sim":
	default:
		_, resolveErr := uc.PreflightKeystore()
		return fmt.Errorf("keystore cannot be generated without a JDK 21; no project was created: %w", resolveErr)
	}

	if installErr := installTermuxPackages(ctx, []string{tools.TermuxJDKPackage}, offer.loading, tools.TermuxJDKPackage); installErr != nil {
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(installErr, context.Canceled) {
			fmt.Println("  Run the wizard again, or install by hand: " + offer.command)
			fmt.Println()
			return fmt.Errorf("installing %s was interrupted; no project was created", tools.TermuxJDKPackage)
		}
		fmt.Println("  You can also install by hand: " + offer.command)
		fmt.Println()
		_, resolveErr := uc.PreflightKeystore()
		return fmt.Errorf("installing %s failed (%v); no project was created: %w", tools.TermuxJDKPackage, installErr, resolveErr)
	}
	if _, err := uc.PreflightKeystore(); err != nil {
		fmt.Println("  " + tools.TermuxJDKPackage + " installed, but keytool is still not resolvable")
		fmt.Println("  Full install log: " + installLogPath())
		fmt.Println()
		return fmt.Errorf("%s was installed but keytool is still not resolvable; no project was created: %w", tools.TermuxJDKPackage, err)
	}
	fmt.Println("  ✓ JDK 21 ready (keytool found)")
	fmt.Println()
	return nil
}
