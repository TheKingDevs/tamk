// Package cli wires the command-line interface.
package cli

import (
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoRemote "github.com/TheKingDevs/tamk/internal/repository"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/internal/usecase"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

var (
	verbose  bool
	password string
	guardian bool
	optimize bool
	debug    bool
	parallel bool
)

func NewRootCmd() *cobra.Command {
	cfg := config.New()
	projRepo := repoFS.NewProjectRepository()
	tmplRepo := repoFS.NewTemplateRepository(cfg)
	buildRepo := repoFS.NewBuildRepository()
	updateRepo := repoRemote.NewUpdateRepository()
	toolMgr := tools.New(tools.Config{
		DevDir:   cfg.DevDir,
		SDKPath:  cfg.SDKPath,
		ToolsDir: cfg.ToolsDir,
	})

	createUC := usecase.NewCreateProjectUseCase(cfg, projRepo, tmplRepo)
	buildUC := usecase.NewBuildProjectUseCase(cfg, buildRepo, projRepo)
	setupUC := usecase.NewSetupEnvironmentUseCase(cfg)
	devUC := usecase.NewDevModeUseCase(cfg, buildUC, projRepo)
	updateUC := usecase.NewUpdateUseCase(cfg, updateRepo)
	runUC := usecase.NewRunUseCase(toolMgr)

	cmd := &cobra.Command{
		// main prints the returned error once; cobra must not also print
		// it plus the full usage on every failure.
		SilenceUsage:  true,
		SilenceErrors: true,
		Use:           "tamk",
		Short:         "Termux APK Manager Kit — build Android APKs from any platform",
		Long:          `T.A.M.K (Termux APK Manager Kit) v` + config.DisplayVersion() + ` — Professional automation framework for native Android app development.`,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			logger.Init(verbose)
		},
		Run: func(cmd *cobra.Command, args []string) {
			_ = cmd.Help()
		},
	}

	cmd.PersistentFlags().BoolVarP(&verbose, "verbose", "V", false, "Debug-level logging")
	// No -p shorthand for the password: -p means --project on the
	// commands that operate on a project. The hidden prompt is the
	// normal way in; --password stays for scripts.
	cmd.PersistentFlags().StringVar(&password, "password", "", "Keystore password (prefer the hidden prompt; a flag value is visible in shell history and process lists)")
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return flagErrorWithMigration(err)
	})
	cmd.PersistentFlags().BoolVar(&guardian, "guardian", false, "Enable Guardian security protection")
	cmd.PersistentFlags().BoolVar(&optimize, "optimize", false, "Deprecated: distribution builds are always optimized and obfuscated with R8")
	cmd.PersistentFlags().BoolVar(&parallel, "parallel", false, "Build immediately even when another build is running (default: builds queue so the device stays responsive)")
	cmd.PersistentFlags().BoolVar(&debug, "debug", false, "Debug build: debuggable and unobfuscated, for your own device only (never distribute)")

	cmd.AddCommand(newCreateCmd(createUC))
	cmd.AddCommand(newBuildCmd(buildUC, projRepo))
	cmd.AddCommand(newDevCmd(devUC, projRepo, cfg))
	cmd.AddCommand(newSetupCmd(setupUC))
	cmd.AddCommand(newRunCmd(toolMgr))
	cmd.AddCommand(newInstallCmd(projRepo))
	cmd.AddCommand(newUpdateCmd(updateUC))
	cmd.AddCommand(newVersionCmd())
	cmd.AddCommand(newShellCmd(cfg, createUC, buildUC, devUC, setupUC, updateUC, runUC, projRepo))
	cmd.AddCommand(newLibsCmd(cfg))

	return cmd
}

