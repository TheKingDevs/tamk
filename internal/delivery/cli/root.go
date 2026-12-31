// Package cli wires the command-line interface.
package cli

import (
	"context"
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
)

func NewRootCmd() *cobra.Command {
	cfg := config.New()
	projRepo := repoFS.NewProjectRepository()
	tmplRepo := repoFS.NewTemplateRepository(cfg)
	buildRepo := repoFS.NewBuildRepository()
	updateRepo := repoRemote.NewUpdateRepository()
	toolMgr := tools.New(tools.ConfigFor(cfg))

	createUC := usecase.NewCreateProjectUseCase(cfg, projRepo, tmplRepo)
	buildUC := usecase.NewBuildProjectUseCase(cfg, buildRepo, projRepo)
	setupUC := usecase.NewSetupEnvironmentUseCase(cfg)
	devUC := usecase.NewDevModeUseCase(cfg, buildUC, projRepo)
	updateUC := usecase.NewUpdateUseCase(cfg, updateRepo)

	cmd := &cobra.Command{
		// main prints the returned error once; cobra must not also print
		// it plus the full usage on every failure.
		SilenceUsage:  true,
		SilenceErrors: true,
		Use:           "tamk",
		Version:       config.DisplayVersion(),
		Short:         "Toolkit for Android Management and Compilation — build Android APKs from any platform",
		Long:          `T.A.M.K (Toolkit for Android Management and Compilation) v` + config.DisplayVersion() + ` — Professional automation framework for native Android app development.`,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			logger.Init(verbose)
		},
		Run: func(cmd *cobra.Command, args []string) {
			_ = cmd.Help()
		},
	}

	cmd.PersistentFlags().BoolVarP(&verbose, "verbose", "V", false, "Detailed logs, including build tool names and versions (normal logs stay clean)")
	// No -p shorthand for the password: -p means --project on the
	// commands that operate on a project. The password prompt is the
	// normal way in; --password stays for scripts.
	cmd.PersistentFlags().StringVar(&password, "password", "", "Keystore password (prefer the prompt or TAMK_KEYSTORE_PASSWORD; a flag value is visible in shell history and process lists)")
	cmd.SetFlagErrorFunc(humanFlagError)
	// Build-only flags (--guardian/--optimize/--parallel/--debug)
	// live on the build command itself, not here: as persistent
	// flags they showed up in every command's help and were silently
	// accepted (and ignored) by version, libs, setup and friends.
	cmd.SetVersionTemplate("T.A.M.K v{{.Version}}\n")
	cmd.SetHelpCommand(newHelpCmd())
	// The default completion command accepts an unknown shell name
	// and prints help with exit 0; ours validates like every other
	// command group.
	cmd.CompletionOptions.DisableDefaultCmd = true

	cmd.AddCommand(newCreateCmd(createUC, cfg))
	cmd.AddCommand(newTemplatesCmd())
	cmd.AddCommand(newBuildCmd(buildUC, projRepo))
	cmd.AddCommand(newDevCmd(devUC, projRepo, cfg))
	cmd.AddCommand(newSetupCmd(setupUC))
	cmd.AddCommand(newRunCmd(toolMgr))
	cmd.AddCommand(newInstallCmd(projRepo, cfg))
	cmd.AddCommand(newLogsCmd(projRepo, cfg))
	cmd.AddCommand(newDeviceCmd(cfg))
	cmd.AddCommand(newUpdateCmd(updateUC))
	cmd.AddCommand(newVersionCmd())
	cmd.AddCommand(newShellCmd(cfg, createUC, buildUC, devUC, setupUC, updateUC, toolMgr, projRepo))
	cmd.AddCommand(newLibsCmd(cfg))
	cmd.AddCommand(newDoctorCmd(cfg, toolMgr))
	cmd.AddCommand(newLockCmd(buildUC))
	cmd.AddCommand(newLintCmd())
	cmd.AddCommand(newTestCmd(cfg, toolMgr))
	cmd.AddCommand(newAnalyzeCmd(cfg, toolMgr))
	cmd.AddCommand(newPreviewCmd())
	cmd.AddCommand(newScanCmd(cfg, toolMgr))
	cmd.AddCommand(newLaunchCmd(cfg, buildUC, projRepo))
	cmd.AddCommand(newExportCmd())
	cmd.AddCommand(newImportCmd(cfg, createUC))
	cmd.AddCommand(newCICmd())
	cmd.AddCommand(newOTACmd())
	cmd.AddCommand(newTemplateCmd(cfg, createUC))
	cmd.AddCommand(newMCPCmd(cfg))
	cmd.AddCommand(newCompletionCmd())

	return cmd
}

