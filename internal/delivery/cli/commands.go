package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/internal/usecase"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// keystorePassword resolves the password in the one safe order:
// --password flag, TAMK_KEYSTORE_PASSWORD environment (the CI path;
// never in argv), then the masked prompt. allowDefault keeps the
// historical non-interactive create behavior (well-known default
// with a loud warning) only where it already existed.
func keystorePassword(allowDefault bool) (string, error) {
	if password != "" {
		return password, nil
	}
	if env := os.Getenv("TAMK_KEYSTORE_PASSWORD"); env != "" {
		return env, nil
	}
	pwd, err := askSecret("Keystore password:")
	if err == nil && pwd != "" {
		return pwd, nil
	}
	if errors.Is(err, errPromptCanceled) {
		return "", fmt.Errorf("canceled")
	}
	if allowDefault {
		logger.Warn("No password given: keystore created with the well-known default password \"test123\". Create the project interactively (tamk create) to choose a strong password at the password prompt for anything you publish.")
		return "test123", nil
	}
	return "", fmt.Errorf("keystore password required: enter it at the prompt, set TAMK_KEYSTORE_PASSWORD, or pass --password")
}

func printJSON(cmd *cobra.Command, value interface{}) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func resolveOptionalProject(projectDir string) (string, error) {
	cwd, _ := os.Getwd()
	return resolveProjectDir(projectDir, cwd)
}

// --- doctor ---------------------------------------------------------

func newDoctorCmd(cfg *config.Config, toolMgr tools.ToolManager) *cobra.Command {
	var projectDir string
	var jsonOut, noProbe bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine: tools, versions, disk, memory, devices",
		Long: `Measure this machine without changing it: tamk version, platform,
state and tools directories, disk and memory, every build tool
with its version and path, the Android platform jar, and adb
devices. Doctor never downloads, installs, extracts or repairs
anything; a missing tool is reported with the exact fix, and the
exit code is non-zero when a check fails, so CI can gate on it.

  tamk doctor                 human report
  tamk doctor --json          machine-readable (schemaVersion 1)
  tamk doctor -p MyApp        also check that project
  tamk doctor --no-probe      do not run tools to read versions

The network is not probed: a DNS hiccup would be a false alarm,
and the first build that needs the network names what failed.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := usecase.DoctorOptions{NoProbe: noProbe}
			if projectDir != "" {
				projPath, err := resolveOptionalProject(projectDir)
				if err != nil {
					return err
				}
				opts.ProjectPath = projPath
			} else if cwd, err := os.Getwd(); err == nil {
				if _, err := os.Stat(filepath.Join(cwd, "tamk.config")); err == nil {
					opts.ProjectPath = cwd
				}
			}
			report := usecase.NewDoctorUseCase(cfg, toolMgr).RunWithOptions(cmd.Context(), opts)
			if jsonOut {
				if err := printJSON(cmd, report); err != nil {
					return err
				}
			} else {
				renderDoctor(cmd, report)
			}
			if !report.OK {
				return fmt.Errorf("doctor found %d failing check(s); fix the lines marked fail above, then run 'tamk doctor' again", report.Summary.Fail)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Also check this project folder (default: current folder when it is a project)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Machine-readable JSON report (schemaVersion 1)")
	cmd.Flags().BoolVar(&noProbe, "no-probe", false, "Do not run tools to read their versions")
	return cmd
}

func renderDoctor(cmd *cobra.Command, report usecase.DoctorReport) {
	out := cmd.OutOrStdout()
	width := termWidth()
	fmt.Fprintf(out, "tamk doctor — %s, %s\n\n", report.Platform, report.Environment)
	for _, check := range report.Checks {
		mark := map[string]string{"ok": "✓", "warn": "!", "fail": "✗", "info": "·"}[check.Status]
		line := fmt.Sprintf("%s %-18s %s", mark, check.Name, check.Detail)
		for _, wrapped := range wrapDisplay(line, width) {
			fmt.Fprintln(out, wrapped)
		}
		if check.Path != "" && check.Status != "ok" {
			for _, wrapped := range wrapDisplay("    "+check.Path, width) {
				fmt.Fprintln(out, wrapped)
			}
		}
		if check.Fix != "" {
			for _, wrapped := range wrapDisplay("    fix: "+check.Fix, width) {
				fmt.Fprintln(out, wrapped)
			}
		}
	}
	fmt.Fprintf(out, "\n%d ok, %d warning(s), %d failing, %d info\n",
		report.Summary.OK, report.Summary.Warn, report.Summary.Fail, report.Summary.Info)
}

// --- lock -----------------------------------------------------------

func newLockCmd(buildUC *usecase.BuildProjectUseCase) *cobra.Command {
	var projectDir string
	var check bool
	cmd := &cobra.Command{
		Use:   "lock",
		Short: "Write or check tamk.lock.json (pinned dependency hashes)",
		Long: `Resolve the project's dependencies and write tamk.lock.json,
pinning every dependency and tool archive by SHA-256. Commit the
lockfile: later builds refuse to silently re-pin a dependency
whose bytes changed under the same coordinate, and
'tamk build --locked' (the CI mode) stops unless the resolved
dependencies match the lock byte for byte.

  tamk lock              write/update the lockfile
  tamk lock --check      verify only, write nothing`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			projPath, err := resolveOptionalProject(projectDir)
			if err != nil {
				return err
			}
			if check {
				if err := buildUC.CheckLock(cmd.Context(), projPath); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Lockfile matches the resolved dependencies: %s\n",
					config.DisplayPath(filepath.Join(projPath, usecase.LockFileName)))
				return nil
			}
			path, err := buildUC.LockProject(cmd.Context(), projPath)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Lockfile written: %s\nCommit it with the project.\n", config.DisplayPath(path))
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder (default: current folder)")
	cmd.Flags().BoolVar(&check, "check", false, "Verify dependencies against the lockfile without writing")
	return cmd
}

// --- lint / test / analyze ------------------------------------------

func newLintCmd() *cobra.Command {
	var projectDir string
	var strict, jsonOut bool
	cmd := &cobra.Command{
		Use:   "lint",
		Short: "Check the project as written (tamk's own rules)",
		Long: `Check the project without executing its code: manifest shape,
exported components, debuggable/backup/cleartext flags, sensitive
permissions, SDK levels, profile and OTA configuration, secret
coverage in .gitignore, secret-looking fields in tamk.config,
and source shape for Kotlin and Java (recorded language vs files,
Java class/package shape, cleartext URLs, debug output).

These are tamk's own rules, not Android Lint; the output says so
instead of claiming the official tool's coverage. Errors fail the
command; --strict also fails on warnings.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			projPath, err := resolveOptionalProject(projectDir)
			if err != nil {
				return err
			}
			report, err := usecase.LintProject(projPath, strict)
			if err != nil {
				return err
			}
			if jsonOut {
				if err := printJSON(cmd, report); err != nil {
					return err
				}
			} else if len(report.Findings) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "No lint findings for %s (tamk rules, not Android Lint).\n", report.Project)
			} else {
				out := cmd.OutOrStdout()
				width := termWidth()
				for _, finding := range report.Findings {
					line := fmt.Sprintf("%s %s %s: %s", finding.Severity, finding.Code, finding.File, finding.Message)
					for _, wrapped := range wrapDisplay(line, width) {
						fmt.Fprintln(out, wrapped)
					}
					if finding.Help != "" {
						for _, wrapped := range wrapDisplay("    "+finding.Help, width) {
							fmt.Fprintln(out, wrapped)
						}
					}
				}
			}
			if !report.OK {
				return fmt.Errorf("lint failed for %s; fix the findings above", report.Project)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder (default: current folder)")
	cmd.Flags().BoolVar(&strict, "strict", false, "Fail on warnings too")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Machine-readable JSON report (schemaVersion 1)")
	return cmd
}

