package usecase

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
)

// Doctor check statuses. A fail makes the command exit non-zero;
// warn and info never do.
const (
	doctorStatusOK   = "ok"
	doctorStatusWarn = "warn"
	doctorStatusFail = "fail"
	doctorStatusInfo = "info"
)

// Canonical external tool names, mirroring the tools catalog, so
// the doctor, setup and build preflights can never drift apart on
// a spelling.
const (
	toolKeytool    = "keytool"
	toolJava       = "java"
	toolJavac      = "javac"
	toolAAPT2      = "aapt2"
	toolZipalign   = "zipalign"
	toolKotlinc    = "kotlinc"
	toolApkSigner  = "apksigner"
	toolD8         = "d8"
	toolR8         = "r8"
	toolBundletool = "bundletool"
	toolJadx       = tools.ToolJadx
	toolApktool    = tools.ToolApktool
)

// DoctorCheck is one measured fact about this machine. Status is
// ok, warn, fail or info; a fail makes the command exit non-zero.
// ID is stable for scripts; Name is the human label.
type DoctorCheck struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Detail  string `json:"detail,omitempty"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Fix     string `json:"fix,omitempty"`
}

type DoctorSummary struct {
	OK   int `json:"ok"`
	Warn int `json:"warn"`
	Fail int `json:"fail"`
	Info int `json:"info"`
}

type DoctorReport struct {
	SchemaVersion int           `json:"schemaVersion"`
	OK            bool          `json:"ok"`
	TamkVersion   string        `json:"tamkVersion"`
	Platform      string        `json:"platform"`
	Environment   string        `json:"environment"`
	Summary       DoctorSummary `json:"summary"`
	Checks        []DoctorCheck `json:"checks"`
}

// DoctorOptions selects the optional project checks and whether
// tool versions are probed by running each tool once. Probing is
// the only execution doctor does; it never downloads, installs,
// extracts, repairs or writes anything.
type DoctorOptions struct {
	ProjectPath string
	NoProbe     bool
}

type DoctorUseCase struct {
	cfg   *config.Config
	tools tools.ToolManager
}

func NewDoctorUseCase(cfg *config.Config, manager tools.ToolManager) *DoctorUseCase {
	return &DoctorUseCase{cfg: cfg, tools: manager}
}

var doctorToolNames = []string{toolJava, toolKeytool, toolJavac, toolAAPT2, toolZipalign, toolKotlinc, toolApkSigner, toolD8, toolR8, toolBundletool}

// Run measures the machine with default options.
func (uc *DoctorUseCase) Run(ctx context.Context) DoctorReport {
	return uc.RunWithOptions(ctx, DoctorOptions{})
}

// RunWithOptions measures the machine: it inspects every build tool
// read-only (Inspect never provisions), optionally probes versions,
// checks disk and memory, asks adb about devices when adb exists,
// and checks the named project when one is given. It does not probe
// the network: a DNS or captive-portal hiccup would be a false
// alarm, while the first build that needs the network already names
// the download that failed.
func (uc *DoctorUseCase) RunWithOptions(ctx context.Context, opts DoctorOptions) DoctorReport {
	report := DoctorReport{
		SchemaVersion: 1,
		OK:            true,
		TamkVersion:   config.DisplayVersion(),
		Platform:      runtime.GOOS + "/" + runtime.GOARCH,
		Environment:   string(uc.cfg.Env),
	}
	add := func(check DoctorCheck) {
		switch check.Status {
		case doctorStatusFail:
			report.OK = false
			report.Summary.Fail++
		case doctorStatusWarn:
			report.Summary.Warn++
		case doctorStatusInfo:
			report.Summary.Info++
		default:
			report.Summary.OK++
		}
		report.Checks = append(report.Checks, check)
	}

	add(DoctorCheck{ID: "tamk", Name: "tamk", Status: doctorStatusOK, Detail: "version " + config.DisplayVersion(), Version: config.DisplayVersion()})
	add(DoctorCheck{ID: "platform", Name: "platform", Status: doctorStatusInfo, Detail: report.Platform + " (" + report.Environment + ")"})
	stateStatus, stateDetail, stateFix := stateDirCheck(uc.cfg.TAMKHome)
	add(DoctorCheck{ID: "state-directory", Name: "state directory", Status: stateStatus, Path: uc.cfg.TAMKHome, Detail: stateDetail, Fix: stateFix})
	toolsDetail := "not provisioned yet; run 'tamk setup'"
	if info, err := os.Stat(uc.cfg.ToolsDir); err == nil && info.IsDir() {
		toolsDetail = "present"
	}
	add(DoctorCheck{ID: "tools-directory", Name: "tools directory", Status: doctorStatusInfo, Path: uc.cfg.ToolsDir, Detail: toolsDetail})

	if free, total, ok := diskSpace(existingAncestor(uc.cfg.TAMKHome)); ok {
		status := doctorStatusOK
		fix := ""
		if free < 1<<30 {
			status = doctorStatusWarn
			fix = "free at least 1 GB before downloading build tools or building a Compose app"
		}
		add(DoctorCheck{ID: "disk", Name: "disk", Status: status, Detail: fmt.Sprintf("%s free of %s", humanBytes(free), humanBytes(total)), Fix: fix})
	} else {
		add(DoctorCheck{ID: "disk", Name: "disk", Status: doctorStatusInfo, Detail: "free space could not be measured on this platform"})
	}
	totalMB := totalRAMMB()
	if totalMB == 0 {
		totalMB = platformMemoryMB()
	}
	if totalMB > 0 {
		status := doctorStatusOK
		fix := ""
		if totalMB < 2048 {
			status = doctorStatusWarn
			fix = "builds will be slow and may be killed; close other apps before building"
		}
		add(DoctorCheck{ID: "memory", Name: "memory", Status: status, Detail: fmt.Sprintf("%d MB total", totalMB), Fix: fix})
	} else {
		add(DoctorCheck{ID: "memory", Name: "memory", Status: doctorStatusInfo, Detail: "total memory could not be measured on this platform"})
	}

	for _, name := range doctorToolNames {
		add(uc.toolCheck(ctx, name, opts.NoProbe))
	}
	for _, name := range tools.ScanToolNames {
		add(uc.scanToolCheck(ctx, name, opts.NoProbe))
	}
	add(uc.androidJarCheck())
	add(uc.deviceCheck(ctx))
	if opts.ProjectPath != "" {
		for _, check := range uc.projectChecks(opts.ProjectPath) {
			add(check)
		}
	}
	return report
}

func (uc *DoctorUseCase) toolCheck(ctx context.Context, name string, noProbe bool) DoctorCheck {
	inspection := uc.tools.Inspect(name)
	if !inspection.Present {
		return DoctorCheck{
			ID: "tool." + name, Name: name, Status: doctorStatusFail, Detail: "not found",
			Fix: missingToolFix(name),
		}
	}
	origin := "system copy"
	if inspection.Managed {
		origin = "pinned copy"
	}
	check := DoctorCheck{ID: "tool." + name, Name: name, Status: doctorStatusOK, Path: inspection.Path, Detail: origin}
	if noProbe {
		check.Detail = origin + "; version not probed (--no-probe)"
		return check
	}
	version := probeDoctorTool(ctx, name, inspection.Reference)
	check.Version = version
	if version == "unknown" && name != toolZipalign {
		check.Status = doctorStatusWarn
		check.Detail = origin + ", but its version could not be read; it may not run"
		check.Fix = "run 'tamk setup' to provision the pinned copy"
		return check
	}
	if tools.BelowMinimum(name, version) {
		minimum, _ := tools.MinimumVersion(name)
		check.Status = doctorStatusWarn
		check.Detail = fmt.Sprintf("%s, version %s is below the supported minimum %s", origin, version, minimum)
		check.Fix = "run 'tamk setup' to provision the pinned copy"
		return check
	}
	if name == toolZipalign && !tools.ZipalignSupports16K(ctx, inspection.Reference) {
		// The version is often unknowable (Termux packages carry no
		// source.properties), but the capability is probed directly:
		// without "-P" (Build-Tools 35+) no APK with native
		// libraries can be aligned or verified for 16 KB pages.
		check.Status = doctorStatusWarn
		check.Detail = origin + ", but it cannot align or verify 16 KB native libraries (Android SDK Build-Tools 35 or newer is required); apps with native libraries targeting Android 15 or higher will stop instead of producing an unapproved APK"
		if config.IsTermuxEnv() {
			check.Fix = "pkg update && pkg install -y aapt"
		} else {
			check.Fix = "run 'tamk setup' to provision the pinned copy"
		}
		return check
	}
	if version != "" && version != "unknown" {
		check.Detail = origin + ", version " + version
	}
	return check
}

// scanToolCheck reports one optional deep-scan tool. Absence is
// info, never a failure: building apps does not need jadx or
// apktool, only `tamk scan --deep` does, and the fix names the
// explicit setup group that provisions the pinned copies.
func (uc *DoctorUseCase) scanToolCheck(ctx context.Context, name string, noProbe bool) DoctorCheck {
	resolution, ok := tools.ResolveScanTool(uc.cfg.ToolsDir, name, "")
	if !ok {
		return DoctorCheck{
			ID: "tool." + name, Name: name, Status: doctorStatusInfo,
			Detail: "not installed; only needed for the deep security scan",
			Fix:    "run 'tamk setup --scan-tools' to download the pinned copy",
		}
	}
	origin := map[string]string{
		"environment": "environment override",
		"managed":     "pinned copy",
		"path":        "system copy",
	}[resolution.Origin]
	check := DoctorCheck{ID: "tool." + name, Name: name, Status: doctorStatusOK, Path: resolution.Path, Detail: origin}
	if noProbe {
		check.Detail = origin + "; version not probed (--no-probe)"
		return check
	}
	version := tools.ProbeVersion(ctx, append(resolution.Argv, "--version"))
	check.Version = version
	switch {
	case version == "unknown":
		check.Status = doctorStatusWarn
		check.Detail = origin + ", but its version could not be read; it may not run"
		check.Fix = "run 'tamk setup --scan-tools --force' to repair the pinned copy"
	case tools.BelowMinimum(name, version):
		minimum, _ := tools.MinimumVersion(name)
		check.Status = doctorStatusWarn
		check.Detail = fmt.Sprintf("%s, version %s is below the supported minimum %s", origin, version, minimum)
		check.Fix = "run 'tamk setup --scan-tools' to provision the pinned copy"
	default:
		check.Detail = origin + ", version " + version
	}
	return check
}

func probeDoctorTool(ctx context.Context, name, reference string) string {
	if name == toolZipalign {
		return tools.ZipalignVersion(reference)
	}
	argv := toolArgv(reference)
	switch name {
	case toolAAPT2, toolApkSigner, toolBundletool:
		argv = append(argv, "version")
	case toolKotlinc:
		argv = append(argv, "-version")
	case toolD8, toolR8:
		argv = append(argv, "--version")
	default:
		argv = append(argv, "-version")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return tools.ProbeVersion(probeCtx, argv)
}

func missingToolFix(name string) string {
	if config.IsTermuxEnv() {
		switch name {
		case toolJava, toolKeytool, toolJavac:
			return "pkg install -y openjdk-21"
		case toolAAPT2:
			return "pkg install -y aapt2"
		case toolZipalign:
			return "pkg install -y aapt"
		}
	}
	if name == toolJava || name == toolKeytool || name == toolJavac {
		return tools.JDKInstallGuidance()
	}
	return "run 'tamk setup' to download the pinned build tools"
}

func (uc *DoctorUseCase) androidJarCheck() DoctorCheck {
	path := uc.cfg.SDKPath
	info, err := os.Stat(path)
	if err != nil {
		return DoctorCheck{ID: "android-jar", Name: "android.jar", Status: doctorStatusWarn, Path: path, Detail: "not present yet; setup extracts it from the binary", Fix: "run 'tamk setup'"}
	}
	return DoctorCheck{ID: "android-jar", Name: "android.jar", Status: doctorStatusOK, Path: path, Detail: humanBytes(info.Size())}
}

func (uc *DoctorUseCase) deviceCheck(ctx context.Context) DoctorCheck {
	devices := NewDeviceUseCase(uc.cfg)
	adb := devices.ADBPath()
	if adb == "" {
		return DoctorCheck{ID: "adb", Name: "adb", Status: doctorStatusInfo, Detail: "not found; only needed to install on a device or read its logs", Fix: devices.ADBInstallGuidance()}
	}
	list, err := devices.List(ctx)
	if err != nil {
		return DoctorCheck{ID: "adb", Name: "adb", Status: doctorStatusWarn, Path: adb, Detail: "found, but listing devices failed", Fix: "run 'tamk device' for the guided connection flow"}
	}
	ready := 0
	var names []string
	for _, device := range list {
		if device.State == "device" {
			ready++
			label := device.Serial
			if device.Model != "" {
				label += " (" + device.Model + ")"
			}
			names = append(names, label)
		}
	}
	detail := fmt.Sprintf("%d device(s) known, %d ready", len(list), ready)
	if len(names) > 0 {
		detail += ": " + strings.Join(names, ", ")
	}
	return DoctorCheck{ID: "adb", Name: "adb", Status: doctorStatusOK, Path: adb, Detail: detail}
}

// projectChecks validates the project as written: config load
// (which already validates profiles, capabilities, OTA and
// dependencies), manifest presence, keystore presence, and whether
// a lockfile exists. Nothing is written.
func (uc *DoctorUseCase) projectChecks(projectPath string) []DoctorCheck {
	repo := filesystem.NewProjectRepository()
	project, err := repo.Load(context.Background(), projectPath)
	if err != nil {
		return []DoctorCheck{{
			ID: "project.config", Name: "project config", Status: doctorStatusFail,
			Path: filepath.Join(projectPath, "tamk.config"), Detail: err.Error(),
			Fix: "fix tamk.config, or run doctor inside a project folder",
		}}
	}
	checks := []DoctorCheck{{
		ID: "project.config", Name: "project config", Status: doctorStatusOK,
		Path:   filepath.Join(projectPath, "tamk.config"),
		Detail: fmt.Sprintf("%s, %s, package %s, version %s (%d)", project.Name, project.Type, project.PackageName, project.Version, project.VersionCode),
	}}
	if project.TemplateOrigin != nil {
		origin := project.TemplateOrigin
		checks = append(checks, DoctorCheck{
			ID: "project.template-origin", Name: "template origin", Status: doctorStatusInfo,
			Detail: fmt.Sprintf("community template %s@%s, author fingerprint %s", origin.Name, origin.Version, origin.Fingerprint),
		})
	}
	if project.Type != entity.ProjectTypeConsole {
		manifest := filepath.Join(projectPath, "AndroidManifest.xml")
		if _, err := os.Stat(manifest); err != nil {
			checks = append(checks, DoctorCheck{
				ID: "project.manifest", Name: "project manifest", Status: doctorStatusFail,
				Path: manifest, Detail: "AndroidManifest.xml is missing",
				Fix: "restore it from the template or recreate the project",
			})
		} else {
			checks = append(checks, DoctorCheck{
				ID: "project.manifest", Name: "project manifest", Status: doctorStatusOK, Path: manifest,
			})
		}
		keystore := filepath.Join(projectPath, "secret", "project.keystore")
		if _, err := os.Stat(keystore); err != nil {
			checks = append(checks, DoctorCheck{
				ID: "project.keystore", Name: "project keystore", Status: doctorStatusWarn,
				Path: keystore, Detail: "signing key not found; builds cannot sign",
				Fix: "recreate the project interactively to generate a key, or restore secret/project.keystore from backup",
			})
		} else {
			checks = append(checks, DoctorCheck{
				ID: "project.keystore", Name: "project keystore", Status: doctorStatusOK, Path: keystore,
			})
		}
	}
	// Language: recorded intent plus the sources actually on disk,
	// and which compilers this project needs.
	{
		var kotlinCount, javaCount int
		if project.Type == entity.ProjectTypeConsole {
			srcDir := filepath.Join(projectPath, "src")
			for _, f := range collectSourcesByExt(srcDir, ".kt") {
				if !strings.Contains(filepath.ToSlash(f), "/src/test/") {
					kotlinCount++
				}
			}
			for _, f := range collectSourcesByExt(srcDir, ".java") {
				if !strings.Contains(filepath.ToSlash(f), "/src/test/") {
					javaCount++
				}
			}
		} else {
			sources := discoverProjectSources(projectPath,
				filepath.Join(projectPath, "src", "main", "kotlin"))
			kotlinCount, javaCount = len(sources.kotlin), len(sources.java)
		}
		needs := "javac (JDK 21)"
		if projectNeedsKotlin(project, projectPath, false) || kotlinCount > 0 {
			needs = "kotlinc and javac (JDK 21)"
		}
		status := doctorStatusOK
		detail := fmt.Sprintf("%s, %d Kotlin and %d Java source(s); needs %s",
			project.Language, kotlinCount, javaCount, needs)
		if kotlinCount+javaCount == 0 && project.Type != entity.ProjectTypeWebApp {
			status = doctorStatusWarn
			detail += "; no sources found"
		}
		checks = append(checks, DoctorCheck{
			ID: "project.language", Name: "project language", Status: status,
			Detail: detail,
		})
	}
	profiles := project.SortedProfileNames()
	if len(profiles) > 0 {
		checks = append(checks, DoctorCheck{
			ID: "project.profiles", Name: "build profiles", Status: doctorStatusInfo,
			Detail: "debug, release, " + strings.Join(profiles, ", "),
		})
	}
	if len(project.Capabilities) > 0 {
		names := make([]string, 0, len(project.Capabilities))
		for _, capability := range project.Capabilities {
			names = append(names, string(capability))
		}
		sort.Strings(names)
		checks = append(checks, DoctorCheck{
			ID: "project.capabilities", Name: "WebApp capabilities", Status: doctorStatusInfo,
			Detail: strings.Join(names, ", "),
		})
	}
	if project.OTA != nil {
		checks = append(checks, DoctorCheck{
			ID: "project.ota", Name: "WebApp OTA", Status: doctorStatusInfo,
			Detail: "channel " + project.OTA.Channel + ", runtime " + fmt.Sprint(project.OTA.RuntimeVersion),
		})
	}
	lockPath := filepath.Join(projectPath, LockFileName)
	if _, err := os.Stat(lockPath); err == nil {
		checks = append(checks, DoctorCheck{
			ID: "project.lock", Name: "lockfile", Status: doctorStatusOK, Path: lockPath,
		})
	} else {
		checks = append(checks, DoctorCheck{
			ID: "project.lock", Name: "lockfile", Status: doctorStatusInfo, Path: lockPath,
			Detail: "not written yet; the first build or 'tamk lock' writes it",
		})
	}
	return checks
}

// stateDirCheck reports the state directory without writing a probe
// file into it: doctor is read-only, so writability is judged from
// the directory mode, and the detail says so.
func stateDirCheck(path string) (status, detail, fix string) {
	if path == "" {
		return doctorStatusWarn, "not configured", "point TAMK_HOME at a writable directory"
	}
	info, err := os.Stat(path)
	if err == nil && info.IsDir() {
		if info.Mode().Perm()&0o200 != 0 {
			return doctorStatusOK, "present and writable by its owner", ""
		}
		return doctorStatusWarn, "present but not writable by its owner",
			"fix the directory permissions, or point TAMK_HOME at a writable directory"
	}
	parent := filepath.Dir(path)
	if parentInfo, parentErr := os.Stat(parent); parentErr == nil && parentInfo.IsDir() {
		return doctorStatusInfo, "will be created on first use", "run 'tamk setup'"
	}
	return doctorStatusWarn, "does not exist yet", "run 'tamk setup', or point TAMK_HOME at a writable directory"
}

func humanBytes(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	for _, suffix := range []string{"KB", "MB", "GB", "TB"} {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%.1f PB", value/unit)
}

// existingAncestor returns path or its nearest existing parent, so
// disk space measures the filesystem the state directory will live
// on even before first setup creates it.
func existingAncestor(path string) string {
	for {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}
