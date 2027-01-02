# tamk experimental Gecko migration (latest published: 2.0.0-beta.6)

> **Experimental. Not the official tamk release.**
>
> This directory is the whole tamk program migrated from Go to
> the Gecko language, published as the experimental prerelease
> [v2.0.0-beta.6](https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.6).
> The official, supported version of tamk remains the Go
> implementation on the `main` branch until the migration is
> proven safe. Nothing built from here is a stable or official
> release. Concurrency is proven behaviorally, not race-checked
> (the Gecko toolchain has no race-detector equivalent yet); the
> owner accepted that risk explicitly on 2026-12-21 for this
> prerelease only.

## Branch flow

- `main` — official release line, in Go. Untouched by the migration.
- `test` — where migration slices are attempted and proven.
- `beta` — only slices that passed on `test` land here. The latest
  **published** prerelease from it is `v2.0.0-beta.6`; the branch is
  ahead of that tag with **no new release published yet**: the Java
  template renamed to `tasker` (edit mode, icon and color picker,
  theme-selector height fix; `taker`/`javaLab` remain deprecated
  creation aliases), the dead `security` config block and
  write-only project fields removed, and Linux Landlock filesystem
  confinement for the children that parse untrusted packages or run
  downloaded code (deep-scan jadx/apktool, the update-probe binary,
  the `tamk test` JVM — read what they need, write only in scratch,
  classic TCP refused; Landlock TCP rights do not cover MPTCP, and
  where Landlock is unavailable the child runs unconfined and the
  log/report says so). Still experimental, still not official.

## What is migrated

- `src/valueobject/` — the domain value objects (project name,
  package name and semantic version validation), rewritten in
  Gecko with the same behavior and the same test cases as the Go
  originals in `internal/domain/valueobject/`.
- `src/qrcode/` — the install QR code renderer (`pkg/qrcode` in
  Go), on the same external QR library, resolved through `gpm`.
- `src/tamkerrors/` — the shared sentinel errors and `BuildError`
  (`pkg/errors` in Go; the Gecko package cannot be named `errors`
  because a local directory with that name shadows the standard
  library package project-wide).
- `src/entity/` — the domain entities (project, build, security,
  templates, update), including `NormalizeTypeFields`.
- `src/repository/` — the four repository contracts, redesigned as
  base classes implementations extend (Gecko has no behavioral
  interface type). Their consumer in the beta is the test suite
  until the use-case slice migrates.
- `src/assets/` — the logo art and its parser (`assets/` in Go),
  embedded in the binary; the beta banner renders the compact
  variant from any working directory.
- `src/bundled/` — the embedded templates, install pages and
  library catalog (`internal/bundled/` in Go), with the same
  override precedence: a user file under TAMK_HOME wins, a broken
  override fails loudly, pages have no override. Its consumer in
  the beta is the test suite until the wizard and use-case slices
  migrate. While both lines ship, its asset files are
  byte-identical copies of the Go tree's, kept honest by a test
  that compares the two trees file by file.
- `src/config/` — runtime configuration (`internal/config/` in
  Go): environment detection (Termux first, then the distro),
  state paths from the one root (`TAMK_HOME` or `$HOME/.tamk`,
  with `TAMK_DEV_DIR`/`TAMK_SDK_PATH`/`TAMK_KEYSTORE`/
  `TAMK_PROJECT_DIR` overrides recorded as explicit), home and
  temporary-directory resolution that never falls back to `/root`
  or `/tmp` inside Termux, `DisplayPath`, `SecurePath` and the
  default SDK levels. The beta `version` command is its consumer,
  showing the detected environment and the state directory the
  same way the official release does. Reading `tamk.config` does
  not live in this package in either line; it belongs to the
  entity and filesystem-repository slices.
