package cli

import (
	"bufio"
	"context"
	"errors"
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
	"github.com/TheKingDevs/tamk/pkg/logger"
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
	runUC    *usecase.RunUseCase
	projRepo *repoFS.ProjectRepository
}

func newShellCmd(
	cfg *config.Config,
	createUC *usecase.CreateProjectUseCase,
	buildUC *usecase.BuildProjectUseCase,
	devUC *usecase.DevModeUseCase,
	setupUC *usecase.SetupEnvironmentUseCase,
	updateUC *usecase.UpdateUseCase,
	runUC *usecase.RunUseCase,
	projRepo *repoFS.ProjectRepository,
) *cobra.Command {
	return &cobra.Command{
		Use:   "shell",
		Short: "Start interactive development shell",
		Args:  cobra.NoArgs,
		Long:  `Open an interactive REPL session to create, build, and manage projects without leaving the shell.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			s := &shellState{
				cwd:      getCwd(),
				cfg:      cfg,
				createUC: createUC,
				buildUC:  buildUC,
				devUC:    devUC,
				setupUC:  setupUC,
				updateUC: updateUC,
				runUC:    runUC,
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

func (s *shellState) exec(input string) error {
	parts := strings.Fields(input)
	if len(parts) == 0 {
		return nil
	}

	cmd := parts[0]
	args := parts[1:]

	switch cmd {
	case "help":
		return s.showHelp()
	case "exit", "quit":
		fmt.Println(paint(currentBannerStyle(), paintRobot, "Goodbye!"))
		os.Exit(0)
		return nil
	case "history":
		return s.showHistory()
	case "pwd":
		fmt.Println(s.cwd)
		return nil
	case "cd":
		return s.changeDir(args)
	case "version":
		return s.showVersion()
	case "create":
		return s.doCreate()
	case "templates":
		if len(args) > 0 {
			return fmt.Errorf("unknown argument %q: templates takes no arguments", args[0])
		}
		fmt.Print(renderTemplateList(termWidth()))
		return nil
	case "build":
		return s.doBuild(args)
	case "dev":
		return s.doDev(args)
	case "setup":
		return s.doSetup()
	case "update":
		return s.doUpdate()
	case "run":
		return s.doRun(args)
	case "install":
		return s.doInstall(args)
	case "logs":
		return s.doLogs(args)
	case "device":
		return s.doDevice(args)
	default:
		return fmt.Errorf("unknown command: %s (type 'help' for available commands)", cmd)
	}
}

func (s *shellState) showHelp() error {
	fmt.Println()
	fmt.Println("\033[1mAvailable commands:\033[0m")
	fmt.Println()
	type entry struct{ cmd, desc string }
	entries := []entry{
		{"help", "Show this help message"},
		{"create", "Create a new project via interactive wizard"},
		{"templates", "List the named project templates (simple, counter, webLab)"},
		{"build [-p <project>]", "Build APK (asks for the keystore password; -p selects the project folder)"},
		{"dev [-p <project>] [--no-ws]", "Start development mode with live preview"},
		{"run <code>", "Execute Kotlin/Java snippet"},
		{"install [-p <project>] [--adb]", "Install the APK: QR page, or --adb to the connected device"},
		{"logs [-p <project>]", "Show the installed app's logs (Ctrl+C stops following)"},
		{"device [--list|--connect|--remove <id>]", "Known devices with ids, guided Wi-Fi connect, remove; 'device' alone shows status"},
		{"setup", "Download build tools and create the debug signing key"},
		{"update", "Check for and install T.A.M.K updates"},
		{"version", "Show version and environment info"},
		{"cd <dir>", "Change working directory"},
		{"pwd", "Show current working directory"},
		{"history", "Show command history"},
		{"exit / quit", "Exit the interactive shell"},
	}
	for _, e := range entries {
		fmt.Printf("  \033[36m%-28s\033[0m %s\n", e.cmd, e.desc)
	}
	return nil
}

func (s *shellState) showHistory() error {
	if len(s.history) == 0 {
		fmt.Println("\033[90m(no commands yet)\033[0m")
		return nil
	}
	for i, h := range s.history {
		fmt.Printf("  \033[90m%3d\033[0m  %s\n", i+1, h)
	}
	return nil
}

func (s *shellState) changeDir(args []string) error {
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
	fmt.Printf("\033[90mchanged to %s\033[0m\n", s.cwd)
	return nil
}

func (s *shellState) showVersion() error {
	fmt.Printf("T.A.M.K %s\n", paint(currentBannerStyle(), paintWordmark, "v"+config.DisplayVersion()))
	fmt.Printf("Environment: %s\n", s.cfg.Env)
	fmt.Printf("TAMK Home: %s\n", s.cfg.TAMKHome)
	fmt.Printf("Working dir: %s\n", s.cwd)
	return nil
}

func (s *shellState) doCreate() error {
	logger.Init(false)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return createProjectInteractive(ctx, s.createUC)
}

// parseShellProjectFlag extracts -p/--project (and, for build,
// --password/--debug) from shell command arguments, with the same
// meaning as the CLI flags: -p selects the project folder, never
// the password. Unknown arguments are an error instead of being
// silently ignored.
func parseShellProjectFlag(args []string, allowPasswordAndDebug, allowNoWS bool) (project, pwd string, debugOrNoWS bool, err error) {
	pwd = password
	for i := 0; i < len(args); i++ {
		arg := args[i]
		value := func() (string, bool) {
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch {
		case arg == "-p" || arg == "--project":
			v, ok := value()
			if !ok {
				return "", "", false, fmt.Errorf("%s needs a project folder: %s", arg, projectFlagMigrationNote)
			}
			project = v
		case strings.HasPrefix(arg, "--project="):
			project = strings.TrimPrefix(arg, "--project=")
		case allowPasswordAndDebug && arg == "--password":
			v, ok := value()
			if !ok {
				return "", "", false, fmt.Errorf("--password needs a value (or leave it out and answer the prompt)")
			}
			pwd = v
		case allowPasswordAndDebug && strings.HasPrefix(arg, "--password="):
			pwd = strings.TrimPrefix(arg, "--password=")
		case allowPasswordAndDebug && arg == "--debug":
			debugOrNoWS = true
		case allowNoWS && arg == "--no-ws":
			debugOrNoWS = true
		default:
			return "", "", false, fmt.Errorf("unknown argument %q: use -p/--project <folder>%s", arg, map[bool]string{true: ", --debug, or --password", false: ""}[allowPasswordAndDebug])
		}
	}
	return project, pwd, debugOrNoWS, nil
}

func (s *shellState) doBuild(args []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	project, pwd, debugBuild, err := parseShellProjectFlag(args, true, false)
	if err != nil {
		return err
	}
	projPath, err := resolveProjectDir(project, s.cwd)
	if err != nil {
		return err
	}

	if err := ensureToolsResolved(ctx,
		s.buildUC.MissingBuildTools(ctx, debugBuild, nil),
		s.buildUC.DownloadMissingBuildTools,
		func() []tools.MissingTool { return s.buildUC.MissingBuildTools(ctx, debugBuild, nil) },
	); err != nil {
		return err
	}

	if pwd == "" {
		var err error
		pwd, err = askSecret("Keystore password:")
		if err != nil {
			if errors.Is(err, errPromptCanceled) {
				return fmt.Errorf("build canceled")
			}
			return fmt.Errorf("keystore password required: enter it at the prompt, or pass --password")
		}
	}

	result, err := s.buildUC.FullBuild(ctx, usecase.BuildInput{
		ProjectPath: projPath,
		Debug:       debugBuild,
		Password:    pwd,
	})
	if err != nil {
		return err
	}
	if !result.Success {
		return fmt.Errorf("%s", result.ErrorMsg)
	}
	// FullBuild already confirmed the artifact; do not repeat it.
	return nil
}

func (s *shellState) doDev(args []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	project, _, noWS, err := parseShellProjectFlag(args, false, true)
	if err != nil {
		return err
	}
	projPath, err := resolveProjectDir(project, s.cwd)
	if err != nil {
		return err
	}
	s.devUC.SetNoWebSocket(noWS)

	fmt.Println("\033[33mStarting dev mode (press Ctrl+C to stop and return to shell)...\033[0m")

	if stdinIsTerminal() {
		s.devUC.SetPasswordPrompt(func() string {
			pwd, _ := askSecret("Keystore password (once for this dev session, empty = preview only):")
			return pwd
		})
	} else {
		s.devUC.SetPasswordPrompt(nil)
	}
	if err := s.devUC.Start(ctx, projPath, password); err != nil {
		return err
	}
	defer s.devUC.Stop(ctx)

	<-ctx.Done()
	signal.Reset(syscall.SIGINT, syscall.SIGTERM)

	fmt.Println("\033[32mDev mode stopped. Back to shell.\033[0m")
	return nil
}

func (s *shellState) doSetup() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return s.setupUC.Execute(ctx)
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
		fmt.Println("\033[32mUpdate installed. Restart the shell to run the new version.\033[0m")
	}
	return nil
}

func (s *shellState) doRun(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: run <filename>")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	result, err := s.runUC.Execute(ctx, usecase.RunInput{
		ProjectPath: s.cwd,
		FileName:    args[0],
	})
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("process exited with code %d", result.ExitCode)
	}
	return nil
}

// doInstall mirrors `tamk install`: the QR page by default, or
// straight to the connected device with --adb/--device/--method.
func (s *shellState) doInstall(args []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	project, device, methodName := "", "", ""
	viaADB := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		value := func() (string, error) {
			if i+1 < len(args) {
				i++
				return args[i], nil
			}
			return "", fmt.Errorf("%s needs a value", arg)
		}
		var err error
		switch {
		case arg == "-p" || arg == "--project":
			project, err = value()
		case strings.HasPrefix(arg, "--project="):
			project = strings.TrimPrefix(arg, "--project=")
		case arg == "--device":
			device, err = value()
		case strings.HasPrefix(arg, "--device="):
			device = strings.TrimPrefix(arg, "--device=")
		case arg == "--method":
			methodName, err = value()
		case strings.HasPrefix(arg, "--method="):
			methodName = strings.TrimPrefix(arg, "--method=")
		case arg == "--adb":
			viaADB = true
		default:
			return fmt.Errorf("unknown argument %q: use -p/--project <folder>, --adb, --device <id|serial|host:port> or --method <lan|usb|wifi|emulator|local>", arg)
		}
		if err != nil {
			return err
		}
	}
	method, err := usecase.ParseDeviceMethod(methodName)
	if err != nil {
		return err
	}
	projPath, err := resolveProjectDir(project, s.cwd)
	if err != nil {
		return err
	}
	installUC := usecase.NewInstallUseCase(s.cfg)
	if err := installUC.Devices().CheckMethod(method, usecase.PurposeInstall); err != nil {
		return err
	}
	toDevice := viaADB || device != "" ||
		method == usecase.MethodUSB || method == usecase.MethodWiFi || method == usecase.MethodEmulator
	if toDevice && (method == usecase.MethodLAN || method == usecase.MethodLocal) {
		return fmt.Errorf("--method %s serves the install page and takes no --device/--adb; drop one side", method)
	}
	if toDevice {
		serial, err := installUC.InstallOnDevice(ctx, projPath, device, method, os.Stdout)
		if err != nil {
			return err
		}
		fmt.Printf("Installed on %s. See its logs with 'logs'.\n", serial)
		return nil
	}
	if method == usecase.MethodLocal {
		fmt.Println("Same-phone install: open the URL below in this phone's browser and install the download.")
	}
	if _, err := installUC.Serve(ctx, projPath, 9090); err != nil {
		return err
	}
	<-ctx.Done()
	signal.Reset(syscall.SIGINT, syscall.SIGTERM)
	return nil
}

// doDevice runs the same `tamk device` command tree inside the
// shell, so --list/--connect/--remove and the subcommand aliases
// behave identically in both surfaces.
func (s *shellState) doDevice(args []string) error {
	cmd := newDeviceCmd(s.cfg)
	cmd.SetArgs(args)
	cmd.SetOut(os.Stdout)
	cmd.SetErr(os.Stderr)
	return cmd.ExecuteContext(context.Background())
}

// doLogs mirrors `tamk logs` inside the shell: same -p meaning,
// same filters, Ctrl+C stops following and returns to the shell.
func (s *shellState) doLogs(args []string) error {
	opts := usecase.LogsOptions{
		Source: "auto", MinLevel: usecase.LogInfo, Lines: 100,
		Follow: true, Out: os.Stdout, Color: logger.ColorEnabled(),
	}
	project := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		value := func() (string, error) {
			if i+1 < len(args) {
				i++
				return args[i], nil
			}
			return "", fmt.Errorf("%s needs a value", arg)
		}
		var err error
		switch {
		case arg == "-p" || arg == "--project":
			project, err = value()
		case strings.HasPrefix(arg, "--project="):
			project = strings.TrimPrefix(arg, "--project=")
		case arg == "--level":
			var v string
			if v, err = value(); err == nil {
				opts.MinLevel, err = usecase.ParseLogLevel(v)
			}
		case arg == "--tag":
			opts.Tag, err = value()
		case arg == "--source":
			opts.Source, err = value()
		case arg == "--device":
			opts.Device, err = value()
		case arg == "--method":
			opts.Method, err = value()
		case arg == "-n" || arg == "--lines":
			var v string
			if v, err = value(); err == nil {
				var n int
				if _, scanErr := fmt.Sscanf(v, "%d", &n); scanErr != nil || n < 0 {
					err = fmt.Errorf("--lines must be zero or more")
				} else {
					opts.Lines = n
				}
			}
		case arg == "--no-follow":
			opts.Follow = false
		case arg == "--clear":
			opts.Clear = true
		case arg == "--all":
			opts.All = true
		default:
			return fmt.Errorf("unknown argument %q: use -p/--project <folder>, --level, --tag, --source, --device <id>, --method, -n/--lines, --all, --clear or --no-follow", arg)
		}
		if err != nil {
			return err
		}
	}
	if _, err := usecase.ParseDeviceMethod(opts.Method); err != nil {
		return err
	}
	switch opts.Source {
	case "auto", "logcat", "file":
	default:
		return fmt.Errorf("unknown log source %q (valid: auto, logcat, file)", opts.Source)
	}
	projPath, err := resolveProjectDir(project, s.cwd)
	if err != nil {
		return err
	}
	proj, err := s.projRepo.Load(context.Background(), projPath)
	if err != nil {
		return err
	}
	opts.Package = proj.PackageName
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return usecase.NewLogsUseCase(s.cfg).Run(ctx, opts)
}

// maskSecrets removes password values from a command line before it
// is kept in shell history. The -p value is masked too: -p means
// --project now, but a password typed after it out of old habit
// must not land in history either.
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
