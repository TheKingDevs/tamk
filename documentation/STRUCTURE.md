# 📂 Complete T.A.M.K Project Structure

> Full mapping of all files and directories of T.A.M.K v1.0.0, now built with Go and Clean Architecture v4.

---

## Complete Tree

```
tamk/                                    # Project root
│
├── AGENTS.md                           # Agent instructions (this file)
├── CLAUDE.md                           # Claude AI instructions
├── GEMINI.md                           # Gemini AI instructions
├── README.md                           # Main documentation
├── LICENSE                             # MIT License
├── go.mod                              # Go module definition
├── go.sum                              # Go module checksum
├── Makefile                            # Build, test, lint targets
├── Dockerfile                          # Containerized build environment
├── .golangci.yml                       # Linter configuration
├── .githooks/                          # Git hooks (pre-commit via core.hooksPath)
└── .agents/
    └── hooks/                          # Agent lifecycle hooks (work-finished)
│
├── cmd/                                # Entry points
│   └── tamk/
│       └── main.go                     # Go entry point -> cobra root command
│
├── internal/                           # Clean Architecture layers
│   ├── bundled/                        # Embedded assets (go:embed, leaf package)
│   │   ├── bundled.go                  # Template/catalog access + override precedence
│   │   ├── libraries.json              # Library catalog (embedded)
│   │   ├── pages/ + gradle/            # embedded install page + Gradle bridge assets
│   │   └── templates/                  # 94 .tmpl files + 60 launcher icon PNGs (webapp, ui_apk, console, security)
│   ├── config/                         # Config (config.go, env detection)
│   ├── delivery/
│   │   ├── cli/
│   │   │   ├── root.go                # Cobra root + subcommand wiring
│   │   │   ├── wizard.go              # Interactive project creation wizard
│   │   │   └── shell.go               # Interactive development REPL
│   ├── domain/
│   │   ├── entity/                     # Core domain types
│   │   │   ├── project.go             # Project, ProjectType, WebContentMode
│   │   │   ├── build.go               # BuildResult, build state
│   │   │   ├── template.go            # Template, TemplateMapping, NamedTemplate
│   │   │   └── update.go              # UpdateInfo, UpdateLevel
│   │   ├── valueobject/               # Immutable value objects
│   │   │   ├── project_name.go        # Sanitized project name
│   │   │   ├── version.go             # SEMVER validation
│   │   │   ├── package_name.go        # Android package format
│   │   │   └── errors.go              # Value object validation errors
│   │   └── repository/                # Interface contracts (ports)
│   │       ├── project_repository.go
│   │       ├── build_repository.go
│   │       ├── template_repository.go
│   │       └── update_repository.go
│   ├── repository/
│   │   ├── filesystem/
│   │   │   ├── project_repository.go  # Project CRUD on disk
│   │   │   ├── build_repository.go    # Build pipeline (aapt2, kotlinc, d8, ...)
│   │   │   └── template_repository.go # Template loading + rendering
│   │   └── update_repository.go       # GitHub API client
│   ├── delivery/mcp/                  # MCP stdio server (21 typed tools)
│   └── usecase/                       # Business logic (50 non-test files)
│       ├── project_create.go          # Project creation orchestration
│       ├── project_build.go           # Full + incremental APK build
│       ├── development.go             # HMR dev mode orchestrator
│       ├── install.go                 # HTTP server + QR code for APK install
│       ├── environment_setup.go       # Build tools + embedded android.jar + debug keystore
│       ├── update.go                  # Update check + apply
│       ├── device*.go, logs.go        # Device connection + installed-app logs
│       ├── preview.go, quality.go     # PNG preview; lint/test/analyze/scan
│       ├── guardian/hardening         # hardening.go, dex_strip.go (Guardian injection in project_build.go)
│       └── zip.go                     # Archive helper (zipDir, archive/zip)
│
├── pkg/                               # Shared utilities
│   ├── logger/
│   │   └── logger.go                  # Structured slog logger with ANSI colors
│   ├── errors/
│   │   └── errors.go                  # Domain error types
│   ├── watcher/
│   │   └── watcher.go                 # fsnotify-based file watcher
│   └── qrcode/
│       └── qrcode.go                  # QR code terminal renderer
│
├── assets/                            # Static resources
│   └── images/
│       └── logo.png                   # Project logo
│
├── bin/                               # Compiled binary output
│   └── tamk                           # Go binary
│
├── PRD/                               # Product requirements (workflow.md)
├── documentation/                     # Documentation (30 .md + VERSIONING.txt)
│   ├── ARCHITECTURE.md                # Architecture and data flow
│   ├── API_COMPONENTS.md              # Package/module reference
│   ├── DEV_GUIDE.md                   # Development guide
│   ├── QUICKSTART.md                  # Quick start guide (10 min)
│   ├── STRUCTURE.md                   # This file
│   ├── HMR_SYSTEM.md                  # Complete HMR documentation
│   ├── HMR_GUIDE.md                   # HMR quick guide
│   ├── HMR_EXAMPLES.md                # HMR practical examples
│   ├── UPDATE_SYSTEM.md               # Update system
│   ├── SELF_CONTAINED_BINARY.md       # Embedded assets, state, global install
│   ├── BANNER_UTILS.md                # Banner API
│   ├── WEBAPP_TEMPLATES.md            # WebApp templates
│   ├── CONSOLE_TEMPLATES.md           # Console templates
│   ├── INSTALLATION.md                # Multi-platform installation
│   ├── INSTALLATION_TERMUX.md         # Termux installation
│   ├── INSTALLATION_LINUX.md          # Linux installation
│   ├── INSTALLATION_WINDOWS.md        # Windows installation
│   ├── INSTALLATION_MACOS.md          # macOS installation
│   ├── ANDROID_APK_INSTALL.md         # APK installation via ADB
│   ├── FAQ.md                         # Frequently asked questions
│   ├── CHANGELOG.md                   # Version history
│   ├── CONTRIBUTING.md                # Contribution guide
│   ├── TEMPLATES.md                   # Named templates
│   ├── JAVA.md                        # Java first-class support
│   ├── DEVICE_CONNECTION.md           # Device connection
│   ├── APP_LOGS.md                    # Installed-app logs
│   ├── SECURITY_HARDENING.md          # Hardened distribution build
│   ├── GUARDIAN_SECURITY.md           # Guardian injected library
│   ├── DOCTOR_PROFILES_QUALITY.md     # Doctor/profiles/quality
│   ├── MCP.md                         # MCP server
│   └── VERSIONING.txt                 # Versioning scheme
│
└── setup-install.sh                   # Platform-dispatching installer
```

