# Doctor, profiles, lockfile, quality, Gradle bridge, OTA, templates

The commands below were added so a tamk project can be diagnosed,
reproduced, checked, handed to Android Studio, shipped through CI
and updated without leaving the CLI. Everything here is local and
testable; the one piece that needs an external account (publishing
to Google Play) is generated as CI you run with your own secrets
and is labeled experimental until you have run it.

## `tamk doctor`

Measures the machine without changing it: tamk version, platform,
state and tools directories, disk, memory, every build tool with
version and path (pinned copy vs system copy), the Android
platform jar, adb devices, and — inside a project or with `-p` —
the project config, manifest, keystore, profiles, capabilities,
OTA config, the recorded community-template origin
(`template_origin`, with the author fingerprint) and lockfile.

Doctor never downloads, installs, extracts or repairs anything; a
missing tool is reported with the exact fix. The exit code is
non-zero when a check fails, so CI can gate on it. `--json` prints
the same report as JSON (`schemaVersion: 1`, stable check ids).
`--no-probe` skips running tools to read versions. The network is
not probed on purpose: a DNS hiccup would be a false alarm.

## Build profiles

New Android projects carry three profiles in `tamk.config`:

```json
"profiles": {
  "development": {"extends": "debug",   "package_suffix": ".dev",     "version_name_suffix": "-dev"},
  "staging":     {"extends": "release", "package_suffix": ".staging", "version_name_suffix": "-staging"},
  "production":  {"extends": "release"}
}
```

`debug` and `release` are built in and cannot be redefined. A
custom profile extends one of them (or another custom profile,
cycles are refused) and may set:

- `api_url` — exposed to native code as `TamkBuildProfile.API_URL`,
  to internal WebApps as `window.__TAMK_PROFILE__`, and used as the
  start URL of an external WebApp. Release profiles refuse `http://`.
- `package_suffix` — appended to the application id, so development,
  staging and production install side by side. Provider authorities
  and permission names follow the application id.
- `version_name_suffix`, `target` (`apk`, `aab`, `apk,aab`),
  `guardian`, `debuggable`.
- `keystore` — a project-relative path to that profile's own
  signing key. The password still comes from the prompt or
  `TAMK_KEYSTORE_PASSWORD`, never from the config.

Unknown fields are refused at load time: a typo in a profile must
not silently build the wrong app. Build with
`tamk build --profile staging`; `--debug` with a release profile is
a conflict and is refused. `version_code` in `tamk.config` (default
1) feeds the manifest; bump it for every store upload.

Per-project Maven dependencies can be declared as
`"dependencies": ["group:artifact:version"]`; Compose and WebApp
projects record their roots there at creation. Old projects without
the field keep the previous behavior.

## Lockfile and build report

Every successful build writes `tamk.lock.json` (pinning tool
archives and every resolved dependency/library file by SHA-256)
and `.tamk/build-report.json` (real duration, cache state,
application id, profile, artifact sizes, size delta against the
previous build, artifact hashes). `tamk build --report-json`
prints the report.

- `tamk lock` resolves dependencies and writes the lock without
  building. Commit it.
- `tamk lock --check` verifies without writing.
- `tamk build --locked` (the CI mode) stops unless the resolved
  dependencies match the lock byte for byte. A dependency whose
  bytes changed under the same coordinate is refused with both
  hashes named — investigate before re-pinning; never delete the
  lock to make the error go away without knowing why it changed.

Tool downloads (build-tools, Kotlin compiler, bundletool, the JUnit
test runner, the Gradle wrapper/distribution) are verified against
SHA-256 pins measured from the official archives. The Windows tool
set is provisioned the same way from the official build-tools zip.

## `tamk lint`, `tamk test`, `tamk analyze`

- `tamk lint [--strict] [--json]` checks the project as written:
  manifest shape, exported components, debuggable/backup/cleartext
  flags, sensitive permissions, SDK levels, profile/OTA config,
  `.gitignore` secret coverage, secret-looking config fields. These
  are tamk's own rules, not Android Lint, and the output says so.
- `tamk test [--json]` compiles the Kotlin and/or Java sources
  (`src/main/kotlin`, `src/main/java`, `src/test/kotlin`,
  `src/test/java`) and runs JUnit 5 on the JVM (runner downloaded
  once, SHA-256 verified). Scope is pure logic; Android API calls
  hit platform stubs. Instrumented tests are not faked — use
  `tamk launch` to run the app.
- `tamk analyze <file.apk|file.aab> [--json]` inspects a package
  without installing it: application id, version, SDK levels,
  permissions, component counts, native libraries, size by
  category, signing summary. The archive is streamed with entry
  and size caps; a partial report names what could not be read.