func newTestCmd(cfg *config.Config, toolMgr tools.ToolManager) *cobra.Command {
	var projectDir string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Run the project's JVM unit tests (Kotlin and/or Java)",
		Long: `Compile main and test sources (Kotlin, Java or both, under
src/main and src/test) and run JUnit 5 tests on the JVM. The test runner is downloaded once from Maven
Central and verified by SHA-256 before use.

Scope is pure logic: code that calls Android APIs at runtime hits
the platform stubs and fails. Instrumented tests need a device
and are not faked here; use 'tamk launch' to run the app itself.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			projPath, err := resolveOptionalProject(projectDir)
			if err != nil {
				return err
			}
			result, err := usecase.RunProjectTests(cmd.Context(), cfg, toolMgr, projPath)
			if jsonOut && result.Project != "" {
				_ = printJSON(cmd, result)
			} else if result.Output != "" {
				fmt.Fprintln(cmd.OutOrStdout(), result.Output)
			}
			if err != nil {
				if jsonOut {
					return fmt.Errorf("tests failed for %s", result.Project)
				}
				return err
			}
			if !jsonOut {
				fmt.Fprintf(cmd.OutOrStdout(), "Tests passed for %s.\n", result.Project)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder (default: current folder)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Machine-readable JSON result (schemaVersion 1)")
	return cmd
}

func newAnalyzeCmd(cfg *config.Config, toolMgr tools.ToolManager) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "analyze <file.apk|file.aab>",
		Short: "Inspect an APK/AAB: package, permissions, components, sizes",
		Long: `Inspect a built package without installing it: application id,
version, SDK levels, permissions, component counts, native
libraries, size by category (dex, resources, assets, native,
manifest, signature), and the signing summary when the signing
tool is available. The archive is streamed with entry and size
caps; nothing is extracted. A partial report says what could not
be read and why.`,
		Args: exactArgs(1, "one .apk or .aab file, e.g. 'tamk analyze MyApp-release.apk'"),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := usecase.AnalyzePackage(cmd.Context(), cfg, toolMgr, args[0])
			if err != nil {
				return err
			}
			if jsonOut {
				return printJSON(cmd, report)
			}
			out := cmd.OutOrStdout()
			width := termWidth()
			lines := []string{
				fmt.Sprintf("%s (%s, %s)", report.File, strings.ToUpper(report.Kind), humanSize(report.Size)),
			}
			if report.Package != "" {
				lines = append(lines, fmt.Sprintf("package %s, version %s (%d), SDK %d-%d",
					report.Package, report.VersionName, report.VersionCode, report.MinSDK, report.TargetSDK))
			}
			if report.Debuggable != nil {
				lines = append(lines, fmt.Sprintf("debuggable: %v", *report.Debuggable))
			}
			if len(report.Permissions) > 0 {
				lines = append(lines, "permissions: "+strings.Join(report.Permissions, ", "))
			}
			if len(report.Components) > 0 {
				names := make([]string, 0, len(report.Components))
				for name := range report.Components {
					names = append(names, name)
				}
				sort.Strings(names)
				parts := make([]string, 0, len(names))
				for _, name := range names {
					parts = append(parts, fmt.Sprintf("%s %d", name, report.Components[name]))
				}
				lines = append(lines, "components: "+strings.Join(parts, ", "))
			}
			lines = append(lines, fmt.Sprintf("dex files: %d", report.DexCount))
			if len(report.NativeLibs) > 0 {
				lines = append(lines, "native libraries: "+strings.Join(report.NativeLibs, ", "))
			}
			categories := make([]string, 0, len(report.Categories))
			for name := range report.Categories {
				categories = append(categories, name)
			}
			sort.Strings(categories)
			for _, name := range categories {
				lines = append(lines, fmt.Sprintf("  %-10s %s", name, humanSize(report.Categories[name])))
			}
			if report.Signature != "" {
				lines = append(lines, "signature: "+report.Signature)
			}
			for _, warning := range report.Warnings {
				lines = append(lines, "warning: "+warning)
			}
			if report.Partial {
				lines = append(lines, "partial report: see warnings above")
			}
			for _, line := range lines {
				for _, wrapped := range wrapDisplay(line, width) {
					fmt.Fprintln(out, wrapped)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Machine-readable JSON report (schemaVersion 1)")
	return cmd
}

func humanSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	for _, suffix := range []string{"KB", "MB", "GB"} {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%.1f TB", value/unit)
}

// --- launch ---------------------------------------------------------

func newLaunchCmd(cfg *config.Config, buildUC *usecase.BuildProjectUseCase, projRepo *repoFS.ProjectRepository) *cobra.Command {
	var projectDir, profile, device, method string
	var release, noLogs, keepLogs, allLogs bool
	cmd := &cobra.Command{
		Use:   "launch",
		Short: "Build, install, open the app and follow its logs",
		Long: `One command for the device cycle: build the APK (development
profile by default), install it on the connected device, open the
app, and follow its logs until Ctrl+C. The device is resolved
first, before the password prompt and the build, so a missing
device fails in seconds.

  tamk launch                    development profile, remembered device
  tamk launch --device 1         known device 1
  tamk launch --profile staging  a named build profile
  tamk launch --release          production profile
  tamk launch --no-logs          build, install, open, exit (CI smoke)

The launcher activity is read from the installed package, so
distribution builds with renamed components open correctly.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			projPath, err := resolveOptionalProject(projectDir)
			if err != nil {
				return err
			}
			if project, err := projRepo.Load(cmd.Context(), projPath); err == nil {
				if project.Type == entity.ProjectTypeConsole {
					return fmt.Errorf("console projects have no app to launch: run it with 'tamk run'")
				}
			}
			if release && profile != "" {
				return fmt.Errorf("--release and --profile %s conflict: drop one of them", profile)
			}
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			launchUC := usecase.NewLaunchUseCase(cfg, buildUC)
			serial, err := launchUC.PreflightDevice(ctx, device, method, cmd.OutOrStdout())
			if err != nil {
				return err
			}
			pwd, err := keystorePassword(false)
			if err != nil {
				return err
			}
			_, err = launchUC.Run(ctx, usecase.LaunchOptions{
				ProjectPath: projPath,
				Password:    pwd,
				Profile:     profile,
				Debug:       !release && profile == "",
				Device:      device,
				Method:      method,
				Serial:      serial,
				NoLogs:      noLogs,
				KeepLogs:    keepLogs,
				AllLogs:     allLogs,
				Out:         cmd.OutOrStdout(),
				Color:       logger.ColorEnabled(),
			})
			return err
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder (default: current folder)")
	cmd.Flags().StringVar(&profile, "profile", "", "Build profile from tamk.config (default: development)")
	cmd.Flags().BoolVar(&release, "release", false, "Build the production profile instead of development")
	cmd.Flags().StringVar(&device, "device", "", "Known-device id, serial or Wi-Fi host:port (default: remembered, else only ready)")
	cmd.Flags().StringVar(&method, "method", "", "How to reach the device: usb, wifi or emulator")
	cmd.Flags().BoolVar(&noLogs, "no-logs", false, "Build, install and open, then exit without following logs")
	cmd.Flags().BoolVar(&keepLogs, "keep-logs", false, "Do not clear the log buffer before opening the app")
	cmd.Flags().BoolVar(&allLogs, "all", false, "Show every process/system line, not only the app's own lines")
	return cmd
}

