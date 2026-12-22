# tamk CLI Surface

The command surface of tamk, as shipped. One canonical form per
action; when this file and `--help` disagree, `--help` wins and
this file is the bug.

## Device: one form per action

```bash
tamk device                    # status and recommended method
tamk device --list             # known devices, ids, real states
tamk device --connect          # guided Wi-Fi flow (two ports)
tamk device --connect 192.168.0.10:37123
tamk device --connect 1        # reconnect known device 1
tamk device --connect --method usb
tamk device --remove 1         # forget known device 1
tamk device pair 192.168.0.10:40231
tamk device pair --from-connected 1
tamk device disconnect 192.168.0.10:37123
tamk device use emulator-5554
tamk device methods
tamk install --device 1        # install to known device 1
tamk logs --device 1           # its logs
```

There are no `list`/`status`/`connect`/`remove` subcommands and
no aliases. Typing a removed spelling answers with the canonical
form (target included) and a non-zero exit; never re-add an alias
to make it "work again" — that is the duplication this surface
removed. New device actions get either a flag on `tamk device`
or a subcommand, never both.

## Setup and the Android platform jar

`tamk setup` downloads the pinned build tools and creates the
debug signing key. The base `android.jar` ships inside the binary
and lives in exactly one managed copy,
`$TAMK_HOME/tools/<os>/android.jar`; setup extracts it and
downloads no platform archive. The duplicate older setups kept at
`development/sdk/android.jar` is removed by setup/builds only
after a SHA-256 proof it is byte-identical to the embedded jar; a
divergent copy is kept, named, and no longer used.
`TAMK_SDK_PATH` (or a jar under an explicit `TAMK_DEV_DIR`) is an
explicit user override that wins and is never created,
overwritten or removed. Newer platform jars a library requires
stay separate under `cache/sdk/`.

## Help topics

Subcommand help accepts a hyphen or a space, for every
subcommand: `tamk help device-use` = `tamk help device use`,
`tamk help libs-install`, `tamk help completion-bash`.
`tamk device --help` and `tamk help device` keep working.
Unknown topics fail with the closest real topic suggested.

## Errors

One format everywhere, CLI and shell: `[ERROR] <what went wrong>`
plus the correct form and a suggestion when one is close. No
date/time stamps, no library phrasing (`accepts at most 1
arg(s)`, `unknown shorthand flag`, `Did you mean this?`), no full
help dumped as an error. Exit code is non-zero on error.
`tamk install device 1` and `tamk logs device 1` point at the
`--device` flag with the typed id. New commands validate
arguments with the human validators in
`internal/delivery/cli/errors.go` (official Go) /
`gecko/src/cli/errors.gk` (experimental Gecko mirror), not raw
library counters.

## Logs

Normal logs are clean stages only; tool names, versions and raw
output belong behind `-V`/`--verbose`. A repeated failure (Wi-Fi
connect retries) prints the full reason once, then short lines.
Nothing prints the same fact twice in one run.

## Shell

`tamk shell` delegates to the same commands as the CLI (create,
build, dev, install, logs, device, libs, templates, doctor, lock,
lint, test, analyze, launch, export, import, ci, ota, template,
setup, run)
plus `cd`, `pwd`, `history`, `version`, `update` and
`help [topic]`. Do not reimplement a command inside the shell;
delegate, so flags, help and errors cannot drift.

## Doctor, profiles, lock, quality, bridge, OTA, templates

```bash
tamk doctor [--json] [-p MyApp] [--no-probe]   # read-only, honest exit
tamk build --profile staging [--locked] [--report-json]
tamk lock [--check]                            # tamk.lock.json
tamk lint [--strict] [--json]                  # tamk rules, not Android Lint
tamk test [--json]                             # JUnit 5, src/test/kotlin
tamk analyze app.apk [--json]
tamk launch [--device 1] [--profile staging] [--release] [--no-logs]
tamk export [--out dir] [--force]              # Gradle bridge out
tamk import ../GradleApp [--report]            # never executes Gradle
tamk ci generate [--play-internal] [--force]   # Play job experimental
tamk ota keygen|pack --sequence N|verify manifest.json
tamk template keygen|pack|install|list         # signed, TOFU fingerprint
tamk create --template author/name@1.0.0 --name MyApp
```

Profiles live in `tamk.config` (`development`/`staging`/
`production` in new projects; `debug`/`release` built in, unknown
fields refused). The keystore password order is `--password`,
`TAMK_KEYSTORE_PASSWORD`, masked prompt; never put it in argv in
scripts or CI. Non-interactive create with none of them keeps
the well-known default password with its loud warning. Doctor
must stay read-only: use the pure `Inspect` tool API, never a
resolver that provisions. `--json` reports carry
`schemaVersion: 1`; human reports wrap to the terminal width
(44 columns included), while keys, fingerprints and config
snippets print unwrapped for copy-paste. On `test`/`beta` this
whole surface is the experimental Gecko mirror, not the
official release, and the published v2.0.0-beta binary predates
these commands.

## Gecko migration branches

`main` is the official Go release. `test` is where Go-to-Gecko
migration slices are proven; `beta` receives only proven slices as
the experimental `tamk-2.0.0-beta` base. Nothing on `test`/`beta`
is official or stable, no release/tag is published from them
without an explicit decision, and every beta surface (README,
docs, binary `version`/`help`) carries the experimental warning.
Plan and slice status: `documentation/GECKO_MIGRATION.md`; the
Gecko project lives in `gecko/`.
