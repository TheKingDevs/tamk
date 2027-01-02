# Self-contained binary: embedded assets, state, and global install

## The rule

The tamk executable is the whole distribution. Copying that one file
to a global location is a complete install, and it works from any
working directory:

```bash
cp bin/tamk $PREFIX/bin/   # Termux
tamk create                # from any directory
```

Anything tamk needs in order to function ships inside the binary.
Anything mutable or per-user lives in the state directory. Nothing is
read from the working directory or from an install tree next to the
executable.

## Why

The previous layout read project templates and the library catalog
from disk, searching `TAMK_HOME`, asset directories, the working
directory, and a Termux `opt/tamk` tree. Copying only the binary to
`$PREFIX/bin` — exactly what the README and the release notes told
users to do — therefore failed at project creation with
`required template xml/AndroidManifestCompose.xml.tmpl not found`.
The state root was also derived from the executable path, which only
produced the intended `~/.tamk` for a binary sitting in `~/.tamk/bin`
and silently pointed state at `$PREFIX` or `/usr/local` everywhere
else. Reading templates from the working directory was additionally a
code-injection path: a cloned repository shipping a `templates/`
directory could inject code into generated projects.

## What is embedded

Embedded with `go:embed` from `internal/bundled/` (the package is a
leaf; it imports nothing from the rest of tamk):

| Asset | Source | Size |
| :--- | :--- | ---: |
| 94 project/security templates (`.tmpl`) + 60 launcher icon PNGs | `internal/bundled/templates/` | 652,972 B |
| Install page assets | `internal/bundled/pages/` | 11,594 B |
| Gradle bridge assets | `internal/bundled/gradle/` | 43,504 B |
| Library catalog (20 libraries) | `internal/bundled/libraries.json` | 10,136 B |

These join the assets that were already embedded (`android.jar` in
every binary; the Windows `apksigner`/`d8`/`kotlinc` payloads).