- `src/logger/` — the terminal logger (`pkg/logger` in Go): one
  labeled line per event (`[INFO]`, `[STEP]`, `[ OK ]`, `[WARN]`,
  `[ERROR]`, `[DEBUG]`), no date prefix, color decided by the
  stream the line actually goes to and only on a real terminal
  (never a pipe, `NO_COLOR` or `TERM=dumb`), detail gated behind
  verbose. The beta entry point is its consumer: `-V`/`--verbose`
  anywhere on the command line, errors labeled, configuration
  detail only behind verbose.
- `src/progress/` — the loading spinner (`pkg/progress` in Go):
  ASCII frames (braille renders as tofu in phone fonts), real
  elapsed time, a percentage only from measured progress fed
  through `SetDetail`/`BytesDetail`, plain start/finish lines in
  a pipe with no escape codes, concurrent-safe, and a finish
  that joins the animation goroutine so nothing writes after it.
  Its consumers are the use cases that download (setup, libs,
  update), fed the real bytes the download writes. There is no
  `download` CLI command.
- `src/terminal/` — terminal detection and size over
  `golang.org/x/term`, the leaf behind the logger, progress bar
  and wizard call sites. The masked password prompt stays with
  the CLI slice.
- `src/download/` — the single hardened download path
  (`pkg/download` in Go): HTTPS only (loopback HTTP for local
  testing), status checked with a recoverable `HTTPError`, size
  limited before and while streaming, redirects that cannot
  downgrade, embedded credentials refused, and files landed by
  temp file + rename so a failed download never leaves a
  truncated artifact or follows a symlink at the destination.
  Measured progress feeds the spinner; its consumers are the
  use cases that download (setup, libs, update). There is no
  `download` CLI command.
- `src/filesystem/` — the file-backed repositories
  (`internal/repository/filesystem/` in Go), extending the
  slice 3 contracts: project config read/validated/written
  (legacy `author`/`icon_source_url` migrated on save, fields of
  another engine dropped), build-cache fingerprint and record,
  and templates (override-then-embed precedence, single-pass
  placeholder escaping per destination type, mappings for every
  type and named template). Writes are atomic, destinations
  escaping the project — lexically or through a symlinked
  directory — are refused, and a symlinked destination is
  replaced, never followed. Its consumers are the use cases
  (create/build/dev/...). There is no `project` CLI command.
- `src/tools/` — the build-tools layer (`internal/tools/` in
  Go), whole: the one tool catalog, JDK resolution (PATH, then
  `JAVA_HOME`, then the Termux JVM tree, then the managed copy,
  then desktop locations), pinned managed copies winning over
  PATH with Termux shebang repair, minimum-version probes, the
  single embedded Android platform extracted to
  `~/.tamk/tools/<os>/android.jar` with the legacy duplicate
  migrated only on a SHA-256 match, and per-OS managers behind
  the `ToolManager` base class (system manager off Windows,
  embedded manager on Windows, each stubbed on the other side).
  The Android platform (21,500,314 bytes) is embedded in every
  build; the Windows set (101,785,972 bytes) is embedded only
  in the Windows build through a build-tagged file, proven by
  the cross-build sizes. Its consumers are the build/setup use
  cases. There is no `tools` CLI command. Devices/adb and the per-RAM Java heap
  do not live in this package in either line; they stay with
  the use-case slice.
- `src/usecase/` — every use case (`internal/usecase/` in Go):
  project creation and build (debug, release and AAB, signed and
  verified), dev mode, install page, devices, libraries, setup,
  run and update orchestration.
- `src/updaterepo/` — update checking against the release API,
  with prerelease selection only for prerelease builds and no
  downgrade or reinstall ever offered.
- `src/cli/` and `src/main.gk` — the whole official command
  surface on cobra/pflag via `gpm`: create (wizard and flags),
  build, dev, install, device, libs, setup, run, shell, update,
  version and completions for bash/zsh/fish/powershell, with the
  experimental notice on every version surface.