// --- export / import ------------------------------------------------

func newExportCmd() *cobra.Command {
	var projectDir, format, outDir string
	var force bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export the project to Gradle / Android Studio",
		Long: `Write a standard Gradle project (wrapper pinned by checksum,
Kotlin DSL, single :app module) beside the tamk project, so it
can open in Android Studio or build with ./gradlew. The signing
key and passwords are never copied; keystore.properties.example
shows the shape. Gradle is a bridge, not the core: the tamk
project stays the source of truth unless you move development.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			if format != "gradle" {
				return fmt.Errorf("unknown export format %q: use --format gradle", format)
			}
			projPath, err := resolveOptionalProject(projectDir)
			if err != nil {
				return err
			}
			out, err := usecase.ExportGradle(projPath, outDir, force)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Gradle project written: %s\nOpen it in Android Studio or build with ./gradlew assembleDebug.\n", config.DisplayPath(out))
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder (default: current folder)")
	cmd.Flags().StringVar(&format, "format", "gradle", "Export format: gradle")
	cmd.Flags().StringVar(&outDir, "out", "", "Output folder (default: <project>-gradle)")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite a non-empty output folder")
	return cmd
}

func newImportCmd(cfg *config.Config, createUC *usecase.CreateProjectUseCase) *cobra.Command {
	var format, outDir, name string
	var reportOnly bool
	cmd := &cobra.Command{
		Use:   "import <gradle-project>",
		Short: "Import a simple Gradle project as a tamk project",
		Long: `Read a Gradle project without executing any of it (build files
are code; only literal values in the supported subset are read)
and create the equivalent tamk project: single :app module,
Kotlin DSL, literal namespace/applicationId/SDK/versions,
implementation dependencies including the version catalog.

Anything outside the subset (multi-module, flavors, kapt/ksp,
project or file dependencies, native build, Groovy) is refused
with an itemized list instead of a half-import. A new tamk
signing key is generated; the Gradle signing configuration is
not carried over.`,
		Args: exactArgs(1, "one Gradle project folder, e.g. 'tamk import ../MyApp'"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if format != "gradle" {
				return fmt.Errorf("unknown import format %q: use --format gradle", format)
			}
			source := args[0]
			if reportOnly {
				report, err := usecase.AnalyzeGradleImport(source)
				if err != nil {
					return err
				}
				out := cmd.OutOrStdout()
				project := report.Project
				fmt.Fprintf(out, "package %s, type %s, SDK %d-%d, version %s (%d)\n",
					project.PackageName, project.Type, project.MinSDK, project.TargetSDK, project.Version, project.VersionCode)
				if len(project.Dependencies) > 0 {
					fmt.Fprintf(out, "dependencies: %s\n", strings.Join(project.Dependencies, ", "))
				}
				if len(report.Unsupported) > 0 {
					fmt.Fprintln(out, "unsupported constructs:")
					for _, item := range report.Unsupported {
						fmt.Fprintln(out, "  - "+item)
					}
					return fmt.Errorf("this Gradle project cannot be imported as-is")
				}
				fmt.Fprintln(out, "importable: run without --report to create the tamk project")
				return nil
			}
			if outDir == "" {
				base := name
				if base == "" {
					base = filepath.Base(filepath.Clean(source))
				}
				cwd, _ := os.Getwd()
				outDir = filepath.Join(cwd, base)
			}
			created, err := usecase.ImportGradle(source, outDir, name)
			if err != nil {
				return err
			}
			repo := repoFS.NewProjectRepository()
			project, err := repo.Load(cmd.Context(), created)
			if err != nil {
				return err
			}
			pwd, err := keystorePassword(true)
			if err != nil {
				return err
			}
			if err := createUC.GenerateProjectKeystore(cmd.Context(), project, created, pwd); err != nil {
				return fmt.Errorf("project imported at %s, but the signing key could not be created: %w", config.DisplayPath(created), err)
			}
			if err := repo.Save(cmd.Context(), project, created); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Imported %s as a tamk project: %s\nNext step: cd %s && tamk build\n",
				project.PackageName, config.DisplayPath(created), filepath.Base(created))
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "gradle", "Import format: gradle")
	cmd.Flags().StringVar(&outDir, "out", "", "Output folder (default: ./<name>)")
	cmd.Flags().StringVar(&name, "name", "", "Project name (default: source folder name)")
	cmd.Flags().BoolVar(&reportOnly, "report", false, "Only report what would import or be refused")
	return cmd
}

// --- ci -------------------------------------------------------------

func newCICmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ci",
		Short: "Generate CI for this project",
		Args:  groupArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	var projectDir string
	var playInternal, force bool
	generate := &cobra.Command{
		Use:   "generate",
		Short: "Write .github/workflows/tamk.yml and docs/CI.md",
		Long: `Generate a GitHub Actions workflow for this project: installs
tamk from the official release with checksum verification,
restores the signing key from a secret, then runs doctor, setup,
lint, tests, a signed APK+AAB build and analyze. Secrets needed:
TAMK_KEYSTORE_BASE64 and TAMK_KEYSTORE_PASSWORD (see docs/CI.md).

--play-internal adds a manual-only job uploading the AAB to the
Play internal track behind a protected environment. tamk
generated that job but has not executed it against Google Play;
the first run, with your account, is the proof.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			projPath, err := resolveOptionalProject(projectDir)
			if err != nil {
				return err
			}
			paths, err := usecase.GenerateCI(projPath, playInternal, force)
			if err != nil {
				return err
			}
			for _, path := range paths {
				fmt.Fprintf(cmd.OutOrStdout(), "Written: %s\n", config.DisplayPath(path))
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Create the secrets named in docs/CI.md, then push.")
			return nil
		},
	}
	generate.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder (default: current folder)")
	generate.Flags().BoolVar(&playInternal, "play-internal", false, "Add the manual Play internal-track job (experimental, not proven by tamk)")
	generate.Flags().BoolVar(&force, "force", false, "Overwrite existing generated files")
	cmd.AddCommand(generate)
	return cmd
}