`go:embed` only embeds files at or below the package directory and
silently drops names starting with `.` or `_` unless the `all:`
prefix is used, which is why the assets moved under
`internal/bundled/` and the directive is
`//go:embed all:templates all:pages all:gradle libraries.json`
([pkg.go.dev/embed](https://pkg.go.dev/embed)).

## Read precedence (the only two sources)

Templates, including the Guardian security templates, resolve in
exactly this order:

1. a user override at `$TAMK_HOME/templates/<type>/<name>`, when that
   file exists (for example
   `~/.tamk/templates/ui_apk/xml/AndroidManifest.xml.tmpl`, or
   `~/.tamk/templates/security/kotlin/GuardianBridge.kt.tmpl`);
2. the template embedded in the binary.

The library catalog resolves the same way:

1. a user override at `$TAMK_HOME/libs/libraries.json`, when it
   exists;
2. the catalog embedded in the binary.

Consequences, all deliberate:

- **Overrides are a supported feature**, not an accident of the
  search path. Installers and updates never create, modify, or delete
  them.
- **The embedded catalog is never written to disk.** Persisting it
  (the old behavior) froze the catalog at first run, so a binary-only
  upgrade could never deliver a newer catalog. Deleting an override
  file always restores the catalog embedded in the current binary.
- **A broken override fails loudly.** An override template that
  exists but cannot be read, or a catalog override that does not
  parse or validate, is an error naming the file and the way back —
  never a silent fallback to different content than the user
  installed.
- **Missing templates fail loudly.** Every project mapping and every
  Guardian template is required; a build that cannot inject the
  requested Guardian sources fails instead of shipping an APK that
  claims protection it does not contain.
- Using a catalog override is logged at info level, and template
  overrides at debug level, so stale overrides are discoverable.

### Migrating from the deployed-assets layout

Older installers deployed templates and the catalog into `~/.tamk`.
Those files are now overrides and keep winning over the embedded
assets, so a stale deployed copy would shadow every future binary.
Installers and `scripts/update.sh` warn when they find them. If you
did not customize them, delete `~/.tamk/templates/` and
`~/.tamk/libs/libraries.json` to use the embedded assets. There is no
way to distinguish a deployed copy from a deliberate customization
automatically, so nothing deletes them for you. The same applies to
an old binary left in `~/.tamk/bin/`: the global binary replaces it,
and the old copy can be removed.

## State: `~/.tamk` holds only mutable per-user data

The state root is `$HOME/.tamk` by default, regardless of where the
executable is installed; `TAMK_HOME` overrides it. Every state path
is derived from that one root (`config.Config`): `development/`
(the debug keystore only), `tools/<os>/` (extracted and
downloaded build tools, including the one managed copy of the
base `android.jar`), `libs/` (installed libraries and the
optional catalog override), `cache/`, `tmp/`, and the optional
`templates/` overrides. Individual paths can be relocated with
`TAMK_DEV_DIR`, `TAMK_SDK_PATH`, `TAMK_KEYSTORE`, and
`TAMK_PROJECT_DIR` without splitting the root.

The base `android.jar` has exactly one managed home,
`tools/<os>/android.jar`, extracted from the copy embedded in the
binary; setup downloads no platform archive for it. Older setups
also downloaded a second, byte-identical copy into
`development/sdk/` — setup and builds now remove that duplicate
after proving by SHA-256 that it is the same file, and keep (but
stop using) a copy that differs, naming it and the
`TAMK_SDK_PATH` override that would use it again. A jar pointed
at with `TAMK_SDK_PATH`, or placed under an explicit
`TAMK_DEV_DIR`, is the user's file: it wins over the managed copy
and is never created, overwritten or removed. A newer platform
jar a library requires is a different artifact, cached separately
under `cache/sdk/`, and is untouched by this deduplication.

Home resolution never accepts an empty value, the filesystem root, or
— inside Termux — shared storage. `os.UserHomeDir` falls back to
`/sdcard` on Android when `HOME` is unset
([pkg.go.dev/os](https://pkg.go.dev/os)); `/sdcard` cannot hold
executable private state, so the Termux home is reconstructed from
`$PREFIX` (`.../files/usr` → `.../files/home`) instead. A `TAMK_HOME`
pointing at `/` or at shared storage inside Termux is ignored in
favor of the default rather than honored literally.

There is no user config file. The former `configs/config.yaml` sample
was never read by any code and carried a plaintext debug-password
field; it was removed instead of being kept as decoration. Behavior
is configured through flags and the environment variables above.

## Global install per platform

| Platform | Binary location | PATH |
| :--- | :--- | :--- |
| Termux | `$PREFIX/bin/tamk` | already the default PATH; no rc edit |
| Linux | `~/.local/bin/tamk` | installer warns with the exact line if missing |
| macOS | `~/.local/bin/tamk` | installer warns with the exact line if missing |
| Windows | `%LocalAppData%\Programs\tamk\tamk.exe` | user PATH, added exactly once |
| Docker | `/usr/local/bin/tamk` | image PATH |

Installers (`scripts/install-*.sh`, `scripts/install-windows.bat`)
build and replace only the executable, atomically via a staging file
in the destination directory, and deploy nothing else.
`scripts/update.sh` does the same from a checkout after vet and
tests. `tamk update` downloads the exact release asset for the
platform, verifies it against the release `SHA256SUMS.txt` when
published and by running the staged binary, then replaces the running
executable in place. None of these touch state or overrides, so
upgrading is always "replace one file".

## Termux facts this design relies on

- Termux's default `PATH` contains only `$PREFIX/bin`, so a globally
  usable command must live there; there is no `/usr` and no usable
  `/tmp` at the standard path (the temporary directory is
  `$PREFIX/tmp`)
  ([Termux execution environment](https://github.com/termux/termux-packages/wiki/Termux-execution-environment)).
- `$PREFIX` (`/data/data/com.termux/files/usr`) plays the role of
  `/usr`, and `$HOME` (`.../files/home`) sits beside it, both inside
  the app's private directory where files can be made executable and
  symlinks work
  ([Termux file system layout](https://github.com/termux/termux-packages/wiki/Termux-file-system-layout)).
- Shared storage (`/sdcard`) is mounted `noexec`, does not support
  symlinks or permission changes, and is case-insensitive; it is not
  a place for software or private state
  ([Internal and external storage](https://wiki.termux.com/wiki/Internal_and_external_storage)).
- Termux packages install only inside `$PREFIX` (`bin`, `libexec`,
  `share/<pkg>`, `etc`, `var`, `opt`), and `share` is package-manager
  territory — another reason a single binary in `$PREFIX/bin` plus
  state in `$HOME/.tamk` is the right shape, with no asset tree to
  keep in sync.
- Child processes are spawned by absolute path where it matters:
  Termux's `termux-exec` does not intercept direct `execve` calls from
  Go, and Android 12+ phantom-process limits cap how many child
  processes an app may run, so tamk does not shell out for work the
  binary can do itself.

## Limits

- A real Termux device is still the final proof for `$PREFIX/bin`
  execution, phantom-process behavior, and the Android build tools;
  automated coverage uses a simulated Termux tree and cross-compiled
  `android/arm64` builds.
- Overrides shadow embedded assets by design. A user who keeps an old
  deployed tree keeps old templates until they delete it; the
  installers and logs say so, but tamk will not delete user files.
- Releases before `SHA256SUMS.txt` was published are verified by
  HTTPS plus the staged version check only; the updater warns when a
  release has no checksum file.
