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
- Toolchain: Gecko master `e4c53d66e`, built from a clean
  tree (no uncommitted changes), artifacts unstripped so
  panic traces keep symbol names.

## What is proven

- The full official command surface: create (wizard and
  flags), build (debug, release and AAB, signed and
  verified), dev preview, install QR page, device
  list/pair/disconnect/use, libs, setup, run, shell, update
  check, completions for bash/zsh/fish/powershell.
- New since v2.0.0-beta.1: the same command surface,
  rebuilt and re-proven with the current Gecko toolchain
  (master `e4c53d66e`): runtime mutex spin fix, trimpath by
  default, cached run/test links, seeded stdlib cache,
  structured diagnostics and `gecko cache info/clean` for
  contributors. The release script now records the
  toolchain and warns when it predates `e4c53d66e`; strip
  stays opt-in (`TAMK_BETA_STRIP=1`) because an experimental
  beta needs panic symbols more than the measured ~15%
  size cut. No `.gk` source changed for the new toolchain.
- Command surface from v2.0.0-beta.1: `doctor` (human and `--json`),
  pinned tool checksums, `tamk.lock.json` with
  `build --locked`/`--report-json`, build profiles, Gradle
  `export`/`import` for simple projects, `lint`, `analyze`,
  `test`, `launch` without Shizuku, deny-by-default WebApp
  capabilities, signed community templates, generated CI and
  signed OTA for internal WebApp assets only.
- On a real Android phone under Termux: an exhaustive sweep
  of every command and subcommand, project creation from
  every template family, and signed release builds for the
  simple, counter (Compose) and webLab templates, with clean
  logs and the keystore password shown only as asterisks.
- The test suite: 611 cases covering the migrated
  packages, including version parsing/ordering and update
  selection.

## Known limits, stated plainly

- **Concurrency is proven behaviorally, not race-checked.**
  The Gecko toolchain has no race-detector equivalent yet.
  The owner accepted this risk explicitly on 2026-12-21 for
  the experimental prerelease line; the official Go
  release remains the race-checked line.
- **Windows and macOS binaries are cross-built, not yet run
  on real Windows/macOS systems.** Linux and Android/Termux
  are proven on real systems.
- **Play internal** is a generated workflow only, never run
  against Google Play. **NDK/C/C++** templates and WebApp
  camera/files/biometrics are not included. A real Gradle
  build of an exported project, macOS and Docker still lack
  proof on real systems.
- **`tamk update`** sees prereleases only from a prerelease
  build and never offers a downgrade or reinstall; this
  prerelease is the update path from v2.0.0-beta.1.
- **Toolchain cache invalidation** is a named residue: a
  stale Gecko build cache once produced a spurious
  undefined-method error while building Gecko itself, cured
  by `gecko cache clean`. It is tracked as toolchain work,
  not worked around in tamk.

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
