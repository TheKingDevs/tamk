# T.A.M.K — Agent Instructions

**T.A.M.K (Toolkit for Android Management and Compilation)** v1.0.0 — the K in tamk is a wildcard letter standing for the C in Compilation — Professional automation framework for native Android app development directly in Termux. Built with Go and Kotlin.

## DYNAMIC INDEX

1. [Overview & Philosophy](#overview--philosophy)
2. [Architecture & Data Flow](#architecture--data-flow)
3. [Project Structure](#project-structure)
4. [CLI Reference](#cli-reference)
5. [Project Types & Creation](#project-types--creation)
6. [Template System](#template-system)
7. [Build Pipeline](#build-pipeline)
8. [Dev Mode & HMR](#dev-mode--hmr)
9. [Clean Architecture Layers](#clean-architecture-layers)
10. [Update System](#update-system)
11. [Banner & UI Utilities](#banner--ui-utilities)
12. [Utility Modules](#utility-modules)
13. [Documentation Reference](#documentation-reference)
14. [Security & Stability](#security--stability)
15. [Agent Best Practices](#agent-best-practices)
16. [Critical Notes](#critical-notes)

---

## OVERVIEW & PHILOSOPHY

The project abandons rigid code generation in favor of a **template-oriented architecture** with **factory pattern** for project types, implemented in **Go with Clean Architecture v4** enforcing `internal/` package boundaries.

- **Clean Architecture:** Dependency Rule enforced — domain → usecase → repository → delivery. Inner layers never import outer layers.
- **Modularity:** Each project type (UI, Console, WebApp) is isolated in its own domain entity with use case orchestration.
- **Template Engine:** Code generation via `.tmpl` files with placeholder injection (`{{NAME}}`, `{{PACKAGE}}`, etc.) in `internal/repository/filesystem/template_repository.go`.
- **Tech Stack:** Go 1.26+ (core automation), Kotlin/Java (Android templates; Java is a first-class project language, see documentation/JAVA.md), OpenJDK 21, Android SDK tools.
- **HMR System:** Hot Module Replacement for real-time WebApp development with inline JS bridge + file watcher.
- **Update System:** Manual `tamk update` via the GitHub API with priority levels; only CRITICAL installs without asking, every other level prompts, and no command checks for updates at startup.
- **Build Pipeline:** `go build ./cmd/tamk` → `bin/tamk` binary.
- **Philosophy:** "Code for humans: simple, readable, and decoupled."
- **Target:** Developers seeking hardware independence for Android development.

---

## ARCHITECTURE & DATA FLOW

### Dependency Rule (Clean Architecture v4)

```
+--------------------------------------------------+
|                   delivery/cli/                   |  Cobra commands, CLI handlers
+--------------------------------------------------+
|                   usecase/                        |  Business logic, orchestration
+--------------------------------------------------+
|              repository/filesystem/               |  Data access, file I/O
|                  repository/                      |  Remote (GitHub API)
+--------------------------------------------------+
|     domain/entity/    domain/valueobject/         |  Core types, validation
|     domain/repository/                           |  Interface contracts
+--------------------------------------------------+
|              pkg/ (shared utilities)              |  Logger, errors, watcher, qrcode
+--------------------------------------------------+
|          internal/config/                         |  Central configuration
+--------------------------------------------------+
```

### Entry Point Sequence

```
User Input → cmd/tamk/main.go → cobra.Command → delivery/cli/ → usecase → repository → File System
```

### Component Map

```
cmd/tamk/main.go
└── internal/delivery/cli/root.go       # Cobra root command, dependency wiring
    ├── create                          # CreateProjectUseCase
    ├── build                           # BuildProjectUseCase
    ├── dev                             # DevModeUseCase
    ├── setup                           # SetupEnvironmentUseCase
    ├── run                             # RunUseCase
    ├── install                         # InstallUseCase
    ├── update                          # UpdateUseCase
    ├── version                         # Config display
    └── shell                           # Interactive REPL
├── internal/usecase/
│   ├── project_create.go           # Project creation wizard logic
│   ├── project_build.go            # Full + incremental APK build
│   ├── development.go              # HMR dev mode
│   ├── environment_setup.go        # SDK setup
│   ├── install.go                  # HTTP server + QR install
│   ├── update.go                   # Update logic
│   ├── library_manager.go          # Library download & management
│   ├── run.go                      # Native Kotlin execution
│   ├── hmr_server.go               # WebSocket server for HMR
│   ├── apk_finder.go               # APK discovery helpers
│   ├── hardening.go               # Release hardening: R8 rules, manifest policy, signature guard
│   ├── dex_strip.go               # DEX debug-info stripping
│   └── zip.go                      # Archive helper (zipDir)
├── internal/domain/
│   ├── entity/                        # Project, Build, Template, Update
│   ├── valueobject/                   # ProjectName, Version, PackageName
│   └── repository/                    # Interface contracts (ports)
├── internal/bundled/
│   ├── bundled.go                    # Embedded templates + catalog (leaf package)
│   ├── libraries.json                # Library catalog (embedded)
│   └── templates/                    # 94 .tmpl files + 60 launcher icon PNGs (embedded)
├── internal/config/
│   └── config.go                     # Version, SDK, env, paths
├── internal/repository/
│   ├── filesystem/                    # ProjectRepo, TemplateRepo, BuildRepo
│   └── update_repository.go           # Remote GitHub API
├── internal/tools/
│   ├── manager.go                     # ToolManager interface
│   ├── system.go                      # System tools (Linux/macOS/Android)
│   └── embedded.go                    # Embedded tools (Windows)
└── pkg/
    ├── logger/logger.go               # Structured slog-based logger with ANSI colors
    ├── errors/errors.go               # Domain error types
    ├── watcher/watcher.go             # fsnotify-based file watcher
    └── qrcode/qrcode.go               # QR code terminal renderer
```

### Data Flow Diagram

```mermaid
graph TD
    CLI[cmd/tamk/main.go cobra] -->|create| CUC[CreateProjectUseCase]
    CLI -->|build| BUC[BuildProjectUseCase]
    CLI -->|dev| DUC[DevModeUseCase]
    CLI -->|setup| SUC[SetupEnvironmentUseCase]
    CLI -->|run| RC[RunUseCase]
    CLI -->|install| IC[InstallUseCase]
    CLI -->|update| UUC[UpdateUseCase]
    CLI -->|version| CFG[Config]
    CLI -->|shell| SH[Shell REPL]

    CUC --> PR[ProjectRepository]
    CUC --> TR[TemplateRepository]
    BUC --> BR[BuildRepository]
    BUC --> PR
    DUC --> BUC
    DUC --> PR
    UUC --> UR[UpdateRepository]

    PR & TR & BR --> FS[(File System)]
    UR -->|GitHub API| REL([Releases])

    DUC --> FW[File Watcher]
    DUC --> PV[Loopback preview + websocket]
```

---

## PROJECT STRUCTURE

```
tamk/
├── cmd/tamk/main.go                 # Go entry point
├── internal/                        # Clean Architecture layers
│   ├── delivery/
│   │   ├── cli/root.go              # Cobra root + subcommands
│   │   ├── cli/wizard.go            # Interactive wizard
│   │   ├── cli/shell.go             # Interactive REPL
│   ├── usecase/                     # Business logic
│   │   ├── project_create.go        # Project creation orchestration
│   │   ├── project_build.go         # Full + incremental APK build
│   │   ├── development.go           # HMR dev mode
│   │   ├── environment_setup.go     # SDK setup
│   │   ├── install.go               # HTTP server + QR install
│   │   ├── update.go                # Update logic
│   │   ├── library_manager.go       # Library download & management
│   │   ├── run.go                   # Native Kotlin execution
│   │   ├── hmr_server.go            # WebSocket server for HMR
│   │   ├── apk_finder.go            # APK discovery helpers
│   │   ├── hardening.go               # Release hardening rules/manifest/guard
│   │   └── zip.go                   # Archive helper (zipDir)
│   ├── domain/
│   │   ├── entity/                  # Core domain types
│   │   │   ├── project.go           # Project, ProjectType, WebContentMode
│   │   │   ├── build.go             # BuildResult, build state
│   │   │   ├── template.go          # Template definition
│   │   │   └── update.go            # VersionInfo, UpdateLevel
│   │   ├── valueobject/             # Value objects with validation
│   │   │   ├── project_name.go      # Sanitized project name
│   │   │   ├── version.go           # SEMVER validation
│   │   │   ├── package_name.go      # Android package format
│   │   │   └── errors.go            # Value object validation errors
│   │   └── repository/              # Interface contracts
│   │       ├── project_repository.go
│   │       ├── build_repository.go
│   │       ├── template_repository.go
│   │       └── update_repository.go
│   ├── repository/
│   │   ├── filesystem/
│   │   │   ├── project_repository.go # Project CRUD on disk
│   │   │   ├── build_repository.go   # Build cache, hash calculation, path sanitization
│   │   │   └── template_repository.go # Template loading + rendering
│   │   └── update_repository.go      # GitHub API client
│   ├── tools/                       # Platform-specific tool resolution
│   │   ├── manager.go               # ToolManager interface + New() factory
│   │   ├── system.go                # System tools (Linux/macOS/Android)
│   │   ├── embedded.go              # Embedded tools (Windows, go:embed)
│   │   ├── system_stub.go           # Windows stub for system tools
│   │   ├── embedded_stub.go         # Non-Windows stub for embedded tools
│   │   └── sdk_embed.go             # go:embed for android.jar
│   ├── bundled/                      # Embedded assets (go:embed, leaf package)
│   │   ├── bundled.go                # Template/catalog access + override precedence
│   │   ├── libraries.json            # Library catalog (embedded)
│   │   └── templates/                # .tmpl files per project type (embedded)
│   └── config/                       # Internal config (config.go, env detection)
├── pkg/                             # Shared utilities
│   ├── logger/logger.go             # Structured slog-based logger with ANSI colors
│   ├── errors/errors.go             # Domain error types
│   ├── watcher/watcher.go           # fsnotify-based file watcher
│   └── qrcode/qrcode.go            # QR code terminal renderer
├── scripts/                         # Platform-specific installers
│   ├── install-termux.sh            # Termux installer
│   ├── install-linux.sh             # Multi-distro Linux installer
│   ├── install-macos.sh             # macOS installer
│   ├── install-windows.bat          # Windows installer
├── setup-install.sh                 # Auto-detect + redirect installer
├── assets/
│   ├── assets.go                     # Embeds logo.ascii (leaf package)
│   ├── logo.ascii                    # Logo art: full + compact variants
│   └── images/logo.png
├── PRD/                             # Product requirements docs
├── documentation/                   # 30 markdown docs + VERSIONING.txt
├── .githooks/                       # Git hooks (pre-commit: fmt, vet, tests, bench)
├── .agents/
│   └── hooks/                       # Agent lifecycle hooks (work-finished)
├── go.mod                           # Go module definition
├── go.sum                           # Go module checksum
├── Makefile                         # Build, test, lint targets
├── Dockerfile                       # Containerized build environment
└── .golangci.yml                    # Linter configuration
```

---

## CLI REFERENCE

### All Commands

| Command | Handler Layer | Description |
| :--- | :--- | :--- |
| `tamk version` | `newVersionCmd` | Show version + environment info |
| `tamk create` | `newCreateCmd` | Create project (wizard or flags) |
| `tamk build [-p <project>]` | `newBuildCmd` | Full APK build (compile + sign + align); password via prompt, `TAMK_KEYSTORE_PASSWORD` or `--password` |
| `tamk dev` | `newDevCmd` | HMR development mode with live reload |
| `tamk run [ARQUIVO]` | `newRunCmd` | Execute Kotlin/Java snippet |
| `tamk install [port]` | `newInstallCmd` | Install APK: HTTP + QR page by default, or straight to a connected device (`--adb`/`--device <id|serial|host:port>`/`--method`) |
| `tamk device` | `newDeviceCmd` | Connect phone/emulator (USB, Wi-Fi pairing, emulator, LAN, same-phone); one canonical form per action: plain `device` = status, flags `--list`/`--connect` (guided two-port Wi-Fi flow)/`--remove <id>`, subcommands only where no flag form exists (`pair`, `disconnect`, `use`, `methods`); removed spellings (`list`/`status`/`connect`/`remove`) answer with the canonical form; known-device registry with stable ids (`~/.tamk/devices.json`) feeds `--device <id>` in `logs`/`install`, remembered default feeds plain `logs` and `install --adb`; optional `pair --from-connected [id]` asks a ready trusted device to enable its wireless pairing code (`adb mdns enable-code`, platform-tools 37.0.4+ canary) with capability probe, short timeout and clean fallback to manual pairing — never a first pairing, code still read on the phone |
| `tamk logs` | `newLogsCmd` | Installed app logs, app lines only by default (`--all` widens, `--device <id>`, `--method`, `--source file`) |
| `tamk setup` | `newSetupCmd` | Download build tools, extract embedded android.jar, generate debug keystore; `--scan-tools` instead provisions only the optional pinned deep-scan tools (jadx 1.5.7 + apktool 3.0.3, ~90 MB, SHA-256 verified, atomic install under `$TAMK_HOME/tools/scan/`, jars run through the resolved JDK with no shell wrapper; `--force` re-downloads, healthy copies download nothing); the default setup and scans never download them |
| `tamk update` | `newUpdateCmd` | Check and install updates |
| `tamk shell` | `newShellCmd` | Interactive shell delegating to the same CLI commands (create/build/dev/install/logs/device/libs/templates/doctor/lock/lint/test/analyze/preview/scan/launch/export/import/ci/ota/template/setup/run) plus setup/update/run/version and cd/pwd/history/help; `help <topic>` accepts hyphen form (`help device-use`) like the CLI |
| `tamk libs` | `newLibsCmd` | Manage Android libraries |
| `tamk doctor [--json] [-p <project>]` | `newDoctorCmd` | Read-only machine/project diagnosis (tools, versions, disk, memory, devices); never provisions; non-zero exit on failure. Must use the pure `Inspect` tool API, never a resolver that downloads/extracts/repairs |
| `tamk lock [--check]` / `tamk build --locked --report-json --profile <name>` | `newLockCmd`/`newBuildCmd` | `tamk.lock.json` SHA-256 pins + `.tamk/build-report.json`; profiles in `tamk.config` (development/staging/production + built-in debug/release, unknown fields refused) |
| `tamk lint` / `tamk test` / `tamk analyze <apk|aab>` | `newLintCmd`/`newTestCmd`/`newAnalyzeCmd` | Tamk's own lint rules (not Android Lint), JUnit 5 JVM tests, package inspection; all `--json` schemaVersion 1 |
| `tamk preview [-p <project>]` | `newPreviewCmd` | PNG preview without installing: one plan shared by `--list`/`list_previews` and generation probes the environment (Chromium via PATH/`TAMK_CHROME`, Android CLI via PATH/`TAMK_ANDROID_CLI`) and reports the fidelity generation delivers here — faithful screenshot/render when the engine is installed, labeled approximate wireframe otherwise (internal WebApp falls back to a static HTML wireframe, external WebApp without a browser is `unavailable`, never invented); `--faithful` refuses the wireframe naming setup; source-hash cache in `.tamk/preview-cache`, degraded results never cached under a faithful key |
| `tamk scan <apk|aab> [--deep]` | `newScanCmd` | Security audit: exported components, permissions, deep links, signature, DEX indicators, redacted secrets, endpoints, obfuscation, tamk guard; severity/confidence separate, ordered correction plan; `--deep` runs jadx/apktool when installed (precedence: explicit, `TAMK_JADX`/`TAMK_APKTOOL`, managed pinned copy, PATH; origin reported), reports skipped naming `tamk setup --scan-tools` when absent; never executes package code or uploads it |
| `tamk launch` | `newLaunchCmd` | Build + install + open + logs in one command; device resolved before password/build |
| `tamk export` / `tamk import <gradle>` | `newExportCmd`/`newImportCmd` | Gradle bridge; import never executes Gradle, refuses unsupported constructs by name |
| `tamk ci generate [--play-internal]` | `newCICmd` | Generated GitHub Actions for the project; Play job experimental, never executed by tamk |
| `tamk ota keygen|pack|verify` | `newOTACmd` | Signed OTA for internal WebApp assets only |
| `tamk template keygen|pack|install|list` | `newTemplateCmd` | Signed community templates, TOFU fingerprint pin, no registry; create via `--template author/name@version` |
| `tamk templates` | `newTemplatesCmd` | List the named templates (simple, counter, tasker, webLab) with default app name, type and description; same list as `tamk create --list-templates` |
| `tamk completion bash\|fish\|powershell\|zsh` | Cobra built-in | Generate the shell autocompletion script for the named shell |
| `tamk mcp [--workspace <dir>]` | `newMCPCmd` | MCP (Model Context Protocol) stdio server for AI clients, `internal/delivery/mcp`: revision 2026-07-28 stateless + legacy initialize handshake, 21 typed tools over the same use cases (including preview_app returning PNG image content and scan_app), confined to the workspace root after symlink resolution, password only from `TAMK_KEYSTORE_PASSWORD`, no pairing code, stdout JSON-RPC only; deliberately not in the shell. See documentation/MCP.md |

### Create Flags (Non-Interactive)

| Flag | Description | Example |
| :--- | :--- | :--- |
| `-n, --name` | Project name | `-n MeuApp` |
| `-t, --type` | Project type: `ui_apk`, `webapp`, `console` | `-t webapp` |
| `-v, --version` | Version (SEMVER) | `-v 1.0.0` |
| `-c, --company` | Company responsible (package `com.<company>.<project>`); `--author` is a deprecated alias | `-c acme` |
| `--url` | WebApp URL | `--url https://example.com` |
| `--web-mode` | Web content mode: `internal`, `external` | `--web-mode external` |
| `--framework` | UI framework: `xml`, `compose` | `--framework compose` |
| `--icon` | External WebApp icon: `default`, `site` (favicon), `local` | `--icon site` |
| `--icon-file` | Local icon image for `--icon local` (PNG/JPEG/WebP/ICO) | `--icon-file logo.png` |
| `--template` | Named template: `simple`, `counter`, `tasker`, `webLab` (case-insensitive), or installed community `author/name@version`; implies type/framework/language and the default name | `--template tasker` |
| `--language` | Primary source language: `kotlin`, `java`, `mixed` (implied by `--template`; Compose/WebApp java is recorded as mixed) | `--language java` |
| `--auth-return-url` | External WebApp sign-in return link (deep link or https app link) for Custom Tab sign-in | `--auth-return-url myapp://auth/callback` |
| `--list-templates` | List the named templates and exit | `--list-templates` |

### Libs Commands

| Command | Description |
| :--- | :--- |
| `tamk libs list` | List available libraries by category |
| `tamk libs install <artifact>` | Install library + dependencies |
| `tamk libs remove <artifact>` | Remove installed library |
| `tamk libs installed` | List installed libraries |
| `tamk libs classpath` | Show library classpath |

### Available Libraries

| Category | Libraries |
| :--- | :--- |
| **Kotlin** | `kotlin-stdlib` |
| **KotlinX** | `kotlinx-coroutines-core`, `kotlinx-coroutines-android`, `kotlinx-serialization-core` |
| **Networking** | `okhttp3`, `okhttp3-logging`, `retrofit2`, `retrofit2-gson` |
| **JSON** | `gson`, `jackson-databind` |
| **Logging** | `slf4j-api`, `logback-classic` |
| **Utils** | `guava`, `apache-commons-lang3` |
| **AndroidX / Compose** | `activity-compose`, `compose-material3`, `compose-ui`, `compose-foundation`, `lifecycle-runtime-ktx`, `browser` |

20 catalog entries in total (`internal/bundled/libraries.json` is the
single source; `tamk libs list` prints the live catalog).

### Global Flags

| Flag | Description |
| :--- | :--- |
| `--password SENHA` | Keystore password (prompted if missing; no shorthand) |
| `-V, --verbose` | Debug-level logging |
| `-v, --version` | Print version (root only; `tamk version` shows environment too) |

`-p, --project <folder>` is **not global**: each project command
defines its own (`build`, `dev`, `install`, `logs`, `doctor`, `lint`,
`test`, `preview`, `launch`, `lock`, `export`, `ci generate`,
`ota ...`), always meaning the project folder by name or path,
defaulting to the current folder.
| `--guardian` / `--optimize` / `--parallel` / `--debug` / `--target` | Build-only flags, on `tamk build` (not global) |

---

## PROJECT TYPES & CREATION

### Supported Types (from `entity.ProjectType`)

| Key | Entity Constant | Description |
| :--- | :--- | :--- |
| `webapp` | `ProjectTypeWebApp` | WebView wrapping HTML/CSS/JS + remote URL support |
| `ui_apk` | `ProjectTypeUIAPK` | Native Android UI with XML layouts + Kotlin |
| `console` | `ProjectTypeConsole` | CLI Kotlin application |

### WebApp Content Modes

During `tamk create`, when selecting **WebApp**:

| Mode | Description | URL |
| :--- | :--- | :--- |
| **Internal** (1) | Static files in `src/main/assets/` | `file:///android_asset/index.html` |
| **External** (2) | Remote URL loaded in WebView | Any `http://` or `https://` URL |

### Generated Project Structure (WebApp example)

```
MyWebApp/
├── AndroidManifest.xml
├── tamk.config
├── .gitignore
├── secret/
│   └── project.keystore       # RSA 2048 signing key
├── res/
│   ├── values/strings.xml
│   ├── values/styles.xml
│   ├── drawable/                     # generated launcher icons
│   └── xml/network_security_config.xml
├── src/main/
│   ├── assets/                 # Web content goes here
│   │   ├── index.html
│   │   ├── css/styles.css
│   │   ├── js/app.js
│   │   └── .gitignore
│   └── kotlin/com/company/name/
│       └── MainActivity.kt
└── assets/cache/               # Build temp files
```

---

## TEMPLATE SYSTEM

### Location: `internal/bundled/templates/{type}/` (embedded in the binary)

Reads resolve in exactly two steps: a user override at
`$TAMK_HOME/templates/{type}/{name}` when it exists, otherwise the
embedded template. Nothing is read from the working directory or an
install tree. See `documentation/SELF_CONTAINED_BINARY.md`.

### Template Files

| Type | Templates | Placeholders |
| :--- | :--- | :--- |
| **webapp** | `AndroidManifest.xml`, `MainActivity.kt`, `index.html`, `strings.xml`, `styles.xml`, `icon.xml`, `network_security_config.xml`, `css/styles.css`, `js/app.js`, `gitignore_root`, `gitignore_assets` | `{{NAME}}`, `{{PACKAGE}}`, `{{VERSION}}`, `{{COMPANY}}`, `{{WEB_URL}}`, `{{DEV_MODE}}`, `{{MIN_SDK}}`, `{{TARGET_SDK}}`, `{{TAMK_VERSION}}`, `{{DEV_PORT}}` |
| **ui_apk** | `AndroidManifest.xml`, `MainActivity.kt`, `activity_main.xml`, `strings.xml`, `styles.xml`, `icon.xml` | `{{NAME}}`, `{{PACKAGE}}`, `{{VERSION}}`, `{{COMPANY}}` |
| **console** | `Main.kt` | `{{NAME}}`, `{{VERSION}}`, `{{COMPANY}}` |
| **security** | `GuardianBridge.kt`, `RASPSecurityModule.kt`, `CertificatePinner.kt`, `StringObfuscator.kt`, `IntegrityVerifier.kt` | `{{PACKAGE}}` |

### Template Processing Flow (in `internal/repository/filesystem/template_repository.go`)

```
1. Resolve the .tmpl via TemplateRepository (override, then embedded)
2. Apply replacements via strings.Replacer ({{PLACEHOLDER}})
3. Write to final_path in project directory
4. A missing or unreadable template is a hard error (never skipped)
```

### MainActivity.kt.tmpl Key Features (WebApp)

- A package-scoped `BroadcastReceiver` (`<package>.ACTION_REFRESH_ASSET` / `<package>.ACTION_REFRESH_ALL`) registered **not exported** on API 33+ — nothing in tamk sends those broadcasts (no ADB push/broadcast in dev mode; see documentation/HMR_SYSTEM.md), so do not document a manual `adb shell am broadcast` refresh: it does not reach the receiver
- Local pages served by the WebApp runtime from the virtual `https://appassets.invalid/` origin (decrypted in release builds), not `file:///android_asset/`
- `WebViewClient` + `WebChromeClient` with logging
- `onBackPressed()` for WebView history navigation
- Error handling with `Toast` notifications
- `onResume()` / `onPause()` lifecycle for broadcast receiver

### WebView Configuration

```kotlin
webView.settings.apply {
    javaScriptEnabled = true
    domStorageEnabled = true
    allowFileAccess = false
    allowContentAccess = false
    allowFileAccessFromFileURLs = false
    allowUniversalAccessFromFileURLs = false
    cacheMode = WebSettings.LOAD_DEFAULT
    setSupportZoom(true)
    builtInZoomControls = true
    displayZoomControls = false
}
```

---

## BUILD PIPELINE

### Full Build (`BuildProjectUseCase.FullBuild()`)

1. **Validation**: Check SDK exists, validate keystore password (min 6 chars)
2. **Hash Check**: SHA-256 of all source files via `BuildRepository.CalculateHash()`
3. **Cache Hit**: If `.build_cache` matches current hash AND APK exists on disk → skip build ("Nada mudou")
4. **AAPT2 Compile**: `aapt2 compile --dir res -o res.zip`
5. **AAPT2 Link**: `aapt2 link -I <tools/{os}/android.jar> --manifest AndroidManifest.xml -o app.apk [-A src/main/assets] res.zip --auto-add-overlay`
6. **Kotlin Compile**: `kotlinc src/main/kotlin gen/ -cp <tools/{os}/android.jar> -d obj/`
7. **D8 DEX**: `d8 --lib <tools/{os}/android.jar> --release --output . *.class`
8. **Package DEX**: the DEX (and native libraries) are written into the APK with Go `archive/zip` — there is no external `zip` dependency and no `zip -j` step
9. **Zipalign**: `zipalign -f -P 16 4 app.apk app-unsigned.apk` when native libraries are packaged (`-f -p 4` without them); a distribution build targeting API 35+ then verifies the signed APK's 16 KB entry offsets and every 64-bit library's ELF/RELRO alignment, and the AAB carries an explicit `PAGE_ALIGNMENT_16K` bundle configuration — a tool without `-P` (pre-35 build-tools) stops such a build, never silently approves it
10. **Sign**: `apksigner sign --ks keystore --ks-pass env:TAMK_KS_PASS --out <name>-<version>-release.apk app-unsigned.apk` (password via environment, never argv)
11. **Cleanup**: Remove temp files, save `.build_cache`

### Incremental Assets Build (`BuildProjectUseCase.AssetsOnlyBuild()`)

Used by HMR dev mode for fast iteration:

1. Extract the existing base APK (the last full build's `<name>-<version>-release.apk` or `-debug.apk`)
2. Remove old assets/ folder
3. Copy current `src/main/assets/` into extracted APK
4. Repackage and sign → `<name>-<version>-dev.apk` in the project folder
5. Nothing installs it: no ADB push, broadcast or auto-install exists in dev mode — install with `tamk install` (see documentation/HMR_SYSTEM.md)

### No ADB push/broadcast in dev mode

There is no asset-push method, no `adb push` of assets, no refresh
broadcast and no auto-install: `tamk dev` serves the preview on
loopback and, without a connected page, repackages the dev APK in
the project folder. `documentation/HMR_SYSTEM.md` is the truth;
keep every other doc aligned with it.

### Security Measures

- `SanitizePath()` blocks path traversal (`[;&|`$]`, `..`)
- Commands use `exec.Command()` (list-based, no shell=True equivalent)
- Passwords never in argv: apksigner reads `--ks-pass env:TAMK_KS_PASS`; logs redact secrets
- Password validated inline (min 6 chars) before build
- 10-minute timeout on full build, 5-minute on assets build

---

## DEV MODE & HMR

### Architecture (`DevModeUseCase` in `internal/usecase/development.go`)

```
DevModeUseCase
├── FileWatcher (fsnotify)        — File system monitoring
│   ├── onFileChanged             — Debounced callback (500ms)
│   └── Watch extensions: .html, .css, .js, .json, .png, .jpg, .jpeg, .svg, .webp, .xml, .kt, .java, .config
├── Preview server (loopback)     — Serves src/main/assets/ on 127.0.0.1:8765 (or a free port)
└── HMR Bridge (inline JS)       — Injected into index.html as WebSocket client
    ├── Connects to ws://localhost:8765
    ├── Handles reload, css-update messages
    └── Sends hello on connect
```

### Client-Side Bridge (injected inline by `injectDevBridge()`)

A WebSocket client is injected into `index.html` before `</body>`:

```javascript
(function() {
    var ws = new WebSocket('ws://localhost:8765');
    ws.onmessage = function(e) {
        var msg = JSON.parse(e.data);
        if (msg.type === 'reload') { location.reload(); }
        else if (msg.type === 'css-update') {
            document.querySelectorAll('link[rel="stylesheet"]').forEach(function(link) {
                link.href = link.href.split('?')[0] + '?t=' + Date.now();
            });
        }
    };
    ws.onopen = function() {
        ws.send(JSON.stringify({type: 'hello', url: window.location.href}));
    };
})();
```

### Dev Mode Lifecycle

```
Start (tamk dev):
1. Validate project is WebApp (check tamk.config via ProjectRepository);
   ui_apk/console get the command that works instead (build/run)
2. Serve the preview on loopback; no base APK is required to start —
   without one the preview still works and only the dev-APK
   repackage is unavailable
3. Inject dev bridge (inline JS into index.html, backup saved;
   nothing injected with --no-ws)
4. Start file watcher on src/main/assets/
5. Show the preview address in the log

Change detected:
1. Page connected: .css swaps the stylesheet without reload;
   .js and everything else reloads the page
2. No page connected: non-.css/.js changes repackage the dev APK
   via AssetsOnlyBuild() (password asked once at session start)

Stop (Ctrl+C):
1. Stop file watcher
2. Restore index.html from .tamk_backup (an edit made during the
   session is kept, only the bridge is removed)
```

---

## CLEAN ARCHITECTURE LAYERS

### Dependency Rule

```
domain/entity → domain/valueobject → domain/repository (interfaces)
    ↑
usecase/  (imports domain, repository interfaces)
    ↑
repository/filesystem/  (implements domain repository interfaces)
    ↑
delivery/cli/  (wires dependencies, handles CLI input)
```

### Domain Layer (`internal/domain/`)

| Package | Types | Purpose |
| :--- | :--- | :--- |
| `entity/` | `Project`, `ProjectType`, `WebContentMode`, `UIFramework`, `Language`, `BuildResult`, `BuildPhase`, `BuildTarget`, `BuildCache`, `BuildProfile`, `Template`, `TemplateMapping`, `NamedTemplate`, `UpdateInfo`, `UpdateLevel` | Core domain types with no external dependencies |
| `valueobject/` | `ProjectName`, `Version`, `PackageName`, validation errors | Immutable value objects with built-in validation |
| `repository/` | `ProjectRepository`, `BuildRepository`, `TemplateRepository`, `UpdateRepository` | Interface contracts (Go interfaces) |

### Use Case Layer (`internal/usecase/`)

| Use Case | Key Methods | Description |
| :--- | :--- | :--- |
| `CreateProjectUseCase` | `Execute(ctx, input)` | Project creation wizard, template processing |
| `BuildProjectUseCase` | `FullBuild(ctx, input)`, `AssetsOnlyBuild(ctx, input)` | APK build pipeline + incremental |
| `DevModeUseCase` | `Start(ctx, projectPath, password)`, `Stop(ctx)`, `GetStatus()` | HMR dev mode orchestrator |
| `SetupEnvironmentUseCase` | `Execute()` | Build tools + embedded android.jar + keystore generation |
| `InstallUseCase` | `Serve(ctx, projectPath, port)`, `FindAPK(projectPath)`, `FindAPKs(projectPath)` | HTTP server + QR code for APK download |
| `UpdateUseCase` | `Check(ctx)`, `Install(ctx, info)`, `ShouldAutoInstall(info)`, `ShouldPrompt(info)`, `PrintUpdateInfo(info)` | GitHub release check; only CRITICAL auto-installs, the rest prompt |
| `LibraryManager` | `ListLibraries()`, `InstallLibrary(ctx, artifact)`, `RemoveLibrary(artifact)`, `GetClasspath()`, `GetInstalledLibraries()` | Library management |
| `RunUseCase` | `Execute(ctx, filePath)` | Native Kotlin execution |
| `HMRServer` | `Start()`, `Stop()`, `OnFileChanged(path)` | WebSocket server for HMR |

### Repository Layer (`internal/repository/`)

| Repository | File | Implements |
| :--- | :--- | :--- |
| `filesystem.ProjectRepository` | `project_repository.go` | `domain/repository.ProjectRepository` |
| `filesystem.BuildRepository` | `build_repository.go` | `domain/repository.BuildRepository` |
| `filesystem.TemplateRepository` | `template_repository.go` | `domain/repository.TemplateRepository` |
| `update_repository.go` | `update_repository.go` | `domain/repository.UpdateRepository` |

### Delivery Layer (`internal/delivery/`)

| Package | File | Purpose |
| :--- | :--- | :--- |
| `cli/` | `root.go` | Cobra root command + subcommand wiring |
| `cli/` | `wizard.go` | Interactive project creation wizard |
| `cli/` | `shell.go` | Interactive development REPL |

---

## UPDATE SYSTEM

### Components

| Package | Type | Responsibility |
| :--- | :--- | :--- |
| `internal/repository/update_repository.go` | `UpdateRepository` | HTTP client for GitHub releases API + 6h cache |
| `internal/usecase/update.go` | `UpdateUseCase` | Orchestrates check, print, prompt/auto-install decision |

### Update Priority Levels

| Level | Detection | Behavior |
| :--- | :--- | :--- |
| **CRITICAL** | Keywords `critical`/`security`/`urgent` in the release notes | Auto-install without asking (inside an explicit `tamk update`) |
| **PATCH** | patch version bump | Prompt user |
| **MAJOR** | major version bump | Prompt user |
| **MINOR** | minor version bump | Prompt user |
| **OPTIONAL** | same version line, no bump | Prompt user |

The level comes from the semver difference; only the
critical/security/urgent keywords raise it to CRITICAL. There is no
update check at startup of any command — checking happens only when
the user runs `tamk update`.

### Update Methods (auto-detected)

The running executable is replaced in place with the exact release
asset for the platform (checksum-verified when the release publishes
`SHA256SUMS.txt`, staged binary run before the swap). State and
overrides under `~/.tamk` are never touched.

---

## BANNER & UI UTILITIES

### Banner (`internal/delivery/cli/`)

Banners are built in the CLI layer (`internal/delivery/cli/banner.go`) from the plain-text art in `assets/logo.ascii`, embedded by the leaf `assets/` package (single source; never read from disk at runtime, no subprocess):

- Dynamic width detection (`golang.org/x/term.GetSize()`); full art 58 cols, compact 37, plain text below — never a truncated robot
- Color by region (Android green robot, sky wordmark, gray captions) only on a real terminal; none in pipes, with `NO_COLOR`, or `TERM=dumb` (`logger.ColorEnabled()`)
- Shown by the create wizard, interactive shell, and `tamk version` on a terminal; `help` carries no art

### Color Utilities (`pkg/logger/logger.go`)

| Function/Type | Description |
| :--- | :--- |
| `slog.Level` extensions | Custom levels (Debug, Info, Step, Success, Warn, Error) |
| `logger.Init(verbose bool)` | Initialize structured logger |
| `logger.Debug(msg, args...)` | Debug-level logging |
| `logger.Info(msg, args...)` | Info-level logging |
| `logger.Success(msg, args...)` | Success-level logging |
| `logger.Warn(msg, args...)` | Warning-level logging |
| `logger.Error(msg, args...)` | Error-level logging |
| ANSI constant helpers | Terminal color codes in logger output |

### Logo Output

ASCII art logo from embedded `assets/logo.ascii`, rendered during `tamk create`, `tamk shell`, and `tamk version` (terminal only).

---

## UTILITY MODULES

### File Watcher (`pkg/watcher/watcher.go`)

| Component | Function |
| :--- | :--- |
| `Watcher` | fsnotify-based file watcher with single-timer debounced callback |
| `New(handler FileChangeHandler, debounce time.Duration)` | Create new watcher with debounce |
| `Start(watchPath string)` | Begin watching directory recursively (returns error) |
| `Stop()` | Stop watcher gracefully |
| `IsRunning()` | Check if watcher is active |
| Watch extensions | `.html`, `.css`, `.js`, `.json`, `.png`, `.jpg`, `.jpeg`, `.svg`, `.webp`, `.xml`, `.kt`, `.java`, `.config` |
| Ignore patterns | `.git`, `node_modules`, `secret`, `.idea` |

### Config (`internal/config/config.go`)

| Feature | Details |
| :--- | :--- |
| `Version` | `"1.0.0"` |
| Environment detection | Termux (`/data/data/com.termux`), Debian, Ubuntu, Arch/Manjaro, Fedora, unknown |
| Secure paths | `SecurePath()` with `filepath.Join()` + `filepath.Clean()` + prefix check |
| Path validation | Ensures all paths are under home or cwd |
| Template resolution | Embedded (`internal/bundled/`); explicit override under `$TAMK_HOME/templates/` wins; never cwd or install tree |

### QR Code (`pkg/qrcode/qrcode.go`)

| Component | Description |
| :--- | :--- |
| `PrintTerminal(url string)` | Render QR code in terminal using Unicode block chars |

### Errors (`pkg/errors/errors.go`)

| Sentinel | Description |
| :--- | :--- |
| `ErrProjectNotFound` | No project in current directory |
| `ErrKeystoreNotFound` | Keystore file not found |
| `ErrKeystoreInvalidPass` | Wrong keystore password |
| `ErrNotAWebAppProject` | Dev mode only supports WebApp |
| `ErrAPKBaseNotFound` | APK base not found (build project first) |
| `BuildError` | Structured build error with Phase field |

That is the whole sentinel set in `pkg/errors/errors.go` — do not
document sentinels that do not exist there.

---

## DOCUMENTATION REFERENCE

| File | Purpose |
| :--- | :--- |
| `ARCHITECTURE.md` | System architecture and data flow diagrams |
| `API_COMPONENTS.md` | Class and module reference |
| `DEV_GUIDE.md` | Development workflow and debugging |
| `QUICKSTART.md` | Step-by-step getting started guide |
| `STRUCTURE.md` | Complete directory tree reference |
| `WEBAPP_TEMPLATES.md` | WebApp-specific template docs |
| `CONSOLE_TEMPLATES.md` | Console template documentation |
| `HMR_SYSTEM.md` | Hot Module Replacement system (detailed) |
| `HMR_GUIDE.md` | HMR quick reference and API |
| `HMR_EXAMPLES.md` | HMR practical patterns and recipes |
| `UPDATE_SYSTEM.md` | Auto-update system with priority levels |
| `BANNER_UTILS.md` | Banner API reference |
| `INSTALLATION.md` | Multi-platform installation guide |
| `INSTALLATION_TERMUX.md` | Termux-specific installation |
| `INSTALLATION_LINUX.md` | Linux installation |
| `INSTALLATION_WINDOWS.md` | Windows installation |
| `INSTALLATION_MACOS.md` | macOS installation |
| `ANDROID_APK_INSTALL.md` | ADB/root APK installation guide |
| `FAQ.md` | Frequently asked questions |
| `CHANGELOG.md` | Version history and changes |
| `CONTRIBUTING.md` | Contribution guidelines |
| `VERSIONING.txt` | Version scheme reference |
| `GUARDIAN_SECURITY.md` | Guardian security system documentation |
| `TEMPLATES.md` | Named templates and starters |
| `JAVA.md` | Java as a first-class project language |
| `DEVICE_CONNECTION.md` | Device connection (USB, Wi-Fi pairing, emulator, LAN, same-phone) |
| `APP_LOGS.md` | Installed-app logs |
| `SECURITY_HARDENING.md` | Hardened distribution build and its honest limits |
| `DOCTOR_PROFILES_QUALITY.md` | Doctor, build profiles, lint/test/analyze quality surface |
| `MCP.md` | MCP stdio server for AI clients |
| `ANDROID_APK_INSTALL.md` | Installing APKs (QR page, ADB, root pm) |

30 markdown docs + `VERSIONING.txt` in `documentation/`.

---

## HOOKS SYSTEM

Two independent hooks systems coexist in the project:

| Directory | Trigger | Purpose | Standard |
| :--- | :--- | :--- | :--- |
| `.githooks/` | `git commit` | Code quality gates (fmt, vet, tests, bench + perf regression guard) | Git convention via `core.hooksPath` |
| `.agents/hooks/` | Agent task completion | User notification (vibrate/notify) | opencode agent lifecycle |

**Do not conflate them.** They serve different layers:
- `.githooks/pre-commit` runs on every `git commit` — enforces Go formatting, vet, tests, and benchmarks with performance regression detection.
- `.agents/hooks/work-finished` runs when an AI agent finishes a task — notifies the user.

### Setup

```bash
make setup  # Includes: git config core.hooksPath .githooks
```

---

## SECURITY & STABILITY

### Security Measures

- **Path sanitization**: All user-supplied paths are sanitized (`SanitizePath()` blocks special chars `[;&|`$]` + path traversal via `filepath.Clean()`)
- **Password handling**: Never logged and never in argv (apksigner reads `--ks-pass env:TAMK_KS_PASS`)
- **Subprocess safety**: `exec.Command()` list-based (no shell interpolation), shell=True equivalent never used
- **File permissions**: Project keystore files set to `0o600` (owner read/write only); debug keystore uses `0o644`
- **SDK validation**: The base android.jar is embedded and extracted to the one managed copy at `~/.tamk/tools/{os}/android.jar` (never downloaded; the legacy `development/sdk/` duplicate is removed only after a SHA-256 identity proof); SHA-256 also used for source change detection (build cache)
- **Keystore isolation**: Per-project keystore (`secret/project.keystore`) with debug fallback
- **Input validation**: Project names, versions, packages validated via value objects before creation

### Error Handling

- All use cases return `error` with user-friendly messages
- Verbose mode (`-V`) enables debug-level logging
- 10-minute timeout on full build, 5-minute on assets build (`context.WithTimeout`)
- Graceful cleanup of cache on build failures
- `os.RemoveAll` cleanup on project creation failures

### Common Errors

| Error | Cause | Solution |
| :--- | :--- | :--- |
| `Keystore password incorrect` | Wrong password in `--build` | Re-enter correct password |
| `aapt2 not found` | Missing dependency | `pkg install aapt2` |
| `SDK not configured` | SDK path not set | `tamk setup` |
| `Build failed: D8 error` | Kotlin syntax error | Check generated Kotlin files |
| `no project found in current directory` | No tamk.config | Run from project directory |
| Dev APK not repackaged | No base APK yet (preview still works) | `tamk build` once, then dev repackages on asset changes |

---

## GUARDIAN SECURITY SYSTEM

### Overview

`--guardian` injects the Guardian Kotlin sources into the project
sources for that build. It is a **library the app must initialize
itself** (`GuardianBridge.initialize(context)` /
`RASPSecurityModule.start(...)` from your own Activity code):
nothing calls it automatically, so a `--guardian` build whose app
never initializes Guardian has **no runtime protection at all** —
no automatic anti-debug, anti-root, anti-Frida or RASP. There are
no security levels and no per-check toggles.

### Quick Start

```bash
# Build with security protection
tamk build --guardian

# Verify security features
jadx -d decompiled app.apk
find decompiled -name "*.java" | grep -E "(Guardian|RASP)"
```

### Security Features

| Feature | Description |
| :--- | :--- |
| Anti-Debug | Detection methods (API, TracerPid, Timing, Props, JDWP) — only when the app calls them |
| Anti-Root | Checks (Files, /data/data, Apps, Magisk) — only when the app calls them |
| Anti-Frida | Detection methods (Process, Maps, Ports, TCP, Files) — only when the app calls them |
| Anti-Emulator | Build props, files, QEMU, CPU info — only when the app calls them |
| RASP | Periodic runtime checks with threat callbacks — only after the app starts it |

Asset encryption is **not** a Guardian capability: ui_apk/console
assets are packaged as-is (the build log says so). The one asset
encryption that ships is WebApp local assets in a distribution
build (staged copy + runtime decryption), with or without
`--guardian`; project sources are never rewritten.

### Key Files

| File | Purpose |
| :--- | :--- |
| `internal/bundled/templates/security/kotlin/GuardianBridge.kt.tmpl` | Main security class |
| `internal/bundled/templates/security/kotlin/RASPSecurityModule.kt.tmpl` | Runtime protection |
| `documentation/GUARDIAN_SECURITY.md` | Full documentation |

### Usage in Code

The app must wire this itself — tamk injects the sources and
compiles them, it does not insert these calls:

```kotlin
// Initialize Guardian (your code, e.g. in MainActivity.onCreate)
GuardianBridge.initialize(context)

// Check for threats
if (GuardianBridge.isDebuggerAttached()) {
    // Handle threat
}

// Start RASP protection
RASPSecurityModule.start(context, 5000L) { threat ->
    when (threat) {
        GuardianBridge.SecurityThreat.DEBUGGER -> finish()
        GuardianBridge.SecurityThreat.FRIDA -> finish()
        GuardianBridge.SecurityThreat.ROOT -> {
            // Disable sensitive features
        }
        else -> { /* handle other threats */ }
    }
}
```

---

## AGENT BEST PRACTICES

1. **Always read** `./AGENTS.md` first for context.
2. **Language Convention** — All communication with the user (text, questions, todowrite, etc.) MUST be in **Portuguese (pt-BR)**. Code, comments, commit messages, variables, and documentation MUST be in **English**. Never mix languages — code stays English, conversation stays Portuguese.
3. **Always read** `.agents/memory/MEMORY.md` for project memory before starting work.
3. **Check existing docs** in `documentation/` before creating new files.
4. **Preserve template structure** when modifying `.tmpl` files.
5. **Test changes** with `go test ./...` and `make build`.
6. **Update CHANGELOG.md** for new features or fixes.
7. **Respect user settings** in `settings.local.json`.
8. **Never expose credentials** (Keystore passwords, paths).
9. **Understand HMR system** — Review `HMR_SYSTEM.md` for WebApp dev workflows.
10. **Incremental builds** — `AssetsOnlyBuild()` is key for HMR; do not break it.
11. **File Watcher** depends on the `fsnotify` library (a required module dependency, no fallback).
12. **Async cleanup** — Dev server has complex goroutine lifecycle; preserve proper shutdown.
13. **Version updates** — Update `config.Version` constant in `internal/config/config.go` for new releases.
14. **Build cache** — APK existence is verified (`os.Stat`) alongside hash comparison; do not remove this check.
15. **Never remove existing code** — Do not delete functions, features, files, or interface methods without explicit user approval. If a critical case truly requires removal, report in the anchored summary: (a) why removal is necessary, (b) what problem the removed code caused, (c) what replaces it. The user must explicitly approve before removal.
16. **Only improve, fix, or update** — The default stance is to extend and enhance existing code, not replace or delete. When you find broken code, fix it — do not rip it out and start over.
17. **Libraries registry** — `internal/bundled/libraries.json` is the shipped library catalog, embedded in the binary and the single source of truth. A user override at `$TAMK_HOME/libs/libraries.json` wins when present; the embedded catalog is never persisted to disk.

---

## ANTI-REGRESSION RULES

### Mandatory Validation Before Any Change

Every agent MUST validate the following before marking a task as done:

#### 1. Build Pipeline Test (REQUIRED)
```bash
# Rebuild tamk binary
go build -o bin/tamk ./cmd/tamk && cp bin/tamk "$PREFIX/bin/tamk"  # or ~/.local/bin/tamk on Linux/macOS

# Create and build ALL 3 project types using flags (non-interactive).
# One scratch dir for the whole script: a fresh $(mktemp -d) per line
# would create each project in a different directory and the builds
# below would not find them.
SCRATCH="$(mktemp -d)"
cd "$SCRATCH"
tamk create -n RegTestUIAPK -t ui_apk -v 1.0.0 -c Agent
tamk create -n RegTestWebLocal -t webapp -v 1.0.0 -c Agent --web-mode internal
tamk create -n RegTestWebExtern -t webapp -v 1.0.0 -c Agent --web-mode external --url https://example.com

# Build all 3 (password via TAMK_KEYSTORE_PASSWORD or the prompt)
cd "$SCRATCH/RegTestUIAPK" && tamk build
cd "$SCRATCH/RegTestWebLocal" && tamk build
cd "$SCRATCH/RegTestWebExtern" && tamk build
```

**ALL 3 builds MUST succeed. If any fails, the change has a regression.**

#### 2. Go Tests (REQUIRED)
```bash
go test ./... -count=1
```

**ALL tests MUST pass. No exceptions.**

#### 3. Build & Vet (REQUIRED)
```bash
go build ./... && go vet ./...
```

### What Constitutes a Regression

| Check | Pass Criteria | Fail Action |
|:--|:--|:--|
| UIAPK build | APK generated, 0 errors | Fix compilation error, do NOT commit |
| WebAppLocal build | APK generated, 0 errors | Fix compilation error, do NOT commit |
| WebAppExtern build | APK generated, 0 errors | Fix compilation error, do NOT commit |
| Go tests | All pass, 0 failures | Fix failing test, do NOT commit |
| go vet | 0 warnings | Fix vet issue, do NOT commit |

### Regression Test Projects Location

Test projects for validation are created in a scratch directory:
- `RegTestUIAPK/` — Native Android UI project
- `RegTestWebLocal/` — WebApp with local assets
- `RegTestWebExtern/` — WebApp with external URL

**Always clean up after testing:**
```bash
rm -rf RegTest*
```

### Anti-Regression Checklist (per task)

- [ ] `go build ./...` passes
- [ ] `go vet ./...` passes
- [ ] `go test ./...` passes
- [ ] `tamk create` works for all 3 project types
- [ ] `tamk build` works for all 3 project types
- [ ] No sentinel errors removed or renamed
- [ ] No repository interfaces changed without implementation update
- [ ] No template placeholders removed
- [ ] Clean Architecture dependency rule not violated

---

## CRITICAL NOTES

- **Templates**: All templates in `internal/bundled/templates/`, embedded in the binary — never modify without testing both creation and build. Every mapping must resolve to an embedded template (coverage test).
- **Keystore**: Sensitive files in `secret/` — never log or expose passwords in error output.
- **Environment**: Assumes Termux with Go 1.26+, OpenJDK 21, Kotlin, aapt2, apksigner, zipalign.
- **SDK Path**: Derived in `internal/config/config.go` from the state root (`$TAMK_HOME` or `$HOME/.tamk`, never from the executable location); falls back to `tamk setup`.
- **Build Cache**: `.build_cache` file for hash comparison + APK existence check; `assets/cache/` for temp files — safe to delete.
- **Dev Bridge**: Inline JS injected/removed by dev mode; `index.html.tamk_backup` preserved.
- **Config Singleton**: `config.New()` instantiates fresh config per call — paths derive from the one state root (`$TAMK_HOME` or `$HOME/.tamk`).
- **Async Lifecycle**: Dev server runs goroutines; proper shutdown via context cancellation + WaitGroup.
- **fsnotify**: A real, required dependency (`go.mod`); the watcher is built on it, there is no optional/fallback path.
- **Libraries Registry**: `internal/bundled/libraries.json` is the shipped library catalog, embedded in the binary; there is no second copy to keep in sync. `$TAMK_HOME/libs/libraries.json` is a user override, never auto-created.
- **Self-contained binary**: Copying the executable alone to a global location (`$PREFIX/bin`, `~/.local/bin`, `%LocalAppData%\Programs\tamk`) is a complete install. Never reintroduce filesystem asset lookup outside the documented `TAMK_HOME` overrides. See `documentation/SELF_CONTAINED_BINARY.md`.
- **Clean Architecture**: Never break the Dependency Rule — `internal/` packages must only import inward.

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Made with ❤️ by @mrx_dev</sub>
</div>