// --- ota ------------------------------------------------------------

func newOTACmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ota",
		Short: "Signed over-the-air updates for internal WebApp assets",
		Long: `Publish signed updates for the local assets of an internal
WebApp. Only web assets travel over the air, never native code.
The app verifies the manifest signature, channel, runtime
version, sequence and every file hash before swapping bundles;
any failure keeps the current assets. Rollback is publishing the
old content again with a higher sequence.`,
		Args: groupArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	var projectDir string
	keygen := &cobra.Command{
		Use:   "keygen",
		Short: "Create the OTA signing key (secret/ota-signing.key)",
		Args:  noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			projPath, err := resolveOptionalProject(projectDir)
			if err != nil {
				return err
			}
			publicKey, err := usecase.OTAKeygen(projPath)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, "OTA signing key created: secret/ota-signing.key (keep it private, back it up).")
			fmt.Fprintln(out, "Put this in tamk.config under \"ota\":")
			fmt.Fprintf(out, "  \"update_url\": \"https://example.com/ota/manifest.json\",\n")
			fmt.Fprintf(out, "  \"public_key\": \"%s\",\n", publicKey)
			fmt.Fprintln(out, "  \"channel\": \"production\",\n  \"runtime_version\": 1")
			return nil
		},
	}
	keygen.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder (default: current folder)")

	var packProject, outDir, bundleVersion string
	var sequence int64
	pack := &cobra.Command{
		Use:   "pack",
		Short: "Bundle and sign the current assets as an OTA update",
		Args:  noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			projPath, err := resolveOptionalProject(packProject)
			if err != nil {
				return err
			}
			paths, err := usecase.OTAPack(projPath, outDir, sequence, bundleVersion)
			if err != nil {
				return err
			}
			for _, path := range paths {
				fmt.Fprintf(cmd.OutOrStdout(), "Written: %s\n", config.DisplayPath(path))
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Upload both files beside ota.update_url; sequence must increase on every publish.")
			return nil
		},
	}
	pack.Flags().StringVarP(&packProject, "project", "p", "", "Project folder (default: current folder)")
	pack.Flags().StringVar(&outDir, "out", "", "Output folder (default: dist/ota)")
	pack.Flags().Int64Var(&sequence, "sequence", 0, "Publish sequence; must increase on every publish, including rollbacks")
	pack.Flags().StringVar(&bundleVersion, "version", "", "Bundle version label (default: project version)")

	var verifyProject, publicKey string
	verify := &cobra.Command{
		Use:   "verify <manifest.json>",
		Short: "Verify a signed OTA manifest and its bundle",
		Args:  exactArgs(1, "one manifest.json, e.g. 'tamk ota verify dist/ota/manifest.json'"),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := publicKey
			if key == "" {
				projPath, err := resolveOptionalProject(verifyProject)
				if err != nil {
					return err
				}
				repo := repoFS.NewProjectRepository()
				project, err := repo.Load(cmd.Context(), projPath)
				if err != nil {
					return err
				}
				if project.OTA == nil || project.OTA.PublicKey == "" {
					return fmt.Errorf("no ota.public_key in tamk.config; pass --public-key or run 'tamk ota keygen'")
				}
				key = project.OTA.PublicKey
			}
			payload, err := usecase.OTAVerify(args[0], key)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Manifest verified: sequence %d, version %s, channel %s, runtime %d, bundle %s.\n",
				payload.Sequence, payload.BundleVersion, payload.Channel, payload.RuntimeVersion, payload.BundleURL)
			return nil
		},
	}
	verify.Flags().StringVarP(&verifyProject, "project", "p", "", "Project folder for ota.public_key (default: current folder)")
	verify.Flags().StringVar(&publicKey, "public-key", "", "Base64 public key instead of the project's")

	cmd.AddCommand(keygen, pack, verify)
	return cmd
}

