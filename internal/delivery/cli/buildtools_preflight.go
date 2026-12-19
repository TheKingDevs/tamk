package cli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

// renderMissingToolsBlock prints the one missing-tools block: the
// names once, how each group is obtained, and the exact pkg command
// when Termux packages are involved. It replaces the old per-tool
// error list, which repeated a giant tools-dir path for every tool
// and broke words mid-line on a phone terminal.
func renderMissingToolsBlock(missing []tools.MissingTool, width int) string {
	if width <= 0 {
		width = termWidth()
	}
	textWidth := width - 5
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
	wrap := func(b *strings.Builder, text string) {
		for _, line := range progress.WrapText(text, textWidth) {
			b.WriteString("     " + paint(logger.AnsiGray, line) + "\n")
		}
	}

	packages := []string(nil)
	if config.IsTermuxEnv() {
		packages = tools.TermuxPackages(missing)
	}
	downloads := tools.DownloadableNames(missing)

	var b strings.Builder
	b.WriteString("\n")
	b.WriteString("  " + paint(logger.AnsiYellow+logger.AnsiBold, "⚠  Build tools missing") + "\n\n")
	wrap(&b, strings.Join(tools.Names(missing), ", "))
	b.WriteString("\n")
	switch {
	case len(packages) > 0 && len(downloads) > 0:
		wrap(&b, "The native tools come from Termux packages — the official "+
			"desktop binaries cannot run here. The rest are multi-platform "+
			"jars tamk downloads, pinned, from their official sources.")
	case len(packages) > 0:
		wrap(&b, "These come from Termux packages — the official desktop "+
			"binaries cannot run here.")
	default:
		wrap(&b, "tamk can download them, pinned, from their official sources.")
	}
	if len(packages) > 0 {
		b.WriteString("\n")
		b.WriteString("     " + paint(logger.AnsiGray, "Install command:") + "\n")
		b.WriteString("       " + paint(logger.AnsiCyan+logger.AnsiBold,
			"pkg install -y "+strings.Join(packages, " ")) + "\n")
	}
	if len(downloads) > 0 {
		b.WriteString("\n")
		b.WriteString("     " + paint(logger.AnsiGray, "Download:") + "\n")
		for _, line := range progress.WrapText(strings.Join(downloads, ", "), textWidth-2) {
			b.WriteString("       " + paint(logger.AnsiCyan+logger.AnsiBold, line) + "\n")
		}
	}
	b.WriteString("\n")
	return b.String()
}

// ensureToolsResolved is the build/setup tool preflight. When tools
// are missing on an interactive terminal it offers to fix them right
// there — pkg install with explicit consent for the Termux native
// tools (loading spinner, captured log), pinned downloads with real
// byte progress for the jars — instead of only listing the failure.
// Without a TTY, or when the user declines, nothing is installed and
// the error is the short guidance block. A missing JDK outside
// Termux cannot be fixed here, so it only guides.
func ensureToolsResolved(
	ctx context.Context,
	missing []tools.MissingTool,
	download func(context.Context, []string) error,
	recheck func() []tools.MissingTool,
) error {
	if len(missing) == 0 {
		return nil
	}
	guidance := tools.MissingGuidance(missing)
	if !stdinIsTerminal() {
		return fmt.Errorf("%s", guidance)
	}
	termux := config.IsTermuxEnv()
	var packages []string
	if termux {
		packages = tools.TermuxPackages(missing)
	}
	downloads := tools.DownloadableNames(missing)
	if !termux {
		for _, m := range missing {
			if tools.IsJDKTool(m.Name) {
				return fmt.Errorf("%s", guidance)
			}
		}
	}
	if len(packages) == 0 && len(downloads) == 0 {
		return fmt.Errorf("%s", guidance)
	}

	fmt.Print(renderMissingToolsBlock(missing, termWidth()))
	if len(packages) > 0 {
		if _, err := exec.LookPath("pkg"); err != nil {
			return fmt.Errorf("%s", guidance)
		}
	}
	question := "Install/download them now?"
	if len(packages) == 0 {
		question = "Download them now?"
	} else if len(downloads) == 0 {
		question = "Install them now?"
	}
	switch strings.ToLower(strings.TrimSpace(askOrDefault(question, "y/N"))) {
	case "y", "yes", "s", "sim":
	default:
		return fmt.Errorf("nothing was installed.\n%s", guidance)
	}

	if len(packages) > 0 {
		loading := "Installing " + strings.Join(packages, " ")
		if err := installTermuxPackages(ctx, packages, loading, "build-tools"); err != nil {
			if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
				return fmt.Errorf("installing build tools was interrupted\n%s", guidance)
			}
			return fmt.Errorf("installing %s failed (%v)\n%s", strings.Join(packages, " "), err, guidance)
		}
	}
	if len(downloads) > 0 {
		if err := download(ctx, downloads); err != nil {
			return fmt.Errorf("downloading build tools failed: %w\n%s", err, guidance)
		}
	}
	if still := recheck(); len(still) > 0 {
		return fmt.Errorf("some build tools are still missing:\n%s", tools.MissingGuidance(still))
	}
	fmt.Println("  ✓ Build tools ready")
	fmt.Println()
	return nil
}
