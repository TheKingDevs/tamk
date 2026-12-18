package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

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
	if err != nil || w < 40 {
		return 80
	}
	return w
}

func center(text string, width int) string {
	clean := stripANSI(text)
	padding := (width - len(clean)) / 2
	if padding < 0 {
		padding = 0
	}
	return strings.Repeat(" ", padding) + text
}

func separator(char, color string, width int) string {
	if width <= 0 {
		width = termWidth()
	}
	return color + strings.Repeat(char, width) + logger.AnsiReset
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
	prompt := logger.AnsiYellow + logger.AnsiBold + question + logger.AnsiReset +
		" " + logger.AnsiYellow + "❯" + logger.AnsiReset + " "
	_, _ = os.Stdout.WriteString(clr + "  " + prompt)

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
	_, _ = os.Stdout.WriteString("\033[H\033[2J")
	w := termWidth()

	art := renderArt("TAMK", w)
	if art != "" {
		fmt.Println(art)
	} else {
		fmt.Println(center(logger.AnsiCyan+"  ╔══════════════════════════════╗"+logger.AnsiReset, w))
		fmt.Println(center(logger.AnsiCyan+"  ║     T.A.M.K v"+config.DisplayVersion()+"     ║"+logger.AnsiReset, w))
		fmt.Println(center(logger.AnsiCyan+"  ╚══════════════════════════════╝"+logger.AnsiReset, w))
	}
	fmt.Println()
	fmt.Println(center(logger.AnsiGray+logger.AnsiDim+"Termux APK Manager Kit"+logger.AnsiReset, w))
	fmt.Println(center(logger.AnsiGray+logger.AnsiDim+"Terminal Wizard"+logger.AnsiReset, w))
	fmt.Println()
	fmt.Println(center(separator("─", logger.AnsiGray, 0), w))
	fmt.Println()
}

func tryToilet(text string) []byte {
	out, err := exec.Command("toilet", text).Output()
	if err == nil && len(out) > 0 {
		return out
	}
	fonts := []string{"mono12", "bigmono12", "ascii12", "future", "smblock"}
	for _, font := range fonts {
		o, err := exec.Command("toilet", "-f", font, text).Output()
		if err == nil && len(o) > 0 {
			return o
		}
	}
	return nil
}

func renderArt(text string, width int) string {
	out := tryToilet(text)
	if len(out) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	var result []string
	for _, line := range lines {
		result = append(result, center(logger.AnsiCyan+line+logger.AnsiReset, width))
	}
	return strings.Join(result, "\n")
}

func showSuccessBanner(name, projType, projPath, pkg string) {
	fmt.Println()
	fmt.Println("  " + logger.AnsiGreen + separator("═", logger.AnsiGreen, 0) + logger.AnsiReset)
	fmt.Println(clr + "  " + logger.AnsiGreen + "✅  PROJETO '" + logger.AnsiBold + name + logger.AnsiReset + logger.AnsiGreen + "' CRIADO!" + logger.AnsiReset)
	fmt.Println("  " + logger.AnsiGreen + separator("═", logger.AnsiGreen, 0) + logger.AnsiReset)
	fmt.Println()
	fmt.Println("  " + logger.AnsiCyan + "▸" + logger.AnsiReset + " Tipo: " + logger.AnsiBold + projType + logger.AnsiReset)
	fmt.Println("  " + logger.AnsiCyan + "▸" + logger.AnsiReset + " Pacote: " + logger.AnsiBold + pkg + logger.AnsiReset)
	fmt.Println("  " + logger.AnsiCyan + "▸" + logger.AnsiReset + " Destino: " + logger.AnsiBold + projPath + logger.AnsiReset)
	fmt.Println()
	fmt.Println("  " + logger.AnsiGray + separator("─", logger.AnsiGray, 0) + logger.AnsiReset)
	fmt.Println("  " + logger.AnsiYellow + logger.AnsiBold + "Próximo passo:" + logger.AnsiReset + " " + logger.AnsiGray + nextStepHint(name, projType) + logger.AnsiReset)
	fmt.Println()
}

// nextStepHint returns the command that actually works for the project
// type: console projects run, they do not build an APK.
func nextStepHint(name, projType string) string {
	if projType == string(entity.ProjectTypeConsole) {
		return "cd " + name + " && tamk run"
	}
	return "cd " + name + " && tamk build -p <senha>"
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

	webURL = "file:///android_asset/index.html"
	if projType == entity.ProjectTypeWebApp {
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

	showSuccessBanner(name, string(projType), output.ProjectPath, output.Project.PackageName)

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

	if projType == entity.ProjectTypeWebApp && webMode == entity.WebContentInternal {
		webURL = "file:///android_asset/index.html"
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
		logger.Warn("No -p password given: keystore created with the well-known default password \"test123\". Pass -p with a strong password for anything you publish.")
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

	showSuccessBanner(name, string(projType), output.ProjectPath, output.Project.PackageName)
	return nil
}
