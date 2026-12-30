package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/TheKingDevs/tamk/internal/config"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/internal/usecase"
)

type shellState struct {
	scanner  *bufio.Scanner
	history  []string
	cwd      string
	cfg      *config.Config
	createUC *usecase.CreateProjectUseCase
	buildUC  *usecase.BuildProjectUseCase
	devUC    *usecase.DevModeUseCase
	setupUC  *usecase.SetupEnvironmentUseCase
	updateUC *usecase.UpdateUseCase
	toolMgr  tools.ToolManager
	projRepo *repoFS.ProjectRepository
}

func newShellCmd(
	cfg *config.Config,
	createUC *usecase.CreateProjectUseCase,
	buildUC *usecase.BuildProjectUseCase,
	devUC *usecase.DevModeUseCase,
	setupUC *usecase.SetupEnvironmentUseCase,
	updateUC *usecase.UpdateUseCase,
	toolMgr tools.ToolManager,
	projRepo *repoFS.ProjectRepository,
) *cobra.Command {
	return &cobra.Command{
		Use:   "shell",
		Short: "Start interactive development shell",
		Args:  noArgs(""),
		Long: `Open an interactive shell with the same commands as the CLI
(create, build, dev, install, logs, device, libs, templates,
doctor, lock, lint, test, analyze, preview, scan, launch, export,
import, ci,
ota, template, setup, update, run, version) plus cd, pwd,
history and help.
'help' lists them; 'help device-use' shows a command's full help,
exactly like 'tamk help device-use'.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			s := &shellState{
				cwd:      getCwd(),
				cfg:      cfg,
				createUC: createUC,
				buildUC:  buildUC,
				devUC:    devUC,
				setupUC:  setupUC,
				updateUC: updateUC,
				toolMgr:  toolMgr,
				projRepo: projRepo,
			}
			return s.run()
		},
	}
}

func getCwd() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return cwd
}

func (s *shellState) run() error {
	scanner := bufio.NewScanner(os.Stdin)
	s.scanner = scanner
	// Default scanner limit is 64K; long pasted commands must not kill
	// the shell.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	style := currentBannerStyle()
	fmt.Println(renderBanner(termWidth(), []string{
		"Interactive Shell · v" + config.DisplayVersion(),
		"Type 'help' for commands",
	}, style))
	fmt.Println()

	for {
		fmt.Printf("%s> ", paint(style, paintWordmark, "tamk"))
		if !scanner.Scan() {
			break
		}

		input := strings.TrimSpace(scanner.Text())
		if input == "" {
			continue
		}

		recorded := maskSecrets(input)
		if len(s.history) == 0 || s.history[len(s.history)-1] != recorded {
			s.history = append(s.history, recorded)
			if len(s.history) > 500 {
				s.history = s.history[len(s.history)-500:]
			}
		}

		if err := s.exec(input); err != nil {
			fmt.Fprintf(os.Stderr, "%s\n", paintError(style, err))
		}
		fmt.Println()
	}

	fmt.Println(paint(style, paintRobot, "Goodbye!"))
	return scanner.Err()
}

// shellCommands is every word the shell accepts, for help and
// for "did you mean" suggestions. The CLI commands in it run the
// very same cobra command as outside the shell (delegate), so
// flags, validation and error wording can never drift between
// the two surfaces.
var shellCommands = []string{
	"help", "create", "templates", "build", "dev", "run", "install",
	"logs", deviceCommandName, "libs", "doctor", "lock", "lint",
	"test", "analyze", "preview", "scan", "launch", "export", "import",
	"ci", "ota",
	"template", "setup", "update", "version",
	"cd", "pwd", "history", "exit", "quit",
}

func (s *shellState) exec(input string) error {
	parts := strings.Fields(input)
	if len(parts) == 0 {
		return nil
	}
	cmd, args := parts[0], parts[1:]

	switch cmd {
	case "help":
		if len(args) == 0 {
			return s.showHelp()
		}
		// help <topic>, hyphen or space form, is the CLI help.
		root := NewRootCmd()
		root.SetOut(os.Stdout)
		root.SetErr(os.Stderr)
		root.SetArgs(append([]string{"help"}, args...))
		return executeCommand(context.Background(), root)
	case "exit", "quit":
		if len(args) > 0 {
			return fmt.Errorf("'%s' takes no arguments, but got %s", cmd, quoteArgs(args))
		}
		fmt.Println(paint(currentBannerStyle(), paintRobot, "Goodbye!"))
		os.Exit(0)
		return nil
	case "history":
		if len(args) > 0 {
			return fmt.Errorf("'history' takes no arguments, but got %s", quoteArgs(args))
		}
		return s.showHistory()
	case "pwd":
		if len(args) > 0 {
			return fmt.Errorf("'pwd' takes no arguments, but got %s", quoteArgs(args))
		}
		fmt.Println(s.cwd)
		return nil
	case "cd":
		return s.changeDir(args)
	case "version":
		if len(args) > 0 {
			return s.delegate(newVersionCmd(), args)
		}
		return s.showVersion()
	case "create":
		return s.delegate(newCreateCmd(s.createUC, s.cfg), args)
	case "templates":
		return s.delegate(newTemplatesCmd(), args)
	case "build":
		return s.delegate(newBuildCmd(s.buildUC, s.projRepo), args)
	case "dev":
		return s.delegate(newDevCmd(s.devUC, s.projRepo, s.cfg), args)
	case "setup":
		return s.delegate(newSetupCmd(s.setupUC), args)
	case "update":
		if len(args) > 0 {
			return fmt.Errorf("'update' takes no arguments, but got %s", quoteArgs(args))
		}
		return s.doUpdate()
	case "run":
		return s.delegate(newRunCmd(s.toolMgr), args)
	case "install":
		return s.delegate(newInstallCmd(s.projRepo, s.cfg), args)
	case "logs":
		return s.delegate(newLogsCmd(s.projRepo, s.cfg), args)
	case deviceCommandName:
		return s.delegate(newDeviceCmd(s.cfg), args)
	case "libs":
		return s.delegate(newLibsCmd(s.cfg), args)
	case "doctor":
		return s.delegate(newDoctorCmd(s.cfg, s.toolMgr), args)
	case "lock":
		return s.delegate(newLockCmd(s.buildUC), args)
	case "lint":
		return s.delegate(newLintCmd(), args)
	case "test":
		return s.delegate(newTestCmd(s.cfg, s.toolMgr), args)
	case "analyze":
		return s.delegate(newAnalyzeCmd(s.cfg, s.toolMgr), args)
	case "preview":
		return s.delegate(newPreviewCmd(), args)
	case "scan":
		return s.delegate(newScanCmd(s.cfg, s.toolMgr), args)
	case "launch":
		return s.delegate(newLaunchCmd(s.cfg, s.buildUC, s.projRepo), args)
	case "export":
		return s.delegate(newExportCmd(), args)
	case "import":
		return s.delegate(newImportCmd(s.cfg, s.createUC), args)
	case "ci":
		return s.delegate(newCICmd(), args)
	case "ota":
		return s.delegate(newOTACmd(), args)
	case "template":
		return s.delegate(newTemplateCmd(s.cfg, s.createUC), args)
	default:
		msg := fmt.Sprintf("unknown command %q.", cmd)
		if near := closestName(cmd, shellCommands); near != "" {
			msg += fmt.Sprintf("\n  Did you mean '%s'?", near)
		}
		msg += "\n  Type 'help' for the available commands."
		return fmt.Errorf("%s", msg)
	}
}

// delegate runs one CLI command inside the shell, with the same
// flags, validation and human error format as outside. Ctrl+C
// cancels the command and returns to the shell instead of killing
// it; the shell's working directory is the process directory, so
// -p/--project and relative paths mean the same as in the CLI.
func (s *shellState) delegate(cmd *cobra.Command, args []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	cmd.SetArgs(args)
	cmd.SetOut(os.Stdout)
	cmd.SetErr(os.Stderr)
	return executeCommand(ctx, cmd)
}

func (s *shellState) showHelp() error {
	style := currentBannerStyle()
	fmt.Println()
	fmt.Println(paint(style, paintWordmark, "Available commands:"))
	fmt.Println()
	type entry struct{ cmd, desc string }
	entries := []entry{
		{"help [topic]", "This list, or a command's full help: 'help device-use'"},
		{"create [--template <name>]", "Create a project (wizard with no flags)"},
		{"templates", "List the named templates (simple, counter, javaLab, webLab)"},
		{"build [-p <project>]", "Build APK/AAB (--target, --debug, --guardian, --parallel)"},
		{"dev [-p <project>] [--no-ws]", "Development mode with live preview"},
		{"run [file]", "Execute a Kotlin/Java file"},
		{"install [port] [--device <id>]", "Install the APK: QR page, or straight to a device"},
		{"logs [--device <id>] [--all]", "The installed app's logs (Ctrl+C stops following)"},
		{"device [--list|--connect|--remove <id>]", "Status, known devices, guided Wi-Fi connect, remove"},
		{"device pair|disconnect|use|methods", "Pairing, disconnect, remembered default, method matrix"},
		{"libs [list|install|remove|installed|classpath]", "Manage Android libraries"},
		{"doctor [--json] [-p <project>]", "Check tools, versions, disk, memory, devices"},
		{"lock [--check]", "Write or verify tamk.lock.json"},
		{"lint [--strict] [--json]", "Check the project as written (tamk rules)"},
		{"test [--json]", "Run JVM unit tests (Kotlin and/or Java)"},
		{"analyze <file.apk|file.aab>", "Inspect a built package"},
		{"preview [-p <project>] [--list]", "PNG preview without installing the app"},
		{"scan <file.apk|file.aab> [--deep]", "Security-scan a built package"},
		{"launch [--device <id>] [--no-logs]", "Build, install, open the app, follow logs"},
		{"export [--format gradle]", "Export to Gradle / Android Studio"},
		{"import <gradle-project>", "Import a simple Gradle project"},
		{"ci generate [--play-internal]", "Generate GitHub Actions CI for the project"},
		{"ota keygen|pack|verify", "Signed OTA for internal WebApp assets"},
		{"template keygen|pack|install|list", "Signed community templates"},
		{"setup", "Download build tools and create the debug signing key"},
		{"update", "Check for and install updates"},
		{"version", "Version, environment and working directory"},
		{"cd <dir>", "Change working directory"},
		{"pwd", "Show current working directory"},
		{"history", "Show command history (passwords masked)"},
		{"exit / quit", "Exit the shell"},
	}
	for _, e := range entries {
		fmt.Printf("  %s %s\n", paint(style, paintWordmark, fmt.Sprintf("%-42s", e.cmd)), e.desc)
	}
	fmt.Println()
	fmt.Println("Every command accepts the same flags as in the CLI; '<command> --help' shows them.")
	return nil
}

func (s *shellState) showHistory() error {
	if len(s.history) == 0 {
		fmt.Println(paint(currentBannerStyle(), paintCaption, "(no commands yet)"))
		return nil
	}
	for i, h := range s.history {
		fmt.Printf("  %s  %s\n", paint(currentBannerStyle(), paintCaption, fmt.Sprintf("%3d", i+1)), h)
	}
	return nil
}

func (s *shellState) changeDir(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("'cd' takes one directory, but got %s", quoteArgs(args))
	}
	target := "."
	if len(args) > 0 {
		target = args[0]
	}

	newDir := target
	if !filepath.IsAbs(target) {
		newDir = filepath.Join(s.cwd, target)
	}

	info, err := os.Stat(newDir)
	if err != nil {
		return fmt.Errorf("cannot access %s: %w", target, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", target)
	}

	if err := os.Chdir(newDir); err != nil {
		return fmt.Errorf("failed to change directory: %w", err)
	}
	s.cwd = newDir
	fmt.Println(paint(currentBannerStyle(), paintCaption, "changed to "+s.cwd))
	return nil
}

func (s *shellState) showVersion() error {
	fmt.Printf("T.A.M.K %s\n", paint(currentBannerStyle(), paintWordmark, "v"+config.DisplayVersion()))
	fmt.Printf("Environment: %s\n", s.cfg.Env)
	fmt.Printf("TAMK Home: %s\n", s.cfg.TAMKHome)
	fmt.Printf("Working dir: %s\n", s.cwd)
	return nil
}

func (s *shellState) doUpdate() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// The same flow as `tamk update`: prompt and install, patch and
	// optional included, reading the answer through the shell's own
	// scanner so buffered input is not split between readers.
	installed, err := runUpdateFlow(ctx, s.updateUC, func() (string, error) {
		if s.scanner != nil && s.scanner.Scan() {
			return strings.TrimSpace(s.scanner.Text()), nil
		}
		return "", fmt.Errorf("no answer")
	})
	if err != nil {
		return err
	}
	if installed {
		fmt.Println(paint(currentBannerStyle(), paintRobot, "Update installed. Restart the shell to run the new version."))
	}
	return nil
}

func maskSecrets(input string) string {
	parts := strings.Fields(input)
	for i, part := range parts {
		if (part == "-p" || part == "--password") && i+1 < len(parts) {
			parts[i+1] = "********"
		}
		if strings.HasPrefix(part, "--password=") {
			parts[i] = "--password=********"
		}
	}
	return strings.Join(parts, " ")
}
