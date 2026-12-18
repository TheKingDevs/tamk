package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
	"github.com/TheKingDevs/tamk/internal/usecase"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

var stdinReader = bufio.NewReader(os.Stdin)

const (
	clr = "\033[2K\r"
	up  = "\033[A"
)

func termWidth() int {
	w, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		w, _, err = term.GetSize(int(os.Stderr.Fd()))
	}
	if err != nil || w <= 0 {
		return 80
	}
	return w
}

func separator(char, color string, width int) string {
	if width <= 0 {
		width = termWidth()
	}
	line := strings.Repeat(char, width)
	if !logger.ColorEnabled() {
		return line
	}
	return color + line + logger.AnsiReset
}

func stripANSI(s string) string {
	re := regexp.MustCompile(`\x1b\[[0-9;]*[mGKF]`)
	return re.ReplaceAllString(s, "")
}

func readLine() string {
	input, err := stdinReader.ReadString('\n')
	if err != nil {
		return ""
	}
	return strings.TrimRight(input, "\n\r")
}

func ask(question, defaultVal string) string {
	if !logger.ColorEnabled() {
		// Pipe, log, NO_COLOR or dumb terminal: plain prompt, no
		// escape codes leaking into captured output.
		_, _ = os.Stdout.WriteString("  " + question + " (" + defaultVal + ") ❯ ")
		input := readLine()
		if input == "" {
			return defaultVal
		}
		return input
	}
	prompt := logger.AnsiCyan + logger.AnsiBold + question + logger.AnsiReset +
		" " + logger.AnsiGray + "(" + defaultVal + ")" + logger.AnsiReset +
		" " + logger.AnsiCyan + "❯" + logger.AnsiReset + " "
	_, _ = os.Stdout.WriteString(clr + "  " + prompt)

	input := readLine()
	if input == "" {
		return defaultVal
	}
	return input
}

func askSecret(question string) string {
	if !logger.ColorEnabled() {
		_, _ = os.Stdout.WriteString("  " + question + " ❯ ")
	} else {
		prompt := logger.AnsiYellow + logger.AnsiBold + question + logger.AnsiReset +
			" " + logger.AnsiYellow + "❯" + logger.AnsiReset + " "
		_, _ = os.Stdout.WriteString(clr + "  " + prompt)
	}

	// ReadPassword disables echo on the real terminal. The previous
	// stty subprocess had no stdin attached, failed silently, and the
	// password echoed on screen.
	if term.IsTerminal(int(os.Stdin.Fd())) {
		secret, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err == nil {
			return strings.TrimSpace(string(secret))
		}
	}
	input := readLine()
	return strings.TrimSpace(input)
}

func showBanner() {
	// Clearing the screen is a terminal operation; never emit the
	// escape sequence into a pipe or log.
	if term.IsTerminal(int(os.Stdout.Fd())) {
		_, _ = os.Stdout.WriteString("\033[H\033[2J")
	}
	w := termWidth()
	fmt.Println(renderBanner(w, []string{
		"Termux APK Manager Kit",
		"Terminal Wizard · v" + config.DisplayVersion(),
	}, currentBannerStyle()))
	fmt.Println()
	// One column short of the terminal: a rule exactly as wide as
	// the screen leaves some terminals in pending-wrap and the
	// newline then drops a stray blank line under it.
	fmt.Println(separator("─", logger.AnsiGray, w-1))
	fmt.Println()
}

func showSuccessBanner(name, projType, framework, projPath, pkg string) {
	fmt.Print(renderSuccessScreen(name, projType, framework, projPath, pkg, termWidth()))
}

