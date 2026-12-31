package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/internal/usecase"
)

// Dependencies are the application services the tools call. They
// are the same objects the CLI wires; the MCP adapter adds no
// business rule of its own beyond workspace confinement, argument
// shape and result shape.
type Dependencies struct {
	Config   *config.Config
	ToolMgr  tools.ToolManager
	ProjRepo *repoFS.ProjectRepository
	TmplRepo *repoFS.TemplateRepository
	Build    *usecase.BuildProjectUseCase
}

// NewDependencies wires the standard services from cfg, exactly
// like the CLI root command does.
func NewDependencies(cfg *config.Config) Dependencies {
	projRepo := repoFS.NewProjectRepository()
	return Dependencies{
		Config:   cfg,
		ToolMgr:  tools.New(tools.ConfigFor(cfg)),
		ProjRepo: projRepo,
		TmplRepo: repoFS.NewTemplateRepository(cfg),
		Build:    usecase.NewBuildProjectUseCase(cfg, repoFS.NewBuildRepository(), projRepo),
	}
}

// toolDef is one catalog entry: descriptor data plus the handler.
// run returns structured content (also rendered as the text
// block), an optional human text override, or an error that
// becomes an isError result.
type toolDef struct {
	Name        string
	Title       string
	Description string
	inputSchema map[string]interface{}
	annotations map[string]interface{}
	timeout     time.Duration
	serial      bool
	run         func(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error)
}

func (t *toolDef) descriptor() map[string]interface{} {
	return map[string]interface{}{
		keyName:        t.Name,
		"title":        t.Title,
		keyDescription: t.Description,
		"inputSchema":  t.inputSchema,
		"annotations":  t.annotations,
	}
}

func readOnly() map[string]interface{} {
	return map[string]interface{}{
		"readOnlyHint": true, "destructiveHint": false,
		"idempotentHint": true, "openWorldHint": false,
	}
}

func writes(destructive, idempotent, openWorld bool) map[string]interface{} {
	return map[string]interface{}{
		"readOnlyHint": false, "destructiveHint": destructive,
		"idempotentHint": idempotent, "openWorldHint": openWorld,
	}
}

var projectProp = stringProp("Project folder, relative to the workspace root (default: the workspace root itself, when the server runs inside a project). Use list_apps to find projects.")