// --- community templates --------------------------------------------

func newTemplateCmd(cfg *config.Config, createUC *usecase.CreateProjectUseCase) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "template",
		Short: "Signed community templates (no central registry)",
		Long: `Community templates are signed packages (.tamktmpl) shared as
files or HTTPS URLs; there is no central registry. The signature
proves origin and integrity, not safety: template files become
project code you build. First install pins the author fingerprint
you confirm out of band; later packages from another key are
refused. Create from an installed template with:
  tamk create --template author/name@version --name MyApp`,
		Args: groupArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	var keyPath string
	keygen := &cobra.Command{
		Use:   "keygen",
		Short: "Create a template author signing key",
		Args:  noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			fingerprint, err := usecase.TemplateKeygen(keyPath)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Author key created: %s (keep it private).\n", keyPath)
			fmt.Fprintf(out, "Fingerprint to publish for users: %s\n", fingerprint)
			return nil
		},
	}
	keygen.Flags().StringVar(&keyPath, "key", "tamk-template.key", "Where to write the author key")

	var packKey, packOut string
	pack := &cobra.Command{
		Use:   "pack <template-folder>",
		Short: "Sign a template folder into a .tamktmpl package",
		Args:  exactArgs(1, "one template folder holding tamk-template.json"),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := usecase.TemplatePack(args[0], packKey, packOut)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Template package written: %s\n", config.DisplayPath(out))
			return nil
		},
	}
	pack.Flags().StringVar(&packKey, "key", "tamk-template.key", "Author key from 'tamk template keygen'")
	pack.Flags().StringVar(&packOut, "out", "", "Output .tamktmpl path (default: author-name-version.tamktmpl)")

	var trustFingerprint string
	install := &cobra.Command{
		Use:   "install <file.tamktmpl|https://...>",
		Short: "Verify and install a community template package",
		Args:  exactArgs(1, "one .tamktmpl file or https URL"),
		RunE: func(cmd *cobra.Command, args []string) error {
			manifest, fingerprint, err := usecase.TemplateInstall(cmd.Context(), cfg, args[0], trustFingerprint)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Installed %s@%s (fingerprint %s).\n", manifest.Name, manifest.Version, fingerprint)
			fmt.Fprintf(out, "Create with: tamk create --template %s@%s --name MyApp\n", manifest.Name, manifest.Version)
			return nil
		},
	}
	install.Flags().StringVar(&trustFingerprint, "trust-fingerprint", "", "Author fingerprint confirmed out of band (first install only)")

	list := &cobra.Command{
		Use:   "list",
		Short: "List installed community templates",
		Args:  noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			lines := usecase.TemplateList(cfg)
			if len(lines) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No community templates installed. Install one with 'tamk template install <file.tamktmpl>'.")
				return nil
			}
			for _, line := range lines {
				fmt.Fprintln(cmd.OutOrStdout(), line)
			}
			return nil
		},
	}

	cmd.AddCommand(keygen, pack, install, list)
	return cmd
}