// renderSuccessScreen is the post-password confirmation, with the
// same discipline as the install-offer block: air before and after,
// one language (the wizard's English), every line inside the real
// terminal width, and paths relative to where the user stands
// ("./MyApp", "secret/project.keystore") instead of the absolute
// Termux path that used to wrap mid-word across the phone screen.
// No decorative rule: the old double-line box was wider than the
// terminal and left "══" residue on the next line.
func renderSuccessScreen(name, projType, framework, projPath, pkg string, width int) string {
	if width <= 0 {
		width = termWidth()
	}
	if width < 24 {
		width = 24
	}
	// Prose stays in a readable column even on wide terminals.
	textWidth := width - 4
	if textWidth > 64 {
		textWidth = 64
	}
	paint := func(code, text string) string {
		if !logger.ColorEnabled() {
			return text
		}
		return code + text + logger.AnsiReset
	}

	var b strings.Builder
	b.WriteString("\n")
	for i, line := range wrapDisplay("✓ Project '"+name+"' created", width-2) {
		indent := "  "
		if i > 0 {
			indent = "    "
		}
		b.WriteString(indent + paint(logger.AnsiGreen+logger.AnsiBold, line) + "\n")
	}
	b.WriteString("\n")

	fields := [][2]string{{"Type", projectTypeLabel(projType, framework)}}
	if projType != string(entity.ProjectTypeConsole) {
		fields = append(fields, [2]string{"Package", pkg})
	}
	fields = append(fields, [2]string{"Folder", config.DisplayPath(projPath)})
	if projType != string(entity.ProjectTypeConsole) {
		fields = append(fields, [2]string{"Keystore", "secret/project.keystore"})
	}
	for _, field := range fields {
		b.WriteString(renderField(field[0], field[1], width, paint))
	}

	b.WriteString("\n")
	b.WriteString("  " + paint(logger.AnsiYellow+logger.AnsiBold, "Next step") + "\n")
	for _, line := range wrapDisplay(nextStepHint(name, projType), textWidth) {
		b.WriteString("    " + paint(logger.AnsiCyan+logger.AnsiBold, line) + "\n")
	}
	if projType != string(entity.ProjectTypeConsole) {
		note := "tamk build asks for the keystore password itself, " +
			"so it never goes on the command line."
		for _, line := range wrapDisplay(note, textWidth) {
			b.WriteString("    " + paint(logger.AnsiGray, line) + "\n")
		}
	}
	b.WriteString("\n")
	return b.String()
}

// renderField renders one "Label   value" row. The value wraps under
// itself (hanging indent aligned with the value column), never under
// the label and never past the terminal width; on very narrow
// terminals the label stacks above the value instead of squeezing
// both into unreadable columns.
func renderField(label, value string, width int, paint func(code, text string) string) string {
	const indent = "    "
	labelCol := 10 // "Keystore" + two spaces
	valueWidth := width - len(indent) - labelCol
	var b strings.Builder
	if valueWidth < 12 {
		b.WriteString(indent + paint(logger.AnsiGray, label) + "\n")
		for _, line := range wrapDisplay(value, width-len(indent)-2) {
			b.WriteString(indent + "  " + line + "\n")
		}
		return b.String()
	}
	padded := label + strings.Repeat(" ", labelCol-utf8.RuneCountInString(label))
	for i, line := range wrapDisplay(value, valueWidth) {
		if i == 0 {
			b.WriteString(indent + paint(logger.AnsiGray, padded) + line + "\n")
		} else {
			b.WriteString(indent + strings.Repeat(" ", labelCol) + line + "\n")
		}
	}
	return b.String()
}

// projectTypeLabel names the engine the way the wizard offered it,
// not by its internal identifier ("ui_apk").
func projectTypeLabel(projType, framework string) string {
	switch projType {
	case string(entity.ProjectTypeConsole):
		return "Console"
	case string(entity.ProjectTypeWebApp):
		return "WebApp"
	case string(entity.ProjectTypeUIAPK):
		if framework == string(entity.UIFrameworkCompose) {
			return "Android · Compose"
		}
		return "Android · XML"
	default:
		return projType
	}
}

// nextStepHint returns the command that actually works for the
// project type: console projects run, they do not build an APK. The
// build hint carries no password flag: tamk build asks for the
// keystore password with a hidden prompt, and suggesting it in argv
// would put the secret in shell history and the process list.
func nextStepHint(name, projType string) string {
	if projType == string(entity.ProjectTypeConsole) {
		return "cd " + name + " && tamk run"
	}
	return "cd " + name + " && tamk build"
}

