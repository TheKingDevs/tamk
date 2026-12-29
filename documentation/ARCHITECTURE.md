# 🏗️ T.A.M.K Architecture

> **Version:** 1.0.0 — Complete internal architecture and data flow documentation.

---

## 📋 Overview

T.A.M.K is built with **Clean Architecture v4** in Go. The CLI (Cobra) delegates to use cases that orchestrate domain entities and repositories. Templates are processed via `internal/repository/filesystem/template_repository.go` to generate Android projects.

```
┌──────────────────────────────────────────────────┐
│                  delivery/cli/                    │  Cobra commands
├──────────────────────────────────────────────────┤
│                   usecase/                        │  Business logic
├──────────────────────────────────────────────────┤
│              repository/filesystem/               │  File I/O
│                  repository/                      │  Remote (GitHub API)
├──────────────────────────────────────────────────┤
│     domain/entity/    domain/valueobject/         │  Core types, validation
│     domain/repository/                           │  Interface contracts
├──────────────────────────────────────────────────┤
│              pkg/ (shared utilities)              │  Logger, errors, watcher, qrcode
├──────────────────────────────────────────────────┤
│          internal/config/                         │  Central configuration
└──────────────────────────────────────────────────┘
```

---

## 🗺️ Component Diagram

```mermaid
graph TD
    A[cmd/tamk/main.go] --> B[cobra.Command]
    
    B -->|create| C[CreateProjectUseCase]
    B -->|build| D[BuildProjectUseCase]
    B -->|dev| E[DevModeUseCase]
    B -->|run| F[Run (stub)]
    B -->|setup| G[SetupEnvironmentUseCase]
    B -->|install| H[InstallUseCase]
    B -->|update| I[UpdateUseCase]
    B -->|version| J[Config]
    
    C --> K[ProjectRepository]
    C --> L[TemplateRepository]
    D --> M[BuildRepository]
    D --> K
    E --> D
    E --> K
    I --> N[UpdateRepository]
    
    K & L & M --> O[(File System)]
    N --> P[GitHub API]
    
    E --> S[File Watcher]
    E --> T[ADB Bridge]
```

---

## 🔄 Project Creation Flow

### WebApp (complete example)

```mermaid
sequenceDiagram
    participant U as User
    participant CLI as cobra.Command
    participant CUC as CreateProjectUseCase
    participant PR as ProjectRepository
    participant TR as TemplateRepository
    participant FS as File System
    
    U->>CLI: tamk create
    CLI->>CUC: Execute(input)
    CUC->>PR: Create(project)
    PR->>FS: Create directories
    PR->>FS: Generate keystore
    CUC->>TR: Render(templates)
    TR->>FS: Write files
    CUC->>PR: SaveConfig()
    PR-->>CUC: Output
    CUC-->>CLI: Success
    CLI->>U: ✅ Project created!
```

---

## 🔄 Full Build Flow

```mermaid
sequenceDiagram
    participant U as User
    participant BUC as BuildProjectUseCase
    participant BR as BuildRepository
    participant AP as AAPT2
    participant KT as kotlinc
    participant D8 as R8 (D8 only with --debug)
    participant ZIP as zipalign
    participant AS as apksigner
    
    U->>BUC: tamk build
    BUC->>BR: ValidateProject()
    BUC->>BR: CalculateHash()
    BUC->>BR: MustRecompile()
    alt Cache hit
        BUC->>U: ✨ Nada mudou
    else Recompile
        BUC->>BR: CompileResources()
        BR->>AP: aapt2 compile --dir res
        AP-->>BR: res.zip
        BR->>AP: aapt2 link --proto-format --non-final-ids -I sdk res.zip (hardened manifest)
        AP-->>BR: app.apk
        BR->>KT: kotlinc src -cp sdk -d obj/
        KT-->>BR: .class files
        BR->>D8: r8 --release --pg-conf rules --android-resources linked-proto shrunk-proto *.class
        D8-->>BR: classes.dex
        BR->>BR: zip -j app.apk classes.dex
        BR->>ZIP: zipalign -f -P 16 4 app.apk app-unsigned.apk (native libraries; -p 4 without)
        BR->>AS: apksigner sign --out {name}-{version}-release.apk
        AS-->>BR: {name}-{version}-release.apk
        BUC->>BR: SaveHash()
        BUC->>U: ✅ {name}-{version}-release.apk
    end
```

---

## 🔄 HMR (Dev Mode) Flow

```mermaid
sequenceDiagram
    participant Dev as Developer
    participant DUC as DevModeUseCase
    participant FW as FileWatcher
    participant BUC as BuildProjectUseCase
    participant ADB as ADB Bridge
    participant App as WebView
    
    Dev->>DUC: tamk dev
    DUC->>DUC: Validate project
    DUC->>DUC: Inject dev bridge
    DUC->>FW: Start(assets/)
    DUC->>BUC: AssetsOnlyBuild() (initial)
    
    loop File Changes
        FW->>DUC: onChange(path)
        
        alt CSS/JS/JSON
            Note over DUC: Hot-swap ready (logs only)
        else HTML/Images
            DUC->>BUC: AssetsOnlyBuild()
            BUC->>ADB: adb install -r {name}-{version}-dev.apk
            ADB->>App: Install APK
            App->>App: Reload
        end
    end
    
    Dev->>DUC: Ctrl+C
    DUC->>FW: Stop()
    DUC->>DUC: Remove bridge, restore index.html
```