## `tamk launch`

Build, install, open the app and follow its logs in one command.
The device is resolved first (known id, serial, Wi-Fi address, or
the remembered/only ready device), before the password prompt and
the build. Development profile by default; `--profile`,
`--release`, `--device`, `--method usb|wifi|emulator`, `--no-logs`
(CI smoke), `--keep-logs`, `--all`. The launcher activity is read
from the installed package, so distribution builds with renamed
components open correctly. No Shizuku, no extra app on the phone.

## Gradle bridge: `tamk export` / `tamk import`

Gradle is a bridge, not the core.

- `tamk export [--out dir] [--force]` writes a standard Gradle
  project (wrapper pinned by checksum, Kotlin DSL, single `:app`
  module) that opens in Android Studio or builds with
  `./gradlew`. Signing keys and passwords are never copied;
  `keystore.properties.example` shows the shape.
- `tamk import <gradle-project> [--report] [--out dir] [--name X]`
  reads a Gradle project **without executing any of it** — build
  files are code, only literal values in the supported subset are
  read: single `:app` module, Kotlin DSL, literal
  namespace/applicationId/SDK/versions, `implementation`
  dependencies including the version catalog. Multi-module,
  flavors, kapt/ksp, project/file dependencies, native builds and
  Groovy are refused with an itemized list. A new tamk signing key
  is generated; the Gradle signing config is not carried over.

## WebApp native capabilities

Denied by default. Declare in `tamk.config`:

```json
"capabilities": ["share", "clipboard", "vibrate", "device_info", "secure_storage"]
```

Only declared capabilities are generated into the app as
`window.TamkNative` methods (`share`, `clipboardWrite`,
`clipboardRead`, `vibrate`, `deviceInfo`, `secureSet/Get/Remove`),
each checking the current page origin (the internal asset origin,
or the exact configured external origin) and returning a JSON
string `{ok:true,...}` / `{ok:false,error:"..."}`.
`secure_storage` is AES-GCM with the key in AndroidKeyStore.
`vibrate` adds the `VIBRATE` permission only when declared.
`clipboard` and `secure_storage` are internal-assets-only: the
bridge checks the main-frame origin, but a JavaScript interface is
reachable from iframes too, so external WebApps are refused those
two at config load (share, vibrate and device_info remain).
Camera, files and biometrics are intentionally not offered yet:
they need interactive proof on real devices before shipping.

## OTA for internal WebApp assets

Only web assets travel over the air, never native code.

```bash
tamk ota keygen            # secret/ota-signing.key + public key to paste
tamk ota pack --sequence 1 # dist/ota/manifest.json + bundle-1.zip
tamk ota verify dist/ota/manifest.json
```

Put `ota.update_url`, `ota.public_key`, `ota.channel` and
`ota.runtime_version` in `tamk.config`, upload the two pack files
beside the update URL. The app verifies the ECDSA P-256 manifest
signature, channel, runtime version, increasing sequence, bundle
hash and every file hash before swapping bundles atomically; any
failure keeps the current assets. Rollback is publishing the old
content again with a higher sequence. Release builds refuse
`http://` update URLs.

## Community templates

Signed packages (`.tamktmpl`), shared as files or HTTPS URLs.
There is no central registry. The signature proves origin and
integrity, not safety: template files become project code you
build, so read them like any dependency.

```bash
tamk template keygen                          # author key + fingerprint
tamk template pack ./my-template              # needs tamk-template.json
tamk template install ./author-name-1.0.0.tamktmpl --trust-fingerprint <hex>
tamk template list
tamk create --template author/name@1.0.0 --name MyApp
```

First install pins the author fingerprint you confirm out of band;
later packages from another key are refused. Packages are checked
for traversal, symlinks, size caps and per-file hashes before any
file is written, and destinations are limited to project source,
assets, resources and a few root files — never `secret/`, `.git/`
or hooks. Provenance is recorded as `template_origin` in the new
project's `tamk.config`.

## Generated CI: `tamk ci generate`

Writes `.github/workflows/tamk.yml` and `docs/CI.md`: installs
tamk from the official release with checksum verification,
restores the signing key from `TAMK_KEYSTORE_BASE64`, then runs
doctor, setup, lint, tests, a signed APK+AAB build (`--locked`
when a lockfile is committed) and analyze. The keystore password
comes from the `TAMK_KEYSTORE_PASSWORD` secret — the same
environment variable every tamk command reads, so passwords never
travel in argv.

`--play-internal` adds a manual-only job uploading the AAB to the
Play internal track behind a protected `play-internal`
environment. tamk generated that job but has **not** executed it
against Google Play; the first run with your account and app is
the proof. Treat it as experimental until then.