---

## Generated Project Structure

### WebApp (internal mode)

```
MeuWebApp/
├── AndroidManifest.xml                 # Android manifest
├── tamk.config                         # Metadata
├── .gitignore                          # Ignores APK, cache, keystore
├── secret/
│   └── project.keystore               # RSA 2048 signing key
├── res/
│   ├── values/strings.xml             # Name, version, company
│   ├── values/styles.xml              # Material theme
│   ├── drawable/                      # Generated launcher icons
│   └── xml/network_security_config.xml
├── src/main/
│   ├── assets/                        # ⭐ WEB CONTENT
│   │   ├── index.html                 # Entry point
│   │   ├── css/styles.css             # Styles
│   │   ├── js/app.js                  # JavaScript
│   │   └── .gitignore                 # Assets
│   └── kotlin/com/company/appname/
│       └── MainActivity.kt            # WebView + HMR bridge
├── assets/cache/                      # Build temp files
├── .build_cache                       # Hash cache (incremental build)
├── {name}-{version}-release.apk       # Signed APK
└── {name}-{version}-dev.apk           # Development APK
```

### WebApp (external/URL mode)

```
MeuWebApp/
├── AndroidManifest.xml                 # With INTERNET permission
├── tamk.config                         # web_url=https://example.com
├── secret/project.keystore            # Keystore
├── res/                               # Android resources (no web assets)
└── src/main/kotlin/.../MainActivity.kt # WebView loading URL
```

### UI APK

```
MeuApp/
├── AndroidManifest.xml
├── tamk.config
├── secret/project.keystore
├── res/
│   ├── layout/activity_main.xml
│   ├── values/strings.xml
│   ├── values/styles.xml
│   └── drawable/                      # Generated launcher icons
└── src/main/kotlin/.../MainActivity.kt  # Native Activity
```

### Console

```
MeuConsole/
├── tamk.config                          # type=console
├── src/Main.kt                          # Kotlin entry point
└── libs/                                # Libraries (optional)
```

---

## Important Notes

- **`src/main/assets/`**: Most important folder for WebApps. Content is packaged in the APK and served by the WebApp runtime from the virtual `https://appassets.invalid/` origin (decrypted in release builds); the WebView has `allowFileAccess = false`.
- **`.gitignore`**: Root ignores APKs, cache, keystore. `assets/.gitignore` ignores temp files.
- **Keystore**: `secret/` contains sensitive data. **Never version.**
- **Dev Mode**: Dev bridge JS is injected inline into `index.html`. `index.html.tamk_backup` preserves original.
- **Build Cache**: `assets/cache/` and `.build_cache` are safe to delete.
- **Clean Architecture**: The `internal/` package enforces the Dependency Rule — inner layers never import outer layers.

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Project Structure</sub>
</div>
