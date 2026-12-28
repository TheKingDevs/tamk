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

## What is new since v2.0.0-beta.3

This prerelease carries the fixes for everything the
real-device validation of v2.0.0-beta.3 on Termux (opencode
driving the MCP server as a common user would) found:

- **Preview fidelity tells the truth about this environment**
  — `list_previews` and `tamk preview --list` now probe for a
  headless Chromium and the Android CLI and report the
  fidelity, engine and setup warning generation will actually
  deliver here; listing and generation share one plan, so a
  Termux without those engines no longer hears `faithful` and
  receives a wireframe or an error.
- **WebApp preview without Chromium** — an internal WebApp
  falls back to a labeled approximate wireframe drawn
  statically from the local HTML (no JavaScript executed,
  nothing fetched, no browser downloaded behind your back).
  An external WebApp without a browser is `unavailable`
  instead of an invented picture of a site never seen.
- **Wireframe footer fits** — the approximate-preview label
  is no longer clipped at the bottom edge at any supported
  size, descenders included.
- **`tamk update` respects its channel** — a prerelease build
  updates to the next prerelease or the stable after it, a
  stable build is never pushed onto a prerelease, and
  drafts, same-version and downgrades are never offered,
  with checksum verification and the atomic swap unchanged.
  **One last manual download:** binaries published before
  this fix (v2.0.0-beta.2, v2.0.0-beta.3) refuse prerelease
  targets, so reaching v2.0.0-beta.4 from them is a manual
  download; from v2.0.0-beta.4 on, beta-to-beta is
  `tamk update` again.
- **opencode setup documented** — `documentation/MCP.md`
  now shows the opencode registration proven on a real
  Termux device, next to the generic `mcpServers` form.

Still present from v2.0.0-beta.3: the MCP server for AI
clients (`tamk mcp [--workspace <dir>]`, 21 typed tools
confined to the workspace, keystore password only from
`TAMK_KEYSTORE_PASSWORD`, no pairing code, stdout JSON-RPC
only), PNG app preview without installing (`tamk preview`,
MCP `preview_app` returning image content), the full
security scan (`tamk scan <apk|aab> [--deep]`, severity and
confidence per finding, redacted evidence, ordered
correction plan) and pinned jadx 1.5.7 / apktool 3.0.3 in
`tamk setup --scan-tools` (SHA-256-pinned official
artifacts, never in the default setup, a scan never
downloads anything).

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
- The test suite: 635 cases covering the migrated packages,
  including the MCP protocol, preview fidelity per
  environment, scan findings and the channel-aware update
  matrix.
- On a real Android phone under Termux: the published
  v2.0.0-beta.3 artifact was driven end to end by opencode
  over MCP as a common user — projects created from the
  simple, counter and webLab templates, signed release APKs
  built, analyzed and scanned, deep scan with the pinned
  managed jadx/apktool (apktool resource decoding, including
  its native `aapt2`, proven on Termux/arm64) and previews
  rendered without installing anything. The fixes above were
  then revalidated on the same device with a proof binary:
  honest `list_previews`, WebApp fallback wireframe and the
  footer fully inside the PNG.
- A proof binary stamped v2.0.0-beta.2 with the update fix
  updated itself to the real published v2.0.0-beta.3
  artifact (checksum verified, atomic swap); a
  stable-stamped proof binary was offered no prerelease.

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
- **Play internal** is a generated workflow only, never run
  against Google Play. **NDK/C/C++** templates and WebApp
  camera/files/biometrics are not included. A real Gradle
  build of an exported project, macOS and Docker still lack
  proof on real systems.
- **`tamk update` from an already-published beta still
  needs one manual download**: v2.0.0-beta.2 and
  v2.0.0-beta.3 binaries refuse prerelease targets, so they
  cannot auto-update to v2.0.0-beta.4. Download this
  prerelease manually once; from v2.0.0-beta.4 on,
  beta-to-beta updates work through `tamk update`, and a
  stable build is still never pushed onto a prerelease.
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
