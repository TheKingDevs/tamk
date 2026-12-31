package cli

import (
	"bufio"
	"context"
	"fmt"
	"image"
	"net/url"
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

// errInputClosed is returned when stdin ends (EOF, closed pipe, or
// the context watcher closing it on Ctrl+C/SIGTERM) before a prompt
// is answered. Prompts must fail with it instead of treating EOF as
// an empty answer forever: the password loop spun at full CPU on a
// closed stdin and ignored SIGTERM, because the signal context was
// canceled but nothing ever unblocked the read.
var errInputClosed = fmt.Errorf("input closed before the question was answered")

func readLine() (string, error) {
	input, err := stdinReader.ReadString('\n')
	if err != nil {
		if input == "" {
			return "", errInputClosed
		}
		// A final line without a trailing newline is still an answer.
		return strings.TrimRight(input, "\n\r"), nil
	}
	return strings.TrimRight(input, "\n\r"), nil
}

func ask(question, defaultVal string) (string, error) {
	// No default means no empty "()" in the prompt.
	suffix := ""
	if defaultVal != "" {
		suffix = " (" + defaultVal + ")"
	}
	if !logger.ColorEnabled() {
		// Pipe, log, NO_COLOR or dumb terminal: plain prompt, no
		// escape codes leaking into captured output.
		_, _ = os.Stdout.WriteString("  " + question + suffix + " ❯ ")
	} else {
		prompt := logger.AnsiCyan + logger.AnsiBold + question + logger.AnsiReset
		if suffix != "" {
			prompt += " " + logger.AnsiGray + "(" + defaultVal + ")" + logger.AnsiReset
		}
		prompt += " " + logger.AnsiCyan + "❯" + logger.AnsiReset + " "
		_, _ = os.Stdout.WriteString(clr + "  " + prompt)
	}
	input, err := readLine()
	if err != nil {
		return "", err
	}
	if input == "" {
		return defaultVal, nil
	}
	return input, nil
}

// askOrDefault is for consent prompts (install offers): a closed
// stdin declines, exactly like answering with the default.
func askOrDefault(question, defaultVal string) string {
	answer, err := ask(question, defaultVal)
	if err != nil {
		return defaultVal
	}
	return answer
}

func showBanner() {
	clearStage()
	if !clearEnabled(term.IsTerminal(int(os.Stdout.Fd())), os.Getenv("TERM")) {
		// Pipe, log, CI or dumb terminal: a plain title line, no
		// banner art and no escape sequences in captured output.
		fmt.Println("Toolkit for Android Management and Compilation · Terminal Wizard · v" + config.DisplayVersion())
		fmt.Println()
		return
	}
	w := termWidth()
	fmt.Println(renderBanner(w, []string{
		"Toolkit for Android Management and Compilation",
		"Terminal Wizard · v" + config.DisplayVersion(),
	}, currentBannerStyle()))
	fmt.Println()
	// One column short of the terminal: a rule exactly as wide as
	// the screen leaves some terminals in pending-wrap and the
	// newline then drops a stray blank line under it.
	fmt.Println(separator("─", logger.AnsiGray, w-1))
	fmt.Println()
}

func showSuccessBanner(name, template, projType, framework, language, projPath, pkg, iconLabel string) {
	fmt.Print(renderSuccessScreenLang(name, template, projType, framework, language, projPath, pkg, iconLabel, termWidth()))
}

// renderSuccessScreen is the post-password confirmation, with the
// same discipline as the install-offer block: air before and after,
// one language (the wizard's English), every line inside the real
// terminal width, and paths relative to where the user stands
// ("./MyApp", "secret/project.keystore") instead of the absolute
// Termux path that used to wrap mid-word across the phone screen.
// No decorative rule: the old double-line box was wider than the
// terminal and left "══" residue on the next line.
func renderSuccessScreen(name, template, projType, framework, projPath, pkg, iconLabel string, width int) string {
	return renderSuccessScreenLang(name, template, projType, framework, "", projPath, pkg, iconLabel, width)
}

func renderSuccessScreenLang(name, template, projType, framework, language, projPath, pkg, iconLabel string, width int) string {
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
		b.WriteString(indent + tint(logger.AnsiGreen+logger.AnsiBold, line) + "\n")
	}
	b.WriteString("\n")

	fields := [][2]string{}
	if template != "" {
		fields = append(fields, [2]string{"Template", template})
	}
	fields = append(fields, [2]string{"Type", projectTypeLabel(projType, framework)})
	if language != "" {
		fields = append(fields, [2]string{"Language", language})
	}
	if iconLabel != "" {
		fields = append(fields, [2]string{"Icon", iconLabel})
	}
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
	b.WriteString("  " + tint(logger.AnsiYellow+logger.AnsiBold, "Next step") + "\n")
	for _, line := range wrapDisplay(nextStepHint(name, projType), textWidth) {
		b.WriteString("    " + tint(logger.AnsiCyan+logger.AnsiBold, line) + "\n")
	}
	if projType != string(entity.ProjectTypeConsole) {
		note := "tamk build asks for the keystore password itself, " +
			"so it never goes on the command line."
		for _, line := range wrapDisplay(note, textWidth) {
			b.WriteString("    " + tint(logger.AnsiGray, line) + "\n")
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
		b.WriteString(indent + tint(logger.AnsiGray, label) + "\n")
		for _, line := range wrapDisplay(value, width-len(indent)-2) {
			b.WriteString(indent + "  " + line + "\n")
		}
		return b.String()
	}
	padded := label + strings.Repeat(" ", labelCol-utf8.RuneCountInString(label))
	for i, line := range wrapDisplay(value, valueWidth) {
		if i == 0 {
			b.WriteString(indent + tint(logger.AnsiGray, padded) + line + "\n")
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
// keystore password with a password prompt, and suggesting it in argv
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

// clearStage wipes the terminal between wizard stages so each stage
// stands alone on a phone screen: project details, then only the
// engine question, then only the framework/web/icon question, then
// only the keystore password, then only the success screen.
// Validation errors never trigger a clear: the stage stays on screen
// with the error above the re-asked field until the answer is valid,
// so an error is never erased before it is read and fixed.
//
// Clearing is a terminal operation: the escape sequence is emitted
// only when stdout is a real terminal that understands it
// (TERM=dumb excluded). NO_COLOR does not block it — clearing is not
// color — and pipes, logs and CI never receive the sequence.
func clearStage() {
	if clearEnabled(term.IsTerminal(int(os.Stdout.Fd())), os.Getenv("TERM")) {
		_, _ = os.Stdout.WriteString("\033[H\033[2J")
	}
}

func clearEnabled(isTerminal bool, termName string) bool {
	return isTerminal && termName != "dumb"
}

// tint wraps text in an ANSI code only when color is enabled, so
// menus and errors stay plain in pipes, logs, NO_COLOR and TERM=dumb.
func tint(code, text string) string {
	if !logger.ColorEnabled() {
		return text
	}
	return code + text + logger.AnsiReset
}

// stageTitle prints one wizard stage heading.
func stageTitle(title string) {
	fmt.Println("  " + tint(logger.AnsiBold+logger.AnsiYellow, title))
	fmt.Println()
}

// fieldError prints a validation error directly above the field that
// is about to be re-asked. It never moves the cursor or clears a
// line: on a narrow terminal the previous prompt may have wrapped,
// and cursor-up arithmetic would erase the wrong line and could hide
// the error itself.
func fieldError(message string) {
	fmt.Println("  " + tint(logger.AnsiRed, "✖") + " " + message)
}

func createProjectInteractive(ctx context.Context, uc *usecase.CreateProjectUseCase) error {
	// Ctrl+C/SIGTERM cancels ctx, but a blocked stdin read does not
	// notice: close stdin so the current prompt fails and the wizard
	// exits instead of ignoring the signal until Enter is pressed.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = os.Stdin.Close()
		case <-done:
		}
	}()

	// Stage 1: the template choice under the banner. It comes first
	// because it decides the default app name offered in the details
	// stage (notify/Counter/WebLab) and whether a keystore is needed
	// at all, so the keytool preflight can run before any detail is
	// asked. Console and the plain starters stay reachable: console
	// directly, the rest through "custom".
	showBanner()

	// Every prompt funnels through askQ: the first input error
	// (EOF/closed stdin) sticks and is reported once, instead of
	// each stage inventing defaults for answers nobody gave.
	var inputErr error
	askQ := func(question, defaultVal string) string {
		if inputErr != nil {
			return defaultVal
		}
		answer, err := ask(question, defaultVal)
		if err != nil {
			inputErr = err
			return defaultVal
		}
		return answer
	}
	closed := func() error {
		if inputErr != nil {
			return fmt.Errorf("wizard canceled: %w (run 'tamk create --template <simple|counter|tasker|webLab>' or 'tamk create --name <name> --type <ui_apk|webapp|console>' for non-interactive creation)", inputErr)
		}
		return nil
	}

	stageTitle("SELECT TEMPLATE")
	for i, tmpl := range entity.NamedTemplates {
		fmt.Printf("  %s %s — %s\n", tint(logger.AnsiCyan, fmt.Sprintf("[%d]", i+1)), tmpl.Name, tmpl.DefaultName)
		// Wrap the description inside the terminal: on a phone the
		// simple line is far past the edge and would wrap mid-word
		// under the menu number.
		for j, line := range wrapDisplay(tmpl.TypeLabel()+" · "+tmpl.Description, termWidth()-9) {
			if j == 0 {
				fmt.Printf("    %s %s\n", tint(logger.AnsiGray, "└─"), tint(logger.AnsiGray, line))
			} else {
				fmt.Printf("       %s\n", tint(logger.AnsiGray, line))
			}
		}
		fmt.Println()
	}
	consoleChoice := len(entity.NamedTemplates) + 1
	customChoice := consoleChoice + 1
	fmt.Printf("  %s console\n", tint(logger.AnsiGreen, fmt.Sprintf("[%d]", consoleChoice)))
	fmt.Printf("    %s Kotlin, Java or mixed CLI scripts and automation\n\n", tint(logger.AnsiGray, "└─"))
	fmt.Printf("  %s custom\n", tint(logger.AnsiPurple, fmt.Sprintf("[%d]", customChoice)))
	fmt.Printf("    %s Choose engine and framework yourself\n\n", tint(logger.AnsiGray, "└─"))

	var templateName string
	var projType entity.ProjectType
	var uiFw entity.UIFramework
	var language entity.Language
	custom := false
	for inputErr == nil {
		choice := strings.TrimSpace(askQ(fmt.Sprintf("Template (1-%d or name)", customChoice), "1"))
		matched := false
		for i, tmpl := range entity.NamedTemplates {
			if choice == fmt.Sprintf("%d", i+1) || strings.EqualFold(choice, tmpl.Name) {
				templateName = tmpl.Name
				matched = true
				break
			}
		}
		if !matched {
			switch {
			case choice == fmt.Sprintf("%d", consoleChoice) || strings.EqualFold(choice, "console"):
				projType = entity.ProjectTypeConsole
			case choice == fmt.Sprintf("%d", customChoice) || strings.EqualFold(choice, "custom"):
				custom = true
			default:
				fieldError(fmt.Sprintf("Invalid template. Use 1-%d or a name: %s, console, custom.", customChoice, entity.NamedTemplateNames()))
				continue
			}
		}
		break
	}
	if err := closed(); err != nil {
		return err
	}
	if templateName != "" {
		tmpl, _ := entity.LookupNamedTemplate(templateName)
		projType = tmpl.Type
		uiFw = tmpl.Framework
		language = tmpl.EffectiveLanguage()
	}

	if custom {
		// Stage 2 (custom only): only the engine question.
		clearStage()
		stageTitle("SELECT ENGINE")
		fmt.Printf("  %s Standard Console\n", tint(logger.AnsiCyan, "[1]"))
		fmt.Printf("    %s CLI scripts and automation\n\n", tint(logger.AnsiGray, "└─"))
		fmt.Printf("  %s Native Android (UI/APK)\n", tint(logger.AnsiGreen, "[2]"))
		fmt.Printf("    %s Native XML interface, Kotlin or Java\n\n", tint(logger.AnsiGray, "└─"))
		fmt.Printf("  %s Universal WebApp (HTML/JS)\n", tint(logger.AnsiPurple, "[3]"))
		fmt.Printf("    %s Hybrid WebView\n\n", tint(logger.AnsiGray, "└─"))

		choice := askQ("Engine (1-3)", "2")
		if err := closed(); err != nil {
			return err
		}
		switch strings.TrimSpace(choice) {
		case "1":
			projType = entity.ProjectTypeConsole
		case "3":
			projType = entity.ProjectTypeWebApp
		default:
			projType = entity.ProjectTypeUIAPK
		}
	}

	// Keystore preflight the moment the engine is known to need one:
	// before detail questions and before the password prompt, so a
	// missing JDK (the Termux keytool failure) stops the wizard here
	// with the install command — or the offer to install it — instead
	// of after every answer. Console projects never sign an APK. Its
	// output stays on this stage; the next clear happens only after
	// it succeeds, and a failure returns with the guidance visible.
	if projType != entity.ProjectTypeConsole {
		if err := ensureKeytool(ctx, uc, true); err != nil {
			return err
		}
	}

	// Stage: project details. The name default is the template's
	// default app name; typing a name always wins, exactly like
	// --name with --template.
	clearStage()
	stageTitle("PROJECT DETAILS")
	defaultName := "MyApp"
	if tmpl, ok := entity.LookupNamedTemplate(templateName); ok {
		defaultName = tmpl.DefaultName
	}
	var name, company, version, webURL, authReturnURL string
	var webMode entity.WebContentMode
	var iconImage image.Image
	iconLabel := ""
	iconSource := ""

	for inputErr == nil {
		name = askQ("Project name", defaultName)
		if _, err := valueobject.NewProjectName(name); err == nil {
			break
		}
		fieldError("Invalid name. Use letters, numbers, hyphens.")
	}
	if err := closed(); err != nil {
		return err
	}
	company = askQ("Company", "Developer")

	for inputErr == nil {
		version = askQ("Version (SEMVER)", "1.0.0")
		if _, err := valueobject.ParseVersion(version); err == nil {
			break
		}
		fieldError("Invalid version. Use MAJOR.MINOR.PATCH (e.g. 1.0.0)")
	}
	if err := closed(); err != nil {
		return err
	}

	if custom && projType == entity.ProjectTypeUIAPK {
		// Stage: only the framework question. Templates already
		// imply theirs (simple = xml, counter = compose).
		clearStage()
		stageTitle("UI FRAMEWORK")
		fmt.Printf("  %s XML Layouts (standard)\n", tint(logger.AnsiCyan, "[1]"))
		fmt.Printf("  %s Jetpack Compose\n\n", tint(logger.AnsiPurple, "[2]"))

		fw := askQ("Framework", "1")
		if strings.TrimSpace(fw) == "2" {
			uiFw = entity.UIFrameworkCompose
		} else {
			uiFw = entity.UIFrameworkXML
		}
	}

	if templateName == "" {
		// Stage: only the language question. Compose and the
		// WebApp runtime are Kotlin, so there the choice is
		// Kotlin alone or Kotlin plus Java (mixed).
		clearStage()
		stageTitle("LANGUAGE")
		kotlinOnly := projType == entity.ProjectTypeWebApp || uiFw == entity.UIFrameworkCompose
		fmt.Printf("  %s Kotlin\n", tint(logger.AnsiCyan, "[1]"))
		if kotlinOnly {
			fmt.Printf("  %s Mixed (Kotlin runtime + Java sources)\n\n", tint(logger.AnsiGreen, "[2]"))
			choice := askQ("Language (1-2)", "1")
			if strings.TrimSpace(choice) == "2" {
				language = entity.LanguageMixed
			} else {
				language = entity.LanguageKotlin
			}
		} else {
			fmt.Printf("  %s Java\n", tint(logger.AnsiGreen, "[2]"))
			fmt.Printf("  %s Mixed (Kotlin + Java together)\n\n", tint(logger.AnsiPurple, "[3]"))
			choice := askQ("Language (1-3)", "1")
			switch strings.TrimSpace(choice) {
			case "2":
				language = entity.LanguageJava
			case "3":
				language = entity.LanguageMixed
			default:
				language = entity.LanguageKotlin
			}
		}
		if err := closed(); err != nil {
			return err
		}
	}

	if projType == entity.ProjectTypeWebApp {
		webURL = "file:///android_asset/index.html"
		// Stage: only the web content question (webLab internal or
		// external, same as a custom WebApp).
		clearStage()
		stageTitle("WEB CONTENT TYPE")
		fmt.Printf("  %s Internal (assets/ folder)\n", tint(logger.AnsiCyan, "[1]"))
		fmt.Printf("  %s External (Remote URL)\n\n", tint(logger.AnsiPurple, "[2]"))

		mode := askQ("Option", "1")
		if strings.TrimSpace(mode) == "2" {
			webMode = entity.WebContentExternal
			for inputErr == nil {
				webURL = askQ("App URL", "https://example.com")
				if strings.HasPrefix(webURL, "http://") || strings.HasPrefix(webURL, "https://") {
					break
				}
				fieldError("URL must start with http:// or https://")
			}
			// Optional sign-in return link: where the site sends
			// the user back into the app after a Google sign-in
			// that ran in a Custom Tab. Empty skips it; it can be
			// set later as auth_return_url in tamk.config.
			for inputErr == nil {
				answer := askQ("Sign-in return link (optional)", "skip")
				if strings.TrimSpace(answer) == "" || strings.EqualFold(strings.TrimSpace(answer), "skip") {
					break
				}
				normalized, err := usecase.ValidateAuthReturnURL(answer)
				if err == nil {
					authReturnURL = normalized
					break
				}
				fieldError(err.Error())
			}
			// Stage: only the app icon question.
			clearStage()
			var iconErr error
			iconImage, iconLabel, iconSource, iconErr = askWebAppIcon(ctx, webURL)
			if iconErr != nil {
				inputErr = iconErr
			}
		} else {
			webMode = entity.WebContentInternal
		}
	}

	if err := closed(); err != nil {
		return err
	}
	pwd := password
	if pwd == "" {
		pwd = os.Getenv("TAMK_KEYSTORE_PASSWORD")
	}
	if pwd == "" && (projType == entity.ProjectTypeWebApp || projType == entity.ProjectTypeUIAPK) {
		// Stage: only the keystore password.
		clearStage()
		stageTitle("⚠ SECURITY: Keystore password")
		fmt.Println("    " + tint(logger.AnsiGray, "(minimum 6 characters)"))
		for {
			var err error
			pwd, err = askSecret("Keystore password")
			if err != nil {
				return fmt.Errorf("wizard canceled: %w (no project was created)", err)
			}
			if len(pwd) >= 6 {
				break
			}
			fieldError("Password must be at least 6 characters")
		}
	}

	output, err := uc.Execute(ctx, usecase.CreateProjectInput{
		Name:          name,
		Template:      templateName,
		Type:          projType,
		Version:       version,
		Company:       company,
		Password:      pwd,
		WebURL:        webURL,
		WebMode:       webMode,
		AuthReturnURL: authReturnURL,
		UIFramework:   uiFw,
		Language:      language,
		IconImage:     iconImage,
		IconSource:    iconSource,
	})
	if err != nil {
		return err
	}

	// Final stage: only the success screen. The icon outcome is a
	// field on it, so a favicon fallback warning is never lost to
	// the stage clears in between.
	clearStage()
	showSuccessBanner(name, templateName, string(projType), string(output.Project.UIFramework), string(output.Project.Language), output.ProjectPath, output.Project.PackageName, iconLabel)

	return nil
}

// askWebAppIcon asks which launcher icon an external WebApp gets:
// the site's own icon (favicon), a local image file, or the default
// artwork. A site icon that cannot be fetched or decoded falls back
// to the default artwork with the reason on screen and on the
// success screen; a local file is validated in place and re-asked
// until it decodes or the user picks another option by leaving the
// path empty.
// The third return value is the icon origin recorded in
// tamk.config ("site", "local" or "default"), so a later web_url
// edit knows whether the launcher icon must follow the new site.
func askWebAppIcon(ctx context.Context, webURL string) (image.Image, string, string, error) {
	host := webURL
	if parsed, err := url.Parse(webURL); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	stageTitle("APP ICON")
	fmt.Printf("  %s Site icon (favicon from %s)\n", tint(logger.AnsiCyan, "[1]"), host)
	fmt.Printf("  %s Local image file\n", tint(logger.AnsiGreen, "[2]"))
	fmt.Printf("  %s Default artwork\n\n", tint(logger.AnsiPurple, "[3]"))

	choice, err := ask("Icon (1-3)", "1")
	if err != nil {
		return nil, "", "", err
	}
	switch strings.TrimSpace(choice) {
	case "2":
		for {
			answer, err := ask("Icon file (PNG/JPEG/WebP/ICO, empty = default)", "")
			if err != nil {
				return nil, "", "", err
			}
			path := strings.TrimSpace(answer)
			if path == "" {
				return nil, "", entity.IconSourceDefault, nil
			}
			img, err := loadLocalIcon(path)
			if err == nil {
				return img, "Local image", entity.IconSourceLocal, nil
			}
			fieldError(err.Error())
		}
	case "3":
		return nil, "", entity.IconSourceDefault, nil
	default:
		fmt.Println("  Fetching site icon…")
		img, _, err := usecase.FetchSiteIcon(ctx, webURL)
		if err != nil {
			fieldError("Could not fetch a site icon; using the default artwork.")
			logger.Debug(fmt.Sprintf("Fetching the site icon failed: %v", err))
			// Recorded as "site" anyway: the first build retries
			// the fetch once against the configured web_url.
			return nil, "Default (site icon unavailable)", entity.IconSourceSite, nil
		}
		return img, "Site favicon", entity.IconSourceSite, nil
	}
}

// loadLocalIcon reads and validates a user-chosen icon file.
func loadLocalIcon(path string) (image.Image, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read icon file: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("icon path %s is a directory", path)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path chosen by the user for their own project icon
	if err != nil {
		return nil, fmt.Errorf("cannot read icon file: %w", err)
	}
	img, _, err := usecase.DecodeIconImage(data)
	if err != nil {
		return nil, err
	}
	return img, nil
}

func createProjectFromFlags(ctx context.Context, uc *usecase.CreateProjectUseCase, opts createOptions) error {
	name, projTypeStr, version, company := opts.name, opts.projType, opts.version, opts.company
	webURL, webModeStr, framework, languageStr := opts.webURL, opts.webMode, opts.framework, opts.language
	iconChoice, iconFile, authReturnURL := opts.icon, opts.iconFile, opts.authReturn

	// A named template implies type/framework and supplies the
	// default app name. Explicitly typed flags that conflict are
	// errors (never silently overridden or dropped); flags left at
	// their defaults take the template's values. The use case
	// re-checks the same rules, so wizard and flags cannot drift.
	templateName := ""
	if opts.template != "" {
		tmpl, ok := entity.LookupNamedTemplate(opts.template)
		if !ok {
			return fmt.Errorf("unknown template %q: use %s (see 'tamk templates')", opts.template, entity.NamedTemplateNames())
		}
		templateName = tmpl.Name
		if opts.flagChanged("type") && projTypeStr != string(tmpl.Type) {
			return fmt.Errorf("--template %s creates a %s project; --type %s conflicts (drop --type or pick another template)", tmpl.Name, tmpl.Type, projTypeStr)
		}
		projTypeStr = string(tmpl.Type)
		if opts.flagChanged("framework") && framework != string(tmpl.Framework) {
			if tmpl.Framework == "" {
				return fmt.Errorf("--framework is not available for --template %s (%s has no UI framework)", tmpl.Name, tmpl.Type)
			}
			return fmt.Errorf("--template %s uses the %s framework; --framework %s conflicts (drop --framework or pick another template)", tmpl.Name, tmpl.Framework, framework)
		}
		framework = string(tmpl.Framework)
		if opts.flagChanged("language") && languageStr != string(tmpl.EffectiveLanguage()) {
			return fmt.Errorf("--template %s is a %s project; --language %s conflicts (drop --language or pick another template)", tmpl.Name, tmpl.EffectiveLanguage(), languageStr)
		}
		languageStr = string(tmpl.EffectiveLanguage())
		if name == "" {
			name = tmpl.DefaultName
		}
		if tmpl.Name != "webLab" {
			for _, flag := range []string{"url", "web-mode", "icon", "icon-file", "auth-return-url"} {
				if opts.flagChanged(flag) {
					return fmt.Errorf("--%s is only available for --template webLab (external mode) or --type webapp", flag)
				}
			}
		} else if webModeStr == "internal" {
			for _, flag := range []string{"url", "icon", "icon-file", "auth-return-url"} {
				if opts.flagChanged(flag) {
					return fmt.Errorf("--%s needs the external web mode: --template webLab --web-mode external --url https://example.com", flag)
				}
			}
		}
	}

	// Validate the free-form fields before anything with side
	// effects or warnings: a rejected creation must not first claim
	// a keystore was created with the default password.
	if _, err := valueobject.NewProjectName(name); err != nil {
		return err
	}
	if _, err := valueobject.ParseVersion(version); err != nil {
		return err
	}
	if password != "" && len(password) < 6 {
		return fmt.Errorf("keystore password too short (minimum 6 characters)")
	}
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

	var language entity.Language
	switch languageStr {
	case "", "kotlin":
		language = entity.LanguageKotlin
	case "java":
		language = entity.LanguageJava
	case "mixed":
		language = entity.LanguageMixed
	default:
		return fmt.Errorf("unsupported language %q: use kotlin, java or mixed", languageStr)
	}
	if language == entity.LanguageJava && (projType == entity.ProjectTypeWebApp || uiFw == entity.UIFrameworkCompose) {
		language = entity.LanguageMixed
	}

	if projType == entity.ProjectTypeWebApp && webMode == entity.WebContentExternal && webURL == "" {
		return fmt.Errorf("external webapp projects require --url (e.g. --url https://example.com)")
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
	if authReturnURL != "" && (projType != entity.ProjectTypeWebApp || webMode != entity.WebContentExternal) {
		return fmt.Errorf("--auth-return-url is only available for external webapp projects (--type webapp --web-mode external)")
	}

	// Icon choice: only an external WebApp can take a site or local
	// icon; every other project keeps its template artwork. A local
	// file the user named must decode — that is an error, not a
	// silent fallback — while a site icon that cannot be fetched
	// falls back to the default artwork with a warning.
	var iconImage image.Image
	iconLabel := ""
	iconSource := ""
	if projType == entity.ProjectTypeWebApp && webMode == entity.WebContentExternal {
		// Recorded even for the default choice, so a later web_url
		// edit never fetches an icon the user did not ask for.
		iconSource = entity.IconSourceDefault
	}
	switch iconChoice {
	case "", "default":
		if iconFile != "" {
			return fmt.Errorf("--icon-file requires --icon local")
		}
	case "site", "local":
		if projType != entity.ProjectTypeWebApp || webMode != entity.WebContentExternal {
			return fmt.Errorf("--icon %s is only available for external webapp projects (--type webapp --web-mode external)", iconChoice)
		}
		if iconChoice == "local" {
			if iconFile == "" {
				return fmt.Errorf("--icon local requires --icon-file <path>")
			}
			img, err := loadLocalIcon(iconFile)
			if err != nil {
				return err
			}
			iconImage, iconLabel, iconSource = img, "Local image", entity.IconSourceLocal
		} else {
			if iconFile != "" {
				return fmt.Errorf("--icon-file requires --icon local")
			}
			img, source, err := usecase.FetchSiteIcon(ctx, webURL)
			if err != nil {
				logger.Warn("Could not fetch a site icon; using the default artwork")
				logger.Debug(fmt.Sprintf("Fetching the site icon failed: %v", err))
				iconLabel, iconSource = "Default (site icon unavailable)", entity.IconSourceSite
			} else {
				logger.Info("Using the site icon")
				logger.Debug(fmt.Sprintf("Site icon source: %s", source))
				iconImage, iconLabel, iconSource = img, "Site favicon", entity.IconSourceSite
			}
		}
	default:
		return fmt.Errorf("unsupported icon choice %q: use default, site or local", iconChoice)
	}

	// Same preflight on the flags path, before creating anything.
	// Non-interactive: guidance only, never an install.
	if projType != entity.ProjectTypeConsole {
		if err := ensureKeytool(ctx, uc, false); err != nil {
			return err
		}
	}

	pwd := password
	if pwd == "" {
		pwd = os.Getenv("TAMK_KEYSTORE_PASSWORD")
	}
	if pwd == "" && (projType == entity.ProjectTypeWebApp || projType == entity.ProjectTypeUIAPK) {
		pwd = "test123"
		logger.Warn("No password given: keystore created with the well-known default password \"test123\". Create the project interactively (tamk create) to choose a strong password at the password prompt for anything you publish.")
	}

	output, err := uc.Execute(ctx, usecase.CreateProjectInput{
		Name:          name,
		Template:      templateName,
		Type:          projType,
		Version:       version,
		Company:       company,
		Password:      pwd,
		WebURL:        webURL,
		WebMode:       webMode,
		AuthReturnURL: authReturnURL,
		UIFramework:   uiFw,
		Language:      language,
		IconImage:     iconImage,
		IconSource:    iconSource,
	})
	if err != nil {
		return err
	}

	showSuccessBanner(name, templateName, string(projType), string(output.Project.UIFramework), string(output.Project.Language), output.ProjectPath, output.Project.PackageName, iconLabel)
	return nil
}
