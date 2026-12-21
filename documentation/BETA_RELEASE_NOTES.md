# tamk v{{VERSION}} — experimental Gecko beta

**This is an experimental build, not the official tamk
release.** The official release remains the Go implementation.
This beta is the whole tamk program migrated to the Gecko
language, published as a prerelease so it can be tested on
real devices before any promotion decision. Every surface of
the binary says `(experimental)`.

- Version: `{{VERSION}}`
- Commit: `{{COMMIT}}`
- Built: `{{DATE}}`

## What is proven

- The full official command surface: create (wizard and
  flags), build (debug, release and AAB, signed and
  verified), dev preview, install QR page, device
  list/pair/disconnect/use, libs, setup, run, shell, update
  check, completions for bash/zsh/fish/powershell.
- On a real Android phone under Termux: an exhaustive sweep
  of every command and subcommand, project creation from
  every template family, and signed release builds for the
  simple, counter (Compose) and webLab templates, with clean
  logs and the keystore password shown only as asterisks.
- The test suite: over 500 cases covering the migrated
  packages, including version parsing/ordering and update
  selection.

## Known limits, stated plainly

- **Concurrency is proven behaviorally, not race-checked.**
  The Gecko toolchain has no race-detector equivalent yet.
  The owner accepted this risk explicitly on 2026-12-21 for
  this prerelease; the official Go release remains the
  race-checked line.
- **Windows and macOS binaries are cross-built, not yet run
  on real Windows/macOS systems.** Linux and Android/Termux
  are proven on real systems.
- **Install and log sessions against a connected device**
  still need a connected-device run; the disconnected-device
  error paths are proven.
- **`tamk update` against a newer real release** is proven
  for reachability and selection logic, but there is no newer
  beta release to install yet, so the end-to-end self-update
  of this beta line is unproven until the next prerelease.
  A beta build sees prereleases; a stable build never does.

## Downloads

| Platform | File |
|:---------|:-----|
| Linux x64 | `tamk-linux-amd64` |
| Linux ARM64 | `tamk-linux-arm64` |
| Android ARM64 (Termux) | `tamk-android-arm64` |
| macOS ARM64 | `tamk-darwin-arm64` |
| Windows x64 | `tamk-windows-amd64.exe` |

The binary is self-contained: templates and the library
catalog are embedded. Verify downloads against
`SHA256SUMS.txt` before running them.

Termux:

```bash
chmod +x tamk-android-arm64
./tamk-android-arm64 version
```

Keep the official binary installed alongside it; this beta
does not replace it.