func (s *Server) catalog() []toolDef {
	return []toolDef{
		{
			Name: "list_templates", Title: "List project templates",
			Description: "List the named templates create_app accepts (simple, counter, tasker, webLab), with the default app name, project type, framework and language each implies. Plain starters by type (ui_apk, webapp, console) and language (kotlin, java, mixed) are also available in create_app.",
			inputSchema: objectSchema(map[string]interface{}{}),
			annotations: readOnly(),
			timeout:     toolTimeout("read"),
			run:         toolListTemplates,
		},
		{
			Name: "list_apps", Title: "List apps in the workspace",
			Description: "Find tamk projects under the workspace root (directories with a readable tamk.config), with path, name, template, type, language and package. Bounded scan; symlinks are not followed.",
			inputSchema: objectSchema(map[string]interface{}{
				"max_depth": intProp("How deep to scan below the workspace root (default 4, max 8).", 1, 8),
				"limit":     intProp("Maximum projects to return (default 100, max 500).", 1, 500),
			}),
			annotations: readOnly(),
			timeout:     toolTimeout("read"),
			run:         toolListApps,
		},
		{
			Name: "create_app", Title: "Create an app project",
			Description: "Create a new tamk project inside the workspace, non-interactively. Give a template (simple, counter, tasker, webLab) or a type (ui_apk, webapp, console) with an optional language (kotlin, java, mixed; default kotlin). Refuses to overwrite an existing folder. The signing key is generated with the TAMK_KEYSTORE_PASSWORD environment variable of the server when set; without it, the well-known default password is used and the result warns about it. Never pass a password as an argument.",
			inputSchema: objectSchema(map[string]interface{}{
				keyName:           stringProp("App/project name; also the folder name. Defaults to the template's app name when a template is given."),
				"template":        stringProp("Named template: simple, counter, tasker or webLab; implies type, framework and language. Former names of tasker are still accepted and recorded as tasker."),
				keyType:           enumProp("Project type when no template is given.", "ui_apk", "webapp", "console"),
				"framework":       enumProp("UI framework for ui_apk (default xml; counter implies compose).", "xml", "compose"),
				"language":        enumProp("Primary source language (default kotlin; tasker implies java). Compose and WebApp runtimes are Kotlin, so java there is recorded as mixed.", "kotlin", "java", "mixed"),
				"version":         stringProp("Version, SEMVER (default 1.0.0)."),
				"company":         stringProp("Company responsible; the package becomes com.<company>.<name> (default Developer)."),
				"directory":       stringProp("Parent folder inside the workspace (default: the workspace root)."),
				"web_mode":        enumProp("WebApp content mode (default internal).", "internal", "external"),
				"url":             stringProp("External WebApp URL; required with web_mode external."),
				"auth_return_url": stringProp("External WebApp sign-in return link (deep link or https app link)."),
			}),
			annotations: writes(false, false, false),
			timeout:     toolTimeout("device"),
			serial:      true,
			run:         toolCreateApp,
		},
		{
			Name: "build_app", Title: "Build an app (APK/AAB)",
			Description: "Build a project into a signed APK and/or AAB. Distribution builds are hardened by default; debug=true makes a debuggable build for the developer's own device only. The keystore password comes from the server's TAMK_KEYSTORE_PASSWORD environment variable, never from an argument. Returns artifact paths relative to the workspace, sizes, SHA-256 and the real build duration.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
				"targets":  stringArrayProp("Artifacts to build (default [\"apk\"]).", "apk", "aab"),
				"profile":  stringProp("Build profile from tamk.config (development, staging, production, debug, release or custom)."),
				"debug":    boolProp("Debuggable, unobfuscated build; never distribute it."),
				"guardian": boolProp("Enable Guardian security protection templates."),
				"locked":   boolProp("Refuse unless dependencies match tamk.lock.json exactly (CI mode)."),
			}),
			annotations: writes(false, false, true),
			timeout:     toolTimeout("build"),
			serial:      true,
			run:         toolBuildApp,
		},
		{
			Name: "analyze_app", Title: "Analyze an APK/AAB",
			Description: "Inspect a built .apk or .aab inside the workspace without installing it: package, version, SDK levels, permissions, components, native libraries, size by category and signing summary.",
			inputSchema: objectSchema(map[string]interface{}{
				"path": stringProp("Path to the .apk or .aab file, relative to the workspace root."),
			}, "path"),
			annotations: readOnly(),
			timeout:     toolTimeout("read"),
			run:         toolAnalyzeApp,
		},
		{
			Name: "list_previews", Title: "List previewable screens",
			Description: "List the screens preview_app can render for a project without installing the app: the WebApp entry, Compose @Preview functions, XML layouts or the console entry, each with the fidelity and engine generation would deliver in this environment right now (faithful screenshot, approximate wireframe, or unavailable) and a warning naming the setup step when degraded. Read-only.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
			}),
			annotations: readOnly(),
			timeout:     toolTimeout("read"),
			run:         toolListPreviews,
		},
		{
			Name: "preview_app", Title: "Preview an app screen as PNG",
			Description: "Render one screen of a project to a PNG and return it as image content, without installing or running the app — show it to the user before asking them to install anything. Internal WebApps are real headless-Chromium screenshots when a browser is installed (network off unless allow_network), otherwise a labeled approximate wireframe from the local HTML; external WebApps need the browser plus allow_network and are never invented without them; Compose @Preview is faithful when the Android CLI preview engine is installed; XML layouts, Compose without that engine and console apps return a labeled approximate wireframe — check the fidelity field and never present approximate as a screenshot. faithful=true refuses the wireframe and names the setup step.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject:      projectProp,
				"screen":        stringProp("Screen name from list_previews (default: main screen)."),
				"output":        stringProp("PNG output path inside the workspace (default: <project>/.tamk/preview.png)."),
				"width":         intProp("Preview width in pixels (default 412, 240-1600).", 240, 1600),
				"height":        intProp("Preview height in pixels (default 915, 320-3200).", 320, 3200),
				"theme":         enumProp("Theme (default light).", "light", "dark"),
				"allow_network": boolProp("Allow fetching an external WebApp URL and remote assets. Off by default."),
				"faithful":      boolProp("Refuse the approximate wireframe; require a real rendering engine."),
			}),
			annotations: writes(false, true, true),
			timeout:     toolTimeout("device"),
			serial:      true,
			run:         toolPreviewApp,
		},
		{
			Name: "scan_app", Title: "Security-scan an APK/AAB",
			Description: "Audit a built .apk or .aab inside the workspace without installing it or uploading it anywhere: exported components, permissions, deep links, debuggable/backup/cleartext, signature, DEX indicators (WebView bridges, dynamic loading, weak crypto, TLS bypass, SQL/shell patterns), secret-shaped values by fingerprint only, endpoints, obfuscation coverage and the tamk signature guard, ending in an ordered correction plan. deep=true also runs jadx and apktool when installed; absent tools are reported as skipped naming 'tamk setup --scan-tools', which a human runs to provision the pinned copies. Read-only: scan never modifies the package or the project.",
			inputSchema: objectSchema(map[string]interface{}{
				"path": stringProp("Path to the .apk or .aab file, relative to the workspace root."),
				"deep": boolProp("Also run jadx and apktool decompilation when available."),
			}, "path"),
			annotations: readOnly(),
			timeout:     toolTimeout("build"),
			serial:      true,
			run:         toolScanApp,
		},
		{
			Name: "lint_app", Title: "Lint a project",
			Description: "Check a project as written with tamk's own rules (not Android Lint): manifest shape, exported components, debuggable/backup/cleartext flags, sensitive permissions, SDK levels, profile/OTA configuration, source language shape and secret coverage. Read-only.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
				"strict":   boolProp("Treat warnings as failures too."),
			}),
			annotations: readOnly(),
			timeout:     toolTimeout("read"),
			run:         toolLintApp,
		},
		{
			Name: "test_app", Title: "Run project unit tests",
			Description: "Compile main and test sources (Kotlin, Java or both, under src/main and src/test) and run the project's JUnit 5 JVM tests. Executes project code, the same trust level as building it. Instrumented tests need a device and are not faked.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
			}),
			annotations: writes(false, false, true),
			timeout:     toolTimeout("build"),
			serial:      true,
			run:         toolTestApp,
		},
		{
			Name: "doctor", Title: "Diagnose this machine",
			Description: "Measure the machine without changing it: tamk version, platform, directories, disk, memory, build tools with versions, the Android platform jar and adb devices. Optionally also checks one project. Never downloads or repairs anything.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: stringProp("Optional project folder inside the workspace to also check."),
				"no_probe": boolProp("Do not run tools to read their versions."),
			}),
			annotations: readOnly(),
			timeout:     toolTimeout("read"),
			run:         toolDoctor,
		},
		{
			Name: "list_devices", Title: "List known devices",
			Description: "List known Android devices with their short stable ids and real states (ready, unauthorized, offline, known but disconnected), as adb reports them now.",
			inputSchema: objectSchema(map[string]interface{}{}),
			annotations: readOnly(),
			timeout:     toolTimeout("device"),
			run:         toolListDevices,
		},
		{
			Name: "adb_connect", Title: "Connect to a device over adb",
			Description: "Connect to an already-paired Wi-Fi device (host:port), an emulator serial, a USB serial, or a known-device id from list_devices, and remember it as the default device. Pairing a new device needs the code on the phone screen and stays a human step ('tamk device pair'); no pairing code is accepted here.",
			inputSchema: objectSchema(map[string]interface{}{
				"target": stringProp("Known-device id, serial, or Wi-Fi host:port (for example 192.168.0.10:37123)."),
				"method": enumProp("How to reach the device; inferred from the target when omitted.", "usb", "wifi", "emulator"),
			}, "target"),
			annotations: writes(false, true, true),
			timeout:     toolTimeout("device"),
			run:         toolADBConnect,
		},
		{
			Name: "install_app", Title: "Install an app on a device",
			Description: "Install the project's built APK straight to a connected device over adb. The device must be explicit (id, serial or host:port) or unambiguous (the remembered device, else the only ready one); an ambiguous target is refused, never guessed. Build first with build_app when no APK exists.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
				"device":   stringProp("Known-device id, serial or Wi-Fi host:port. Omit only when exactly one device can be meant."),
				"method":   enumProp("How to reach the device.", "usb", "wifi", "emulator"),
			}),
			annotations: writes(false, false, true),
			timeout:     toolTimeout("device"),
			serial:      true,
			run:         toolInstallApp,
		},
		{
			Name: "launch_app", Title: "Build, install and open an app",
			Description: "One device cycle without log following: build the APK, install it on the resolved device, open the app and report the launcher component and process id. Use get_logs afterwards for a bounded log snapshot.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
				"device":   stringProp("Known-device id, serial or Wi-Fi host:port. Omit only when exactly one device can be meant."),
				"method":   enumProp("How to reach the device.", "usb", "wifi", "emulator"),
				"profile":  stringProp("Build profile from tamk.config (default development)."),
				"release":  boolProp("Build the production profile instead of development."),
			}),
			annotations: writes(false, false, true),
			timeout:     toolTimeout("build"),
			serial:      true,
			run:         toolLaunchApp,
		},
		{
			Name: "get_logs", Title: "Read recent app logs",
			Description: "Read a bounded snapshot of the installed app's recent logs (sanitized, app lines only unless all=true). Never follows forever; call again for newer lines.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
				"package":  stringProp("Package name to read logs for, instead of a project folder."),
				"device":   stringProp("Known-device id, serial or Wi-Fi host:port."),
				"method":   enumProp("How to reach the device.", "usb", "wifi", "emulator", "local"),
				"source":   enumProp("Log source (default auto).", "auto", "logcat", "file"),
				"level":    enumProp("Minimum level (default i).", "v", "d", "i", "w", "e"),
				"tag":      stringProp("Only this log tag."),
				"lines":    intProp("Recent lines to return (default 100, max 1000).", 1, 1000),
				"all":      boolProp("Widen beyond the app's own lines to process and system lines about the package."),
				"profile":  stringProp("Build profile whose installed variant to log (package suffix)."),
			}),
			annotations: readOnly(),
			timeout:     toolTimeout("device"),
			run:         toolGetLogs,
		},
		{
			Name: "export_gradle", Title: "Export a project to Gradle",
			Description: "Write a standard Gradle/Android Studio project for a tamk project, inside the workspace. The signing key and passwords are never copied.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
				"out":      stringProp("Output folder inside the workspace (default: <project>-gradle)."),
				"force":    boolProp("Overwrite a non-empty output folder."),
			}),
			annotations: writes(true, false, false),
			timeout:     toolTimeout("device"),
			serial:      true,
			run:         toolExportGradle,
		},
		{
			Name: "import_gradle", Title: "Import a Gradle project",
			Description: "Import a simple Gradle project (single :app module, Kotlin DSL, literal values) from inside the workspace as a tamk project, without executing any of its build files. Unsupported constructs are refused by name. With report_only, only reports what would import or be refused. A fresh signing key is generated like create_app.",
			inputSchema: objectSchema(map[string]interface{}{
				"source":      stringProp("Gradle project folder inside the workspace."),
				"out":         stringProp("Output folder inside the workspace (default: ./<name>)."),
				keyName:       stringProp("Project name (default: source folder name)."),
				"report_only": boolProp("Only report; create nothing."),
			}, "source"),
			annotations: writes(false, false, false),
			timeout:     toolTimeout("device"),
			serial:      true,
			run:         toolImportGradle,
		},
		{
			Name: "lock_project", Title: "Write the dependency lockfile",
			Description: "Resolve the project's dependencies and write tamk.lock.json, pinning every dependency and tool archive by SHA-256. Later builds refuse silently re-pinned bytes; build_app with locked=true gates on it.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
			}),
			annotations: writes(false, true, true),
			timeout:     toolTimeout("device"),
			serial:      true,
			run:         toolLockProject,
		},
		{
			Name: "check_lock", Title: "Check the dependency lockfile",
			Description: "Verify the project's resolved dependencies against tamk.lock.json without writing anything.",
			inputSchema: objectSchema(map[string]interface{}{
				keyProject: projectProp,
			}),
			annotations: readOnly(),
			timeout:     toolTimeout("device"),
			run:         toolCheckLock,
		},
		{
			Name: "list_libraries", Title: "List the library catalog",
			Description: "List the Android libraries tamk can install (AndroidX, Jetpack and friends) with versions and whether each is already installed on this machine. Read-only; installing stays a human CLI step.",
			inputSchema: objectSchema(map[string]interface{}{}),
			annotations: readOnly(),
			timeout:     toolTimeout("read"),
			run:         toolListLibraries,
		},
	}
}