// wrapDisplay word-wraps text to width columns and guarantees no
// line exceeds it. A single token longer than the width (a package
// name, a path) breaks at its last separator inside the width —
// after "/" or "." — so it reads as a path continuing, not a word
// cut in half; only a token with no separator at all is hard-split.
func wrapDisplay(text string, width int) []string {
	if width < 8 {
		width = 8
	}
	var lines []string
	current := ""
	flush := func() {
		if current != "" {
			lines = append(lines, current)
			current = ""
		}
	}
	for _, word := range strings.Fields(text) {
		for utf8.RuneCountInString(word) > width {
			flush()
			head, tail := splitLongToken(word, width)
			lines = append(lines, head)
			word = tail
		}
		switch {
		case current == "":
			current = word
		case utf8.RuneCountInString(current)+1+utf8.RuneCountInString(word) <= width:
			current += " " + word
		default:
			flush()
			current = word
		}
	}
	flush()
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

func splitLongToken(token string, width int) (string, string) {
	runes := []rune(token)
	cut := width
	for i := width - 1; i >= 4; i-- {
		if strings.ContainsRune("/._-", runes[i]) {
			cut = i + 1
			break
		}
	}
	return string(runes[:cut]), string(runes[cut:])
}

func createProjectInteractive(ctx context.Context, uc *usecase.CreateProjectUseCase) error {
	showBanner()

	var name, author, version, webURL string
	var projType entity.ProjectType
	var webMode entity.WebContentMode

	for {
		name = ask("Project name", "MyApp")
		if _, err := valueobject.NewProjectName(name); err == nil {
			break
		}
		fmt.Printf(up + clr + "  " + logger.AnsiRed + "✖" + logger.AnsiReset + " Invalid name. Use letters, numbers, hyphens.\n")
	}

	author = ask("Author", "Developer")

	for {
		version = ask("Version (SEMVER)", "1.0.0")
		if _, err := valueobject.ParseVersion(version); err == nil {
			break
		}
		fmt.Printf(up + clr + "  " + logger.AnsiRed + "✖" + logger.AnsiReset + " Invalid version. Use MAJOR.MINOR.PATCH (e.g. 1.0.0)\n")
	}

	fmt.Println()
	fmt.Println("  " + logger.AnsiBold + logger.AnsiYellow + "SELECT ENGINE" + logger.AnsiReset)
	fmt.Println()
	fmt.Printf("  %s[1]%s Standard Console\n", logger.AnsiCyan, logger.AnsiReset)
	fmt.Printf("    %s└─%s CLI scripts and automation\n\n", logger.AnsiGray, logger.AnsiReset)
	fmt.Printf("  %s[2]%s Native Android (UI/APK)\n", logger.AnsiGreen, logger.AnsiReset)
	fmt.Printf("    %s└─%s Native XML/Kotlin interface\n\n", logger.AnsiGray, logger.AnsiReset)
	fmt.Printf("  %s[3]%s Universal WebApp (HTML/JS)\n", logger.AnsiPurple, logger.AnsiReset)
	fmt.Printf("    %s└─%s Hybrid WebView\n\n", logger.AnsiGray, logger.AnsiReset)

	choice := ask("Engine (1-3)", "2")
	switch strings.TrimSpace(choice) {
	case "1":
		projType = entity.ProjectTypeConsole
	case "3":
		projType = entity.ProjectTypeWebApp
	default:
		projType = entity.ProjectTypeUIAPK
	}

	// Keystore preflight the moment the engine is known to need one:
	// before framework questions and before the password prompt, so a
	// missing JDK (the Termux keytool failure) stops the wizard here
	// with the install command — or the offer to install it — instead
	// of after every answer. Console projects never sign an APK.
	if projType != entity.ProjectTypeConsole {
		if err := ensureKeytool(ctx, uc, true); err != nil {
			return err
		}
	}

	var uiFw entity.UIFramework
	if projType == entity.ProjectTypeUIAPK {
		fmt.Println()
		fmt.Println("  " + logger.AnsiBold + logger.AnsiYellow + "UI FRAMEWORK" + logger.AnsiReset)
		fmt.Println()
		fmt.Printf("  %s[1]%s XML Layouts (standard)\n", logger.AnsiCyan, logger.AnsiReset)
		fmt.Printf("  %s[2]%s Jetpack Compose\n\n", logger.AnsiPurple, logger.AnsiReset)

		fw := ask("Framework", "1")
		if strings.TrimSpace(fw) == "2" {
			uiFw = entity.UIFrameworkCompose
		} else {
			uiFw = entity.UIFrameworkXML
		}
	}

	if projType == entity.ProjectTypeWebApp {
		webURL = "file:///android_asset/index.html"
		fmt.Println()
		fmt.Println("  " + logger.AnsiBold + logger.AnsiYellow + "WEB CONTENT TYPE" + logger.AnsiReset)
		fmt.Println()
		fmt.Printf("  %s[1]%s Internal (assets/ folder)\n", logger.AnsiCyan, logger.AnsiReset)
		fmt.Printf("  %s[2]%s External (Remote URL)\n\n", logger.AnsiPurple, logger.AnsiReset)

		mode := ask("Option", "1")
		if strings.TrimSpace(mode) == "2" {
			webMode = entity.WebContentExternal
			for {
				webURL = ask("App URL", "https://example.com")
				if strings.HasPrefix(webURL, "http://") || strings.HasPrefix(webURL, "https://") {
					break
				}
				fmt.Printf(up + clr + "  " + logger.AnsiRed + "✖" + logger.AnsiReset + " URL must start with http:// or https://\n")
			}
		} else {
			webMode = entity.WebContentInternal
		}
	}

	pwd := password
	if pwd == "" && (projType == entity.ProjectTypeWebApp || projType == entity.ProjectTypeUIAPK) {
		fmt.Println()
		fmt.Println("  " + logger.AnsiBold + logger.AnsiYellow + "⚠ SECURITY: Keystore password" + logger.AnsiReset)
		fmt.Println("    " + logger.AnsiGray + "(minimum 6 characters)" + logger.AnsiReset)
		for {
			pwd = askSecret("Keystore password")
			if len(pwd) >= 6 {
				break
			}
			fmt.Printf(up + clr + "  " + logger.AnsiRed + "✖" + logger.AnsiReset + " Password must be at least 6 characters\n")
		}
	}

	output, err := uc.Execute(ctx, usecase.CreateProjectInput{
		Name:        name,
		Type:        projType,
		Version:     version,
		Author:      author,
		Password:    pwd,
		WebURL:      webURL,
		WebMode:     webMode,
		UIFramework: uiFw,
	})
	if err != nil {
		return err
	}

	showSuccessBanner(name, string(projType), string(output.Project.UIFramework), output.ProjectPath, output.Project.PackageName)

	return nil
}

func createProjectFromFlags(ctx context.Context, uc *usecase.CreateProjectUseCase, name, projTypeStr, version, author, webURL, webModeStr, framework string) error {
	var projType entity.ProjectType
	switch projTypeStr {
	case "console":
		projType = entity.ProjectTypeConsole
	case "webapp":
		projType = entity.ProjectTypeWebApp
	case "ui_apk":
		projType = entity.ProjectTypeUIAPK
	default:
		return fmt.Errorf("unsupported project type %q: use ui_apk, webapp or console", projTypeStr)
	}

	var webMode entity.WebContentMode
	switch webModeStr {
	case "external":
		webMode = entity.WebContentExternal
	case "internal":
		webMode = entity.WebContentInternal
	default:
		return fmt.Errorf("unsupported web mode %q: use internal or external", webModeStr)
	}

	var uiFw entity.UIFramework
	if projType == entity.ProjectTypeUIAPK {
		switch framework {
		case "compose":
			uiFw = entity.UIFrameworkCompose
		case "xml":
			uiFw = entity.UIFrameworkXML
		default:
			return fmt.Errorf("unsupported UI framework %q: use xml or compose", framework)
		}
	} else if framework == "compose" {
		return fmt.Errorf("the compose framework is only available for ui_apk projects")
	}

	if projType != entity.ProjectTypeWebApp {
		webURL = ""
		webMode = ""
	} else if webMode == entity.WebContentInternal {
		webURL = "file:///android_asset/index.html"
	}
	if projType != entity.ProjectTypeUIAPK {
		uiFw = ""
	}

	// Same preflight on the flags path, before creating anything.
	// Non-interactive: guidance only, never an install.
	if projType != entity.ProjectTypeConsole {
		if err := ensureKeytool(ctx, uc, false); err != nil {
			return err
		}
	}

	pwd := password
	if pwd == "" && (projType == entity.ProjectTypeWebApp || projType == entity.ProjectTypeUIAPK) {
		pwd = "test123"
		logger.Warn("No password given: keystore created with the well-known default password \"test123\". Create the project interactively (tamk create) to choose a strong password at the hidden prompt for anything you publish.")
	}

	output, err := uc.Execute(ctx, usecase.CreateProjectInput{
		Name:        name,
		Type:        projType,
		Version:     version,
		Author:      author,
		Password:    pwd,
		WebURL:      webURL,
		WebMode:     webMode,
		UIFramework: uiFw,
	})
	if err != nil {
		return err
	}

	showSuccessBanner(name, string(projType), string(output.Project.UIFramework), output.ProjectPath, output.Project.PackageName)
	return nil
}
