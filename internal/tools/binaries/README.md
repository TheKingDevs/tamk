# Embedded tool payloads

This directory holds the third-party payloads embedded into the
tamk binary via `go:embed`. It is not a drop zone for new files:
adding a payload means wiring it in code and pinning its version
and checksum.

## What is actually here

| Path | Embedded by | Platforms |
| :--- | :--- | :--- |
| `sdk/android.jar` (~21 MB) | `internal/tools/sdk_embed.go` | every binary (the one managed copy is extracted to `~/.tamk/tools/<os>/android.jar`; setup downloads no platform archive) |
| `windows/apksigner.jar` | `internal/tools/embedded.go` | Windows only |
| `windows/d8.jar` | `internal/tools/embedded.go` | Windows only |
| `windows/kotlinc.zip` | `internal/tools/embedded.go` | Windows only |

The Windows payloads total ~103 MB in the repository. There is no
embedded `aapt2.exe` or `zipalign.exe`: on Windows those come from
the pinned download path like the other build tools
(`tamk setup`), and on Linux/macOS/Termux from the system or the
same pinned downloads.

## Updating a payload

Replace the file only together with the version pin and checksum
the code verifies (`internal/tools/pins.go`, `versions.go`), and
prove a build on the affected platform. Verify checksums before
embedding:

```bash
sha256sum internal/tools/binaries/windows/* internal/tools/binaries/sdk/*
```