func newCreateCmd(uc *usecase.CreateProjectUseCase) *cobra.Command {
	var (
		name       string
		projType   string
		version    string
		company    string
		webURL     string
		webMode    string
		framework  string
		icon       string
		iconFile   string
		authReturn string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new project",
		Long:  `Create a new T.A.M.K project. Run without flags for interactive wizard.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if name != "" && projType != "" && version != "" && company != "" {
				return createProjectFromFlags(cmd.Context(), uc, name, projType, version, company, webURL, webMode, framework, icon, iconFile, authReturn)
			}
			return createProjectInteractive(cmd.Context(), uc)
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Project name")
	cmd.Flags().StringVarP(&projType, "type", "t", "", "Project type: ui_apk, webapp, console")
	cmd.Flags().StringVarP(&version, "version", "v", "1.0.0", "Version (SEMVER)")
	cmd.Flags().StringVarP(&company, "company", "c", "Developer", "Company responsible for the project (package: com.<company>.<project>)")
	// Deprecated alias: scripts written before the rename keep working.
	cmd.Flags().StringVarP(&company, "author", "a", "Developer", "Deprecated alias for --company")
	_ = cmd.Flags().MarkDeprecated("author", "use --company instead")
	cmd.Flags().StringVar(&webURL, "url", "", "WebApp URL (for webapp type)")
	cmd.Flags().StringVar(&webMode, "web-mode", "internal", "Web content mode: internal, external")
	cmd.Flags().StringVar(&framework, "framework", "xml", "UI framework: xml or compose")
	cmd.Flags().StringVar(&icon, "icon", "default", "External WebApp icon: default, site (favicon) or local")
	cmd.Flags().StringVar(&iconFile, "icon-file", "", "Local icon image for --icon local (PNG, JPEG, WebP or ICO)")
	cmd.Flags().StringVar(&authReturn, "auth-return-url", "", "External WebApp sign-in return link: deep link (myapp://auth/callback) or https app link the site redirects to after Custom Tab sign-in")

	return cmd
}

func newBuildCmd(uc *usecase.BuildProjectUseCase, projRepo *repoFS.ProjectRepository) *cobra.Command {
	var buildTarget string
	var projectDir string

	cmd := &cobra.Command{
		Use:   "build",
		Short: "Build APK or AAB (hardened distribution build by default; --debug for a debuggable build)",
		Long: `Build the project in the current folder, or the one -p/--project
points at from anywhere: tamk build -p MyApp. The keystore password
is asked at a hidden prompt (or passed with --password).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			ctx := cmd.Context()
			projPath, err := resolveProjectDir(projectDir, cwd)
			if err != nil {
				return err
			}
			if project, err := projRepo.Load(ctx, projPath); err == nil {
				if project.Type == entity.ProjectTypeConsole {
					return fmt.Errorf("console projects do not produce an APK: run it with 'tamk run' instead of 'tamk build'")
				}
			}

			targets, err := parseBuildTargets(buildTarget)
			if err != nil {
				return fmt.Errorf("invalid build target %q: %w", buildTarget, err)
			}

			// Tool preflight before the password prompt: missing
			// tools are offered for install/download right here
			// (interactive) or reported in one short block, never
			// discovered mid-build.
			if err := ensureToolsResolved(ctx,
				uc.MissingBuildTools(ctx, debug, targets),
				uc.DownloadMissingBuildTools,
				func() []tools.MissingTool { return uc.MissingBuildTools(ctx, debug, targets) },
			); err != nil {
				return err
			}

			pwd := password
			if pwd == "" {
				pwd = askSecret("Keystore password:")
			}

			result, err := uc.FullBuild(ctx, usecase.BuildInput{
				ProjectPath: projPath,
				Password:    pwd,
				Targets:     targets,
				Guardian:    guardian,
				Optimize:    optimize,
				Debug:       debug,
				Parallel:    parallel,
			})
			if err != nil {
				return err
			}
			if !result.Success {
				return fmt.Errorf("%s", result.ErrorMsg)
			}
			// FullBuild already confirms each artifact once, with a
			// path relative to here; repeating it was duplicate noise.
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder to build (folder name or path; default: current folder)")
	cmd.Flags().StringVar(&buildTarget, "target", "apk", "Build target: apk, aab, or apk,aab")
	cmd.Flags().BoolVar(&guardian, "guardian", false, "Enable Guardian security protection")
	return cmd
}

func parseBuildTargets(s string) ([]entity.BuildTarget, error) {
	parts := strings.Split(s, ",")
	targets := make([]entity.BuildTarget, 0, len(parts))
	seen := make(map[string]bool)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		switch p {
		case string(entity.BuildTargetAPK):
			targets = append(targets, entity.BuildTargetAPK)
		case string(entity.BuildTargetAAB):
			targets = append(targets, entity.BuildTargetAAB)
		default:
			return nil, fmt.Errorf("unknown target %q (valid: apk, aab)", p)
		}
		seen[p] = true
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no valid targets specified (use: apk, aab, or apk,aab)")
	}
	return targets, nil
}