func newCreateCmd(uc *usecase.CreateProjectUseCase, cfg *config.Config) *cobra.Command {
	var (
		name          string
		template      string
		listTemplates bool
		projType      string
		version       string
		company       string
		webURL        string
		webMode       string
		framework     string
		language      string
		icon          string
		iconFile      string
		authReturn    string
	)

	// Every flag that makes creation non-interactive. Plain
	// 'tamk create' (none of them typed) is the wizard.
	createFlags := []string{"name", "template", "type", "version", "company", "author", "url", "web-mode", "framework", "language", "icon", "icon-file", "auth-return-url"}

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new project",
		Long: `Create a new T.A.M.K project. Run without flags for the interactive
wizard, pass --template for a named template, or pass --name and
--type for a plain starter:

  tamk create --template simple            notify app (XML, Kotlin)
  tamk create --template counter           Counter app (Compose, Kotlin)
  tamk create --template tasker           Tasker app (XML, Java)
  tamk create --template webLab            WebLab app (WebApp, internal)
  tamk create --template webLab --web-mode external --url https://example.com
  tamk create --name MyApp --type ui_apk --language java
                                          plain Java starter by type
  tamk create --template author/name@1.0.0 --name MyApp
                                          installed community template

A template implies its type, framework and language and supplies a default
app name when --name is omitted (an informed name always wins).
Template names ignore case: weblab, WEBLAB and webLab are the same
template. Run 'tamk templates' (or 'tamk create --list-templates')
for the full list.`,
		Args: noArgs("Create with flags, e.g. 'tamk create --template simple', or plain 'tamk create' for the wizard."),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := make(map[string]bool, len(createFlags))
			for _, flag := range createFlags {
				changed[flag] = cmd.Flags().Changed(flag)
			}
			if listTemplates {
				for _, flag := range createFlags {
					if changed[flag] {
						return fmt.Errorf("--list-templates only lists the templates; drop --%s or run 'tamk templates'", flag)
					}
				}
				_, err := fmt.Fprint(cmd.OutOrStdout(), renderTemplateList(termWidth()))
				return err
			}
			if strings.Contains(template, "@") {
				return createFromCommunityTemplate(cmd, cfg, uc, template, name, company, changed)
			}
			if template != "" || (name != "" && projType != "") {
				return createProjectFromFlags(cmd.Context(), uc, createOptions{
					name:       name,
					template:   template,
					projType:   projType,
					version:    version,
					company:    company,
					webURL:     webURL,
					webMode:    webMode,
					framework:  framework,
					language:   language,
					icon:       icon,
					iconFile:   iconFile,
					authReturn: authReturn,
					changed:    changed,
				})
			}
			// Any create flag without a complete non-interactive
			// form is a script error, not a wizard invitation:
			// silently dropping the flags the user typed and asking
			// every question again (forever, on a closed stdin) is
			// never what they meant.
			for _, flag := range createFlags {
				if changed[flag] {
					return fmt.Errorf("non-interactive create needs --template <simple|counter|tasker|webLab> or --name and --type (e.g. tamk create --template simple, or tamk create --name MyApp --type ui_apk); run plain 'tamk create' for the wizard")
				}
			}
			return createProjectInteractive(cmd.Context(), uc)
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Project name (with --template, defaults to the template's app name)")
	cmd.Flags().StringVar(&template, "template", "", "Named template: simple, counter, tasker, webLab (case-insensitive; see 'tamk templates')")
	cmd.Flags().BoolVar(&listTemplates, "list-templates", false, "List the named templates and exit")
	cmd.Flags().StringVarP(&projType, "type", "t", "", "Project type: ui_apk, webapp, console (implied by --template)")
	cmd.Flags().StringVarP(&version, "version", "v", "1.0.0", "Version (SEMVER)")
	cmd.Flags().StringVarP(&company, "company", "c", "Developer", "Company responsible for the project (package: com.<company>.<project>)")
	// Deprecated alias: scripts written before the rename keep working.
	cmd.Flags().StringVarP(&company, "author", "a", "Developer", "Deprecated alias for --company")
	_ = cmd.Flags().MarkDeprecated("author", "use --company instead")
	cmd.Flags().StringVar(&webURL, "url", "", "WebApp URL (for webapp type / webLab external mode)")
	cmd.Flags().StringVar(&webMode, "web-mode", "internal", "Web content mode: internal, external")
	cmd.Flags().StringVar(&framework, "framework", "xml", "UI framework: xml or compose (implied by --template)")
	cmd.Flags().StringVar(&language, "language", "kotlin", "Primary source language: kotlin, java or mixed (implied by --template; Compose/WebApp java is recorded as mixed)")
	cmd.Flags().StringVar(&icon, "icon", "default", "External WebApp icon: default, site (favicon) or local")
	cmd.Flags().StringVar(&iconFile, "icon-file", "", "Local icon image for --icon local (PNG, JPEG, WebP or ICO)")
	cmd.Flags().StringVar(&authReturn, "auth-return-url", "", "External WebApp sign-in return link: deep link (myapp://auth/callback) or https app link the site redirects to after Custom Tab sign-in")

	return cmd
}

func newBuildCmd(uc *usecase.BuildProjectUseCase, projRepo *repoFS.ProjectRepository) *cobra.Command {
	var buildTarget string
	var projectDir string
	var profile string
	var guardian, optimize, parallel, debug, locked, reportJSON bool

	cmd := &cobra.Command{
		Use:   "build",
		Short: "Build APK or AAB (hardened distribution build by default; --debug for a debuggable build)",
		Long: `Build the project in the current folder, or the one -p/--project
points at from anywhere: tamk build -p MyApp. The keystore password
is asked at a password prompt that shows one asterisk per character
(or read from TAMK_KEYSTORE_PASSWORD, the CI path, or --password).
The build log shows only the clean stages; add -V/--verbose for
tool names, versions and other detail.

--profile selects a build profile from tamk.config (development,
staging and production are written into new projects; debug and
release are built in). A profile can carry its own API URL,
package suffix, version suffix, target and signing key.
--locked stops unless dependencies match tamk.lock.json exactly.
Every successful build writes tamk.lock.json and
.tamk/build-report.json (real duration, cache state, artifact
sizes and delta); --report-json prints the report.`,
		Args: noArgs("To build another project folder, use -p/--project: 'tamk build -p MyApp'."),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			ctx := cmd.Context()
			// Flag values validate before the project lookup: a
			// mistyped --target must say so, not "no project found".
			targets, err := parseBuildTargets(buildTarget)
			if err != nil {
				return fmt.Errorf("invalid build target %q: %w", buildTarget, err)
			}
			projPath, err := resolveProjectDir(projectDir, cwd)
			if err != nil {
				return err
			}
			if project, err := projRepo.Load(ctx, projPath); err == nil {
				if project.Type == entity.ProjectTypeConsole {
					return fmt.Errorf("console projects do not produce an APK: run it with 'tamk run' instead of 'tamk build'")
				}
			}

			// Tool preflight before the password prompt: missing
			// tools are offered for install/download right here
			// (interactive) or reported in one short block, never
			// discovered mid-build.
			if err := ensureToolsResolved(ctx,
				uc.MissingBuildToolsFor(ctx, projPath, guardian, debug, targets),
				uc.DownloadMissingBuildTools,
				func() []tools.MissingTool { return uc.MissingBuildToolsFor(ctx, projPath, guardian, debug, targets) },
			); err != nil {
				return err
			}

			uc.WarnIncapableAlignmentTool(ctx, targets)

			pwd, err := keystorePassword(false)
			if err != nil {
				if err.Error() == "canceled" {
					return fmt.Errorf("build canceled")
				}
				return err
			}

			result, err := uc.FullBuild(ctx, usecase.BuildInput{
				ProjectPath: projPath,
				Password:    pwd,
				Targets:     targets,
				Guardian:    guardian,
				Optimize:    optimize,
				Debug:       debug,
				Parallel:    parallel,
				Profile:     profile,
				Locked:      locked,
			})
			if err != nil {
				return err
			}
			if !result.Success {
				return fmt.Errorf("%s", result.ErrorMsg)
			}
			// FullBuild already confirms each artifact once, with a
			// path relative to here; repeating it was duplicate noise.
			if reportJSON && result.ReportPath != "" {
				data, err := os.ReadFile(result.ReportPath)
				if err != nil {
					return err
				}
				_, err = fmt.Fprint(cmd.OutOrStdout(), string(data))
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder to build (folder name or path; default: current folder)")
	cmd.Flags().StringVar(&buildTarget, "target", "apk", "Build target: apk, aab, or apk,aab")
	cmd.Flags().BoolVar(&guardian, "guardian", false, "Enable Guardian security protection")
	cmd.Flags().BoolVar(&optimize, "optimize", false, "Deprecated: distribution builds are always optimized and protected")
	cmd.Flags().BoolVar(&parallel, "parallel", false, "Build immediately even when another build is running (default: builds queue so the device stays responsive)")
	cmd.Flags().BoolVar(&debug, "debug", false, "Debug build: debuggable and unobfuscated, for your own device only (never distribute)")
	cmd.Flags().StringVar(&profile, "profile", "", "Build profile from tamk.config: development, staging, production, debug, release or custom")
	cmd.Flags().BoolVar(&locked, "locked", false, "Refuse unless dependencies match tamk.lock.json exactly (CI mode)")
	cmd.Flags().BoolVar(&reportJSON, "report-json", false, "Print .tamk/build-report.json after the build")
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
	var noWS bool
	cmd := &cobra.Command{
		Use:   "dev",
		Short: "Start development mode with live preview",
		Args:  noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			projPath, err := resolveProjectDir(projectDir, cwd)
			if err != nil {
				return err
			}
			uc.SetNoWebSocket(noWS)

			// Interactive session: ask the keystore password once
			// at start so asset rebuilds never prompt (or fail)
			// mid-session. Without a terminal there is no prompt;
			// the dev session explains the preview-only mode.
			if stdinIsTerminal() {
				uc.SetPasswordPrompt(func() string {
					pwd, _ := askSecret("Keystore password (once for this dev session, empty = preview only):")
					return pwd
				})
			} else {
				uc.SetPasswordPrompt(nil)
			}
			devPassword := password
			if devPassword == "" {
				devPassword = os.Getenv("TAMK_KEYSTORE_PASSWORD")
			}
			if err := uc.Start(ctx, projPath, devPassword); err != nil {
				return err
			}
			defer uc.Stop(ctx)

			<-ctx.Done()
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder to run dev mode for (folder name or path; default: current folder)")
	cmd.Flags().BoolVar(&noWS, "no-ws", false, "Plain HTTP preview without the live-reload websocket (refresh by hand; no bridge is injected)")
	return cmd
}

func newSetupCmd(uc *usecase.SetupEnvironmentUseCase) *cobra.Command {
	var scanTools, force bool
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Download the build tools, prepare the Android platform, and create the debug signing key",
		Long: `Download the pinned build tools tamk was tested with, prepare
the Android platform jar that ships inside tamk, and create the
debug signing key. Tools already on this device at a supported
version are left alone; missing or outdated ones are provisioned
so builds use the pinned copies.

With --scan-tools, setup instead provisions only the optional
deep-scan tools (jadx and apktool, about 90 MB together) that
'tamk scan --deep' uses; they are never downloaded by the default
setup or by a scan. --force re-downloads them even when the
pinned copies are already installed and intact.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if scanTools {
				return uc.ExecuteScanTools(ctx, force)
			}
			if force {
				return fmt.Errorf("--force only applies to 'tamk setup --scan-tools'")
			}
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
	cmd.Flags().BoolVar(&scanTools, "scan-tools", false, "Install only the optional deep-scan tools (jadx and apktool) for 'tamk scan --deep'")
	cmd.Flags().BoolVar(&force, "force", false, "With --scan-tools, re-download the pinned copies even when intact")
	return cmd
}

func newRunCmd(tools tools.ToolManager) *cobra.Command {
	runUC := usecase.NewRunUseCase(tools)
	return &cobra.Command{
		Use:   "run [file]",
		Short: "Execute Kotlin/Java snippet",
		Long:  `Compile and run a Kotlin or Java file, or a console project (Main.kt, Main.java, or both together when mixed). If no file is specified, looks in src/.`,
		Args:  maxArgs(1, "Run one file at a time: 'tamk run Main.kt'."),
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

func newInstallCmd(projRepo *repoFS.ProjectRepository, cfg *config.Config) *cobra.Command {
	installUC := usecase.NewInstallUseCase(cfg)
	var projectDir, device, methodName string
	var viaADB bool
	cmd := &cobra.Command{
		Use:   "install [port]",
		Short: "Install the APK: QR page on the local network, or straight to a connected device",
		Long: `Install the built APK of the project in the current folder, or the
one -p/--project points at: tamk install -p MyApp.

By default tamk serves a download page on the local network with a
QR code (the lan method): scan it with the phone, no adb needed, on
every system including Termux. The optional [port] chooses the page
port (default 9090).

With --adb, --device or an adb --method, the APK goes straight to a
connected device instead: USB, an emulator, or Wi-Fi (wireless
debugging, including to this same phone from Termux). --device
takes a known-device id from 'tamk device --list', a serial, or a
Wi-Fi host:port, which is connected first; the device's real state
is verified before installing. Without --device, the remembered device from
'tamk device --connect' is used, else the only ready one.

  tamk install                          QR page (local network)
  tamk install 8080                     QR page on port 8080
  tamk install --adb                    remembered / only device
  tamk install --device 1               known device 1 (ids: 'tamk device --list')
  tamk install --device emulator-5554   that emulator
  tamk install --device 192.168.0.10:37123   Wi-Fi device
  tamk install --method usb             the USB device
  tamk install --method local           Termux: open the page on this phone

A method that does not exist on this system (for example usb in
Termux, or local on a computer) says so and names the method to
use instead. 'tamk device methods' shows the full matrix.`,
		Args: installArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()

			method, err := usecase.ParseDeviceMethod(methodName)
			if err != nil {
				return err
			}
			// Unsupported here fails first, before any project or
			// port handling, with the recommended alternative.
			if err := installUC.Devices().CheckMethod(method, usecase.PurposeInstall); err != nil {
				return err
			}
			toDevice := viaADB || device != "" ||
				method == usecase.MethodUSB || method == usecase.MethodWiFi || method == usecase.MethodEmulator
			if toDevice && (method == usecase.MethodLAN || method == usecase.MethodLocal) {
				return fmt.Errorf("--method %s serves the install page and takes no --device/--adb; drop one side (for a connected device use --method usb, wifi or emulator)", method)
			}
			if toDevice && len(args) > 0 {
				return fmt.Errorf("the [port] argument belongs to the QR page; installing to a device takes no port. Drop %q, or drop --device/--adb/--method to serve the page", args[0])
			}

			port := 9090
			if len(args) > 0 {
				parsed, err := strconv.Atoi(args[0])
				if err != nil || parsed < 1 || parsed > 65535 {
					return fmt.Errorf("invalid port %q: the positional argument is the QR page port, a number between 1 and 65535 (e.g. 'tamk install 8080'). To install to a device instead, use 'tamk install --device <id>'", args[0])
				}
				port = parsed
			}

			projPath, err := resolveProjectDir(projectDir, cwd)
			if err != nil {
				return err
			}

			if toDevice {
				serial, err := installUC.InstallOnDevice(ctx, projPath, device, method, cmd.OutOrStdout())
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Installed on %s. See its logs with 'tamk logs'.\n", serial)
				return nil
			}

			if method == usecase.MethodLocal {
				fmt.Fprintln(cmd.OutOrStdout(), "Same-phone install: open the URL below in this phone's browser and install the download.")
			}
			if _, err := installUC.Serve(ctx, projPath, port); err != nil {
				return err
			}
			<-ctx.Done()
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder whose APK to install (folder name or path; default: current folder)")
	cmd.Flags().StringVar(&device, "device", "", "Install straight to this device: a known-device id from 'tamk device --list', a serial, or a Wi-Fi host:port")
	cmd.Flags().StringVar(&methodName, "method", "", "Install method: lan (QR page, default), usb, wifi, emulator, or local (Termux, same phone)")
	cmd.Flags().BoolVar(&viaADB, "adb", false, "Install to the connected device (the remembered one, else the only ready one) instead of serving the QR page")
	return cmd
}

func newUpdateCmd(uc *usecase.UpdateUseCase) *cobra.Command {
	return &cobra.Command{
		Use:   "update",
		Short: "Check and install updates",
		Args:  noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := runUpdateFlow(cmd.Context(), uc, func() (string, error) {
				var answer string
				_, err := fmt.Fscan(cmd.InOrStdin(), &answer)
				return answer, err
			})
			return err
		},
	}
}

// runUpdateFlow is the one update flow, shared by `tamk update` and
// the shell's update command: check, show what is available, then
// install — automatically for a critical release, after a prompt
// for every other level, patch and optional included. It reports
// whether an install happened so the shell can tell the user to
// restart into the new binary. prompt reads one answer; each
// surface supplies its own input (cobra stdin, the shell scanner)
// so buffered input is never split between two readers.
func runUpdateFlow(ctx context.Context, uc *usecase.UpdateUseCase, prompt func() (string, error)) (bool, error) {
	info, err := uc.Check(ctx)
	if err != nil {
		return false, err
	}
	if info == nil {
		logger.Info("No updates available")
		return false, nil
	}
	if info.PrereleaseOnly {
		// Same contract as "no updates": a plain answer and
		// a zero exit, naming the channel and the manual
		// path instead of offering the prerelease.
		logger.Info(fmt.Sprintf("No stable update available for v%s. The experimental prerelease v%s exists, but a stable build is never updated onto a prerelease; download it manually from https://github.com/TheKingDevs/tamk/releases if you want to test it.", strings.TrimPrefix(info.CurrentVersion, "v"), strings.TrimPrefix(info.LatestVersion, "v")))
		return false, nil
	}
	uc.PrintUpdateInfo(info)

	if uc.ShouldAutoInstall(info) {
		logger.Info("Auto-installing update...")
		return true, uc.Install(ctx, info)
	}
	if uc.ShouldPrompt(info) {
		fmt.Print("\nInstall update? [y/N] ")
		answer, _ := prompt()
		if strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes") {
			return true, uc.Install(ctx, info)
		}
		logger.Info("Update skipped")
	}
	return false, nil
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show version information",
		Args:  noArgs(""),
		Run: func(cmd *cobra.Command, args []string) {
			cfg := config.New()
			// Logo only on a terminal; piped version output stays
			// plain and stable. Help deliberately carries no art:
			// it is reference text, often piped or captured.
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprint(out, versionHeader(term.IsTerminal(int(os.Stdout.Fd())), termWidth(), currentBannerStyle(), config.DisplayVersion()))
			fmt.Fprintf(out, "T.A.M.K v%s\n", config.DisplayVersion())
			fmt.Fprintf(out, "Environment: %s\n", cfg.Env)
			fmt.Fprintf(out, "TAMK Home: %s\n", cfg.TAMKHome)
		},
	}
}

func newLibsCmd(cfg *config.Config) *cobra.Command {
	libMgr := usecase.NewLibraryManager(cfg)

	cmd := &cobra.Command{
		Use:   "libs",
		Short: "Manage Android libraries",
		Long:  `Download, install, and manage Android libraries (AndroidX, Jetpack, etc.)`,
		Args:  groupArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List available libraries",
		Args:  noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			return libMgr.ListLibraries()
		},
	}

	installCmd := &cobra.Command{
		Use:   "install [artifact]",
		Short: "Install a library",
		Args:  exactArgs(1, "one library artifact, e.g. 'tamk libs install okhttp3'"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return libMgr.InstallLibrary(cmd.Context(), args[0])
		},
	}

	removeCmd := &cobra.Command{
		Use:   "remove [artifact]",
		Short: "Remove an installed library",
		Args:  exactArgs(1, "one library artifact, e.g. 'tamk libs remove okhttp3'"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return libMgr.RemoveLibrary(args[0])
		},
	}

	cpCmd := &cobra.Command{
		Use:   "classpath",
		Short: "Show library classpath",
		Args:  noArgs(""),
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
		Args:  noArgs(""),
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