---

## 🗄️ Clean Architecture Layers

### Domain Layer (`internal/domain/`)

| Package | Types | Purpose |
| :--- | :--- | :--- |
| `entity/` | `Project`, `ProjectType`, `WebContentMode`, `BuildResult`, `BuildPhase`, `BuildCache`, `Template`, `TemplateMapping`, `Keystore`, `UpdateInfo`, `UpdateLevel` | Core domain types, zero external dependencies |
| `valueobject/` | `ProjectName`, `Version`, `PackageName` | Immutable value objects with built-in validation |
| `repository/` | `ProjectRepository`, `BuildRepository`, `TemplateRepository`, `UpdateRepository` | Interface contracts (ports) |

### Use Case Layer (`internal/usecase/`)

| Use Case | Key Methods | Description |
| :--- | :--- | :--- |
| `CreateProjectUseCase` | `Execute(input)` | Project creation wizard, template processing |
| `BuildProjectUseCase` | `FullBuild(ctx, input)`, `AssetsOnlyBuild(ctx, input)` | Full + incremental APK build |
| `DevModeUseCase` | `Start(ctx, projectPath, password)`, `Stop(ctx)`, `GetStatus()` | HMR dev mode orchestrator |
| `SetupEnvironmentUseCase` | `Execute()` | Build tools + embedded android.jar + keystore generation |
| `InstallUseCase` | `Serve(ctx, projectPath, port)`, `FindAPK()` | HTTP server + QR code for APK download |
| `UpdateUseCase` | `Check(ctx)`, `ShouldAutoInstall(info)`, `ShouldPrompt(info)`, `PrintUpdateInfo(info)` | GitHub release checks |
| *(helper)* `zipDir` | `internal/usecase/zip.go` | Archive helper for directory zipping |

### Repository Layer (`internal/repository/`)

| Repository | Implements | Responsibility |
| :--- | :--- | :--- |
| `filesystem.ProjectRepository` | `domain/repository.ProjectRepository` | Project CRUD on disk |
| `filesystem.BuildRepository` | `domain/repository.BuildRepository` | Build pipeline (aapt2, kotlinc, d8, etc.) |
| `filesystem.TemplateRepository` | `domain/repository.TemplateRepository` | Template loading + rendering |
| `update_repository.go` | `domain/repository.UpdateRepository` | GitHub API client |

### Delivery Layer (`internal/delivery/`)

| Package | File | Purpose |
| :--- | :--- | :--- |
| `cli/` | `root.go` | Cobra root command + subcommand wiring |
| `cli/` | `wizard.go` | Interactive project creation wizard |
| `cli/` | `shell.go` | Interactive development REPL |

---

## 🔧 Central Configuration

### `Config` (`internal/config/config.go`)

```go
const Version = "1.0.0"

type Config struct {
    Version  string
    Env      Environment  // "termux" | "smartide" | "unknown"
    TAMKHome string       // State root ($TAMK_HOME or $HOME/.tamk)
    DevDir   string       // development/
    SDKPath  string       // tools/{os}/android.jar (one managed copy)
    Keystore string       // development/secret/debug.keystore
}
```

### Template Resolution

Templates and the library catalog are embedded in the binary
(`internal/bundled/`). Reads resolve in exactly two steps:
1. a user override at `$TAMK_HOME/templates/{type}/{name}` (or
   `$TAMK_HOME/libs/libraries.json` for the catalog), when it exists;
2. the embedded asset.

Nothing is read from the working directory or an install tree. See
[SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md).

---

## 📊 External Dependencies

| Tool | Usage | Required? |
| :--- | :--- | :--- |
| `go 1.26+` | Core engine | ✅ |
| `openjdk-21` | Kotlin/Java compilation | ✅ (for build) |
| `kotlinc` | Kotlin compiler | ✅ (for build) |
| `aapt2` | Android asset packaging | ✅ (for build) |
| `apksigner` | APK signing | ✅ (for build) |
| `zipalign` | APK alignment | ✅ (for build) |
| `d8` | DEX compiler | ✅ (for build) |
| `keytool` | Keystore generation | ✅ |
| `zip` | APK packaging | ✅ |
| `toilet` | ASCII art banners | Optional |
| `adb` | Device bridge | Optional (for auto-install) |

---

## 🔐 Security

### Implemented Measures

1. **Path sanitization** — `SanitizePath()` removes `[;&|\`$]` and blocks path traversal
2. **Password handling** — Zeroed after use (`clear` byte slice), redacted in logs
3. **Subprocess safety** — `exec.Command()` list-based (no shell interpolation)
4. **File permissions** — Keystore at `0o600`
5. **SDK validation** — SHA-256 hash verification
6. **Input validation** — Names, versions, packages validated via value objects before creation
7. **Build timeouts** — 10-minute timeout on full build, 5-minute on assets build via `context.WithTimeout`

---

## 📈 Metrics

- **Go source files**: 33 modules
- **Test files**: 11 (`*_test.go`)
- **Templates**: 19 `.tmpl` files
- **Documentation**: 21 `.md` files + VERSIONING.txt
- **Lines of code**: ~3,500 Go, ~300 Kotlin (templates)
- **Go version**: 1.26.12

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Architecture Documentation</sub>
</div>
