# 📋 T.A.M.K Changelog

All notable changes. Format based on [Keep a Changelog](https://keepachangelog.com/), adhering to [Semantic Versioning](https://semver.org/).

---

## [Unreleased]

### Security

- **Deep-scan tools are Landlock-confined on Linux and run with
  an allowlisted environment.** jadx and apktool parse an
  untrusted package; on Linux they now run under a Landlock
  ruleset (the Go 1.28 `syscall.SysProcAttr` fields the Gecko
  standard library inherits from its go1.28rc1 pin) that grants
  read/execute on the system and tool directories, read on the
  package, and write only inside the scan scratch, with classic
  TCP bind/connect refused. Landlock's TCP rights do not cover
  MPTCP, so the report says exactly that and no network barrier
  is claimed. Where Landlock is unavailable the tool still runs
  and the report names it unconfined. On every platform the
  tools also get an allowlisted environment (never the caller's
  tokens or keystore password) and a scratch HOME/JVM temp
  directory. The official Go line gets the environment and
  scratch home now and the confinement when it moves to
  Go 1.28.
- **The update probe and `tamk test` are confined the same
  way.** The downloaded update binary probed before install
  runs on Linux under Landlock with read/execute on itself and
  the system and write only inside a scratch directory; the
  compilers and JVM behind `tamk test` read the project and
  classpath and write only inside the test scratch, and the
  test result carries a `confinement` note. Classic TCP is
  refused; MPTCP is not covered by Landlock and no network
  barrier is claimed. A confinement failure is fail-open and
  named in the log or result, never silent and never a reason
  to break a legitimate update or test run. Every platform
  also gets the allowlisted environment and scratch home, so
  neither child inherits caller tokens or the keystore
  password. The official Go line ships the environment and
  scratch home now and names both children unconfined on Linux
  until the Go 1.28 move.

### Fixed

- **Dead surface removed, config typos refused.** Two bundled
  templates nothing referenced (`icon_circle`, `segment_idle`)
  and the write-only fields and contracts the audit proved dead
  are gone. An unknown top-level field in `tamk.config` or
  `libraries.json` is now refused by name, while legacy keys
  (`security`, `debug_password`, `author`, `icon_source_url`,
  the catalog `version`, devices' `last_seen`) still load and
  drop on the next save. Redefining the built-in `debug` or
  `release` build profile is an error instead of being silently
  ignored, community-template creation refuses `--version` and
  `--language` (the template declares both), the HMR bridge acts
  on `js-update` pushes, `tamk doctor` reports the recorded
  community-template origin with its author fingerprint, and a
  `--guardian` build whose app never starts the security modules
  says so instead of implying active protection. The MCP
  `list_libraries` catalog matches the official line: `category`
  is the display name and each entry carries `group`/`artifact`
  (no `categoryName`).
- **Dead config surface removed.** The documented `security`
  block in `tamk.config` (enabled/level/guardian toggles) was
  loaded and re-saved but no consumer ever read it: Guardian is
  switched on by `--guardian` or a build profile, and the module
  always carries the full check set. The block, its entity types
  and the write-only `KeystorePath`/`CreatedAt`/`UpdatedAt`
  project fields are gone. An old config carrying `security` (or
  stray keys such as `debug_password` from the removed
  `configs/config.yaml` sample) still loads, and the next save
  drops the dead fields.

- **Tasker theme selector no longer stretches over the whole
  screen.** The sliding indicator is `match_parent` tall, and
  inside a `wrap_content` frame that stretched the selector to
  the full display height on a real device, hiding the task
  list. The selector now has a fixed pill height, with a
  regression test keeping it bounded.

### Changed

- **tamk now expands to Toolkit for Android Management and
  Compilation** (the K is a wildcard letter standing for the C
  in Compilation), replacing the old expansion on every surface:
  banner, version, help, installers, MCP, README and docs. The
  command, repository and binary names are unchanged.
- **The `javaLab` template is now `tasker`** (app `Tasker`), a
  redesigned task inbox: true-black dark theme by default with
  an orange accent (no green tint), one-tap Dark/Light/Auto
  segmented theme selector with a sliding indicator, search,
  categories, duration badges and chips, add/edit with a
  per-task icon and card color (the pencil toggles edit mode,
  + always creates), visible delete plus long-press delete with
  undo, and an original clipboard-and-clock launcher icon drawn
  inside the adaptive-icon safe zone. `taker` and `javaLab`
  remain deprecated creation aliases, never listed. This fixes
  the theme toggle needing two taps to leave dark on a dark
  system (the old cycle passed through "system", which looked
  unchanged) and long-press delete never firing (the row's
  checkbox consumed the gesture).

### Added

- **Java is a first-class project language** (official and
  experimental Gecko lines), with the new `javaLab` template
  (JavaLab: XML task list in pure Java — persistence, persisted
  system/light/dark theme, edge-to-edge insets, `TamkLog`, JUnit
  test, no unused permissions). Projects record
  `"language": "kotlin" | "java" | "mixed"` in `tamk.config`
  (absent means Kotlin, so old projects are untouched) and the
  build discovers real `.kt`/`.java` sources in both roots, so
  mixed Kotlin+Java compiles in both directions (Kotlin first
  with Java as symbols, then `javac` 17 against android.jar, the
  Kotlin output, R and library jars; D8/R8 desugar for the
  manifest minSdk). A pure-Java XML app needs no Kotlin compiler
  and ships no kotlin-stdlib; generated `TamkLog`,
  `TamkBuildProfile` and the release signature guard are Java in
  a Java-only build. `--language` works on create by flag and
  wizard (Compose/WebApp record `mixed`, their runtime is
  Kotlin; Guardian stays a Kotlin module and says so in the
  build log), and test/lint/preview/doctor/Gradle export-import/
  MCP/library catalog all carry the language. Reference with
  examples, limits and official links:
  [documentation/JAVA.md](JAVA.md).
- **Scan no longer flags a package name as DEX source
  metadata**: a segment such as `javalab` contains `.java` but
  is not a source file name; the check now requires a real
  `Name.kt`/`Name.java` file name.

### Fixed

- **`tamk update` on a git-describe development build answers by
  channel instead of failing to parse its own version** (official
  and experimental Gecko lines): a stamp such as
  `1.0.0-177-g06f745c` is a development build past the `v1.0.0`
  tag on the stable channel (and `2.0.0-beta.5-3-gabcdef0` stays
  on the beta channel), ordering after its tag and before any
  later release, so its own tag is never offered as a downgrade.
  With no stable release published, the command now says so
  plainly — naming the experimental prerelease as a manual
  download only — and exits like "no updates", instead of
  `invalid current version` or a silent nothing. The readable
  git-describe stamp is kept; the parser is what learned it.
- **16 KB page alignment is aligned and verified, never assumed**
  (official and experimental Gecko lines): APKs with native
  libraries were aligned with the legacy 4 KB page alignment
  (`zipalign -p 4`), ELF alignment was never checked, and the AAB
  never asked Play for 16 KB alignment — an app could build green
  and still be rejected for 16 KB page devices. Now a distribution
  build targeting Android 15 (API 35) or higher with native
  libraries aligns uncompressed `.so` files to 16 KB
  (`zipalign -P 16`, Build-Tools 35+), verifies the final signed
  APK's entry offsets and every 64-bit library's ELF load-segment
  and RELRO alignment itself, and fails with the named library and
  the fix when any half cannot be proven. The AAB carries an
  explicit bundle configuration (`PAGE_ALIGNMENT_16K`, native
  libraries uncompressed) verified against the produced bundle.
  A packaging tool without `-P` (pre-35 build-tools, including an
  old Termux `aapt` package) is probed by capability, named by
  `doctor`/setup and before the password prompt, and stops such a
  build instead of silently producing an unapproved APK; setup
  re-provisions the pinned copy where it can download. Debug
  builds and targets below 35 warn and continue; apps without
  native libraries are untouched. The dev assets rebuild no
  longer signs an unaligned APK when alignment fails.
- **Windows CI artifact collection no longer masks the real
  failure**: the always-run collect step built paths from
  `TAMK_WORK`, which only the isolation step sets, so a vet, test
  or build failure before isolation also failed collection with a
  null `Join-Path` base. It now collects whatever exists and says
  so when isolation never ran; the original step failure remains
  the job's failure.
- **Preview fidelity tells the truth about this environment, and
  update respects its channel** (official and experimental Gecko
  lines): `list_previews`/`tamk preview --list` now probe for a
  headless Chromium (`PATH`/`TAMK_CHROME`) and the Android CLI
  (`PATH`/`TAMK_ANDROID_CLI`) and report the fidelity and engine
  generation would actually deliver here, with a warning naming
  the setup step when degraded — listing and generation share one
  plan, so a Termux without those engines no longer hears
  `faithful` and receives a wireframe or an error. An internal
  WebApp without a browser falls back to a labeled approximate
  wireframe drawn statically from the local HTML (no JavaScript,
  nothing fetched); an external WebApp without a browser is
  `unavailable` instead of an invented picture. The wireframe
  footer label now fits every supported size, descenders
  included. `documentation/MCP.md` documents the opencode setup
  proven on a real Termux device. `tamk update` is channel-aware:
  a prerelease build updates to the next prerelease or the stable
  after it, a stable build is never pushed onto a prerelease,
  drafts/same-version/downgrades are never offered, and version
  ordering is full semver including prereleases — effective from
  the next publication of each line, so already-published
  binaries that refused prerelease targets need one last manual
  download.

### Added

- **Pinned deep-scan tools in setup**: `tamk setup --scan-tools`
  downloads the official jadx 1.5.7 and apktool 3.0.3 releases
  (about 90 MB together, so the default setup never fetches them),
  verifies each artifact against its pinned SHA-256 before
  extracting or running anything, installs atomically under
  `$TAMK_HOME/tools/scan/`, and probes the staged copies before
  they land. Re-running is idempotent (a healthy pinned copy
  downloads nothing), a corrupt copy is repaired, and `--force`
  re-downloads. Both run as jars through the resolved JDK, so the
  same layout works on Termux, Linux, macOS and Windows with no
  shell wrapper. Resolution precedence for `scan --deep` and
  `doctor` is explicit path, `TAMK_JADX`/`TAMK_APKTOOL`, the
  managed pinned copy, then `PATH`; absence is doctor `info`,
  never a build-environment failure, and a skipped deep scan
  names `tamk setup --scan-tools`. No MCP setup/download tool was
  added: `scan_app` deep simply uses the managed copies when
  installed.

### Added

- **App preview without installing, and a full security scan**:
  `tamk preview` renders one screen to PNG — a real
  headless-Chromium screenshot for WebApps (network off unless
  `--allow-network`), the Android CLI preview engine for Compose
  `@Preview` when installed, and a labeled approximate wireframe
  for XML layouts, Compose without that engine and console apps;
  `--faithful` refuses the wireframe and names the setup step.
  The counter template now ships a `@Preview` composable.
  `tamk scan <apk|aab> [--deep]` audits a built package
  (exported components, permissions, deep links, signature, DEX
  indicators, redacted secrets, endpoints, obfuscation, guard)
  with severity/confidence per finding and an ordered correction
  plan; `--deep` adds jadx/apktool decompilation when installed
  and reports them as skipped with the setup step when absent.
  MCP gains `list_previews`, `preview_app` (PNG returned as image
  content for the agent to show the user) and `scan_app`, for 21
  tools. See documentation/MCP.md.

### Added

- **MCP server for AI clients**: `tamk mcp [--workspace <dir>]`
  serves the Model Context Protocol on stdio (revision
  2026-07-28 stateless with `server/discover`, plus the legacy
  `initialize` handshake back to 2024-11-05) with 18 typed tools
  over the same use cases as the CLI: `list_templates`,
  `list_apps`, `create_app`, `build_app`, `analyze_app`,
  `lint_app`, `test_app`, `doctor`, `list_devices`,
  `adb_connect`, `install_app`, `launch_app`, `get_logs`,
  `export_gradle`, `import_gradle`, `lock_project`,
  `check_lock` and `list_libraries`. Tools are confined to the
  workspace root after symlink resolution, the keystore password
  comes only from `TAMK_KEYSTORE_PASSWORD` in the server
  environment (never a tool argument), pairing codes are not
  accepted, and stdout carries JSON-RPC only. No HTTP transport,
  no shell tool, no silent downloads. See documentation/MCP.md.

### Added

- **Doctor, profiles, lockfile, quality commands, Gradle bridge,
  launch, generated CI, OTA and community templates**:
  `tamk doctor [--json]` measures the machine (tools, versions,
  paths, disk, memory, devices, project) without changing it and
  exits non-zero on failure. Build profiles in `tamk.config`
  (development/staging/production written into new projects, plus
  built-in debug/release) carry API URL, package/version suffix,
  target and their own signing key; `version_code` and per-project
  `dependencies` are recorded in the config. Every build writes
  `tamk.lock.json` (SHA-256 pins for tool archives and resolved
  dependencies; changed bytes under the same coordinate are
  refused) and `.tamk/build-report.json` (real duration, cache
  state, artifact sizes and delta); `tamk lock [--check]` and
  `tamk build --locked` gate CI on it. Tool downloads are verified
  against SHA-256 pins measured from the official archives,
  including the Windows tool set. `tamk lint` (tamk's own rules,
  not Android Lint), `tamk test` (JUnit 5 JVM tests) and
  `tamk analyze` (APK/AAB permissions, components, native libs,
  sizes, signature) check the generated app. `tamk launch` builds,
  installs, opens the app and follows logs in one command.
  `tamk export` writes a standard Gradle project and
  `tamk import` reads a simple one without executing it, refusing
  unsupported constructs by name. WebApp native capabilities
  (share, clipboard, vibrate, device info, secure storage) are
  denied by default and generated only when declared in
  `tamk.config`. `tamk ota` publishes signed updates for internal
  WebApp assets only, with sequence/channel/runtime checks and
  rollback by forward publish. `tamk template` installs signed
  community templates with a pinned author fingerprint (no central
  registry). `tamk ci generate` writes a GitHub Actions workflow
  for the project; the optional Play internal job is experimental
  and has not been executed against Google Play. The keystore
  password is read from `TAMK_KEYSTORE_PASSWORD` (the CI path)
  before the prompt. See
  documentation/DOCTOR_PROFILES_QUALITY.md.

### Added

- **`tamk device`**: connect the phone or emulator tamk installs
  to and logs from, by the method that fits the system it runs on:
  USB and emulator on Linux/macOS/Windows, Wi-Fi with
  wireless-debugging pairing (Android 11+) everywhere including
  Termux on the same phone, the local-network QR install page, and
  same-phone mode in Termux. `list`/`status` show real device
  states, `methods` prints the method x system matrix with the
  recommended method per system, and a method that does not exist
  on the current system is refused naming the alternative and the
  recommended one instead of failing raw or pretending support.
  (The `list`/`status` subcommand spellings from this entry were
  removed before release; see Changed.)
  The pairing code is only read at a masked prompt and handed to
  adb on stdin (no flag, never logged or stored); Wi-Fi connect
  retries a bounded number of times with clean reasons, raw adb
  detail only under `-V/--verbose`; missing adb names the exact
  install step per system and downloads nothing in silence. A
  successful connect is remembered, so plain `tamk logs` and the
  new `tamk install --adb` reach that device; `tamk install` and
  `tamk logs` both accept `--device <serial|host:port>` and
  `--method <usb|wifi|emulator|lan|local>` with the same meaning,
  existing flags unchanged. See documentation/DEVICE_CONNECTION.md.
- **Known devices with ids, guided wireless flow, quiet logs**:
  `tamk device --list` lists known devices with short stable ids
  and real states (ready, unauthorized, offline, known but
  disconnected), `tamk device --connect` walks the two
  wireless-debugging ports in order (pairing address and code from
  the 'Pair device with pairing code' screen, then the connect
  address from the main screen) and warns on the spot when the
  pairing address is typed where the connect address belongs —
  including a later connect to the address that just paired — and
  `tamk device --remove <id>` forgets a device, disconnecting it
  first when connected over Wi-Fi. The subcommands remain as
  aliases. The registry (`~/.tamk/devices.json`, 0600, atomic;
  the old `device.json` migrates into it) never holds a pairing
  code, ids survive Wi-Fi port changes and are never reused, and
  `tamk install --device <id>` / `tamk logs --device <id>` resolve
  an id with the real state verified first. Mistyped addresses
  (an IP part over 255, a missing port, `user@host`) are refused
  with the problem named before adb ever sees them. `tamk logs`
  now shows only the app's own lines by default; `--all` widens to
  the whole app process plus system lines about the package, with
  secret redaction in both modes.

- **Pairing code from a connected device (optional shortcut)**:
  `tamk device pair --from-connected [id|serial]`, also offered
  inside the guided flow when exactly one phone is ready, asks an
  already connected, trusted device to enable its wireless
  pairing code (`adb mdns enable-code`, platform-tools 37.0.4+ —
  still a canary in December 2026, so most adb installs do not
  have it yet). Capability is probed first and the attempt is
  bounded by a short timeout against a ready serial only, so an
  adb without mDNS (for example Termux `android-tools`), no ready
  device, or a device that does not answer falls back to the
  manual pairing screen with a clean message instead of a raw adb
  error or a hang. It cannot do a first pairing (an untrusted host
  has no connection to ask through) and does not pair by itself:
  the pairing address and code are still read on the phone, and
  the code is never stored or logged. See
  documentation/DEVICE_CONNECTION.md.

### Fixed

- **JDK directory order is numeric, not lexicographic**: when
  several JVMs sit side by side (`$PREFIX/lib/jvm` on Termux,
  `/usr/lib/jvm`, the macOS JVM root) and the pinned
  `java-21-openjdk` is absent, the resolver now tries the newest
  version first by numeric component. As text, `java-9-openjdk`
  sorted ahead of `java-17-openjdk` and `21.0.2` ahead of
  `21.0.10`, so the older JDK shadowed the newer one. Build-tools
  resolution never had the defect: the managed copy lives in one
  flat pinned directory (no version subdirectories to order), and
  tool versions already compared numerically per component
  (`35.0.10` > `35.0.2`, now pinned by a regression case).
- **Device input validation and output format**: an address that
  starts with a digit and contains dots is an IP address, which is
  only numbers and dots, so a letter inside it (for example
  `192.1y81.18:28189`) is now refused on the spot instead of
  passing as a hostname and advancing the guided flow to the
  pairing code; ports are digits only, and the pairing code is
  exactly six digits with no letters or spaces, re-asked when
  mistyped so no pairing attempt is spent on it. `tamk device
  --list` prints an aligned table (ID, address, method, status,
  name) that stacks into labeled blocks on narrow terminals, with
  hints and id instructions on their own lines below; `tamk
  device` is spaced blocks (system, devices, default, next steps)
  and `tamk device methods` fits a phone-width terminal.

### Changed

- **One `android.jar`, no platform download in setup**: the base
  Android platform jar now lives in exactly one managed copy,
  `~/.tamk/tools/<os>/android.jar`, extracted from the binary.
  Setup no longer downloads the platform archive to keep a
  second, byte-identical copy under `development/sdk/` (that
  directory now holds only the debug keystore). The old duplicate
  is removed by setup/builds after a SHA-256 proof it is the same
  file; a copy that differs is kept, named, and no longer used.
  `TAMK_SDK_PATH` and a jar under an explicit `TAMK_DEV_DIR`
  remain explicit overrides that win and are never written to.
  Newer platform jars a library requires stay separate under
  `cache/sdk/`.

- **One canonical form per device action, human errors, shell
  parity**: `tamk device` no longer duplicates its flag actions as
  subcommands. Status is plain `tamk device`, listing is
  `--list`, connecting is `--connect`, removing is `--remove
  <id>`; `pair`, `disconnect`, `use` and `methods` remain
  subcommands because they have no flag form. Typing a removed
  spelling (`device list`, `device connect --method usb`, ...)
  answers with the canonical form, target included, instead of
  running or failing raw. Help topics accept a hyphen for every
  subcommand (`tamk help device-use` = `tamk help device use`).
  Usage errors across the CLI now say what went wrong and the
  correct form, with a suggestion when one is close (`tamk i`,
  `tamk install device 1` pointing at `--device 1`, unknown
  flags, extra arguments) — never a date/time stamp and never
  library phrasing. Wi-Fi connect retries print the full reason
  once and short lines after that. `tamk shell` runs the same
  commands as the CLI (including `libs`, `templates`,
  `install --device`, `create --template`) with the same help
  and error format, instead of its own drifting copies.

- **`tamk install` page**: the download page served to the phone is
  now a real page (HTML/CSS/JS under `internal/bundled/pages/install/`,
  embedded in the binary, no override) instead of markup embedded in
  Go source. It shows the app name, version (from `tamk.config`),
  size and file name, follows the phone's light/dark theme with a
  manual toggle, and walks through the Android install steps. The
  session token still gates the page, its assets and the APK; every
  response carries a restrictive CSP, `nosniff`, `no-store` and
  `no-referrer`, and the APK bytes are served exactly as built.


- **No readable generated names in distribution builds**: the
  signature-check classes (component factory, Application, provider
  and the verifier) are now generated with illegible names in the
  flat obfuscated package, derived per application package, instead
  of shipping as readable `TamkGuard*` classes next to a package of
  dictionary names. Manifest components in the application package
  (activities, services, receivers, providers, a custom
  Application, backup agent, alias targets) are declared in the
  shipped manifest under illegible names too, with R8 forced to the
  same names, so `MainActivity` and friends no longer appear
  readable in the manifest or the DEX. The provider authority and
  the wrapped-factory meta-data are neutral/encoded, injected
  hardening resources have opaque names, and the build fails if a
  readable generated name survives in the DEX or the manifest, or if
  a project keep rule pins a component name the manifest already
  renamed. This makes the check harder to find and remove; it does
  not make it impossible. Debug builds stay readable on purpose.
  Neutral names elsewhere in the distribution package: the app log
  file is `logs/app.log` (the legacy `logs/tamk.log` is still read
  by `tamk logs --source file`), sealed WebApp assets live under
  `assets/app-web/` served from `https://appassets.invalid/` (the
  origin change resets WebView local storage for existing installs),
  and the WebApp template refresh actions are scoped to the
  application package. See documentation/SECURITY_HARDENING.md.

### Added

- **`tamk logs`**: the installed app's logs, filtered to the
  project (`-p/--project`, or `--package`), following in real time
  over adb (USB, emulator, Wi-Fi/wireless debugging via
  `--device host:port`), with `--level`, `--tag`, `-n/--lines`,
  `--no-follow` and `--clear`. Templates and the generated runtime
  emit structured logs under the fixed `tamk` tag in debug and
  release builds alike, WebView console messages and load errors
  are captured (query strings never logged), and crashes print
  with their stack across restarts. The same lines land in a
  rotating `logs/tamk.log` in the app external files directory,
  readable with `--source file` after the logcat buffer rotates.
  Messages are sanitized first (URL queries dropped, common secret
  assignments redacted, lines truncated). On the same phone in
  Termux, Android's per-uid logcat isolation blocks direct access,
  so the command explains that and points at wireless debugging
  paired to the same phone. Release builds now keep `Log.i` and
  above (only verbose/debug are compiled out). See
  documentation/APP_LOGS.md.


- **Signature check at every startup layer**: the distribution
  build now verifies the signing certificate at the earliest point
  each Android version allows, so code added to a re-signed copy
  does not run before the check stops the process. A generated
  component factory (API 28+, wrapping any factory the project or
  a library declares) verifies from the APK signing block before
  the `Application` class loads and before any activity, service,
  receiver or provider is created, in every process; a generated
  `Application` verifies in `attachBaseContext` when the project
  declares none of its own; and the guard provider now runs at the
  maximum `initOrder` in the main process and every secondary
  process the manifest uses, with tying providers clamped below
  it. `android:zygotePreloadName` is removed with a warning
  (preload code runs before any check is possible). A custom
  `Application` is kept as declared and the build warns that below
  API 28 its constructor and `attachBaseContext` run before the
  provider layer. Still not DRM: removing the guard declarations
  from a tampered APK remains possible. See
  documentation/SECURITY_HARDENING.md.

- **Named templates in `tamk create`** (`--template`): `simple`
  creates `notify`, an XML notification lab with a persisted
  light/dark theme (system by default) and every notification
  style working for real: basic with editable title/text,
  BigText, BigPicture, Inbox, progress, actions, direct reply
  (RemoteInput), grouped with summary, silent and urgent channels
  and an inexact scheduled reminder that needs no exact-alarm
  permission — POST_NOTIFICATIONS asked at runtime with an
  on-screen explanation, tap opens the app, bell icon; `counter` creates
  `Counter`, the Compose tap counter; `webLab` creates `WebLab`,
  a WebApp with internal assets or an external URL. A template
  implies its type/framework and supplies the default app name
  (an informed `--name` always wins); template names ignore case
  (`weblab` = `webLab`, recorded canonically in `tamk.config`).
  `tamk templates` and `tamk create --list-templates` list the
  catalog, the wizard opens on the template choice (console and
  the plain `--type` starters stay available), and conflicting
  `--type`/`--framework` values fail instead of being overridden.
  Template files ship embedded and keep the `~/.tamk/templates/`
  override precedence. See documentation/TEMPLATES.md.

- **AAB carries R8 optimization stats (`r8.json`)**: distribution
  AAB builds embed `BUNDLE-METADATA/com.android.tools/r8.json` —
  the obfuscation/optimization/shrinking percentages Play reads —
  generated by R8 itself (`--build-metadata-output`), validated
  before embedding, with DEX checksums rewritten to the shipped
  (debug-stripped) DEX. It carries percentages and options only, no
  names; `mapping.txt` still never enters the package. An older R8
  from the PATH that cannot emit the metadata builds without it and
  says so. The managed build-tools pin moves from 35.0.1 to the
  current stable 37.0.0 (R8 9.2.4, aapt2 2.20), which is what makes
  the metadata available on the managed path; Termux keeps its
  native `aapt2`/`aapt` packages and only the jars update.

- **Clean build log, detail behind `-V`/`--verbose`**: the normal
  log shows only the human stages (preparing, compiling code,
  optimizing and protecting code, packaging, signing, ready with a
  short path, real elapsed time on the long stages) and never names
  the internal tools. Tool names, versions and origins, paths and
  the other backstage detail are debug-only, shown with
  `-V`/`--verbose`, so a verbose log still reproduces which tools
  ran. The same discipline covers setup, dev rebuilds and install.
  apksigner jar runs also cap JIT tiering
  (`-XX:TieredStopAtLevel=1`, ~0.8s measured on sign); long-running
  R8/D8 keep the full JIT.

- **Pinned build tools win over older PATH copies**: resolution
  prefers the managed pinned copy of every downloadable tool
  whenever one is present, over the PATH and Termux package
  locations, so an older device tool cannot silently change the
  result. `tamk setup` provisions the pin when a tool is missing
  or older than the supported minimum (Kotlin 2.5.0, R8/D8 9.2,
  aapt2 2.19, apksigner 0.9, zipalign 35, JDK 21); a current PATH
  tool is left alone and builds never download silently — they warn
  in plain language and point at `tamk setup`, with names and
  versions behind `--verbose`. An unknown version (zipalign on
  Termux) neither warns nor downloads.

- **Masked keystore password prompt**: every password prompt
  (create, build, dev, shell) now shows one asterisk per character
  typed, backspace erases it, pasted text works and Ctrl+C cancels
  cleanly with the terminal restored. The password itself is never
  echoed; without a terminal the previous plain-line behavior is
  unchanged.

- **`-p`/`--project` selects the project folder**: `tamk build -p
  MyApp`, `tamk dev -p MyApp` and `tamk install -p MyApp` work
  from outside the project, with a folder name, a relative path or
  an absolute path. `-p` used to be the keystore password
  shorthand; the password now comes from the masked prompt, or
  from the long `--password` flag for scripts. Using the old form
  (`tamk build -p <password>`) fails with a note explaining the
  change, without echoing the value back.

- **Bounded parallelism and a build governor**: independent build
  stages now run on pools sized from the device's CPU and RAM —
  Maven metadata and artifact downloads, AAR extraction, library
  resource compiles (aapt2), project/library hashing, file copies,
  web asset encryption and icon rendering — instead of fixed counts
  (32 metadata fetches, 8 downloads) or fully serial loops. App
  resources, library resources and WebApp staging also overlap.
  Heavy Java tools stay one at a time per build with their heap
  sized from RAM (including the SDK `-classpath` R8/D8 form, which
  previously missed the heap cap). Across processes, a governor
  admits only as many simultaneous heavy builds as the device can
  feed (one on a phone) and queues the rest fairly under
  `TAMK_HOME/build-locks`, with a clear waiting message, real
  elapsed time, stale-slot reclaim after a crash, and an explicit
  opt-out: `--parallel` or `TAMK_FORCE_PARALLEL=1`.
  `TAMK_BUILD_SLOTS` and `TAMK_JOBS` tune the limits.

- **Sign-in return link for external WebApps** (`auth_return_url`):
  after a Google sign-in that ran in a Custom Tab, the site can now
  redirect back into the app through a configured deep link
  (`myapp://auth/callback`) or verified https app link. The build
  declares the manifest intent-filter (`singleTop`, `autoVerify`
  for https) and the generated runtime lands the WebView on the
  same-origin page the site names with `?url=` — the one-time code
  exchange that creates the session inside the WebView, since the
  Custom Tab cookie belongs to the browser. The OAuth URL itself is
  opened exactly as the site built it; `redirect_uri` is never
  rewritten. Returning to the app without a return link reloads the
  page once instead of leaving a stale login screen. Set it in the
  wizard, with `--auth-return-url`, or later in `tamk.config`. See
  `documentation/WEBAPP_TEMPLATES.md`.

- **WebApp system bars, Google sign-in and protected local assets**:
  WebApps (and the XML/Compose templates) now handle edge-to-edge
  properly — real window insets keep content clear of the status and
  navigation bars on Android 15+, and the bars follow the loaded
  page's `theme-color`/background with matching icon contrast.
  Google sign-in/OAuth navigation opens in a Custom Tab
  (`androidx.browser`, resolved only for WebApp builds) instead of
  the embedded WebView Google blocks; no user agent is spoofed, and
  the session limit is documented. Internal WebApp assets are
  AES-256-GCM encrypted with opaque names in distribution builds
  and decrypted at runtime from a virtual https origin; `--debug`
  keeps them readable. See `documentation/WEBAPP_TEMPLATES.md`.

- **External WebApp icon choice**: creating an external WebApp now
  asks which launcher icon it gets — the site's own icon, a local
  image file, or the default artwork (`--icon site|local|default`
  and `--icon-file` on the flags path). The site icon is the largest
  usable one the site declares (HTML `link rel=icon` /
  `apple-touch-icon`, the web app manifest, then `/favicon.ico`),
  fetched under strict limits: the project URL's scheme is the floor
  (https never downgrades, http may upgrade), redirects are capped,
  non-public addresses are refused, downloads are size- and
  time-bounded, and the payload is decoded as an image, never
  executed. PNG, JPEG, WebP and ICO decode; SVG is rejected rather
  than rasterized. Any failure falls back to the default artwork
  with a warning, and the outcome is shown on the success screen.
  The chosen image becomes a full adaptive icon set (foreground at
  every density inside the safe zone, background sampled from the
  image, round and pre-API 26 fallbacks).

### Changed

- **One logo source**: `assets/logo.ascii` is now the only logo
  asset. The duplicate installer copy is gone; the binary banner and
  the four shell installers all draw the same art from that one
  file (the standalone scripts embed a copy a test keeps
  byte-identical), told apart by caption only.

- **Author is now Company**: the wizard asks for the company
  responsible, the package is `com.<company>.<project>`, the flag is
  `--company`/`-c` (`--author` remains a deprecated alias), and
  configs carrying the old `author` field still load and migrate on
  the next save.

- **Wizard stages on a clean screen**: after the project details,
  the wizard clears the terminal and shows only the engine question;
  the framework/web/icon, keystore password and success stages each
  stand alone the same way. Validation errors never clear: the
  error stays above the re-asked field until the answer is valid.
  Clearing happens only on a real terminal (`TERM=dumb` excluded);
  pipes, logs and CI receive no escape sequences, and menus/errors
  are plain there too.

- **Launcher artwork per template**: the vector launcher icons are
  replaced by raster artwork drawn for each template — a bell with a
  paper plane for the XML app, a counter (+ 0 -) for the Compose app
  and a globe with a cursor for WebApps. Each ships as an adaptive
  icon (foreground PNG at mdpi..xxxhdpi over a background in the
  color the artwork was drawn on: white, white and black) with round
  variants and square/round fallback mipmaps for pre-API 26
  launchers. The PNGs are embedded in the binary (palette-quantized,
  about 309 KiB total) and a user override under
  `$TAMK_HOME/templates/<type>/icons/<kind>/` still wins.

- **Install offer and text loading**: the wizard's missing-JDK block
  now breathes — warning title, explanation word-wrapped to the real
  terminal width (never breaking a word in the middle), the exact
  install command highlighted, then the question. Accepting runs the
  package manager behind a text loading spinner with real elapsed
  time instead of dumping its raw history on the terminal; output is
  captured to a log under the tamk temp root, a failure shows the
  log tail and its full path, and Ctrl+C stops cleanly with resume
  guidance (`dpkg --configure -a` when pkg was stopped
  mid-configuration). The same single loading component
  (`pkg/progress`) now covers tool/SDK/library/platform downloads
  and self-update with real byte progress, Maven resolution and
  artifact downloads with real counts, and the long silent build
  stages (Kotlin compile, R8, D8). Percentages only ever come from
  measured progress; in pipes, `NO_COLOR` or `TERM=dumb` there is no
  animation and no escape codes, just plain start/finish lines.
- **Logo v2 and installer banner**: the identity is now the Android
  head with antennas beside the TAMK wordmark (full 58 cols, compact
  37 cols, redrawn K), shared by the product banner and the
  installers and told apart by caption. `setup-install.sh` handing
  off to a platform installer shows the logo once, not twice; a
  platform installer run directly still shows it. Embedded copies in
  the standalone scripts stay byte-identical to the asset files by
  test, and colors never leak into pipes, `NO_COLOR` or `TERM=dumb`.
- **Template credits and launcher icons**: every official template
  credits "Desenvolvido pela TheKingDevs" on its surface (the project
  author remains project data), and the prototype purple-square
  launcher is replaced by per-type adaptive icons — Android head on
  navy with XML brackets, on purple with Compose shapes, on teal
  with a WebApp globe — with round variants and pre-adaptive
  fallbacks.

### Fixed

- **Managed apksigner/D8 no longer need `java` on the PATH**: the
  build-tools scripts `tamk setup` downloads exec a bare `java`, so
  with a scrubbed PATH (JDK only in `JAVA_HOME`) signing died after
  minutes of build with `exec: java: not found`. The managed tools
  now resolve to their sibling jar run through the resolved java,
  like the Termux package wrappers already did.

- **CLI sweep: every command validates its arguments**: an unknown
  command, a stray argument (`tamk setup extra`, `tamk update
  extra`, `tamk version extra`, `tamk libs list extra`), an unknown
  help topic or an unknown completion shell now fails with a usage
  error instead of printing help with exit 0 — or, for setup and
  update, running anyway. Partial create flags (`tamk create -n
  MyApp` without `--type`) say what is missing instead of dropping
  the flags and opening the wizard; the wizard itself now ends with
  a clear error on a closed stdin (it used to spin at full CPU in
  the password loop, ignoring SIGTERM). Build-only flags
  (`--guardian`, `--optimize`, `--parallel`, `--debug`) live on
  `tamk build` instead of every command's help, `--target` is
  validated before the project lookup, `tamk --version` works, an
  external WebApp without `--url` and a keystore password under 6
  characters are rejected up front with a clear message, `tamk run`
  compiles lone Java files with javac (kotlinc failed them with "no
  source files"), and piped `tamk libs list` output carries no ANSI
  escapes.

- **Compose compiles against platform 37.1**: the pinned Compose
  libraries declare `minCompileSdk=37` with
  `minCompileMinorSdk=1`, but the minor was dropped and builds
  compiled against the 37.0 `android.jar`. The compile level is now
  major.minor end to end — AAR metadata parsing, the required
  level, the platform download (archive name and checksum resolved
  from the official SDK repository index, never guessed), the
  `android-37.1` cache directory and the build-cache fingerprint.
  `minSdk` 24 / `targetSdk` 36 are unchanged.

- **`tamk dev` asset rebuilds no longer fail with "keystore
  password required"**: the dev APK is re-signed with the project
  keystore (the installed app only accepts updates from its own
  signer, and a distribution base checks that signer), so an
  interactive dev session now asks the password once at start,
  validates it, and keeps it in memory for every rebuild — never
  in argv, never logged, cleared when the session stops. Without
  a terminal (or with an empty answer) the preview and HMR still
  work and the session says up front that dev APK rebuilds are
  off, instead of failing on the first asset edit.

- **A site icon follows `web_url` edits**: an external WebApp
  created with the site icon records `icon_source` in
  `tamk.config`; which `web_url` the icon belongs to is local
  state (a hash in `.cache/tamk-icon-state.json`, never
  versioned), not a second config field duplicating `web_url`.
  Editing `web_url` and rebuilding fetches the new site's icon
  (same guarded fetch as creation) and records the new origin so
  later builds do not fetch again; a missing state file (cloned
  project, deleted cache) fetches the current site's icon once.
  Configs that still carry the old `icon_source_url` field load
  and migrate: the origin moves to the state file and the field
  disappears on the next save. If the new site has no usable
  icon, the launcher falls back to the default artwork instead
  of keeping the old site's branding. Local and default icons —
  and projects created before the origin was recorded — are
  never overwritten.

- **XML apps crash-looped on launch on Android 15/16**: the XML
  template read `window.insetsController` in `onCreate` before
  `setContentView`. `Window.getInsetsController()` dereferences the
  decor view, which does not exist until `setContentView` (or
  `decorView` itself) installs it, so the getter threw a
  NullPointerException inside PhoneWindow on API 30+ — the Kotlin
  safe-call cannot help because the getter itself throws. API 28
  never took that branch, so old emulators opened the app while
  real Android 15/16 devices showed "keeps stopping". The template
  now sets bar appearance after `setContentView`, the WebApp
  runtime installs the decor view before reading the controller,
  and existing XML projects get a fixed staged copy at build time
  (project files untouched, with a warning naming the move).

- **WebApp bars follow the page background, not an accent
  theme-color**: a vivid green `theme-color` over a near-black site
  painted bright bars across the dark design. The runtime now
  samples the real visible background at the top of the page
  (composited through body/html) and lets it win when the
  theme-color diverges from it in luminance; a theme-color close to
  the background still wins, and icon contrast follows the chosen
  color. Light sites keep light bars with dark icons.

- **`web_url` edits now take effect**: the build re-reads
  `tamk.config` on every build (start URL, mode, name, version,
  company, package, framework, SDK levels are in the cache key and
  synced into the package), so editing `web_url` and rebuilding no
  longer keeps opening the old site.
- **`tamk dev` per project kind**: an external WebApp no longer
  fails with "assets directory not found" — the dev session serves a
  status page naming the configured `web_url`, watches
  `tamk.config` and reloads on edit. Internal WebApps serve their
  assets over loopback with HMR as before; UI APK and console
  projects fail with the command that does work (`tamk build` /
  `tamk run`) instead of a generic error.

- **Project config carries only its own engine's fields, and SDK
  levels are aligned**: `tamk.config` for ui_apk/console projects no
  longer contains `web_url`/`web_mode`, webapp/console configs no
  longer contain `ui_framework`, and configs written by older
  versions are cleaned on load instead of breaking builds. Every
  Android template (XML, Compose, WebApp) now starts at
  minSdk 24 / targetSdk 36; previously XML/WebApp started at the
  stale 21/30 while Compose started at 24/36. Builds now compile
  against an android.jar at least at the project's targetSdk
  (downloaded and cached like the Compose platform jar), so
  target-36 manifest attributes link instead of failing against the
  embedded API 30 jar.

- **Build tools resolve on Termux instead of only erroring**:
  `tamk build` no longer answers a missing aapt2/kotlinc/apksigner/
  d8/r8 with a repeated per-tool path list. Tools resolve where the
  Termux packages actually install them (`$PREFIX/bin`,
  `$PREFIX/opt/kotlin`, `$PREFIX/share/java` jars run through the
  resolved JDK), the multi-platform jars and the Kotlin compiler
  download pinned from their official sources into the managed
  tools directory, and the native tools come from pkg (`aapt2` and
  `aapt`, which ships `zipalign` — there is no `zipalign` package;
  the old guidance asked pkg for it and failed the whole install).
  Interactive `tamk build`/`tamk setup` offer to install/download
  what is missing right there, with consent, loading and a captured
  install log; without a terminal the error is one short block with
  the exact command. `tamk setup` on Termux never extracts the
  desktop native binaries from the build-tools archive (they cannot
  run there) — only the jars.

- **Missing JDK discovered before the wizard, not after it**:
  `keytool`/`java`/`javac` now resolve through one JDK resolver
  (PATH, `JAVA_HOME`, the Termux JVM under
  `$PREFIX/lib/jvm/java-21-openjdk`, the managed tools directory)
  used by project creation, `tamk setup`, keystore validation and
  the build. Creating an Android/WebApp project preflights keytool
  as soon as the engine is chosen — before the password prompt and
  before any directory is created — and on an interactive Termux
  terminal offers to run `pkg install -y openjdk-21` with explicit
  consent; elsewhere it prints the exact JDK 21 install command for
  the platform (`apt`, `brew`, `winget`) and creates no partial
  project. Builds likewise preflight keytool/java/aapt2/kotlinc/
  apksigner/d8 before the password prompt and library downloads, a
  missing keytool is no longer misreported as a wrong keystore
  password, and the duplicated "failed to generate keystore:
  failed to generate keystore:" message is gone.

- **Self-contained binary**: templates and the library catalog are
  embedded in the executable (`internal/bundled/`), so copying only
  the binary to a global location (`$PREFIX/bin` on Termux,
  `~/.local/bin` on Linux/macOS, `%LocalAppData%\Programs\tamk` on
  Windows) is a complete install that works from any directory.
  Previously a lone binary failed project creation with
  `required template xml/AndroidManifestCompose.xml.tmpl not found`,
  the state root was derived from the executable path (pointing at
  `$PREFIX` or `/usr/local` for global installs), templates were also
  read from the working directory, Guardian templates were skipped
  silently when missing while the log claimed they were injected, the
  persisted default catalog froze at first run and shadowed
  binary-only upgrades, and a `v`-prefixed version stamp rendered as
  `vv1.0.0-55-g7f7cdd3`. Reads now resolve through one documented
  precedence — an explicit user override under `~/.tamk` wins,
  otherwise the embedded asset — state defaults to `~/.tamk`
  regardless of the executable location, installers deploy nothing
  but the binary, and `tamk update` replaces only the executable in
  place (verified against the release `SHA256SUMS.txt` when
  published). The never-read `configs/config.yaml` sample, which
  carried a plaintext debug-password field, was removed. See
  `documentation/SELF_CONTAINED_BINARY.md`, including the migration
  note for previously deployed `~/.tamk/templates` and
  `~/.tamk/libs/libraries.json` overrides.

- **Termux has no /tmp**: temporary directories now resolve through a
  single resolver (`TMPDIR` when valid, then `$PREFIX/tmp` in Termux,
  then tamk-owned cache directories) instead of assuming the desktop
  `/tmp` path, which does not exist in Termux and broke `tamk run`, the
  update cache fallback and every child tool when `TMPDIR` was scrubbed
  from the environment. The CLI also exports a working `TMPDIR` for the
  tools it spawns. Installers, the update script and the pre-commit hook
  no longer write logs to `/tmp` or carry a fixed `/bin/bash` shebang
  (Termux has no interpreter at the standard paths, so direct execution
  failed with "bad interpreter"). Home resolution no longer falls back
  to `/root` or `/tmp`, Termux detection is unified
  (`TERMUX_VERSION`, `PREFIX`, package directory, android build), the
  HMR server falls back to an ephemeral loopback port when 8765 is busy
  instead of dying silently, and `make build-arm` now produces the
  android/arm64 binary Termux actually runs.
- **Manifest merge kept every library meta-data**: when several
  libraries declare the same component (for example the shared
  startup provider), the merge now folds their children together
  instead of keeping only the first declaration whole. Dropping the
  later declarations lost their meta-data entries and crashed
  Compose apps at startup; verified on an emulator.

### Added

- **Professional logo banner**: the create wizard, the interactive
  shell and `tamk version` (on a terminal) now show a colored ASCII
  logo — a green Android robot beside a TAMK wordmark — from
  `assets/logo.ascii`, embedded in the binary as the single source
  of the art. It adapts to terminal width (58-column full art,
  37-column compact art for phones in portrait, plain text below
  that, never a truncated robot) and to color capability
  (truecolor, 256-color, basic ANSI, or no color at all in pipes,
  with `NO_COLOR`, or on `TERM=dumb`, with identical layout). The
  previous banner depended on an external `toilet` binary when
  present and fell back to a plain box; the logo now renders the
  same everywhere with no subprocess. Piped `tamk version` output
  is unchanged plain text, and `help` carries no art.

- **Jetpack Compose**: `tamk create -t ui_apk --framework compose` now
  generates a real Compose project (ComponentActivity, Material3 theme,
  stateful counter screen, minSdk 24 / targetSdk 36) and `tamk build`
  produces signed APK and AAB. AndroidX dependencies are pinned roots
  (Compose BOM 2026.12.00, activity-compose 1.13.0, lifecycle 2.11.1,
  core-ktx 1.20.0) resolved transitively from Google Maven and Maven
  Central with highest-version-wins and dependency-constraint alignment,
  downloaded over HTTPS with size limits, atomic rename and SHA-256
  verification when published, then cached under `TAMK_HOME/cache` so
  later builds work offline. AAR libraries are fully supported:
  classes, resources (app resources win conflicts), manifest merge
  (app wins, minSdk raised to the library minimum, `${applicationId}`
  expanded), per-library R classes, assets, native libraries and
  consumer keep rules for R8. The Compose compiler plugin comes from
  the Kotlin distribution, so it always matches kotlinc. The first
  Compose build also downloads the API 37 `android.jar` the libraries
  require. `tamk libs install` accepts AAR libraries (e.g.
  `compose-material3`) with transitive resolution, and installed AARs
  participate in any project build. A JDK (`javac`) is required for
  library builds to compile generated R classes.


### 🔒 Security

- **Hardened distribution builds by default**: `tamk build` now always
  produces an obfuscated release APK/AAB — R8 in full mode (code and
  resource shrinking, aggressive renaming with an illegible dictionary,
  debug metadata stripped from the DEX, `Log.v/d/i` compiled out),
  aapt2 resource-path shortening and name collapsing, and a hardened
  manifest (`debuggable=false` and `allowBackup=false` forced, no
  cleartext by default, backup/extraction rules, network security
  config, `extractNativeLibs=false`) applied even to projects created
  before this change. A generated runtime check verifies the APK is
  still signed with the build keystore's certificate and stops with a
  generic message when a modified copy is re-signed with another key.
  Mapping/seeds/usage land in `build/outputs/mapping/release/`, never
  inside the package (the build fails if they ever appear there).
  `--debug` is the explicit opt-out for a debuggable, unobfuscated
  `-debug.apk`; `--optimize` is now a documented no-op alias, since
  optimizing is no longer optional. Project `proguard-rules.pro` and
  `resources.cfg` files are honored as escape hatches. This raises the
  cost of decompilation and detects re-signing; it does not make
  reverse engineering impossible. See
  [SECURITY_HARDENING.md](SECURITY_HARDENING.md).
- **WebApp template**: external WebApps get no WebView file access,
  file-URL/universal access is off in both modes, WebView debugging is
  explicitly disabled, and the refresh receiver is not exported.

- **HMR/dev server**: binds `127.0.0.1` only (was all interfaces), rejects
  non-local WebSocket origins, caps clients and message size, uses
  read/write deadlines, and broadcasts no longer block on a slow client.
  Stopping dev mode now closes the HMR server and its clients, and the
  `index.html` bridge backup/restore can no longer truncate the file or
  overwrite a good backup.
- **Install server**: the QR code URL carries a random per-session token;
  the page and the APK download refuse requests without it. HTTP timeouts
  added and port fallback is announced instead of silent.
- **Project creation**: strict project-name validation (path traversal,
  slashes and quotes rejected), existing non-empty destinations and
  symlinks are refused, version/author/URL/package are validated in one
  place, template placeholders are escaped per destination language
  (Kotlin/JS/XML/HTML) in a single pass, and a cloned project's
  `tamk.config` is validated on load. `secret/` is created `0700` and the
  keystore DN value is escaped.
- **Update system**: only strictly newer versions are offered (no
  downgrade), comparison is numeric semver, the level comes from the
  version diff (release-note words like "prefix" no longer trigger a
  patch auto-install), only CRITICAL auto-installs, the cache lives in
  the private user cache directory, git updates verify the origin remote
  is this repository, and `go install` pins the approved version instead
  of `@latest`. Release notes are stripped of terminal escape sequences.
- **Downloads**: SDK, tools and libraries go through one hardened path —
  HTTPS only, status checked, size limited, redirects cannot downgrade,
  temp file plus atomic rename. SDK extraction reads only `android.jar`
  in-process; zip extraction rejects zip-slip entries and symlinks.
  The library registry is validated (safe path segments, Maven Central
  or Google Maven HTTPS only) and cyclic dependencies are rejected.
- **Passwords**: keystore passwords reach `keytool`/`apksigner` through
  the environment instead of argv (visible in `ps`), the secret prompt
  really disables echo, shell history masks `-p` values, and creating a
  project without `-p` warns about the well-known default password.

### 🐛 Fixed

- **Downloaded build tools run on Termux, and setup proves it**: the
  compiler launcher tamk downloads named a desktop interpreter path
  that does not exist on Termux, so builds failed while compiling
  code with an empty cause. Downloaded scripts are now adapted to
  the device when extracted, an already-broken installation is
  repaired in place by re-running `tamk setup` (no need to delete
  anything or download again), and setup only reports ready after
  checking that every build tool actually runs. A build stage that
  fails before its tool can say anything now reports the real cause
  instead of an empty one, and a site icon that cannot be fetched
  warns in plain language without exposing the address or the raw
  network error (that detail is behind `--verbose`).
- Windows embedded-tools build compiles again (R8 referenced an undefined
  context); D8 invoked as `java -jar ...` now executes correctly and tool
  paths containing spaces survive. External `unzip`/`cp`/`zip` calls were
  replaced by in-process helpers.
- Watcher: restart no longer leaks the previous instance, reuse after
  stop no longer panics, directories created after start are watched,
  and removals/renames trigger rebuilds.
- `tamk run` uses a per-run temp directory instead of a fixed
  `.tamk-run` inside the project; `tamk install <port>` validates the
  port; Ctrl+C cancels through one signal-aware context.
- CI: Go pinned to 1.26.12 with `check-latest` (the unpinned `1.26`
  resolved to a release with known `net/http` vulnerabilities), action
  pins updated to real current SHAs (the previous gosec/CodeQL pins did
  not resolve, so those scans never ran), the maintenance workflow opens
  its PR from the semantic `chore` branch with a real diff in the body.

### ⬆️ Updated

- Go toolchain directive and CI: 1.26.3 → **1.26.12**.
- Modules: `spf13/pflag` v1.0.9 → v1.1.0, `golang.org/x/sys` v0.46.0 →
  v0.51.0, `golang.org/x/term` v0.44.0 → v0.49.0 (fsnotify, cobra,
  go-qrcode and gorilla/websocket were already current).
- GitHub Actions: checkout v7.0.1, setup-go v7.1.0, upload-artifact
  v7.0.2, download-artifact v8.0.2, create-pull-request v8.1.4,
  action-gh-release v3.0.6, gosec v2.30.0, codeql-action v4.39.7.
- Dockerfile: Go 1.26.12 / Alpine 3.25 (3.21 is end-of-life) with
  packages that exist in Alpine 3.25.
- bundletool 1.17.1 → 1.18.3.

---

## [1.0.0] - 2026-06-23

### ✨ Added

- **Clean Architecture v4**: Full migration from Python to Go
  - Domain entities + value objects + repository interfaces
  - Use cases: CreateProject, BuildProject, DevMode, Setup, Install, Update, Run
  - CLI with Cobra + interactive wizard + REPL shell
  - Dependency injection via constructor wiring in `root.go`
- **Project Creation**: `tamk create` wizard
  - WebApp (WebView + HTML/CSS/JS) — internal (assets) or external (URL)
  - UI APK Nativo (XML + Kotlin)
  - Console Kotlin CLI — boilerplate with Calculator and StringUtils
  - Validation: name, author, SEMVER version, Android package name
  - Per-project keystore RSA 2048 (`secret/project.keystore`)
  - 18 `.tmpl` templates organized in `xml/`, `kotlin/`, `css/`, `js/`
- **APK Build Pipeline**: `tamk build -p SENHA`
  - Full pipeline via ToolManager: AAPT2 → kotlinc → D8 → zipalign → apksigner
  - Incremental assets build (`AssetsOnlyBuild()`) for dev mode
  - SHA-256 build cache (skip if nothing changed)
  - Keystore password validation before build (`keytool -list`)
  - Timeout: 10min full build, 5min incremental
- **Development Mode (HMR)**: `tamk dev`
  - File watcher (fsnotify) with 500ms debounce
  - Bridge JS inline injected into `index.html`
  - **WebSocket server on port 8765** for real-time hot reload
  - Messages: `reload`, `css-update`, `js-update`
  - Fallback to full assets rebuild when no HMR clients connected
  - ADB push for HTML/CSS/JS + broadcast `ACTION_REFRESH`
  - Backup and restore of `index.html`
- **Code Execution**: `tamk run [file]`
  - Compiles and executes Kotlin/Java files natively
  - Auto-detection of `Main.kt` in `src/`
  - Automatic main class resolution
  - Uses ToolManager for tool paths
- **Environment Setup**: `tamk setup`
  - Tool extraction to `~/.tamk/tools/{os}/` ("Setup Once, Run Forever")
  - SDK download (android.jar platform-30)
  - Debug keystore generation
  - Version marker (`.version`) for re-extraction only on TAMK update
- **APK Installation**: `tamk install [port]`
  - Built-in HTTP server + QR code in terminal
  - ADB side-load support
- **Automatic Update System**: `tamk update`
  - GitHub API release checker (6h cache)
  - 5 priority levels: CRITICAL, MAJOR, MINOR, PATCH, OPTIONAL
  - **Auto-install via `git pull --rebase --autostash`** (if `.git` in TAMK_HOME)
  - **Auto-install via `go install @latest`** (fallback)
  - CRITICAL/PATCH: auto-install silently
  - MAJOR/MINOR: prompt user before install
- **Interactive Shell**: `tamk shell`
  - Commands: `create`, `build`, `dev`, `setup`, `install`, `update`, `run`, `version`
  - `cd`, `pwd`, `history`, `help`
- **Guardian Security System**: `tamk build --guardian`
  - Anti-Debug: 5 detection methods (API, TracerPid, Timing, Props, JDWP)
  - Anti-Root: 4 layers (Files, /data/data, Apps, Magisk)
  - Anti-Frida: 5 methods (Process, Maps, Ports, TCP, Files)
  - Anti-Emulator: Build props, files, QEMU, CPU info
  - Asset Encryption: AES-256-GCM with magic header `TAMK_ENC_1`
  - RASP: Periodic runtime checks with threat callbacks
  - Security levels: none, basic, standard, maximum
- **ToolManager**: Multi-platform tool management
  - Linux/macOS/Android: system tools (lightweight)
  - Windows: embedded tools via `go:embed` (zero config)
- **8 GitHub Actions workflows**: CI, build, release, tags, security, maintenance, Windows test, T2T audit
- **Platform-specific installers**: Termux, Linux (5 distros), macOS, Windows
- **13 test files**: usecase, entity, valueobject, errors packages

### 🔧 Changed

- **Complete migration from Python to Go with Clean Architecture v4**
  - Language: Python 3.x → Go 1.26
  - CLI framework: argparse → Cobra
  - Architecture: Controllers + Factory → Clean Architecture (domain → usecase → repository → delivery)
  - Logger: Custom Python logger → structured slog-based logger with ANSI colors
  - File watcher: watchdog (Python) → fsnotify (Go)
  - Build: `python src/main.py` → `go build ./cmd/tamk`
  - Binary: PyInstaller bundle → native Go binary at `bin/tamk`
  - Template engine: string replacements → `internal/repository/filesystem/template_repository.go`
  - Update checker: standalone Python → `internal/usecase/update.go` + `internal/repository/update_repository.go`
- Shell `run` command: Now calls `RunUseCase.Execute()` (was stub)
- Stack: Added `gorilla/websocket` dependency

### 📚 Documentation

- AGENTS.md: Go + Clean Architecture, 16 sections, Mermaid diagrams
- ARCHITECTURE.md: Clean Architecture layer diagrams
- API_COMPONENTS.md: Go package reference
- QUICKSTART.md, STRUCTURE.md, README.md updated
- HMR_SYSTEM.md, HMR_GUIDE.md, HMR_EXAMPLES.md
- UPDATE_SYSTEM.md, BANNER_UTILS.md
- GUARDIAN_SECURITY.md: Complete security documentation
- CONTRIBUTING.md, FAQ.md, CHANGELOG.md
- 21 docs + VERSIONING.txt total

---

## Versioning Format

`MAJOR.MINOR.PATCH` (with optional suffix):
- **MAJOR**: Incompatible changes
- **MINOR**: New compatible features
- **PATCH**: Bug fixes
- **-HMR**: Release with Hot Module Replacement support

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Changelog</sub>
</div>
