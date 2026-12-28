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

## What is new since v2.0.0-beta.2

- **MCP server for AI clients** — `tamk mcp [--workspace <dir>]`
  serves the Model Context Protocol on stdio (revision
  2026-07-28 stateless with `server/discover`, plus the legacy
  `initialize` handshake back to 2024-11-05) with 21 typed
  tools over the same use cases as the CLI: `list_templates`,
  `list_apps`, `create_app`, `build_app`, `analyze_app`,
  `lint_app`, `test_app`, `doctor`, `list_devices`,
  `adb_connect`, `install_app`, `launch_app`, `get_logs`,
  `export_gradle`, `import_gradle`, `lock_project`,
  `check_lock`, `list_libraries`, `list_previews`,
  `preview_app` and `scan_app`. Tools are confined to the
  workspace root after symlink resolution, the keystore
  password comes only from `TAMK_KEYSTORE_PASSWORD` in the
  server environment (never a tool argument), pairing codes
  are not accepted, and stdout carries JSON-RPC only. No HTTP
  transport, no shell tool, no silent downloads. See
  `documentation/MCP.md`.
- **App preview without installing** — `tamk preview` renders
  one screen to PNG, and the MCP `preview_app` tool returns
  the PNG as image content an agent can show the user.
  Fidelity is reported honestly per app type: WebApps get a
  real headless-Chromium screenshot (network off unless
  `--allow-network`; external URLs need that opt-in and
  private/metadata addresses are refused), Compose `@Preview`
  renders faithfully through the Android CLI preview engine
  when it is installed (the counter template now ships a
  `@Preview` composable), and XML layouts, Compose without
  that engine and console apps get a labeled approximate
  wireframe — never presented as a screenshot. `--faithful`
  refuses the wireframe and names the setup step instead.
- **Full security scan** — `tamk scan <apk|aab> [--deep]`
  audits a built package (exported components, permissions,
  deep links, signature schemes, DEX indicators, redacted
  secrets, endpoints, obfuscation coverage, signature guard)
  with severity and confidence per finding, located evidence,
  an attack path and an ordered correction plan. The embedded
  pass always runs and never executes the package; `--deep`
  adds jadx/apktool decompilation when those tools are
  installed and reports them as skipped, naming the setup
  step, when they are absent. A scan never downloads
  anything.
- **Pinned jadx/apktool in setup** —
  `tamk setup --scan-tools` downloads jadx 1.5.7 and apktool
  3.0.3 from their official releases, verified against pinned
  SHA-256 digests before anything is extracted or run, into
  the managed tools directory, atomically and idempotently
  (`--force` re-downloads intact copies, a corrupted copy is
  repaired, a JDK 21+ preflight runs before any download).
  The default `tamk setup` never downloads them (about 90 MB
  together; only `scan --deep` needs them). Resolution
  precedence for scan and doctor: explicit path,
  `TAMK_JADX`/`TAMK_APKTOOL`, the pinned managed copy, then
  `PATH`, with version and origin reported; doctor lists them
  as optional info, never a build-environment failure.

## What is proven

- The full official command surface: create (wizard and
  flags), build (debug, release and AAB, signed and
  verified), dev preview, install QR page, device
  list/pair/disconnect/use, libs, setup, run, shell, update
  check, completions for bash/zsh/fish/powershell, plus
  doctor, lockfile/checksums, build profiles and reports,
  Gradle export/import, lint/analyze/test, launch, WebApp
  capabilities, signed templates, generated CI, signed OTA
  for internal WebApp assets, and now mcp, preview and scan.
- The MCP journey against the beta binary over stdio:
  templates listed, a project created, its signed release APK
  built and analyzed, doctor and device listing answered,
  preview PNG returned as image content, and a deep scan run
  with the pinned managed jadx/apktool copies.
- On a real Android phone under Termux (earlier betas): an
  exhaustive sweep of every command and subcommand, project
  creation from every template family, and signed release
  builds for the simple, counter (Compose) and webLab
  templates, with clean logs and the keystore password shown
  only as asterisks.
- The test suite: 631 cases covering the migrated packages,
  including the MCP protocol, preview fidelity and scan
  findings.

## Known limits, stated plainly

- **Concurrency is proven behaviorally, not race-checked.**
  The Gecko toolchain has no race-detector equivalent yet.
  The owner accepted this risk explicitly on 2026-12-21 for
  the experimental prerelease line; the official Go
  release remains the race-checked line.
- **Windows and macOS binaries are cross-built, not yet run
  on real Windows/macOS systems.** Linux and Android/Termux
  are proven on real systems.
- **Faithful preview needs its engine installed**: Compose
  needs the Android CLI preview engine (and its Gradle
  workspace), WebApps need a headless Chromium. Without them
  the preview is the labeled approximate wireframe (internal
  WebApp drawn statically from the local HTML; external
  WebApp without a browser is `unavailable`, never invented),
  and `list_previews` reports that degraded fidelity up front
  with the setup step. XML and console previews are
  approximate by design.
- **Deep scan tools are proven on linux/amd64.** apktool
  embeds a native `aapt2` for resource decoding that may not
  run on Termux/arm64; manifest and smali decoding should
  still work there, but full resource decoding on the phone
  is not promised until proven on a real device.
- **Play internal** is a generated workflow only, never run
  against Google Play. **NDK/C/C++** templates and WebApp
  camera/files/biometrics are not included. A real Gradle
  build of an exported project, macOS and Docker still lack
  proof on real systems.
- **`tamk update` between prereleases is fixed in source, not
  yet in a published binary**: a v2.0.0-beta.2 binary sees
  v2.0.0-beta.3 in the release list but refuses it as
  non-installable. The channel-aware check (prerelease builds
  update to the next prerelease or the stable after it; stable
  builds are never pushed onto a prerelease; drafts,
  same-version and downgrades never offered) lands with the
  next publication, so already-published binaries need one
  last manual download.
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