// createFromCommunityTemplate materializes an installed community
// template ('tamk create --template author/name@version --name
// MyApp') and generates the signing key through the normal path.
// The package is re-verified against the pinned author fingerprint
// before any file is written.
func createFromCommunityTemplate(cmd *cobra.Command, cfg *config.Config, createUC *usecase.CreateProjectUseCase, ref, name, company string, changed map[string]bool) error {
	for _, flag := range []string{"type", "version", "language", "url", "web-mode", "framework", "icon", "icon-file", "auth-return-url"} {
		if changed[flag] {
			return fmt.Errorf("--%s does not apply to a community template; the template declares its own type, version and language", flag)
		}
	}
	if name == "" {
		return fmt.Errorf("a community template needs an app name: 'tamk create --template %s --name MyApp'", ref)
	}
	if _, err := valueobject.NewProjectName(name); err != nil {
		return err
	}
	if _, err := createUC.PreflightKeystore(); err != nil {
		return err
	}
	if company == "" {
		company = "TheKingDevs"
	}
	projectPath := cfg.GetProjectDir(name)
	project, err := usecase.CreateFromCommunityTemplate(cfg, ref, projectPath, name, company)
	if err != nil {
		return err
	}
	pwd, err := keystorePassword(true)
	if err != nil {
		return err
	}
	if err := createUC.GenerateProjectKeystore(cmd.Context(), project, projectPath, pwd); err != nil {
		return fmt.Errorf("project created at %s, but the signing key could not be generated: %w", config.DisplayPath(projectPath), err)
	}
	repo := repoFS.NewProjectRepository()
	if err := repo.Save(cmd.Context(), project, projectPath); err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Project %s created from %s: %s\nNext step: cd %s && tamk build\n",
		name, ref, config.DisplayPath(projectPath), name)
	return nil
}