// keystorePasswordFromEnv is the only password source MCP tools
// use. There is deliberately no password argument anywhere in the
// catalog: a secret in tool arguments would land in model context
// and host transcripts.
func keystorePasswordFromEnv() string {
	return os.Getenv("TAMK_KEYSTORE_PASSWORD")
}

func toolListTemplates(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	templates := make([]interface{}, 0, len(entity.NamedTemplates))
	for _, tmpl := range entity.NamedTemplates {
		templates = append(templates, map[string]interface{}{
			keyName:        tmpl.Name,
			"defaultName":  tmpl.DefaultName,
			keyType:        string(tmpl.Type),
			"framework":    string(tmpl.Framework),
			"language":     string(tmpl.EffectiveLanguage()),
			keyDescription: tmpl.Description,
		})
	}
	return map[string]interface{}{
		"templates": templates,
		"types":     []string{"ui_apk", "webapp", "console"},
		"languages": []string{"kotlin", "java", "mixed"},
	}, "", nil
}

func toolListApps(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	apps, truncated, err := s.listApps(argInt(args, "max_depth", 4), argInt(args, "limit", 100))
	if err != nil {
		return nil, "", err
	}
	return map[string]interface{}{
		"workspace": s.workspace.root,
		"apps":      apps,
		"truncated": truncated,
	}, "", nil
}

func toolCreateApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	template := argString(args, "template")
	projType := argString(args, keyType)
	if template == "" && projType == "" {
		return nil, "", fmt.Errorf("create_app needs a template (simple, counter, tasker, webLab) or a type (ui_apk, webapp, console); call list_templates first")
	}
	parent, err := s.workspace.resolve(argString(args, "directory"))
	if err != nil {
		return nil, "", err
	}
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return nil, "", fmt.Errorf("directory %q does not exist inside the workspace", argString(args, "directory"))
	}

	webMode := argString(args, "web_mode")
	webURL := argString(args, "url")
	isWebApp := projType == "webapp" || template == "webLab"
	if isWebApp && webMode == "external" && webURL == "" {
		return nil, "", fmt.Errorf("external WebApp projects require url (for example https://example.com)")
	}
	if isWebApp && webMode != "external" {
		webURL = "file:///android_asset/index.html"
		webMode = "internal"
	}
	if !isWebApp {
		webURL, webMode = "", ""
	}

	password := keystorePasswordFromEnv()
	defaultPassword := false
	needsKey := projType != "console"
	if needsKey && password == "" {
		// Same historical non-interactive behavior as the CLI
		// flags path, but named in the result instead of only a
		// log line the model cannot see.
		password = "test123"
		defaultPassword = true
	}
	if needsKey && len(password) < 6 {
		return nil, "", fmt.Errorf("TAMK_KEYSTORE_PASSWORD is too short (minimum 6 characters)")
	}

	cfg := *s.deps.Config
	cfg.ProjectDir = parent
	createUC := usecase.NewCreateProjectUseCase(&cfg, s.deps.ProjRepo, repoFS.NewTemplateRepository(&cfg))
	if needsKey {
		if _, err := createUC.PreflightKeystore(); err != nil {
			return nil, "", err
		}
	}
	version := argString(args, "version")
	if version == "" {
		version = "1.0.0"
	}
	company := argString(args, "company")
	if company == "" {
		company = "Developer"
	}
	output, err := createUC.Execute(ctx, usecase.CreateProjectInput{
		Name:          argString(args, keyName),
		Template:      template,
		Type:          entity.ProjectType(projType),
		Version:       version,
		Company:       company,
		Password:      password,
		WebURL:        webURL,
		WebMode:       entity.WebContentMode(webMode),
		AuthReturnURL: argString(args, "auth_return_url"),
		UIFramework:   entity.UIFramework(argString(args, "framework")),
		Language:      entity.Language(argString(args, "language")),
	})
	if err != nil {
		return nil, "", err
	}
	if !s.workspace.contains(output.ProjectPath) {
		return nil, "", fmt.Errorf("created project escaped the workspace; refusing to report it")
	}
	result := map[string]interface{}{
		"path":        s.workspace.rel(output.ProjectPath),
		keyName:       output.Project.Name,
		"template":    output.Project.Template,
		keyType:       string(output.Project.Type),
		"framework":   string(output.Project.UIFramework),
		"language":    string(output.Project.Language),
		"version":     output.Project.Version,
		"packageName": output.Project.PackageName,
		"nextSteps":   []string{"build_app with project \"" + s.workspace.rel(output.ProjectPath) + "\""},
	}
	if defaultPassword {
		result["warning"] = "No TAMK_KEYSTORE_PASSWORD in the server environment: the signing key uses the well-known default password. Set the variable and recreate the project before publishing anything."
	}
	return result, "", nil
}

func toolBuildApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	projPath, project, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	if project.Type == entity.ProjectTypeConsole {
		return nil, "", fmt.Errorf("console projects do not produce an APK: they run with 'tamk run', which MCP does not expose")
	}
	targetNames := argStrings(args, "targets")
	if len(targetNames) == 0 {
		targetNames = []string{"apk"}
	}
	targets := make([]entity.BuildTarget, 0, len(targetNames))
	seen := map[string]bool{}
	for _, name := range targetNames {
		if seen[name] {
			continue
		}
		seen[name] = true
		targets = append(targets, entity.BuildTarget(name))
	}
	debug := argBool(args, "debug")
	password := keystorePasswordFromEnv()
	if password == "" {
		return nil, "", fmt.Errorf("keystore password required: set TAMK_KEYSTORE_PASSWORD in the MCP server environment (never as a tool argument), then retry")
	}
	s.deps.Build.WarnIncapableAlignmentTool(ctx, targets)
	if err := s.deps.Build.PreflightBuildToolsForProject(ctx, projPath, argBool(args, "guardian"), debug, targets); err != nil {
		return nil, "", fmt.Errorf("%w. MCP never downloads tools silently; run 'tamk setup' once, then retry", err)
	}
	started := time.Now()
	result, err := s.deps.Build.FullBuild(ctx, usecase.BuildInput{
		ProjectPath: projPath,
		Password:    password,
		Targets:     targets,
		Guardian:    argBool(args, "guardian"),
		Debug:       debug,
		Profile:     argString(args, "profile"),
		Locked:      argBool(args, "locked"),
	})
	if err != nil {
		return nil, "", err
	}
	if !result.Success {
		return nil, "", fmt.Errorf("%s", result.ErrorMsg)
	}
	artifacts := []interface{}{}
	for _, artifact := range []struct{ kind, path string }{
		{"apk", result.APKPath}, {"aab", result.AABPath},
	} {
		if artifact.path == "" {
			continue
		}
		entry := map[string]interface{}{
			"kind": artifact.kind,
			"path": s.workspace.rel(artifact.path),
		}
		if info, err := os.Stat(artifact.path); err == nil {
			entry["size"] = info.Size()
		}
		if digest, err := fileSHA256(artifact.path); err == nil {
			entry["sha256"] = digest
		}
		artifacts = append(artifacts, entry)
	}
	out := map[string]interface{}{
		keyProject:      s.workspace.rel(projPath),
		"artifacts":     artifacts,
		"profile":       result.Profile,
		"applicationId": result.ApplicationID,
		"cacheHit":      result.CacheHit,
		"durationMs":    time.Since(started).Milliseconds(),
	}
	if result.ReportPath != "" {
		out["reportPath"] = s.workspace.rel(result.ReportPath)
	}
	return out, "", nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path) // #nosec G304 -- artifact path produced by the build inside the workspace
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func toolAnalyzeApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	path, err := s.workspace.resolve(argString(args, "path"))
	if err != nil {
		return nil, "", err
	}
	report, err := usecase.AnalyzePackage(ctx, s.deps.Config, s.deps.ToolMgr, path)
	if err != nil {
		return nil, "", err
	}
	return report, "", nil
}

func toolLintApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	projPath, _, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	report, err := usecase.LintProject(projPath, argBool(args, "strict"))
	if err != nil {
		return nil, "", err
	}
	return report, "", nil
}

func toolTestApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	projPath, _, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	result, err := usecase.RunProjectTests(ctx, s.deps.Config, s.deps.ToolMgr, projPath)
	if err != nil {
		if result.Project != "" {
			// Failing tests are a result the model must read,
			// not a transport failure.
			return result, "", nil
		}
		return nil, "", err
	}
	return result, "", nil
}

func toolDoctor(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	opts := usecase.DoctorOptions{NoProbe: argBool(args, "no_probe")}
	if projectArg := argString(args, keyProject); projectArg != "" {
		projPath, _, err := s.resolveProject(projectArg)
		if err != nil {
			return nil, "", err
		}
		opts.ProjectPath = projPath
	}
	report := usecase.NewDoctorUseCase(s.deps.Config, s.deps.ToolMgr).RunWithOptions(ctx, opts)
	return report, "", nil
}

func deviceInfoMap(d usecase.DeviceInfo) map[string]interface{} {
	return map[string]interface{}{
		"id": d.ID, "serial": d.Serial, "state": d.State,
		"kind": string(d.Kind), "model": d.Model, "product": d.Product,
		"ready": d.Ready(), "selected": d.Selected, "known": d.Known,
	}
}

func toolListDevices(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	devices, err := usecase.NewDeviceUseCase(s.deps.Config).KnownDevices(ctx)
	if err != nil {
		return nil, "", err
	}
	out := make([]interface{}, 0, len(devices))
	for _, device := range devices {
		out = append(out, deviceInfoMap(device))
	}
	return map[string]interface{}{"devices": out}, "", nil
}

func toolADBConnect(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	method, err := usecase.ParseDeviceMethod(argString(args, "method"))
	if err != nil {
		return nil, "", err
	}
	switch method {
	case "", usecase.MethodUSB, usecase.MethodWiFi, usecase.MethodEmulator:
	default:
		return nil, "", fmt.Errorf("method %s cannot connect a device; use usb, wifi or emulator", method)
	}
	device, err := usecase.NewDeviceUseCase(s.deps.Config).Connect(ctx, usecase.ConnectOptions{
		Method: method,
		Target: strings.TrimSpace(argString(args, "target")),
		Out:    io.Discard,
	})
	if err != nil {
		return nil, "", err
	}
	return map[string]interface{}{"device": deviceInfoMap(device)}, "", nil
}

func toolInstallApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	projPath, project, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	if project.Type == entity.ProjectTypeConsole {
		return nil, "", fmt.Errorf("console projects have no APK to install")
	}
	method, err := usecase.ParseDeviceMethod(argString(args, "method"))
	if err != nil {
		return nil, "", err
	}
	serial, err := usecase.NewInstallUseCase(s.deps.Config).InstallOnDevice(
		ctx, projPath, strings.TrimSpace(argString(args, "device")), method, io.Discard)
	if err != nil {
		return nil, "", err
	}
	apkPath, _ := usecase.FindAPKInDir(projPath)
	return map[string]interface{}{
		keyProject: s.workspace.rel(projPath),
		"apk":      s.workspace.rel(apkPath),
		"serial":   serial,
	}, "", nil
}

func toolLaunchApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	projPath, project, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	if project.Type == entity.ProjectTypeConsole {
		return nil, "", fmt.Errorf("console projects have no app to launch")
	}
	profile := argString(args, "profile")
	release := argBool(args, "release")
	if release && profile != "" {
		return nil, "", fmt.Errorf("release and profile %s conflict: drop one of them", profile)
	}
	launchUC := usecase.NewLaunchUseCase(s.deps.Config, s.deps.Build)
	serial, err := launchUC.PreflightDevice(ctx, strings.TrimSpace(argString(args, "device")), argString(args, "method"), io.Discard)
	if err != nil {
		return nil, "", err
	}
	password := keystorePasswordFromEnv()
	if password == "" {
		return nil, "", fmt.Errorf("keystore password required: set TAMK_KEYSTORE_PASSWORD in the MCP server environment (never as a tool argument), then retry")
	}
	result, err := launchUC.Run(ctx, usecase.LaunchOptions{
		ProjectPath: projPath,
		Password:    password,
		Profile:     profile,
		Debug:       !release && profile == "",
		Device:      strings.TrimSpace(argString(args, "device")),
		Method:      argString(args, "method"),
		Serial:      serial,
		NoLogs:      true,
		Out:         io.Discard,
	})
	if err != nil {
		return nil, "", err
	}
	return map[string]interface{}{
		keyProject:      s.workspace.rel(projPath),
		"serial":        result.Serial,
		"applicationId": result.ApplicationID,
		"apk":           s.workspace.rel(result.APKPath),
		"component":     result.Component,
		"pid":           result.PID,
		"profile":       result.Profile,
	}, "", nil
}

