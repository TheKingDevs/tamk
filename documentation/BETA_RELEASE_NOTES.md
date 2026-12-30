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

## What is new since v2.0.0-beta.4

- **Java is a first-class project language** — the new
  `javaLab` named template (JavaLab: an XML task list in pure
  Java, with persistence, persisted system/light/dark theme,
  edge-to-edge insets, `TamkLog` and a JUnit test), plus
  `--language kotlin|java|mixed` on create by flag, wizard and
  MCP. Mixed Kotlin+Java compiles in both directions (Kotlin
  first with Java as symbols, then `javac` 17; D8/R8 desugar
  for the manifest minSdk). A pure-Java XML app needs no Kotlin
  compiler and ships no kotlin-stdlib. Test, lint, preview,
  doctor, Gradle export/import and the library catalog all
  carry the language. Reference with examples and limits:
  `documentation/JAVA.md`. Compose and the WebApp runtime stay
  Kotlin (`java` there records `mixed`); Guardian stays a
  Kotlin module and the build log says so.
- **16 KB page alignment is aligned and verified, never
  assumed** — a distribution build targeting Android 15
  (API 35) or higher with native libraries aligns uncompressed
  `.so` files to 16 KB (`zipalign -P 16`, Build-Tools 35+),
  verifies the final signed APK's entry offsets and every
  64-bit library's ELF load-segment and RELRO alignment
  itself, and fails with the named library and the fix when
  any half cannot be proven. The AAB carries an explicit
  `PAGE_ALIGNMENT_16K` bundle configuration verified against
  the produced bundle. A packaging tool without `-P` (pre-35
  build-tools, including an old Termux `aapt` package) is
  probed by capability, named by `doctor`/setup and before
  the password prompt, and stops such a build instead of
  silently producing an APK Play would reject. Debug builds
  and targets below 35 warn and continue; apps without native
  libraries are untouched.
- **Windows test fixture and artifact collection fixed** —
  the scan-tool PATH test fixture uses a Windows-resolvable
  `jadx.bat` name, and CI artifact collection no longer masks
  the real failure when a step fails before isolation.
- **`tamk update` from v2.0.0-beta.4 reaches this release** —
  beta.4 carries the channel-aware update, so beta-to-beta is
  `tamk update` again, with checksum verification and the
  atomic swap. **One last manual download** remains only for
  v2.0.0-beta.2/v2.0.0-beta.3, whose binaries refuse
  prerelease targets.

Still present from earlier betas: the MCP server for AI
clients (`tamk mcp [--workspace <dir>]`, 21 typed tools
confined to the workspace, keystore password only from
`TAMK_KEYSTORE_PASSWORD`, no pairing code, stdout JSON-RPC
only), PNG app preview without installing (`tamk preview`,
honest fidelity per environment, internal WebApp wireframe
fallback), the full security scan (`tamk scan <apk|aab>
[--deep]`) and pinned jadx 1.5.7 / apktool 3.0.3 in
`tamk setup --scan-tools`.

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
- The test suite: 643 cases covering the migrated packages,
  including the MCP protocol, preview fidelity per
  environment, scan findings, the channel-aware update
  matrix, the 16 KB alignment gate and Java/mixed projects.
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
- Java proven end to end: the beta binary created javaLab,
  ran its JUnit tests and lint, and built signed release APK
  and AAB with no kotlin-stdlib in the DEX; on a real Termux
  device javaLab was created, built and tested without
  installing anything. The 16 KB gate was proven with a real
  project carrying a native library: `.so` at a 16 KB
  boundary, independent `zipalign -c -P 16` verification
  successful, and a 4 KB-aligned ELF failing the preflight
  naming the library.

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
- **`tamk update` from v2.0.0-beta.2/v2.0.0-beta.3 still
  needs one manual download**: those binaries refuse
  prerelease targets. From v2.0.0-beta.4 on, beta-to-beta
  updates work through `tamk update`, and a stable build is
  still never pushed onto a prerelease.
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