// --- preview / scan ------------------------------------------------

func newPreviewCmd() *cobra.Command {
	var projectDir, output, theme, screen string
	var width, height int
	var allowNetwork, faithful, list, jsonOut bool
	cmd := &cobra.Command{
		Use:   "preview",
		Short: "Render a PNG preview of the app without installing it",
		Long: `Render one screen of the project to a PNG, without installing
or running the app, so an agent or a human can see it first.

Fidelity is honest per type and per environment: an internal
WebApp is a real headless-Chromium screenshot of the local
assets when a browser is installed (network off unless
--allow-network), otherwise a labeled approximate wireframe
drawn from the local HTML; an external WebApp needs the browser
and --allow-network and is never invented without them; a
Compose @Preview renders faithfully when the Android CLI
preview engine is installed; XML layouts, Compose screens
without that engine and console apps render a labeled
approximate wireframe drawn from the source — the result and
the PNG itself say so. --faithful refuses the wireframe and
names the setup step instead. --list shows the screens
available with the engine and fidelity generation would
deliver in this environment right now.

Results are cached by source hash under .tamk/preview-cache.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			projPath, err := resolveOptionalProject(projectDir)
			if err != nil {
				return err
			}
			if list {
				catalog, err := usecase.ListPreviews(projPath)
				if err != nil {
					return err
				}
				if jsonOut {
					return printJSON(cmd, catalog)
				}
				out := cmd.OutOrStdout()
				for _, entry := range catalog.Entries {
					fmt.Fprintf(out, "%s (%s, %s via %s) %s\n", entry.Name, entry.Kind, entry.Fidelity, entry.Engine, entry.Source)
					if entry.Warning != "" {
						fmt.Fprintf(out, "  warning: %s\n", entry.Warning)
					}
				}
				return nil
			}
			result, err := usecase.RenderPreview(cmd.Context(), usecase.PreviewOptions{
				ProjectPath: projPath, OutputPath: output,
				Width: width, Height: height, Theme: theme, Screen: screen,
				AllowNetwork: allowNetwork, Faithful: faithful,
			})
			if err != nil {
				return err
			}
			if jsonOut {
				return printJSON(cmd, result)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Preview: %s\n", config.DisplayPath(result.Path))
			fmt.Fprintf(out, "%s, %s screen, %s fidelity via %s, %dx%d, %s\n",
				result.Project, result.Screen, result.Fidelity, result.Engine, result.Width, result.Height, humanSize(result.Size))
			if result.Cached {
				fmt.Fprintln(out, "Served from the source-hash cache (sources unchanged).")
			}
			for _, warning := range result.Warnings {
				fmt.Fprintf(out, "warning: %s\n", warning)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&projectDir, "project", "p", "", "Project folder (default: current folder)")
	cmd.Flags().StringVarP(&output, "output", "o", "", "PNG output path (default: <project>/.tamk/preview.png)")
	cmd.Flags().IntVar(&width, "width", 412, "Preview width in pixels (240-1600)")
	cmd.Flags().IntVar(&height, "height", 915, "Preview height in pixels (320-3200)")
	cmd.Flags().StringVar(&theme, "theme", "light", "Theme: light or dark")
	cmd.Flags().StringVar(&screen, "screen", "", "Screen name from 'tamk preview --list' (default: main screen)")
	cmd.Flags().BoolVar(&allowNetwork, "allow-network", false, "Allow fetching an external WebApp URL (and remote assets)")
	cmd.Flags().BoolVar(&faithful, "faithful", false, "Refuse the approximate wireframe; require a real rendering engine")
	cmd.Flags().BoolVar(&list, "list", false, "List the screens preview can render")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Machine-readable JSON result (schemaVersion 1)")
	return cmd
}

func newScanCmd(cfg *config.Config, toolMgr tools.ToolManager) *cobra.Command {
	var deep, jsonOut bool
	var output string
	cmd := &cobra.Command{
		Use:   "scan <file.apk|file.aab>",
		Short: "Security-scan a built package (manifest, DEX, secrets, guard)",
		Long: `Audit a built package you own or are authorized to inspect,
without installing it and without uploading it anywhere.

The embedded pass always runs: manifest components and exported
surface, permissions, deep links, debuggable/backup/cleartext,
network config, signature schemes, native libraries, DEX
indicators (WebView bridges, dynamic loading, weak crypto, TLS
bypass, SQL and shell patterns), secret-shaped values reported
by fingerprint only, endpoints, source metadata, obfuscation
coverage and the tamk signature guard. Severity and confidence
are separate; there is no aggregate score.

--deep additionally runs jadx (decompiled logic) and apktool
(resources/smali) in an isolated scratch directory when they are
installed (TAMK_JADX/TAMK_APKTOOL override, the pinned copies
from 'tamk setup --scan-tools', or PATH). Absent tools are
reported as skipped naming that command; tamk never downloads
them silently and never executes
package code. The report ends with an ordered correction plan.`,
		Args: exactArgs(1, "one .apk or .aab file, e.g. 'tamk scan MyApp-release.apk --deep'"),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := usecase.ScanPackage(cmd.Context(), cfg, toolMgr, args[0], usecase.ScanOptions{Deep: deep})
			if err != nil {
				return err
			}
			if output != "" {
				data, err := json.MarshalIndent(report, "", "  ")
				if err != nil {
					return err
				}
				if err := os.WriteFile(output, append(data, '\n'), 0o600); err != nil {
					return err
				}
			}
			if jsonOut {
				return printJSON(cmd, report)
			}
			out := cmd.OutOrStdout()
			width := termWidth()
			lines := []string{
				fmt.Sprintf("%s (%s, %s) sha256 %s", report.File, strings.ToUpper(report.Kind), humanSize(report.Size), report.SHA256),
			}
			if report.Package != "" {
				lines = append(lines, fmt.Sprintf("package %s, version %s, SDK %d-%d", report.Package, report.VersionName, report.MinSDK, report.TargetSDK))
			}
			summary := []string{}
			for _, severity := range []string{"critical", "high", "medium", "low", "info"} {
				if count := report.Summary[severity]; count > 0 {
					summary = append(summary, fmt.Sprintf("%s %d", severity, count))
				}
			}
			lines = append(lines, "findings: "+strings.Join(summary, ", "))
			for _, tool := range report.Tools {
				line := fmt.Sprintf("tool %s: %s", tool.Name, tool.Status)
				if tool.Version != "" {
					line += " " + tool.Version
				}
				if tool.Detail != "" {
					line += " — " + tool.Detail
				}
				lines = append(lines, line)
			}
			for _, finding := range report.Findings {
				lines = append(lines, fmt.Sprintf("[%s/%s] %s %s", finding.Severity, finding.Confidence, finding.ID, finding.Title))
				lines = append(lines, "    evidence: "+finding.Evidence)
				if finding.Location != "" {
					lines = append(lines, "    at: "+finding.Location)
				}
				lines = append(lines, "    attack: "+finding.AttackPath)
				lines = append(lines, "    fix ("+finding.Owner+"): "+finding.Remediation)
			}
			if len(report.Plan) > 0 {
				lines = append(lines, "correction plan:")
				for _, step := range report.Plan {
					lines = append(lines, fmt.Sprintf("  %d. [%s] %s", step.Order, step.FindingID, step.Action))
				}
			}
			for _, note := range report.Notes {
				lines = append(lines, "note: "+note)
			}
			if output != "" {
				lines = append(lines, "report written: "+config.DisplayPath(output))
			}
			for _, line := range lines {
				for _, wrapped := range wrapDisplay(line, width) {
					fmt.Fprintln(out, wrapped)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&deep, "deep", false, "Also run jadx and apktool when installed")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Machine-readable JSON report (schemaVersion 1)")
	cmd.Flags().StringVarP(&output, "output", "o", "", "Also write the JSON report to this file")
	return cmd
}