func toolGetLogs(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	packageName := strings.TrimSpace(argString(args, "package"))
	if packageName == "" {
		_, project, err := s.resolveProject(argString(args, keyProject))
		if err != nil {
			return nil, "", err
		}
		if project.Type == entity.ProjectTypeConsole {
			return nil, "", fmt.Errorf("console projects have no installed app to log")
		}
		packageName = project.PackageName
		if profile := argString(args, "profile"); profile != "" {
			resolved, err := project.ResolveBuildProfile(profile, false)
			if err != nil {
				return nil, "", err
			}
			packageName += resolved.PackageSuffix
		}
	}
	level := argString(args, "level")
	if level == "" {
		level = "i"
	}
	minLevel, err := usecase.ParseLogLevel(level)
	if err != nil {
		return nil, "", err
	}
	source := argString(args, "source")
	if source == "" {
		source = "auto"
	}
	lines := argInt(args, "lines", 100)
	var buffer strings.Builder
	err = usecase.NewLogsUseCase(s.deps.Config).Run(ctx, usecase.LogsOptions{
		Package:  packageName,
		Device:   strings.TrimSpace(argString(args, "device")),
		Method:   argString(args, "method"),
		Source:   source,
		MinLevel: minLevel,
		Tag:      argString(args, "tag"),
		Lines:    lines,
		All:      argBool(args, "all"),
		Follow:   false,
		Out:      &buffer,
		Color:    false,
	})
	if err != nil {
		return nil, "", err
	}
	text := buffer.String()
	return map[string]interface{}{
		"package": packageName,
		"lines":   strings.Count(strings.TrimSuffix(text, "\n"), "\n") + boolToInt(text != ""),
		"log":     text,
	}, text, nil
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func toolExportGradle(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	projPath, _, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	outArg := argString(args, "out")
	var outDir string
	if outArg != "" {
		outDir, err = s.workspace.resolve(outArg)
		if err != nil {
			return nil, "", err
		}
	} else {
		outDir = projPath + "-gradle"
		if !s.workspace.contains(outDir) {
			return nil, "", fmt.Errorf("default export folder would escape the workspace; pass out inside the workspace")
		}
	}
	out, err := usecase.ExportGradle(projPath, outDir, argBool(args, "force"))
	if err != nil {
		return nil, "", err
	}
	return map[string]interface{}{
		keyProject: s.workspace.rel(projPath),
		"out":      s.workspace.rel(out),
	}, "", nil
}

func toolImportGradle(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	source, err := s.workspace.resolve(argString(args, "source"))
	if err != nil {
		return nil, "", err
	}
	if argBool(args, "report_only") {
		report, err := usecase.AnalyzeGradleImport(source)
		if err != nil {
			return nil, "", err
		}
		return map[string]interface{}{
			"source":      s.workspace.rel(source),
			"packageName": report.Project.PackageName,
			keyType:       string(report.Project.Type),
			"version":     report.Project.Version,
			"minSdk":      report.Project.MinSDK,
			"targetSdk":   report.Project.TargetSDK,
			"unsupported": report.Unsupported,
			"importable":  len(report.Unsupported) == 0,
		}, "", nil
	}
	name := argString(args, keyName)
	outArg := argString(args, "out")
	var outDir string
	if outArg != "" {
		outDir, err = s.workspace.resolve(outArg)
		if err != nil {
			return nil, "", err
		}
	} else {
		base := name
		if base == "" {
			base = filepath.Base(source)
		}
		outDir = filepath.Join(s.workspace.root, base)
	}
	if outDir == source || strings.HasPrefix(outDir, source+string(os.PathSeparator)) {
		return nil, "", fmt.Errorf("out must not be the Gradle source folder or inside it")
	}
	created, err := usecase.ImportGradle(source, outDir, name)
	if err != nil {
		return nil, "", err
	}
	project, err := s.deps.ProjRepo.Load(ctx, created)
	if err != nil {
		return nil, "", err
	}
	password := keystorePasswordFromEnv()
	defaultPassword := false
	if password == "" {
		password = "test123"
		defaultPassword = true
	}
	createUC := usecase.NewCreateProjectUseCase(s.deps.Config, s.deps.ProjRepo, s.deps.TmplRepo)
	if err := createUC.GenerateProjectKeystore(ctx, project, created, password); err != nil {
		return nil, "", fmt.Errorf("project imported at %s, but the signing key could not be created: %w", s.workspace.rel(created), err)
	}
	if err := s.deps.ProjRepo.Save(ctx, project, created); err != nil {
		return nil, "", err
	}
	result := map[string]interface{}{
		"source":      s.workspace.rel(source),
		"path":        s.workspace.rel(created),
		keyName:       project.Name,
		"packageName": project.PackageName,
		"nextSteps":   []string{"build_app with project \"" + s.workspace.rel(created) + "\""},
	}
	if defaultPassword {
		result["warning"] = "No TAMK_KEYSTORE_PASSWORD in the server environment: the signing key uses the well-known default password. Set the variable and recreate the key before publishing anything."
	}
	return result, "", nil
}

func toolLockProject(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	projPath, _, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	path, err := s.deps.Build.LockProject(ctx, projPath)
	if err != nil {
		return nil, "", err
	}
	return map[string]interface{}{
		keyProject: s.workspace.rel(projPath),
		"lockfile": s.workspace.rel(path),
	}, "", nil
}

func toolCheckLock(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	projPath, _, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	if err := s.deps.Build.CheckLock(ctx, projPath); err != nil {
		return nil, "", err
	}
	return map[string]interface{}{
		keyProject: s.workspace.rel(projPath),
		"ok":       true,
	}, "", nil
}

func toolListLibraries(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	catalog, err := usecase.NewLibraryManager(s.deps.Config).Catalog()
	if err != nil {
		return nil, "", err
	}
	return map[string]interface{}{"libraries": catalog}, "", nil
}

// imageToolResult carries a PNG beside the structured result;
// the server turns it into MCP image content so the agent can
// show the preview to the user.
type imageToolResult struct {
	Structured interface{}
	PNG        []byte
}

const maxPreviewImageBytes = 4 << 20

func toolListPreviews(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	path, _, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	catalog, err := usecase.ListPreviews(path)
	if err != nil {
		return nil, "", err
	}
	return catalog, "", nil
}

func toolPreviewApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	path, _, err := s.resolveProject(argString(args, keyProject))
	if err != nil {
		return nil, "", err
	}
	output := ""
	if raw := argString(args, "output"); raw != "" {
		output, err = s.workspace.resolve(raw)
		if err != nil {
			return nil, "", err
		}
	}
	result, err := usecase.RenderPreview(ctx, usecase.PreviewOptions{
		ProjectPath:  path,
		OutputPath:   output,
		Width:        argInt(args, "width", 0),
		Height:       argInt(args, "height", 0),
		Theme:        argString(args, "theme"),
		Screen:       argString(args, "screen"),
		AllowNetwork: argBool(args, "allow_network"),
		Faithful:     argBool(args, "faithful"),
	})
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(result.Path) // #nosec G304 -- preview output inside the workspace
	if err != nil {
		return nil, "", err
	}
	result.Path = s.workspace.rel(result.Path)
	if len(data) > maxPreviewImageBytes {
		result.Warnings = append(result.Warnings, "PNG is larger than the inline image limit; it was written to the workspace path but not attached")
		return result, "", nil
	}
	text := fmt.Sprintf("Preview of %s (%s screen, %s fidelity via %s) at %s. Show the attached PNG to the user.", result.Project, result.Screen, result.Fidelity, result.Engine, result.Path)
	return imageToolResult{Structured: result, PNG: data}, text, nil
}

func toolScanApp(s *Server, ctx context.Context, args map[string]interface{}) (interface{}, string, error) {
	path, err := s.workspace.resolve(argString(args, "path"))
	if err != nil {
		return nil, "", err
	}
	// Deep-scan scratch stays inside the workspace boundary.
	workDir := filepath.Join(s.workspace.root, ".tamk", "mcp-scan")
	if err := os.MkdirAll(workDir, 0o750); err != nil {
		return nil, "", err
	}
	report, err := usecase.ScanPackage(ctx, s.deps.Config, s.deps.ToolMgr, path, usecase.ScanOptions{
		Deep:    argBool(args, "deep"),
		WorkDir: workDir,
	})
	if err != nil {
		return nil, "", err
	}
	return report, "", nil
}