func newDevCmd(uc *usecase.DevModeUseCase, projRepo *repoFS.ProjectRepository, cfg *config.Config) *cobra.Command {
	var projectDir string
	cmd := &cobra.Command{
		Use:   "dev",
		Short: "Start development mode with HMR",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			projPath, err := resolveProjectDir(projectDir, cwd)
			if err != nil {
				return err
			}

			// Interactive session: ask the keystore password once
			// at start so asset rebuilds never prompt (or fail)
			// mid-session. Without a terminal there is no prompt;
			// the dev session explains the preview-only mode.
			if stdinIsTerminal() {
				uc.SetPasswordPrompt(func() string {
					return askSecret("Keystore password (once for this dev session, empty = preview only):")
				})
			} else {
				uc.SetPasswordPrompt(nil)
			}
			if err := uc.Start(ctx, projPath, password); err != nil {
				return err
			}
			defer uc.Stop(ctx)

			<-ctx.Done()
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder to run dev mode for (folder name or path; default: current folder)")
	return cmd
}

func newSetupCmd(uc *usecase.SetupEnvironmentUseCase) *cobra.Command {
	return &cobra.Command{
		Use:   "setup",
		Short: "Install/download build tools, download SDK and generate debug keystore",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			// On an interactive Termux terminal, offer the pkg
			// install for the native tools (and the JDK) before
			// setup proper; the jars download inside Execute.
			// Without a TTY, Execute still downloads the jars and
			// reports the exact pkg command for the rest.
			if err := ensureToolsResolved(ctx,
				uc.MissingSetupTools(ctx),
				uc.DownloadMissingSetupTools,
				func() []tools.MissingTool { return uc.MissingSetupTools(ctx) },
			); err != nil && stdinIsTerminal() {
				return err
			}
			return uc.Execute(ctx)
		},
	}
}

func newRunCmd(tools tools.ToolManager) *cobra.Command {
	runUC := usecase.NewRunUseCase(tools)
	return &cobra.Command{
		Use:   "run [file]",
		Short: "Execute Kotlin/Java snippet",
		Long:  `Compile and run a Kotlin or Java file. If no file is specified, looks for Main.kt in src/`,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			fileName := ""
			if len(args) > 0 {
				fileName = args[0]
			}

			result, err := runUC.Execute(cmd.Context(), usecase.RunInput{
				ProjectPath: cwd,
				FileName:    fileName,
			})
			if err != nil {
				return err
			}
			if result.ExitCode != 0 {
				return fmt.Errorf("process exited with code %d", result.ExitCode)
			}
			return nil
		},
	}
}