The migration is complete (11 of 11 slices; 631 tests passing at that point; 646/646 measured on the current branch HEAD on 2027-01-02, the same count as the published beta.6 suite)
and was proven on a real Android phone under Termux: an
exhaustive sweep of every command and subcommand, project
creation from every template family, and signed release builds
for the simple, counter (Compose) and webLab templates.
v2.0.0-beta.1 added doctor, lockfile/checksums, build profiles and
reports, Gradle export/import, lint/analyze/test, launch,
WebApp capabilities, signed templates, generated CI and signed
OTA for internal WebApp assets. Known limits: Windows and
macOS beta binaries are cross-built, not yet run on real
Windows/macOS; Play internal is a generated workflow never run
against Google Play; NDK/C/C++ and WebApp camera/files/
biometrics are not included. v2.0.0-beta.2 rebuilt that
surface with Gecko master `e4c53d66e` from a clean tree,
unstripped. v2.0.0-beta.3 adds the MCP server for AI clients
(`tamk mcp`, 21 workspace-confined tools), PNG app preview
without installing (`tamk preview`, honest fidelity per app
type) and the full security scan (`tamk scan`, deep
jadx/apktool pinned by `tamk setup --scan-tools`), on the
same clean `e4c53d66e` toolchain, unstripped. v2.0.0-beta.4
fixes what the real-Termux validation of beta.3 found:
preview listing probes the engines actually installed and
promises only the fidelity generation delivers, internal
WebApp previews fall back to a labeled wireframe without
Chromium, the wireframe footer fits the PNG, the opencode
MCP setup is documented, and `tamk update` is channel-aware
(beta builds update to the next beta; reaching beta.6 from
beta.2/beta.3 is one last manual download). v2.0.0-beta.5
adds Java as a first-class project language (the Java template
then named `javaLab`/`taker` — renamed `tasker` only after
beta.6, still unpublished —, `--language kotlin|java|mixed`, pure-Java projects
with no Kotlin compiler and no kotlin-stdlib shipped) and the
hard 16 KB page-alignment gate for distribution builds
targeting API 35+ with native libraries. v2.0.0-beta.6 is
built with Gecko master `6c45553` (network-confined
`gpm`/driver, checksum-database transparency verification,
the `crypto/tls` cross-signature fix) and fixes `tamk update`
on git-describe development builds: the channel comes from
the base tag, and a stable channel with no stable release
published answers honestly, naming the prerelease as a
manual download only. The published v2.0.0-beta.5 updates to
it through `tamk update`.

Ready-made binaries (no toolchain needed) are on the
[prerelease page](https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.6);
verify downloads against its `SHA256SUMS.txt`.

## Building

Requires the Gecko toolchain (`gecko` and `gpm`). No Go
installation is needed to build or run this project. The beta
is developed and tested against Gecko master `6c45553` or
newer (network-confined `gpm`/driver — the driver never
fetches, the lockfile is the graph — checksum-database
transparency verification, the `crypto/tls` cross-signature
fix, trimpath by default, cached run/test links, seeded
standard-library cache, structured diagnostics with stable
codes, `gecko cache`, opt-in `build -strip`, and a
`gecko-lsp` with diagnostics, hover and go-to-definition).
That toolchain was evaluated against the full beta suite
(646/646) on 2026-12-30, and the published v2.0.0-beta.6
carries it.
Older toolchains may still build it, but the release script
warns when the toolchain predates that point.

```bash
cd gecko
gpm install
gecko test
gecko build -o tamk-beta .
./tamk-beta version
```

Useful while developing here: `gecko build -json` prints
diagnostics as JSON lines with stable codes for scripts and
CI, `gecko cache info` reports the build-cache areas and
`gecko cache clean` empties them safely (package modules are
gpm's and are never touched), and `gecko-lsp` from the same
distribution gives editor diagnostics, hover and definition
over `src/`. Release artifacts are built unstripped on
purpose: `-strip` measured about 15% smaller on linux/amd64
but costs symbol names in panic traces, which an experimental
beta needs; `TAMK_BETA_STRIP=1 scripts/release-beta.sh` opts
in explicitly.

The migration plan, inventory and slice status live in
`../documentation/GECKO_MIGRATION.md`.
