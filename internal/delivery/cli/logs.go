package cli

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/usecase"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// tamk logs: the installed app's logs, filtered to the project.
//
//	tamk logs                  follow the app in the current folder
//	tamk logs -p MyApp         follow another project
//	tamk logs --level e        errors and crashes only
//	tamk logs --no-follow      recent lines, then exit
//	tamk logs --clear          clear the buffer, then follow
//	tamk logs --source file    the app's own log file instead
//	tamk logs --device 1                    known device by id
//	tamk logs --device 192.168.0.10:37123   Wi-Fi / wireless debugging
//	tamk logs --all                         process + system lines too
//	tamk logs --method usb                  the USB device
//
// Without --device, the remembered device from `tamk device
// connect` is used, else the only ready one.
//
// Works for ui_apk (XML and Compose) and WebApp (internal and
// external): templates and the generated runtime emit structured
// logs under the "tamk" tag, WebView console and load errors are
// captured, and crashes print with their stack. See
// documentation/APP_LOGS.md for what each scenario allows.
func newLogsCmd(projRepo *repoFS.ProjectRepository, cfg *config.Config) *cobra.Command {
	var (
		projectDir string
		pkg        string
		device     string
		method     string
		source     string
		level      string
		tag        string
		lines      int
		noFollow   bool
		clear      bool
		all        bool
		profile    string
	)
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Show the installed app's logs (follow, filter, crash stack)",
		Long: `Show the logs of the installed app for the project in the current
folder, or the one -p/--project points at: tamk logs -p MyApp.

By default it prints the recent lines for the app and then follows
new ones until Ctrl+C, over adb (USB, emulator or Wi-Fi). Only the
app's own lines show: its structured logs from the templates,
WebView console messages and load errors, and the crash stack when
the app dies, across restarts. Framework and system noise from the
same process stays out; --all widens the stream to every line from
the app's process plus system lines that name the package, for
when the noise is the point. --level filters by severity, --tag by
log tag, --clear clears the buffer first, --no-follow prints and
exits. Secrets are redacted from shown lines in either mode.

--source file reads the app's own log file (logs/app.log in its
external files directory) instead of logcat, which survives the
logcat buffer. On the same phone in Termux, Android does not let
one app read another's logs: pair wireless debugging once
('tamk device pair <host:port>'), connect ('tamk device --connect
<host:port>'), and plain 'tamk logs' reuses that connection.

--device takes a known-device id (from 'tamk device --list'), a
serial or a Wi-Fi host:port (connected first, with bounded
retries); without it, the remembered device is used,
else the only ready one. --method pins how the device is reached
(usb, wifi, emulator, or local for the same-phone log file); a
method that cannot log on this system (for example lan, which is
install-only) says so and names the recommended one. --profile
logs the installed variant of a build profile (its package
suffix), matching what 'tamk launch --profile' installed. Details in
documentation/APP_LOGS.md and documentation/DEVICE_CONNECTION.md.`,
		Args: logsArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			minLevel, err := usecase.ParseLogLevel(level)
			if err != nil {
				return err
			}
			if _, err := usecase.ParseDeviceMethod(method); err != nil {
				return err
			}
			switch source {
			case "auto", "logcat", "file":
			default:
				return fmt.Errorf("unknown log source %q (valid: auto, logcat, file)", source)
			}
			if lines < 0 {
				return fmt.Errorf("--lines must be zero or more")
			}

			packageName := strings.TrimSpace(pkg)
			if packageName == "" {
				cwd, _ := os.Getwd()
				projPath, err := resolveProjectDir(projectDir, cwd)
				if err != nil {
					return err
				}
				project, err := projRepo.Load(cmd.Context(), projPath)
				if err != nil {
					return err
				}
				if project.Type == entity.ProjectTypeConsole {
					return fmt.Errorf("console projects have no installed app to log: run it with 'tamk run' and read its output there")
				}
				packageName = project.PackageName
				if profile != "" {
					resolved, err := project.ResolveBuildProfile(profile, false)
					if err != nil {
						return err
					}
					packageName += resolved.PackageSuffix
				}
			}
			if packageName == "" {
				return fmt.Errorf("no package name: run inside a project folder, point -p/--project at one, or pass --package <package>")
			}

			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			uc := usecase.NewLogsUseCase(cfg)
			return uc.Run(ctx, usecase.LogsOptions{
				Package:  packageName,
				Device:   device,
				Method:   method,
				Source:   source,
				MinLevel: minLevel,
				Tag:      tag,
				Lines:    lines,
				All:      all,
				Follow:   !noFollow,
				Clear:    clear,
				Out:      cmd.OutOrStdout(),
				Color:    logger.ColorEnabled(),
			})
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder whose app logs to show (folder name or path; default: current folder)")
	cmd.Flags().StringVar(&pkg, "package", "", "Package name to show logs for, without a project folder")
	cmd.Flags().StringVar(&device, "device", "", "Known-device id, device serial or Wi-Fi host:port (connected first); default: the remembered device, else the only ready one")
	cmd.Flags().StringVar(&method, "method", "", "How to reach the device: usb, wifi, emulator, or local (same phone, log file only)")
	cmd.Flags().StringVar(&source, "source", "auto", "Log source: auto, logcat or file (the app's own logs/app.log)")
	cmd.Flags().StringVar(&level, "level", "i", "Minimum level: v, d, i, w or e")
	cmd.Flags().StringVar(&tag, "tag", "", "Only this log tag (for example tamk, AndroidRuntime, chromium)")
	cmd.Flags().IntVarP(&lines, "lines", "n", 100, "Recent lines to show before following (0 = none)")
	cmd.Flags().BoolVar(&noFollow, "no-follow", false, "Print recent lines and exit instead of following")
	cmd.Flags().BoolVar(&clear, "clear", false, "Clear the log buffer (or file) first")
	cmd.Flags().StringVar(&profile, "profile", "", "Build profile whose installed variant to log (package suffix from tamk.config, e.g. development)")
	cmd.Flags().BoolVar(&all, "all", false, "Show every line from the app's process and system lines about the package, not only the app's own lines")
	return cmd
}
