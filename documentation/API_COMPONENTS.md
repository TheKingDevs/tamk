# 📋 API Components — Complete Reference

> **Version:** 1.0.0 — Technical reference for packages, templates, and utilities of T.A.M.K.

---

## Index

- [1. Go Packages](#1-go-packages)
- [2. Templates](#2-templates)
- [3. Placeholders](#3-placeholders)
- [4. Utilities](#4-utilities)
- [5. Types and Constants](#5-types-and-constants)

---

## 1. Go Packages

### `cmd/tamk/main.go` — Entry Point

| Function | Cobra Command | Description |
| :--- | :--- | :--- |
| `main()` | — | Initializes config, repositories, use cases; executes root cobra command |

### `internal/delivery/cli/root.go` — Cobra Root + Wiring

| Function | Command | Description |
| :--- | :--- | :--- |
| `NewRootCmd()` | — | Creates root cobra command with all subcommands wired |
| `newCreateCmd(uc)` | `create` | Instantiates `CreateProjectUseCase` interactive |
| `newBuildCmd(uc, repo)` | `build` | Instantiates `BuildProjectUseCase` with password prompt |
| `newDevCmd(uc, repo, cfg)` | `dev` | Starts `DevModeUseCase` for HMR |
| `newSetupCmd(uc)` | `setup` | Executes `SetupEnvironmentUseCase` |
| `newRunCmd()` | `run` | Kotlin/Java snippet and console-project runner (`RunUseCase`) |
| `newInstallCmd(projRepo)` | `install` | APK installer via HTTP server + QR code |
| `newUpdateCmd(uc)` | `update` | Executes `UpdateUseCase.Check()` |
| `newShellCmd(cfg, createUC, buildUC, devUC, setupUC, updateUC, projRepo)` | `shell` | Interactive development REPL |
| `newVersionCmd()` | `version` | Displays version + environment info |

### `internal/usecase/project_create.go`

```go
type CreateProjectUseCase struct { /* ... */ }
func NewCreateProjectUseCase(cfg, projRepo, tmplRepo) *CreateProjectUseCase
func (uc *CreateProjectUseCase) Execute(input CreateProjectInput) (*CreateProjectOutput, error)
```

| Field/Method | Type | Description |
| :--- | :--- | :--- |
| `CreateProjectInput.Name` | `string` | Sanitized project name |
| `CreateProjectInput.Version` | `string` | SEMVER version |
| `CreateProjectInput.Company` | `string` | Company identifier |
| `CreateProjectInput.Password` | `string` | Keystore password |
| `CreateProjectInput.WebURL` | `string` | URL for external WebApp mode |
| `CreateProjectInput.WebMode` | `WebContentMode` | Internal vs External |

### `internal/usecase/project_build.go`

```go
type BuildProjectUseCase struct { /* ... */ }
func NewBuildProjectUseCase(cfg, buildRepo, projRepo) *BuildProjectUseCase
func (uc *BuildProjectUseCase) FullBuild(ctx context.Context, input BuildInput) (*entity.BuildResult, error)
func (uc *BuildProjectUseCase) AssetsOnlyBuild(ctx context.Context, input BuildInput) (*entity.BuildResult, error)
```

### `internal/usecase/development.go`

```go
type DevModeUseCase struct { /* ... */ }
func NewDevModeUseCase(cfg, buildUC, projRepo) *DevModeUseCase
func (uc *DevModeUseCase) Start(ctx context.Context, projectPath, password string) error
func (uc *DevModeUseCase) Stop(ctx context.Context)
```

*(Watch extensions and ignore patterns are defined in `pkg/watcher/watcher.go`)*

### `internal/usecase/environment_setup.go`

```go
type SetupEnvironmentUseCase struct { /* ... */ }
func NewSetupEnvironmentUseCase(cfg) *SetupEnvironmentUseCase
func (uc *SetupEnvironmentUseCase) Execute(ctx context.Context) error
```

The base `android.jar` ships embedded in the binary and lives in
exactly one managed copy, `tools/{os}/android.jar` under the state
root; setup extracts it and downloads no platform archive.
`TAMK_SDK_PATH` (or a jar under an explicit `TAMK_DEV_DIR`)
overrides it and is never written to.

### `internal/usecase/update.go`

```go
type UpdateUseCase struct { /* ... */ }
func NewUpdateUseCase(cfg, updateRepo) *UpdateUseCase
func (uc *UpdateUseCase) Check(ctx context.Context) (*entity.UpdateInfo, error)
func (uc *UpdateUseCase) ShouldAutoInstall(info *entity.UpdateInfo) bool
func (uc *UpdateUseCase) ShouldPrompt(info *entity.UpdateInfo) bool
func (uc *UpdateUseCase) PrintUpdateInfo(info *entity.UpdateInfo)
```

### `internal/usecase/install.go`

```go
type InstallUseCase struct { /* ... */ }
func NewInstallUseCase() *InstallUseCase
func (uc *InstallUseCase) Serve(ctx context.Context, projectPath string, port int) (*InstallOutput, error)
func (uc *InstallUseCase) FindAPK(projectPath string) (string, error)
func (uc *InstallUseCase) FindAPKs(projectPath string) []string
```

### `internal/usecase/zip.go`

```go
func zipDir(source, target string) error  // Archive helper (zipDir)
```

### `internal/repository/filesystem/project_repository.go`

| Method | Description |
| :--- | :--- |
| `Exists(ctx, path) bool` | Check if tamk.config exists |
| `Load(ctx, path) (*entity.Project, error)` | Read and parse tamk.config |
| `Save(ctx, project, path) error` | Write tamk.config |

### `internal/repository/filesystem/build_repository.go`

| Method | Description |
| :--- | :--- |
| `CalculateProjectHash(ctx, projectPath) (string, error)` | SHA-256 recursive source hash |
| `LoadCache(ctx, projectPath) (*entity.BuildCache, error)` | Read `.build_cache` |
| `SaveCache(ctx, projectPath, cache) error` | Write `.build_cache` |
| `MustRecompile(ctx, projectPath, currentHash) (bool, error)` | Compare hash vs `.build_cache` |

The build pipeline itself (aapt2, kotlinc/javac, R8/D8, packaging
with Go `archive/zip`, zipalign, apksigner with
`--ks-pass env:TAMK_KS_PASS`) lives in
`internal/usecase/project_build.go`, not in the repository.

### `internal/repository/filesystem/template_repository.go`

| Method | Description |
| :--- | :--- |
| `LoadTemplateForType(ctx, projectType, name) (string, error)` | Load a `.tmpl` (override, then embedded) |
| `ApplyPlaceholdersFor(destPath, content, placeholders) string` | Apply replacements with per-destination escaping |
| `WriteTemplate(ctx, projectPath, destPath, content) error` | Write the rendered file |
| `GetMappings(ctx, projectType, isInternal) ([]entity.TemplateMapping, error)` | Starter mappings for a type |
| `GetMappingsForLanguage(ctx, projectType, isInternal, language)` | Language-aware mappings |
| `GetNamedTemplateMappings(ctx, template, isInternal)` | Named-template mappings (simple/counter/tasker/webLab) |

### `internal/config/config.go`

```go
var Version = "1.0.0" // injected at build time via -ldflags -X

type Config struct {
    Version         string
    Env             Environment // "termux" | "debian" | "ubuntu" | "arch" | "fedora" | "unknown"
    TAMKHome        string      // State root ($TAMK_HOME or $HOME/.tamk)
    DevDir          string      // development/ (debug keystore only)
    DevDirExplicit  bool
    ToolsDir        string      // tools/{os}/
    SDKPath         string      // tools/{os}/android.jar (one managed copy, embedded)
    SDKPathExplicit bool
    Keystore        string      // development/secret/debug.keystore
    ProjectDir      string      // Project base directory
}

func New() *Config
func Get() *Config // singleton for CLI entry points
func DisplayVersion() string
func (c *Config) GetProjectDir(name string) string
func (c *Config) IsTermux() bool
func (c *Config) DetectPackageName(company, name string) string
func SecurePath(base string, parts ...string) string
func DisplayPath(path string) string
func HomeDir() string
```

---

## 2. Templates

### WebApp (`internal/bundled/templates/webapp/`, embedded)

| Template | Destination | Purpose |
| :--- | :--- | :--- |
| `AndroidManifest.xml.tmpl` | `AndroidManifest.xml` | Permissions, activities, theme |
| `MainActivity.kt.tmpl` | `src/.../MainActivity.kt` | WebView + BroadcastReceiver |
| (injected inline) | injected in dev mode | HMR WebSocket client bridge |
| `index.html.tmpl` | `src/main/assets/index.html` | Landing page (internal) |
| `css/styles.css.tmpl` | `src/main/assets/css/styles.css` | Global styles (internal) |
| `js/app.js.tmpl` | `src/main/assets/js/app.js` | Main JS (internal) |
| `strings.xml.tmpl` | `res/values/strings.xml` | Resource strings |
| `styles.xml.tmpl` | `res/values/styles.xml` | Material theme |
| `icon.xml.tmpl` | `res/drawable/` (generated launcher icons) | Vector icon |
| `network_security_config.xml.tmpl` | `res/xml/network_security_config.xml` | Network traffic config |
| `gitignore_root.tmpl` | `.gitignore` | Project root |
| `gitignore_assets.tmpl` | `src/main/assets/.gitignore` | Assets (internal) |

### UI APK (`internal/bundled/templates/ui_apk/`, embedded)

| Template | Destination | Purpose |
| :--- | :--- | :--- |
| `AndroidManifest.xml.tmpl` | `AndroidManifest.xml` | Standard manifest |
| `MainActivity.kt.tmpl` | `src/.../MainActivity.kt` | Button Activity |
| `activity_main.xml.tmpl` | `res/layout/activity_main.xml` | XML layout |
| `strings.xml.tmpl` | `res/values/strings.xml` | Strings |
| `styles.xml.tmpl` | `res/values/styles.xml` | Theme |
| `icon.xml.tmpl` | `res/drawable/` (generated launcher icons) | Icon |

### Console (`internal/bundled/templates/console/`, embedded)

| Template | Destination | Purpose |
| :--- | :--- | :--- |
| `Main.kt.tmpl` | `src/Main.kt` | Console entry point |

---

## 3. Placeholders

| Placeholder | Usage | Example |
| :--- | :--- | :--- |
| `{{NAME}}` | All | `MeuApp` |
| `{{PACKAGE}}` | WebApp, UI APK | `com.company.meuapp` |
| `{{VERSION}}` | All | `1.0.0` |
| `{{COMPANY}}` | All | `JoaoSilva` |
| `{{WEB_URL}}` | WebApp | `https://appassets.invalid/index.html` (internal) or the remote URL (external) |
| `{{DEV_MODE}}` | WebApp | `false` |
| `{{MIN_SDK}}` | WebApp | `24` (`config.DefaultMinSDK`) |
| `{{TARGET_SDK}}` | WebApp | `36` (`config.DefaultTargetSDK`) |
| `{{TAMK_VERSION}}` | WebApp | `1.0.0` |
| `{{DEV_PORT}}` | dev_bridge.js | `8765` |

---

## 4. Utilities

### Logger (`pkg/logger/logger.go`)

```go
// Custom slog levels
type Level slog.Level

const (
    LevelDebug   Level = Level(slog.LevelDebug) // -4
    LevelInfo    Level = Level(slog.LevelInfo)  // 0
    LevelStep    Level = Level(slog.Level(2))
    LevelSuccess Level = Level(slog.Level(3))
    LevelWarn    Level = Level(slog.LevelWarn)  // 4
    LevelError   Level = Level(slog.LevelError) // 8
)

func Init(verbose bool)
func Debug(msg string, args ...any)
func Info(msg string, args ...any)
func Step(msg string, args ...any)
func Success(msg string, args ...any)
func Warn(msg string, args ...any)
func Error(msg string, args ...any)
```

### File Watcher (`pkg/watcher/watcher.go`)

```go
type FileChangeHandler func(path string)
type ExtSet map[string]bool

type Watcher struct { /* ... */ }

var WatchExtensions = ExtSet{".html": true, ".css": true, ".js": true, ".json": true, ".png": true, ".jpg": true, ".jpeg": true, ".svg": true, ".webp": true, ".xml": true, ".kt": true, ".java": true, ".config": true}
var IgnoreDirs = map[string]bool{".git": true, "node_modules": true, "secret": true, ".idea": true}

func New(handler FileChangeHandler, debounce time.Duration) *Watcher
func (w *Watcher) Start(path string) error
func (w *Watcher) Stop() error
func (w *Watcher) IsRunning() bool
```

*(Template engine is in `internal/repository/filesystem/template_repository.go`)*

*(Update logic is in `internal/usecase/update.go` and `internal/repository/update_repository.go`)*

---

## 5. Types and Constants

### Config (`tamk.config` — project file)

```
type=webapp|ui_apk|console
name=ProjectName
version=1.0.0
company=CompanyName
package=com.company.name
web_url=https://appassets.invalid/index.html  # internal WebApp origin
created_with=1.0.0
```

### CLI Exit Codes

| Code | Meaning |
| :--- | :--- |
| 0 | Success |
| 1 | Generic error |
| 130 | Cancelled (Ctrl+C) |

### Supported File Extensions

| Context | Extensions |
| :--- | :--- |
| File Watcher | `.html`, `.css`, `.js`, `.json`, `.png`, `.jpg`, `.jpeg`, `.svg`, `.webp`, `.xml`, `.kt`, `.java`, `.config` |
| Build hash | Everything in `src/`, `res/`, `AndroidManifest.xml` |

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Reference Documentation</sub>
</div>
