# T.A.M.K ToolManager Architecture

## Overview

The ToolManager implements a "Lazy Extraction" pattern for embedded tools:
- **Linux/macOS/Termux**: Use system tools (lightweight, updatable)
- **Windows**: Auto-extract embedded tools from binary (zero config)

## Architecture Diagram

```
┌─────────────────────────────────────────────────────────────┐
│                    BuildProjectUseCase                       │
│  (executes build pipeline: aapt2 → kotlinc → d8 → sign)    │
└─────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                      ToolManager                            │
│  - Resolves tool paths based on platform                    │
│  - Lazy extracts embedded tools on first use                │
│  - Caches extracted paths                                   │
└─────────────────────────────────────────────────────────────┘
                              │
            ┌─────────────────┼─────────────────┐
            ▼                 ▼                 ▼
┌───────────────┐   ┌───────────────┐   ┌───────────────┐
│  SystemTools  │   │ EmbeddedTools │   │ PinnedCatalog │
│  (Unix-like)  │   │  (Windows)    │   │  (downloads)  │
└───────────────┘   └───────────────┘   └───────────────┘
```

## Directory Structure

```
internal/tools/
├── manager.go          # ToolManager interface + Inspect (read-only)
├── system.go           # System tools (Linux/macOS/Android)
├── embedded.go         # Embedded Windows payloads (go:embed)
├── sdk_embed.go        # go:embed for the base android.jar (all platforms)
├── catalog.go, pins.go, versions.go  # Pinned tool catalog + versions
├── download_system.go  # Pinned downloads from official sources
├── scan_tools.go       # Optional jadx/apktool provisioning
└── binaries/
    ├── sdk/android.jar          # embedded in every binary
    └── windows/                 # apksigner.jar, d8.jar, kotlinc.zip only
```

## ToolManager Interface

```go
type ToolManager interface {
    // AAPT2 returns path to aapt2 binary
    AAPT2(ctx context.Context) (string, error)
    
    // ApkSigner returns path to apksigner script/binary
    ApkSigner(ctx context.Context) (string, error)
    
    // Zipalign returns path to zipalign binary
    Zipalign(ctx context.Context) (string, error)
    
    // D8 returns path to d8.jar or d8 binary
    D8(ctx context.Context) (string, error)
    
    // KotlinCompiler returns path to kotlinc script/binary
    KotlinCompiler(ctx context.Context) (string, error)
    
    // SDKJar returns the base android.jar: the one managed copy at
    // tools/<os>/android.jar extracted from the binary, or the file
    // the user pointed at with TAMK_SDK_PATH / TAMK_DEV_DIR
    SDKJar() (string, error)
    
    // Cleanup removes extracted temporary files
    Cleanup() error
}
```

## Lazy Extraction Flow

1. **First Call**: `tm.AAPT2(ctx)`
   - Check if system tool exists → return system path
   - Check cache → return cached path
   - Extract from embedded → cache → return path

2. **Subsequent Calls**: Return cached path immediately

3. **Cleanup**: extracted tools live in the state directory (`~/.tamk/tools`); there is no `tamk clean` command

## Platform Behavior

| Platform | Strategy |
|----------|----------|
| Linux amd64/arm64 | System tools + pinned downloads via `tamk setup` |
| macOS arm64 | System tools + pinned downloads via `tamk setup` |
| Android arm64 (Termux) | System tools (pkg) + pinned downloads via `tamk setup` |
| Windows amd64 | Embedded apksigner/d8/kotlinc payloads |

Binary sizes are not promised here; measure the release asset
(`SHA256SUMS.txt` accompanies it).

## Build Tags

```go
//go:build !windows
// system.go - uses exec.LookPath

//go:build windows
// embedded.go - uses go:embed extraction
```
