package usecase

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// LaunchOptions is one `tamk launch` invocation: build the APK,
// install it on a connected device, open the app, and follow its
// logs, in one command. No extra app or privilege bridge is
// involved; the device side is plain adb (USB, emulator or Wi-Fi
// wireless debugging), reusing the same resolver as install/logs.
type LaunchOptions struct {
	ProjectPath string
	Password    string
	// Profile names a build profile; empty with Debug builds the
	// development profile, empty without builds production.
	Profile string
	Debug   bool
	// Device is a known-device id, serial or Wi-Fi host:port.
	Device string
	Method string
	// Serial, when set by PreflightDevice, is the already-resolved
	// device; Run installs to exactly it.
	Serial   string
	NoLogs   bool
	KeepLogs bool
	AllLogs  bool
	Out      io.Writer
	Color    bool
}

type LaunchResult struct {
	Serial        string
	ApplicationID string
	APKPath       string
	Component     string
	PID           int
	Profile       string
}

type LaunchUseCase struct {
	cfg     *config.Config
	build   *BuildProjectUseCase
	devices *DeviceUseCase
	logs    *LogsUseCase
	// Seams for tests; production values come from the constructor.
	buildAPK func(ctx context.Context, input BuildInput) (*entity.BuildResult, error)
	follow   func(ctx context.Context, opts LogsOptions) error
	sleep    func(ctx context.Context, d time.Duration) error
}

func NewLaunchUseCase(cfg *config.Config, build *BuildProjectUseCase) *LaunchUseCase {
	uc := &LaunchUseCase{
		cfg:     cfg,
		build:   build,
		devices: NewDeviceUseCase(cfg),
		logs:    NewLogsUseCase(cfg),
	}
	uc.buildAPK = build.FullBuild
	uc.follow = uc.logs.Run
	uc.sleep = func(ctx context.Context, d time.Duration) error {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	return uc
}

// PreflightDevice resolves the target device before any password
// prompt or build work, so a missing device fails in seconds with
// the guided-connection wording instead of after a full build.
func (uc *LaunchUseCase) PreflightDevice(ctx context.Context, target, methodName string, out io.Writer) (string, error) {
	method, err := parseLaunchMethod(methodName)
	if err != nil {
		return "", err
	}
	if err := uc.devices.CheckMethod(method, PurposeInstall); err != nil {
		return "", err
	}
	if err := uc.devices.CheckMethod(method, PurposeLogs); err != nil {
		return "", err
	}
	return uc.devices.Resolve(ctx, target, method, PurposeInstall, out)
}

// parseLaunchMethod refuses the methods that cannot open an app on
// a device: lan serves a download page, local is the same phone's
// log file. Both get the working alternative named.
func parseLaunchMethod(methodName string) (DeviceMethod, error) {
	method, err := ParseDeviceMethod(methodName)
	if err != nil {
		return "", err
	}
	switch method {
	case MethodLAN:
		return "", fmt.Errorf("--method lan serves the install page and cannot open the app; launch needs a connected device (usb, wifi or emulator), or use 'tamk install' for the QR page")
	case MethodLocal:
		return "", fmt.Errorf("--method local reads the log file on this same phone and cannot install or open the app; connect wireless debugging to this phone ('tamk device pair <host:port>', then 'tamk device --connect <host:port>') and launch over wifi")
	}
	return method, nil
}

func (uc *LaunchUseCase) Run(ctx context.Context, opts LaunchOptions) (*LaunchResult, error) {
	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	method, err := parseLaunchMethod(opts.Method)
	if err != nil {
		return nil, err
	}
	repo := filesystem.NewProjectRepository()
	project, err := repo.Load(ctx, opts.ProjectPath)
	if err != nil {
		return nil, err
	}
	if project.Type == entity.ProjectTypeConsole {
		return nil, fmt.Errorf("console projects have no app to launch: run it with 'tamk run'")
	}
	profileName := opts.Profile
	if profileName == "" {
		if opts.Debug {
			profileName = "development"
		} else {
			profileName = "production"
		}
	}
	profile, err := project.ResolveBuildProfile(profileName, opts.Debug)
	if err != nil {
		// A project created before profiles existed has no
		// development/production entries; fall back to the
		// built-ins instead of failing the launch.
		if opts.Profile == "" {
			profile, err = project.ResolveBuildProfile("", opts.Debug)
		}
		if err != nil {
			return nil, err
		}
		profileName = profile.Name
	}
	applicationID := project.PackageName + profile.PackageSuffix

	serial := opts.Serial
	if serial == "" {
		serial, err = uc.PreflightDevice(ctx, opts.Device, opts.Method, out)
		if err != nil {
			return nil, err
		}
	}

	result, err := uc.buildAPK(ctx, BuildInput{
		ProjectPath: opts.ProjectPath,
		Password:    opts.Password,
		Targets:     []entity.BuildTarget{entity.BuildTargetAPK},
		Profile:     profileName,
		Debug:       opts.Debug,
	})
	if err != nil {
		return nil, err
	}
	if !result.Success {
		return nil, fmt.Errorf("%s", result.ErrorMsg)
	}
	if result.APKPath == "" {
		return nil, fmt.Errorf("the build produced no APK to launch")
	}

	if _, err := uc.devices.InstallAPKToSerial(ctx, result.APKPath, serial, out); err != nil {
		return nil, err
	}
	if !opts.KeepLogs {
		if err := uc.devices.ClearLogcat(ctx, serial); err != nil {
			logger.Warn("The log buffer could not be cleared; older lines may appear first")
		}
	}
	if err := uc.devices.ForceStop(ctx, serial, applicationID); err != nil {
		logger.Debug(fmt.Sprintf("Force-stop before launch failed: %v", err))
	}
	component, err := uc.devices.LauncherComponent(ctx, serial, applicationID)
	if err != nil {
		return nil, err
	}
	if _, err := uc.devices.StartActivity(ctx, serial, component); err != nil {
		return nil, err
	}
	pid := 0
	for attempt := 0; attempt < 10 && pid == 0; attempt++ {
		pid = uc.devices.AppPID(ctx, serial, applicationID)
		if pid == 0 {
			if err := uc.sleep(ctx, 300*time.Millisecond); err != nil {
				break
			}
		}
	}
	launch := &LaunchResult{
		Serial:        serial,
		ApplicationID: applicationID,
		APKPath:       result.APKPath,
		Component:     component,
		PID:           pid,
		Profile:       profileName,
	}
	if pid == 0 {
		fmt.Fprintf(out, "Opened %s on %s, but no running process was seen yet; following its logs.\n", applicationID, serial)
	} else {
		fmt.Fprintf(out, "Opened %s on %s (pid %d).\n", applicationID, serial, pid)
	}
	if opts.NoLogs {
		return launch, nil
	}
	err = uc.follow(ctx, LogsOptions{
		Package:  applicationID,
		Device:   serial,
		Method:   string(method),
		Source:   "logcat",
		MinLevel: LogInfo,
		All:      opts.AllLogs,
		Lines:    0,
		Follow:   true,
		Clear:    false,
		Out:      out,
		Color:    opts.Color,
	})
	if err != nil {
		return launch, err
	}
	return launch, nil
}