func newInstallCmd(projRepo *repoFS.ProjectRepository) *cobra.Command {
	installUC := usecase.NewInstallUseCase()
	var projectDir string
	cmd := &cobra.Command{
		Use:   "install [port]",
		Short: "Serve APK download via local HTTP server",
		Long:  `Start a local HTTP server to download the APK on your Android device.`,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()

			port := 9090
			if len(args) > 0 {
				parsed, err := strconv.Atoi(args[0])
				if err != nil || parsed < 1 || parsed > 65535 {
					return fmt.Errorf("invalid port %q: use a number between 1 and 65535", args[0])
				}
				port = parsed
			}

			projPath, err := resolveProjectDir(projectDir, cwd)
			if err != nil {
				return err
			}

			_, err = installUC.Serve(ctx, projPath, port)
			if err != nil {
				return err
			}

			<-ctx.Done()
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder whose APK to serve (folder name or path; default: current folder)")
	return cmd
}

func newUpdateCmd(uc *usecase.UpdateUseCase) *cobra.Command {
	return &cobra.Command{
		Use:   "update",
		Short: "Check and install updates",
		RunE: func(cmd *cobra.Command, args []string) error {
			info, err := uc.Check(cmd.Context())
			if err != nil {
				return err
			}
			if info == nil {
				logger.Info("No updates available")
				return nil
			}
			uc.PrintUpdateInfo(info)

			if uc.ShouldAutoInstall(info) {
				logger.Info("Auto-installing update...")
				return uc.Install(cmd.Context(), info)
			}

			if uc.ShouldPrompt(info) {
				fmt.Print("\nInstall update? [y/N] ")
				var answer string
				_, _ = fmt.Scan(&answer)
				if strings.ToLower(answer) == "y" || strings.ToLower(answer) == "yes" {
					return uc.Install(cmd.Context(), info)
				}
				logger.Info("Update skipped")
			}

			return nil
		},
	}
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show version information",
		Run: func(cmd *cobra.Command, args []string) {
			cfg := config.New()
			// Logo only on a terminal; piped version output stays
			// plain and stable. Help deliberately carries no art:
			// it is reference text, often piped or captured.
			fmt.Print(versionHeader(term.IsTerminal(int(os.Stdout.Fd())), termWidth(), currentBannerStyle(), config.DisplayVersion()))
			fmt.Printf("T.A.M.K v%s\n", config.DisplayVersion())
			fmt.Printf("Environment: %s\n", cfg.Env)
			fmt.Printf("TAMK Home: %s\n", cfg.TAMKHome)
		},
	}
}

func newLibsCmd(cfg *config.Config) *cobra.Command {
	libMgr := usecase.NewLibraryManager(cfg)

	cmd := &cobra.Command{
		Use:   "libs",
		Short: "Manage Android libraries",
		Long:  `Download, install, and manage Android libraries (AndroidX, Jetpack, etc.)`,
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List available libraries",
		RunE: func(cmd *cobra.Command, args []string) error {
			return libMgr.ListLibraries()
		},
	}

	installCmd := &cobra.Command{
		Use:   "install [artifact]",
		Short: "Install a library",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return libMgr.InstallLibrary(cmd.Context(), args[0])
		},
	}

	removeCmd := &cobra.Command{
		Use:   "remove [artifact]",
		Short: "Remove an installed library",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return libMgr.RemoveLibrary(args[0])
		},
	}

	cpCmd := &cobra.Command{
		Use:   "classpath",
		Short: "Show library classpath",
		RunE: func(cmd *cobra.Command, args []string) error {
			cp, err := libMgr.GetClasspath()
			if err != nil {
				return err
			}
			if cp == "" {
				fmt.Println("No libraries installed")
				return nil
			}
			fmt.Println(cp)
			return nil
		},
	}

	installedCmd := &cobra.Command{
		Use:   "installed",
		Short: "List installed libraries",
		RunE: func(cmd *cobra.Command, args []string) error {
			libs := libMgr.GetInstalledLibraries()
			if len(libs) == 0 {
				fmt.Println("No libraries installed")
				return nil
			}
			fmt.Println("Installed libraries:")
			for _, l := range libs {
				fmt.Printf("  - %s\n", l)
			}
			return nil
		},
	}

	cmd.AddCommand(listCmd)
	cmd.AddCommand(installCmd)
	cmd.AddCommand(removeCmd)
	cmd.AddCommand(cpCmd)
	cmd.AddCommand(installedCmd)

	return cmd
}
