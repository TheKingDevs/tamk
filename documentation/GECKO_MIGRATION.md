# Gecko migration plan

> **Experimental.** The official tamk release remains the Go
> implementation on `main` until the Gecko migration is proven
> safe. Nothing on the `test` or `beta` branches is an official or
> stable release, and no release or tag is published from those
> branches without an explicit decision.

## Branch flow

| Branch | Role |
| --- | --- |
| `main` | Official release line, in Go. The migration never touches it. |
| `test` | Migration slices are attempted and proven here. |
| `beta` | Only slices proven on `test` land here, as the base of `tamk-2.0.0-beta`. Experimental, not official. |

The Gecko project lives in `gecko/` (`gecko.json` + `.gk` sources,
no Go build files inside it). The Go tree stays in place on both
branches while slices migrate one at a time; a slice is only
promoted when its Gecko version builds, runs and passes tests with
the same behavior as the Go original.

## Inventory (measured on `main` at the start of the migration)

170 Go files (90 production, 80 test), 42,757 lines
(28,457 production, 14,300 test).

| Package | Production lines | Share |
| --- | ---: | ---: |
| `internal/usecase` | 16,757 | 58.9% |
| `internal/delivery/cli` | 4,966 | 17.5% |
| `internal/tools` | 3,457 | 12.1% |
| `internal/repository/filesystem` | 575 | 2.0% |
| `internal/config` | 483 | 1.7% |
| `internal/domain/entity` | 381 | 1.3% |
| `internal/repository` | 335 | 1.2% |
| `pkg/progress` | 322 | 1.1% |
| `pkg/watcher` | 235 | 0.8% |
| `pkg/logger` | 193 | 0.7% |
| `pkg/download` | 167 | 0.6% |
| `internal/domain/valueobject` | 155 | 0.5% |
| `internal/bundled` | 147 | 0.5% |
| `assets` | 105 | 0.4% |
| `internal/domain/repository` | 71 | 0.2% |
| `pkg/errors` | 50 | 0.2% |
| `cmd/tamk` | 37 | 0.1% |
| `pkg/qrcode` | 21 | 0.1% |

Three packages hold 88.5% of production code. `internal/usecase`
alone is a 35-file monolith; that is where the migration really
lives, and it migrates last, in pieces.

## External dependencies

| Dependency | Used in | Migration path |
| --- | --- | --- |
| `spf13/cobra` (+ `pflag`, `mousetrap`) | 7 files, the whole CLI tree | Go module via `gpm`, or a Gecko-native CLI. Structural: the CLI does not migrate without one of the two. Unblocked in slice 2 (cobra builds and runs through `gpm`; see below). |
| `golang.org/x/term` (+ `x/sys`) | 6 files: terminal detection, size, masked password | Go module via `gpm`. Encapsulates termios; no direct termios in tamk. **Migrated in slice 2** (`gecko/src/terminal/`); masked password stays with the CLI slice. |
| `gorilla/websocket` | 1 file (HMR server) | Go module via `gpm`, confined. **Migrated in slice 8** (`gecko/src/devserver/`, v1.5.3). |
| `fsnotify/fsnotify` | 1 file (`pkg/watcher`) | Go module via `gpm`, confined. **Migrated in slice 8** (`gecko/src/watcher/`, v1.10.1). |
| `skip2/go-qrcode` | 1 file, 21 lines | Go module via `gpm`. **Migrated in slice 2** (`gecko/src/qrcode/`). |
| `golang.org/x/image` | 1 file (icon resize, WebP) | Go module via `gpm`, confined. Unblocked in slice 2; not yet migrated. |

### Blocker resolved in slice 2: external modules build

The slice 1 blocker had three layers, all in the toolchain, none in
tamk:

1. **Checksum algorithm divergence.** `gpm` records a registry
   package's lockfile sum as the module dirhash and `gpm verify`
   recomputes that, but `gecko build` recomputed every dependency
   with the local-package tree framing, so every registry package
   failed the build checksum while verify passed. The checksum
   algorithms now have one owner shared by `gpm` and the compiler,
   selected by dependency kind, and the build also checks the
   manifest sum. A tampered cache copy or lockfile sum is still
   refused at build and at verify.
2. **No transitive resolution.** `gpm` recorded only the package
   asked for, so `golang.org/x/term` arrived without the
   `golang.org/x/sys` it imports. `gpm add`/`install`/`update` now
   close the lockfile over requirements recursively (minimal
   version selection); transitive packages live in the lockfile
   only, marked `indirect`, and `gpm remove` prunes orphans.
3. **Module graph flattening.** The generated module recorded every
   staged dependency at `v0.0.0`, which graph pruning rejects when
   a dependency requires a real version of another. Locked versions
   are now recorded as-is; the replace to the staged copy still
   wins, so nothing is fetched at build time.

Proven from clean projects with no Go on `PATH`: add, verify, build
and run for `github.com/skip2/go-qrcode`, for
`golang.org/x/term@v0.49.0` (with `x/sys` indirect), and for
`github.com/spf13/cobra@v1.8.1` (6 indirect entries). The toolchain
fix has since landed upstream on the Gecko repository's `master`
(`42331538e`, pushed 2026-12-20), together with standard-install
discovery: an installed `bin/gecko` finds its distribution in the
prefix it lives in (`$PREFIX` on Termux, `~/.local` elsewhere,
including `lib/`/`share/` splits) with no `GECKO_HOME` to set, and
`make install` installs the whole distribution into that prefix.
Proven on the Termux device from that master: `gpm init`, `gpm
start` and `gecko run` in a fresh project with no `GECKO_HOME`, plus
a lone `bin/gecko` copy resolving the toolchain through `$PREFIX`.
A fresh clone of tamk therefore only needs a current Gecko install.

## Hard points

| Point | Size | Verdict |
| --- | --- | --- |
| `go:embed` | 6 directives, 4 files; templates/pages/catalog (491,510 bytes), `android.jar` (21,500,314 bytes), Windows-only jars/zip (101,785,972 bytes) | Proven in slice 4 for every class (below): the same `//go:embed` directive in `.gk`, byte-identical extraction. The large binaries stay out of the beta until the tools slice gives them a consumer. |
| Behavioral interfaces | 5 declarations, 30 methods (`domain/repository` x4, `tools.ToolManager` x14) | Gecko `interface` is a data shape, not a method set. The 4 repository contracts were redesigned as base classes in slice 3 (below); `tools.ToolManager` gets the same treatment in its slice. |
| `os/exec` | 39 calls, 16 files; heart of the build pipeline | Standard library; viable, but the build pipeline migrates late and needs device proof. |
| `archive/zip` | 8 files | Standard library; viable with the build slice. |
| HTTP server/client | 2 servers (dev/HMR, install page), 3 clients | Standard library; viable. WebSocket handler migrated in slice 8 (`gorilla/websocket` via `gpm`, confined to `devserver`); the install-page server remains with its slice. |
| Concurrency | 15 goroutines, 19 channels, 12 selects | Gecko supports `go`/channels/`select`; proven in slice 6 (`pkg/progress` animation goroutine + concurrent logger/spinner hammer cases, including a real pseudo-terminal); `pkg/watcher` and the HMR server migrated in slice 8 with behavioral concurrency proof (no race detector; see below). |
| `context.Context` | 208 signatures, 44 files | Standard library; mechanical. |
| Terminal | only through `x/term` | Detection/size migrated in slice 2; masked password prompt is the sensitive part and stays with the CLI slice. |
| Platform split | build tags only for Windows (`internal/tools`); 37 `runtime.GOOS/GOARCH` checks | `GKOS`/`GKARCH` cross-build proven for android/arm64 in slice 1; Windows embed set needs its own proof. |
| Generics, reflection, cgo, unsafe | 0 in production | Nothing to migrate. |

## Slices

Status: `done` = proven on `test` and promoted to `beta`;
`test` = attempted, stays on `test` with the reason named;
`next` = queued in order.

| # | Slice | Status | Notes |
| --- | --- | --- | --- |
| 1 | `internal/domain/valueobject` → `gecko/src/valueobject/` + beta entry point (`version`/`help`/`validate`) | done | Same behavior and test cases; 9 Gecko tests pass; linux/amd64 and android/arm64 builds proven. |
| 2 | `pkg/qrcode` → `gecko/src/qrcode/` + `x/term` leaf → `gecko/src/terminal/` + beta `qr <url>` command | done | External modules unblocked (above); 6 new Gecko tests, 15 total pass; linux/amd64, windows/amd64 and android/arm64 builds proven. |
| 3 | `pkg/errors` + `internal/domain/entity` + `internal/domain/repository` | done | Errors/entities as shapes and sentinels; the 4 repository contracts redesigned as base classes (below); 37 new Gecko tests, 52 total pass; linux/amd64, windows/amd64 and android/arm64 builds proven, clean-cache install/build/test proven. |
| 4 | `assets` + `internal/bundled` (embed proof) | done | Logo, 96 templates, install pages and catalog embedded for real; embed proven per asset class up to the 101,785,972-byte Windows set; 17 new Gecko tests, 69 total pass; linux/amd64, windows/amd64 and android/arm64 builds proven, clean-copy install/build/test proven. |
| 5 | `internal/config` | done | Environment detection, state paths, home/temp resolution; 23 new Gecko tests, 92 total pass; linux/amd64, windows/amd64 and android/arm64 builds proven, clean-copy install/build/test proven. The beta `version` command consumes it (environment + state directory). |
| 6 | `pkg/logger` + `pkg/progress` | done | Labeled clean lines, color per stream, verbose gating, ASCII spinner with real elapsed time; 24 new Gecko tests, 116 total pass; linux/amd64, windows/amd64 and android/arm64 builds proven. The beta entry point consumes the logger (`-V`/`--verbose`); the spinner's consumer is the test suite until the download/tools slices. |
| 7 | `pkg/download` + `internal/repository/filesystem` | done | Hardened download (HTTPS only, limited, atomic, measured progress into the spinner) and the three file-backed repositories extending the slice 3 contracts; 53 new Gecko tests, 169 total pass; linux/amd64, windows/amd64 and android/arm64 builds proven, clean-copy install/build/test proven. The beta `download` and `project` commands are the consumers. `internal/repository/update_repository.go` (335 lines, update checks) stays for its own slice; it is the remaining repository implementation. |
| 8 | `pkg/watcher` + HMR leaf of `internal/usecase` | done | Watcher whole plus the HMR/dev-server leaf carved from the monolith (origin/host/symlink checks, 32-client cap, frame limit, keepalive); 27 new Gecko tests, 196 total pass; linux/amd64, windows/amd64 and android/arm64 builds proven, live `dev` preview proven on loopback. The beta `dev <assets-directory> [--no-ws]` command is the consumer. `DevModeUseCase` orchestration (password, rebuild, WebApp status) stays for the use-case slice. |
| 9 | `internal/tools` | done | Whole package: catalog, JDK resolution, pinned managed copies with Termux shebang repair, version probes, single embedded Android platform with SHA-256 legacy migration, per-OS managers behind the `ToolManager` base class. Android platform embedded in every build; Windows set embedded only in the Windows build (build-tagged file, proven by cross-build sizes). 52 new Gecko tests, 248 total pass; linux/amd64, windows/amd64 and android/arm64 builds proven, clean-copy install/test/build proven, live `tools` preflight proven (missing and found). The beta `tools [--setup]` command is the consumer. Devices/adb and the per-RAM Java heap live in `internal/usecase` in both lines and stay for slice 10. |
| 10 | `internal/usecase`, in pieces | done | The whole monolith as one Gecko package, pieces below; build pipeline and hardening last, with a signed-APK proof. 227 ported cases pass (475 total in the beta), a real template project and a real WebApp project were created and release-built by the beta binary itself, and the android/arm64 beta ran on the owner's Termux listing his known device. The beta consumer gained `create` (flag form), `build` and `device --list`; the interactive wizard and the guided device flows stay for the CLI slice. |
| 11 | `internal/delivery/cli` | done | Whole command line on cobra/pflag via `gpm` (decision measured below): every command and flag of the official surface, canonical device forms, hyphen help, humanized errors, staged wizard with asterisk-masked password, shell delegating to the same commands, completions for bash/zsh/fish/powershell. 29 new Gecko tests, 504 total pass; the beta created a project, release-built a signed APK, ran the wizard in a 44-column pseudo-terminal, and the android/arm64 beta listed the owner's known device on his Termux. The beta-only subset commands of earlier slices are gone: the surface is the official one, plus the experimental warning. |

## Post-migration parity: preview + scan (2026-12-28)

`tamk preview` (PNG without installing: faithful WebApp
screenshot via headless Chromium, faithful Compose via the
Android CLI preview engine when installed, labeled approximate
wireframe otherwise) and `tamk scan` (embedded security audit
plus optional jadx/apktool deep pass) landed on the official Go
line and were mirrored here with the same CLI flags, MCP tools
(`list_previews`, `preview_app` returning PNG image content,
`scan_app`; 21 tools total), JSON schema and finding ids. The
Gecko port needed three named adaptations, none visible in the
wire format: the scan report field is `ToolStatuses` in Gecko
(`Tools` collides with lowercase `tools` fields in the package;
JSON stays `tools`), the recursive XML wireframe converter is a
named function (Gecko null analysis rejects the recursive
closure), and map-index `++` is written as `+= 1`. Preview/scan
tests: 8 new cases, all passing; MCP catalog test updated to 21.

## Friction found in slice 1

- Two files of the same package cannot import the same module
  under the same name (`duplicate import name "regexp"`), while
  imports are still per-file. Workaround used: distinct import
  aliases per file (`nameRegexp`, `versionRegexp`). Worth a
  toolchain fix or a documented rule before larger packages move.
- Everything else in the slice — regex, sentinel errors with cause
  chains (`errors.Is` works), methods on shapes, template strings,
  `gecko/test` — behaved as documented.

## Comparative analysis (Go vs Gecko), updated every slice

Method, declared once and reused: same machine (linux/amd64,
4 vCPU), same day, wall-clock seconds for one run each. "Cold" is an
empty build cache (`GKCACHE`/`GOCACHE` pointed at a fresh
directory); "warm" repeats the build on that cache. The Gecko side
is the beta binary (slices 1+2: `version`/`help`/`validate`/`qr`).
The Go side is a minimal equivalent program importing the same
packages (`valueobject`, `pkg/qrcode`, `x/term`) built with the
bundled compiler driver, because this machine has no Go toolchain
installed; it is not the full tamk binary, and neither is the beta.
Numbers that could not be measured here are labeled as such instead
of estimated.

### Slice 1 — value objects

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| Production lines | 155 | 149 | Parity; the rewrite neither bloats nor shrinks pure logic. |
| Test lines / cases | 196 / 9 tests | 101 / 9 cases | Same cases in about half the lines: `describe`/`it`/`expect` replaces table boilerplate. |
| Dependencies | 0 | 0 | Stdlib only on both sides. |

### Slice 2 — external dependencies (qrcode + terminal)

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| `pkg/qrcode` production lines | 21 | 32 | Gecko is longer: it splits render/print so the art is testable, and carries the migration comments. |
| Terminal leaf lines | scattered call sites | 25 in one package | One owner for descriptor handling instead of 6 files reaching for `x/term`. |
| New test lines / cases | 0 (no tests for either) | 56 / 6 cases | The migration added coverage the Go side never had. |
| Direct + indirect dependencies | 2 + 1 (`x/sys`) | 2 + 1 (`x/sys`, lockfile-only) | Same graph; `gecko.json` shows only the 2 declared, the indirect entry is marked in the lockfile. |
| Dependency cache on disk | ~9.9 MB module cache | 9,927,874 bytes in `.gecko/packages` | Same weight, dominated by `x/sys` on both sides. |
| Binary size (equivalent program) | 3,331,084 bytes | 3,280,029 bytes | Gecko ~1.5% smaller despite the beta carrying the fuller CLI surface. |
| Cold build | 49.96 s | 34.81 s | Gecko faster cold here; both are the same compiler core, the difference is cache/staging shape, not language magic. Treat as one sample. |
| Warm build | 2.31 s | 6.27 s | Gecko slower warm: every build re-stages sources and re-verifies dependency checksums (~9.9 MB) before compiling. Integrity is the reason; the cost is real. |
| Cross-compile | not measured (no Go toolchain here; the driver cross build produced no binary) | windows/amd64 10.59 s, 3,500,544 bytes; android/arm64 6.51 s, 3,406,673 bytes | Gecko cross targets proven from the same command; the Go comparison needs a machine with Go installed. |
| Test run | not measured (no `go test` here) | 15 cases in 7.62 s wall, compile included | Gecko test time is mostly compilation; case execution itself is milliseconds. |

### Slice 3 — errors, entities and repository contracts

The contract redesign, decided per contract and applied to all four
(`ProjectRepository` 3 methods, `BuildRepository` 4,
`TemplateRepository` 5, `UpdateRepository` 4): each Go behavioral
interface becomes a Gecko base class whose methods throw
"not implemented"; an implementation extends it and overrides every
method, and callers depend on the base class. Proven by in-memory
implementations in the test suite dispatching through base-typed
references, including the `context.Context` parameters, pointer
entities, slice results and the download progress callback. The
alternative — a data shape of function fields — was rejected: it
loses the named contract and method grouping, and an unset field
panics at call time instead of failing at the contract.

What the redesign keeps: inversion of control (use cases will depend
on the base class, not the filesystem implementation), virtual
dispatch, subtyping in parameters/returns, and test doubles (a fake
is a subclass; the four in-memory fakes are exactly that). What it
loses, honestly: structural satisfaction — a type that merely has
the methods no longer qualifies, implementations must explicitly
extend, and adapting a foreign type takes a wrapper subclass; there
is no interface composition/embedding and no downcast or type switch
over contracts yet; forgetting an override is a runtime throw, not
a compile error (the base method names itself in the message, and
the test suite proves that path). None of the four contracts needed
structural satisfaction or composition in the Go code — each has
exactly one production implementation and is consumed through the
interface — so no contract was held back on `test`; if
`tools.ToolManager` (14 methods) turns out to need either, it will
be named there.

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| Production lines (`pkg/errors` 50 + `entity` 381 + `domain/repository` 71) | 502 | 583 | Gecko is ~16% longer here: 16 contract methods each carry a throw body the Go interface did not need, every public name carries an explicit `export`, and the redesign cost is documented in the contract files themselves. Pure entity/error logic is at parity; the contract tax is the difference. |
| Test lines / cases | 383 lines, 17 test functions, 0 for the contracts | 617 lines, 37 cases | All Go cases ported, plus coverage that did not exist: the full `NormalizeTypeFields` matrix (only the template field was tested), every `BuildError` phase mapping, `TypeLabel`, the security JSON field names, and the four contracts with fakes. More lines because there is more proven, not more boilerplate per case. |
| Dependencies | 0 | 0 | Stdlib only on both sides (`context`, `strings`, `encoding/json` in tests). |
| Binary size (beta, linux/amd64) | not measured (no Go toolchain here) | 3,279,711 bytes warm build; 3,279,558 cold | Slice 2 beta was 3,280,029 bytes; the domain slice adds no measurable size because the beta entry point does not pull the contracts into a command yet — the test suite is their consumer until the use-case slice, and that is named rather than hidden behind a fake command. |
| Cold build (clean copy, fresh `GKCACHE`) | not measured | 27.81 s after a 5.06 s `gpm install` | Same method as slice 2 (34.81 s cold then); one sample each, treat as shape, not a race. |
| Warm build | not measured | 1.80 s linux, 1.86 s android/arm64, 2.24 s windows/amd64 | Warm is fast again once staged; slice 2's 6.27 s warm sample included dependency re-verification after install. |
| Test run | not measured (no `go test` here) | 52 cases, 8.66 s wall warm, 12.03 s in the clean copy | Compilation dominates; case execution is microseconds. |

Friction found in slice 3:

- A local package directory named `errors` shadows the standard
  library `errors` package for the whole project: `errors.Is` stops
  resolving even through an alias, including in packages migrated
  earlier. The migrated package therefore lives in
  `gecko/src/tamkerrors/` (package `tamkerrors`), a deliberate name
  divergence from Go's `pkg/errors`, documented in the file. It can
  take the original name back when the toolchain resolves standard
  library and local packages by path instead of by directory name.
- `expect(...).toBe(...)` is type-strict: a defined string type
  (`ProjectType`) is not equal to its string spelling in `toBe`,
  while `==` compares them fine. Tests interpolate typed values
  (`` `${value}` ``) when asserting the spelling.
- `try`/`catch` is a statement and cannot appear inside the `it`
  callback; probing a throw needs a helper function outside the
  callback.
- The duplicate-import-name friction from slices 1-2 is now the
  dominant style tax: four contract files in one package each import
  `context` and the entity package under per-file aliases
  (`projectContext`, `buildEntity`, ...). It needs the toolchain fix
  before the use-case monolith moves.

### Slice 4 — embedded assets (`assets` + `internal/bundled`)

The mechanism needed no invention: a `//go:embed` directive above a
`string`, `[]byte` or `embed.FS` variable in a `.gk` file embeds
exactly as in Go, including the `all:` prefix keeping dotfiles.
The one spelling difference found: embedding into a `string` still
requires the blank embed import, written `import _ from "embed"`.

What migrated: `assets` (logo art + parser) to
`gecko/src/assets/`, wired into the beta banner so a lone copied
executable renders the compact logo from any working directory;
`internal/bundled` to `gecko/src/bundled/` with the real asset
tree — 96 templates, the 3 install-page files and
`libraries.json`, 100 files, 491,510 bytes — and the same
behavior: user override under TAMK_HOME wins, a broken override
fails loudly naming the file, nothing is read from the working
directory, pages have no override. The bundled package's consumer
in the beta is the test suite until the wizard/use-case slices
migrate, named here instead of hidden behind a fake command, so
the beta binary does not carry the template tree yet.

While both lines ship, the asset files under `gecko/src/` are
byte-identical copies of the ones the Go binary embeds (embed
patterns cannot reach outside the package directory), and tests
compare the two trees file by file — embedded bytes against the
Go tree, file counts included — plus the installer-script art
against the embedded logo. The copies become the single source
when the migration completes; until then drift fails a test
instead of shipping. Those drift checks need a repository
checkout; production code reads only the embedded tree.

Embed proof per asset class, same method as before (same
machine, cold = fresh `GKCACHE`, warm = repeat; one sample each).
Each probe program embeds one class and prints the SHA-256 of
what it extracted; every hash matched the source files exactly.

| Class | Asset bytes | Binary size | Cold build | Warm build | Integrity |
| --- | ---: | ---: | ---: | ---: | --- |
| Empty program (baseline) | 0 | 2,390,655 | 17.84 s | 0.84 s | — |
| Small text (`logo.ascii` as `string`) | 3,051 | 2,553,207 | 17.93 s | 0.73 s | SHA-256 identical |
| Template tree (`all:templates all:pages libraries.json` as `embed.FS`) | 491,510 in 100 files | 3,291,068 | 18.52 s | 0.81 s | SHA-256 of the sorted tree identical |
| Medium binary (`android.jar` as `[]byte`) | 21,500,314 | 24,052,764 | 19.20 s | 1.69 s | SHA-256 identical |
| Large binaries (Windows `apksigner.jar` + `d8.jar` + `kotlinc.zip` as `embed.FS`) | 101,785,972 | 104,480,222 | 25.45 s | 9.24 s | SHA-256 of the set identical |

Reading: embedded bytes land in the binary at roughly 1:1 (the
logo/tree probes also carry hashing imports the baseline lacks,
so their deltas overstate embed overhead; the two large classes
add 21,662,109 and 102,089,567 bytes for 21,500,314 and
101,785,972 asset bytes). Cold builds barely notice the asset
class until the Windows set; warm builds re-stage the embedded
files every time, which is where the large set costs 9.24 s —
the same staging tax named in slice 2, now measured at asset
scale. A staged-tree cache keyed by content would remove most
of it.

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| Production lines (`assets` 105 + `bundled` 147) | 252 | 286 | Gecko is ~14% longer: explicit `export`, the copy/drift arrangement documented where it lives, and error construction without formatting helpers. The embed declarations themselves are one line each on both sides. |
| Test lines / cases | 317 lines, 9 test functions, no `Load` precedence tests in the package | 398 lines, 17 cases | Every Go case ported (logo geometry, malformed art, installer art, templates, traversal, credits/icons at every density, install page, catalog), plus coverage that did not exist: the full override precedence (override wins, broken override fails naming the file, no working-directory candidate, missing-everywhere error) and whole-tree byte equality against the Go tree. |
| Dependencies | 0 | 0 | Standard library only on both sides (`embed`, `os`, `path`, `path/filepath`, `strings`). |
| Binary size (beta, linux/amd64) | not measured (no Go toolchain here) | 3,330,647 bytes | Slice 3 beta was 3,279,711 bytes; the logo and its parser add 50,936 bytes. The 491,510-byte template tree is not in the binary yet — no migrated consumer links it — and the probe above prices it when one does. |
| Cold / warm build (beta, linux/amd64) | not measured | 23.86 s cold, 2.76 s warm | Same method; cross builds in the same run: windows/amd64 3,543,552 bytes in 23.94 s, android/arm64 3,487,050 bytes in 23.29 s. |
| Test run | not measured | 69 cases, 7.46 s wall warm; clean copy: `gpm install` 5.62 s, build 21.77 s, 69 cases in 8.24 s | Compilation dominates; the whole-tree byte comparison itself is ~0.11 s. |

What this slice does not ship, honestly: `android.jar` and the
Windows jars/zip are proven embeddable at measured cost but stay
out of the beta — they have no migrated consumer until the tools
slice, and copying 123 MB of binaries into the Gecko tree now
would duplicate them in the repository for no running code. The
cover is the same as every loss: the official Go release carries
them, and the tools slice embeds them with the directive proven
here. One open point that slice must prove: the Windows set is
behind a `windows` build tag in Go, and per-OS conditional embed
has not been exercised in Gecko yet; if it does not exist, the
fallback is embedding the set on every platform at the measured
104,480,222-byte binary size, or splitting the package by target
directory. Warm-build staging cost at that scale (9.24 s) is the
other named price.

Friction found in slice 4:

- The locally installed `bin/gecko`/`bin/gpm` were stale relative
  to the Gecko repository `master`: `gpm verify` passed while
  `gecko test` refused every dependency checksum, the exact
  divergence the slice 2 toolchain fix removed. Rebuilding both
  binaries from the clean `master` (`make build`, ~5 s) restored
  agreement; no toolchain source change was needed. A stale
  binary wearing the same version string is indistinguishable
  from a regression until rebuilt — worth a build stamp in
  `gecko version`.
- Duplicate import names again, now between each package and its
  test file (`os`, `strings`, `path/filepath` aliased per file).
  Same workaround, same pending toolchain fix.
- Build staging writes to the system temp directory; with a
  small/full `/tmp` the 101,785,972-byte embed fails mid-stage
  with `no space left on device` instead of staging next to the
  cache. `TMPDIR` on a roomy filesystem is the workaround.

### Slice 5 — configuration (`internal/config`)

What migrated: the whole package — environment detection
(Termux signals first, then `/etc/os-release`, never guessing a
distro), state paths from the one root (`TAMK_HOME` validated,
else `$HOME/.tamk`; root, `.` and Termux `/sdcard` values
refused), the explicit overrides (`TAMK_DEV_DIR`,
`TAMK_SDK_PATH`, `TAMK_KEYSTORE`, `TAMK_PROJECT_DIR`), home
resolution with no `/root` or `/tmp` fallback inside Termux,
the temporary-directory preference order (valid `TMPDIR`, then
`$PREFIX/tmp`, then `$TAMK_HOME/tmp`, then
`$HOME/.cache/tamk/tmp`, then `os.TempDir()` only outside
Termux or when it is not the bare `/tmp`), owned temp
directories created `0700` with a write probe, `DisplayPath`,
`SecurePath`, package-name derivation, the version display
rule, the singleton and the default SDK levels (24/36).
Reading `tamk.config` does not live in this package in the Go
line either — it belongs to the entity (slice 3) and the
filesystem repository — so nothing of it was invented here.

The consumer in the beta is real, not a placeholder: `version`
now resolves the configuration and prints the detected
environment and the state directory, as the official release
does, with the home rendered through `DisplayPath` so it reads
`~/.tamk` on a narrow terminal instead of wrapping.

One deliberate divergence, named: a tamk-owned temporary
directory reached through a symlink — the owned directory
itself, or any component from a `.cache` segment onward — is
refused and the resolver falls to the next candidate, where
the Go version follows the link and tightens the target to
`0700`. Private state should not land wherever a link points,
shared storage included. A user who intentionally symlinks
`~/.cache` gets the next candidate instead, and an error only
when no candidate remains; both paths are tested.

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| Production lines | 483 | 586 | Gecko is ~21% longer: explicit `export` on every public name, the symlink refusal the Go version does not have, and the resolution rules documented where they live. Pure path logic is at parity. |
| Test lines / cases | 333 lines, 13 test functions | 479 lines, 23 cases | Every Go case ported, plus coverage that did not exist: `SecurePath` traversal (including the sibling-prefix trap), the `DetectPackageName` matrix, `GetProjectDir`, the singleton, SDK constants, keystore/project overrides, the `.cache` fallback at `0700`, and both symlink refusals. More lines because there is more proven; environment scrub/restore helpers replace `t.Setenv`/`t.TempDir`/`t.Chdir`, which `gecko/test` does not provide yet. |
| Dependencies | 0 | 0 | Standard library only on both sides (`bufio`, `os`, `path/filepath`, `runtime`, `strings`, `sync`). |
| Binary size (beta, linux/amd64) | not measured (no Go toolchain here) | 3,458,101 bytes warm build; 3,458,478 cold | Slice 4 beta was 3,330,647 bytes; configuration is linked into `version` now, so the +127,454 bytes are real code (`bufio`/`sync` included), not a placeholder. |
| Cold / warm build (beta, linux/amd64) | not measured | 21.19 s cold after a 3.43 s `gpm install` in a clean copy, 1.73 s warm | Same method, one sample each. Cross builds in the same run, warm cache: windows/amd64 3,686,400 bytes in 2.30 s, android/arm64 3,592,103 bytes in 2.49 s. |
| Test run | not measured | 92 cases, 7.20 s wall warm; clean copy 92 cases in 8.16 s | Compilation dominates; the 23 configuration cases themselves run in milliseconds. |

What this slice loses, honestly: build-time version stamping.
The Go line stamps `config.Version`/`Commit`/`Date` through
`-ldflags -X`; the Gecko package keeps the same variables and
the display rule, but no stamping mechanism is proven in the
beta yet, whose entry point carries its own `2.0.0-beta`
constant. The release slice must solve stamping before the
beta can call itself a release candidate; until then the
official Go release carries it, as with every loss above.

Friction found in slice 5:

- The package name `config` does **not** shadow anything: there
  is no standard library `config` package, so unlike slice 3's
  `errors` the migrated package keeps its Go name and
  `import config from "tamk/config"` resolves next to the
  standard library imports. Verified by the beta build and
  `version` output.
- Duplicate import names, now proven at the test-file level: a
  second `*.test.gk` file in the same package importing
  `describe`/`it`/`expect` fails with
  `duplicate import name "describe"`, so the two Go test files
  became one Gecko test file, and `temp.gk` imports
  `tempOs`/`tempFilepath`/`tempRuntime`/`tempStrings` next to
  `config.gk`'s plain names. Same pending toolchain fix, now
  with a case count: this package alone carries 8 aliased
  imports.
- `expect(...).toBe(...)` type strictness again: `os.FileMode`
  is not the integer `0o700`, and the defined `Environment`
  type is not its string spelling; tests convert and
  interpolate respectively, as in slice 3.
- A failing assertion renders the wrapped error's generated
  type name (`_geckoWrappedError_...`) in the test output.
  Cosmetic, but it is toolchain internals leaking into the
  surface a developer reads first.
- No toolchain change was needed for this slice; the binaries
  were rebuilt from the Gecko `master` before measuring, per
  the slice 4 stale-binary lesson.


### Slice 6 — logging and progress (`pkg/logger` + `pkg/progress`)

What migrated: both packages whole. The logger keeps the exact
surface — `Init(verbose)`, `Verbose`, `Debug`/`Info`/`Step`/
`Success`/`Warn`/`Error` on the same `slog` levels (step 2,
success 3, between info and warn), the ANSI constants,
`ColorEnabled` decided by the stream each line actually goes to
(stderr for log lines, stdout for painted surfaces), never in a
pipe, `NO_COLOR` or `TERM=dumb`, one labeled line per event with
no date prefix, attributes as `key=value`, groups skipped, and a
mutex per line so concurrent callers cannot interleave half a
line. The `slog.Handler` contract is satisfied by exported
methods on a data shape; no redesign was needed. Terminal
questions go through the slice 2 `terminal` leaf instead of
reaching for `x/term` again.

The spinner keeps its honesty rules: ASCII frames (`| / - \`,
never braille), real elapsed time (`0s`, `1m05s`, `1h02m`), a
percentage only from measured bytes (`BytesDetail` with a known
total, capped at 100%), plain start/finish lines with zero escape
codes in a pipe, in-place animation only on a real terminal with
the line truncated to the terminal width instead of wrapping,
`SetDetail` safe from parallel workers, and `Done`/`Fail`/`Stop`
joining the animation goroutine so nothing writes after the
finish line. `Run`, `RunBytes` and `WrapText` moved with the same
behavior, including the width clamp and whole-word wrapping.

The consumer in the beta is real for the logger: the entry point
initializes it before anything can fail, `-V`/`--verbose` works
anywhere on the command line as in the official CLI, errors from
`validate`/`qr`/unknown commands are labeled `[ERROR]` lines,
and configuration detail appears only as `[DEBUG]` behind
verbose. Proven on the built binary: pipe output carries zero
ANSI bytes, a pseudo-terminal gets color, `NO_COLOR` and
`TERM=dumb` suppress it even on a terminal, exit codes unchanged.
The spinner has no honest consumer in the beta yet — nothing in
the migrated surface waits on slow work — so its consumer is the
test suite until the download/tools slices, named here instead
of hidden behind a fake loading command; it is therefore not
linked into the beta binary yet.

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| Production lines (`pkg/logger` 193 + `pkg/progress` 322) | 515 | 598 | Gecko is ~16% longer: explicit `export` on every public name (the logger alone exports 31), the output rules documented where they live, and the stop-channel value type the language requires (below). The logic itself is at parity; both packages are the same shape as the originals. |
| Test lines / cases | 186 lines, 9 test functions | 558 lines, 24 cases | Every Go case ported (labels, color matrix, verbose reflection, pipe lines, finish-once, elapsed table, honest percentage, word wrapping), plus coverage that did not exist: exact line format for all six levels, debug gating, attribute/group rendering, level values, concurrent whole lines (8 workers × 50), `FormatBytes` at every scale, `Run`/`RunBytes` success and failure, truncation, concurrent detail/finish hammering, and the animated path on a real pseudo-terminal — frames, measured 50% detail, and no writes after `Done` returns. The pseudo-terminal case skips where `/dev/ptmx` does not exist instead of pretending a pipe is a terminal. |
| Dependencies | 0 new | 0 new | Standard library plus the already-declared `x/term`, now reached only through the `terminal` leaf. |
| Binary size (beta, linux/amd64) | not measured (no Go toolchain here) | 3,739,447 bytes warm build; 3,739,222 cold | Slice 5 beta was 3,458,101 bytes; the +281,346 bytes are the logger and `log/slog` linked into the entry point. The spinner is not in the binary yet (no consumer), so its cost lands with the download slice. |
| Cold / warm build (beta, linux/amd64) | not measured | 24.92 s cold (fresh `GKCACHE`), 3.88 s warm | Same method, one sample each. Cross builds in the same run, warm cache: windows/amd64 4,186,624 bytes in 4.37 s, android/arm64 3,944,734 bytes in 3.54 s. |
| Test run | not measured | 116 cases, 9.73–11.20 s wall warm across two runs | Compilation dominates; the 24 new cases themselves run in about 0.8 s, most of it the pseudo-terminal case's real sleeps. |

What this slice loses, honestly: the race detector. Go proves
concurrent code with `go test -race`; `gecko test` has no
equivalent flag yet, so the concurrency proof here is behavioral
— hammer cases that would interleave, deadlock or leak a writer
if the locking were wrong, plus the pseudo-terminal case proving
the animation goroutine is joined — not detector-grade. Until
the toolchain grows a race mode, the official Go release remains
the only line where this code is race-checked, and the watcher
slice (slice 8) should re-ask the question. Nothing else was
lost: labels, levels, colors, frames, elapsed and percentage
rules are byte-for-byte the Go behavior, asserted exactly.

Friction found in slice 6:

- `chan struct{}` does not exist: `struct` is not Gecko syntax
  anywhere, including the empty stop-channel value. The spinner
  declares an empty shape (`interface StopSignal {}`) and closes
  `chan StopSignal`; same semantics, one extra declaration.
- A field and a function that differ only by the case of the
  first letter collide in one package: the spinner's `start`
  field against `Start`, its `done` field against `Done`, and
  the handler's `level` field against the `Level` type. Fields
  were renamed (`startedAt`, `finished`, `threshold`) — arguably
  clearer names, but the rule is invisible until it fires.
- Duplicate import names again: the two test files alias 9 imports
  between them (`testSync`, `testStrings`, `testTime`, `testOs`,
  `testSlog`, ...). Same workaround, same pending toolchain fix,
  now counted per slice: 8 in slice 5's package, 9 here.
- No toolchain change was needed; binaries were rebuilt from the
  Gecko `master` before measuring, per the slice 4 lesson.


### Slice 7 — download and filesystem repositories (`pkg/download` + `internal/repository/filesystem`)

What migrated: both packages whole. The download keeps the exact
surface — `ValidateURL`, `Fetch`, `ToFile`, `ToFileWithProgress`,
`HTTPError` recoverable with `errors.As` — and its rules: HTTPS
only with the loopback-HTTP exception for local testing, status
checked, size limited, at most 10 redirects revalidated per hop,
temp file + rename landing with owner-only permissions, progress
throttled to one call per 100 ms plus a final measured call, an
unknown total reported as -1 and never invented. Tightened where
the Go version was loose, each with a case: embedded URL
credentials refused (they leaked into error messages), an HTTPS
download cannot redirect down to plain HTTP even on loopback (the
exception now only applies to a download that started as local
HTTP), a declared `Content-Length` over the limit fails before a
byte is written (the streamed count still decides for servers
that lie or declare nothing), a negative limit is refused
instead of returning an empty success, the limit+1 probe cannot
wrap at `MaxInt64`, and the temp file is flushed before the
rename. A symlink at the destination is replaced by the rename,
never followed, and a failed download leaves the previous file
intact — both asserted now.

The filesystem repositories extend the slice 3 contracts, so the
beta dispatches through the base classes exactly as the use
cases will: project config (fields per engine, legacy
`author`/`icon_source_url` read and migrated away on save,
untrusted name/package/version validated before use), build
cache (bounded parallel SHA-256 fingerprint, `TAMK_JOBS`
override clamped to 1–8, deterministic combine order, ignored
directories), and templates (override-then-embed precedence,
working-directory templates never read, single-pass placeholder
substitution escaped per destination type, mappings for every
type and named template, every mapping proven embedded).
Tightened: every write is atomic now (the Go `Save`,
`SaveCache` and `WriteTemplate` wrote in place; a crash could
truncate `tamk.config`), existing permissions are preserved, a
symlinked destination is replaced instead of followed, a
template destination escaping the project through a symlinked
directory is refused (the lexical `SecurePath` check cannot see
symlinks), and `Exists` requires a real file, not a directory
named `tamk.config`. Zip handling does not live in either
package (it is in `internal/tools` and `internal/usecase`), so
no zip-slip surface moved in this slice.

The consumers in the beta are real: `tamk-beta download
<https-url> <destination>` runs the hardened path behind the
slice 6 spinner fed the measured bytes (512 MiB limit, the tool
downloads' cap), validating the URL before the spinner starts,
and `tamk-beta project <dir>` reads a `tamk.config` through the
filesystem repository with the same validation. Proven on the
built binary against a loopback server, no external network: a
300,000-byte artifact landed byte-identical (same SHA-256),
mode 0600, no temp left; a 404 and a plain-HTTP URL were
refused with labeled errors and no file left; `project` printed
the fixture config and refused a directory without one. The
build and template repositories have no beta command yet — their
consumer is the test suite until the use-case slice, named here
instead of hidden behind a fake command.

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| Production lines (`pkg/download` 167 + `internal/repository/filesystem` 575) | 742 | 937 (`download` 236 + `filesystem` 701) | Gecko is ~26% longer: explicit `export` on every public name, the atomic-write helper and symlink-aware root check the Go version did not have, the redirect/credential/limit tightening, and the output rules documented where they live. The mapping tables and logic are the same shape as the originals. |
| Test lines / cases | 438 lines, 10 test functions + 2 benchmarks | 987 lines, 53 cases | Every Go case ported (URL table, 404/limit/valid download, fields per type, legacy author and icon origin, traversal config, placeholder escaping, single-pass, embed-only loading, override precedence, every mapping embedded), plus coverage that did not exist: `Fetch` at/over the limit, `HTTPError` recovery, cancelled context, redirect follow/downgrade/loop, measured and unknown-total progress, the spinner driven by a real download, symlink replacement on every write path, atomic-write permissions and temp cleanup, template write traversal and symlinked-directory escape, and the whole build repository (deterministic fingerprint, ignored directories, `TAMK_JOBS` serial/invalid/clamped, cache round-trip and corruption) — Go had only benchmarks there. |
| Dependencies | 0 new | 0 new | Standard library only (`net/http` included); the already-declared `x/term` is reached through the `terminal` leaf. |
| Binary size (beta, linux/amd64) | not measured (no Go toolchain here) | 10,292,434 bytes warm build; 10,292,751 cold | Slice 6 beta was 3,739,447 bytes. The +6.55 MB is mostly the embedded template/icon set now linked through the template repository (slice 4 embedded it, but nothing in the binary reached it until now), plus `net/http` and the spinner. This is the self-contained binary arriving, not bloat per package. |
| Cold / warm build (beta, linux/amd64) | not measured | 41.07 s cold (fresh `GKCACHE`), 4.92 s warm | Same method, one sample each. Cross builds in the same run: windows/amd64 10,669,056 bytes in 5.65 s, android/arm64 10,255,530 bytes in 24.68 s (first android build on that cache). |
| Test run | not measured | 169 cases, 10.61 s wall warm | Compilation dominates; the 53 new cases themselves run in well under a second against loopback servers and temp directories. |

What this slice loses, honestly: the build-repository
benchmarks. Go measured `CalculateProjectHash` with
`benchmark_test.go`; `gecko test` has no benchmark harness yet,
so hash performance is proven correct and deterministic here,
not measured against the Go numbers. The update repository
(`internal/repository/update_repository.go`, 335 lines) did not
move: it is the remaining repository implementation and gets
its own slice, reusing this download path. The symlink root
check and the rename are not one atomic step, so a local
process racing to swap a directory for a symlink between them
is out of scope; the threat model is a crafted project tree,
which is refused. Nothing else was lost: config bytes, mapping
tables, fingerprint composition and download rules are the Go
behavior, asserted case by case, with the tightenings above
named.

Friction found in slice 7:

- A class cannot share its name with an exported class of an
  imported package, even when the import itself is aliased:
  `class ProjectRepository extends repo.ProjectRepository`
  fails with "already declared through import". The workaround
  is a named import renaming the parent (`import {
  ProjectRepository as ProjectContract }`), so every
  implementation of a same-named contract carries a rename.
  This is the slice 3 contract design meeting its first real
  implementations; it needs a toolchain fix or a documented
  rule before the use-case slice implements more contracts.
- Duplicate import names at scale: 43 aliased imports across
  the 8 filesystem files and 8 in the download tests, because
  imports are per-file but names collide per-package. The
  `describe`/`it`/`expect` helpers collide the same way across
  test files of one package (6 renames in the second and third
  filesystem test files) — the first package here with more
  than one test file.
- The on-disk config shapes (`ProjectConfig`, `CacheEntry`)
  must be exported for their capitalized fields to cross the
  bridge and marshal; the Go originals were private types with
  exported fields. The beta API surface is wider than the Go
  one by those two shapes.
- `chan struct{}` again: the hash pool's semaphore is
  `chan bool`, same workaround as the spinner's stop channel.
- No toolchain change was needed; binaries were rebuilt from
  the Gecko `master` before measuring, per the slice 4 lesson.

### Slice 8 — watcher and HMR (`pkg/watcher` + the HMR leaf of `internal/usecase`)

What migrated: `pkg/watcher` whole, and the HMR/dev-server leaf
carved out of the use-case monolith (`hmr_server.go` plus the
static preview, health probe and loopback listener that
`development.go` composed inline). The watcher keeps its surface
and rules: recursive watch, 500 ms debounce coalescing a burst
into one call per path, ignored directories and unwatched
extensions skipped, directories created after start picked up,
removals reported, a panicking handler logged without killing
the watch, nothing delivered after stop. Tightened where the Go
version was loose, each with a case: a missing or non-directory
root is refused instead of watching nothing silently, a negative
debounce falls back to the default instead of disabling
coalescing, the event queue is bounded and drops with a warning
instead of blocking the fsnotify goroutine, and concurrent
start/stop/writes survive without leaking goroutines.

The dev server keeps the official behavior — loopback bind on
8765 with an ephemeral fallback when the port is busy, the
bridge injected into the served index page in memory (nothing on
disk is modified), css/js swapped in place, full reload for
everything else, `--no-ws` plain HTTP — and closes the holes the
Go version left open, each with a case: the websocket upgrade
only accepts a local `Origin` (none, `file://`, or loopback; a
foreign origin gets 403 before any client slot is taken), every
route including health sits behind a loopback `Host` check so a
DNS-rebinding site cannot read the preview, a symlink inside the
assets pointing outside is refused after `EvalSymlinks` (the
lexical traversal check cannot see it), clients are capped at
32 with the slot reserved before the upgrade so a flood cannot
race past it, inbound frames are limited to 4096 bytes, and
keepalive is a 30 s ping against a 90 s read deadline so dead
pages are reaped instead of accumulating.

The consumer is real: `tamk-beta dev <assets-directory>
[--no-ws]` binds 127.0.0.1, watches the directory, pushes
reloads to connected pages and stops cleanly on Ctrl+C, under
the experimental warning. Proven on the built binary against a
throwaway assets directory on loopback: the index was served
with the bridge injected, health answered, a foreign `Origin`
upgrade was refused with 403, a local websocket client connected
(101) and received `{"type":"reload"}` after the file was
edited, and SIGINT stopped the process with exit 0. What did
not move: the `DevModeUseCase` orchestration in
`development.go` (743 lines — password prompt, rebuild on
change, external WebApp status, `/__tamk/status`, bridge written
into the file for the WebView). That is use-case slice work; this
slice proves the leaf it will compose.

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| Production lines (`pkg/watcher` 235 + `hmr_server.go` 257) | 492 | 863 (`watcher` 310 + `hmr` 319 + `server` 234) | Not like-for-like, and named as such: `server.gk` is the preview/health/listener leaf extracted from `development.go`, which the Go count does not include because it is still inside the 743-line orchestration file. The rest is explicit `export`s, the origin/host/symlink checks, the client cap with pre-upgrade reservation, keepalive, and the bounded watcher queue — hardening the Go version did not have. |
| Test lines / cases | 354 lines + 29 benchmark lines | 751 lines, 27 cases (10 watcher + 17 devserver) | Every Go case ported, plus coverage that did not exist: foreign-origin refusal, non-loopback Host on every route, symlink escape, client cap, frame limit, dead-client reaping, queue-full drop, handler panic, concurrent start/stop, negative debounce, missing root. |
| Dependencies | 0 new | 2 new declared | `fsnotify v1.10.1` and `gorilla/websocket v1.5.3` via `gpm`, confined to these two packages; `gpm verify` 5 ok, no known vulnerabilities. Both were already the Go implementation's dependencies — no new trust, only newly declared in the manifest. |
| Binary size (beta, linux/amd64) | not measured (no Go toolchain here) | 11,515,795 bytes warm; 11,516,048 cold | Slice 7 beta was 10,292,434 bytes. The +1.22 MB is fsnotify, gorilla/websocket and the dev-server surface now linked through the `dev` command. |
| Cold / warm build (beta, linux/amd64) | not measured | 51.91 s cold (fresh `GKCACHE`), 7.19 s warm | Same method, one sample each. Cross builds in the same run: windows/amd64 11,922,944 bytes in 10.49 s, android/arm64 11,604,973 bytes in 7.71 s. Warm builds keep creeping up with package count (4.92 s at slice 7) — the staged-tree cache named in the accumulated reading matters more each slice. |
| Test run | not measured | 196 cases, 22.1 s wall warm | Up from 169. The watcher cases are time-based by nature (debounce windows), so this slice's cases are the slowest in the suite; compilation still dominates. |

What this slice loses, honestly: the race detector, again, and
this time on the most concurrent code migrated so far.
`gecko test` has no race mode (flags are `-name`/`-timeout`/
`-module`/`-fast`), so watcher and HMR concurrency is proven
behaviorally — concurrent start/stop/writes, queue-full drops,
client churn, no goroutine leak after stop — not race-checked.
The official Go release remains the only race-checked line until
the toolchain grows a race mode; that is the cover, and the
use-case slice should not compose this leaf into a release
candidate before either the race mode exists or that risk is
accepted explicitly. The watcher benchmarks
(`benchmark_test.go`) also have no Gecko harness yet, same as
slice 7's hash benchmarks: debounce behavior is proven correct,
not measured against the Go numbers. And the orchestration
staying in the monolith means the beta `dev` is a preview leaf,
not the official dev session — no rebuild, no password, no
WebApp status — named here instead of implied.

Friction found in slice 8:

- No toolchain change was needed; the toolchain was rebuilt from
  Gecko `master` `42331538e` before measuring, per the slice 4
  lesson, and both new dependencies resolved, verified and built
  through `gpm` without incident — the slice 2 unblocking now
  covers the last two external modules this migration needed
  before the tools slice.
- Time-based tests are the suite's long pole: debounce and
  keepalive cases wait real milliseconds, so the full run grew
  from 10.61 s to 22.1 s for 27 added cases. A fake-clock seam
  in the watcher would fix it, but inventing one for test speed
  alone would diverge from the Go surface; named, not hidden.

### Slice 9 — build tools (`internal/tools`)

What migrated: the whole package, mirroring the Go per-OS split.
The one catalog (10 tools, Termux packages, downloadable set),
JDK resolution for keytool/java/javac (PATH, then `JAVA_HOME`,
then the Termux `$PREFIX/lib/jvm` tree, then the managed copy,
then desktop locations), pinned managed copies winning over
PATH (build-tools 37.0.0, Kotlin 2.5.0, bundletool 1.18.3) with
Termux shebang repair (an interpreter outside the prefix is
rewritten to `$PREFIX`, mode 0755, healed in place without a
re-download, and a managed copy that still cannot run falls
back to the system copy), minimum-version probes with the
fixed 256 MB probe heap, the single embedded Android platform
extracted atomically to `~/.tamk/tools/<os>/android.jar` with
the legacy duplicate removed only on a SHA-256 match (a
divergent or symlinked legacy file is left untouched, and
`TAMK_SDK_PATH`/`TAMK_DEV_DIR` overrides win and are never
touched), provisioning downloads through the slice 7 hardened
path with measured progress into the slice 6 spinner, zip
extraction with zip-slip/symlink/size guards, and the
14-method `ToolManager` contract redesigned as in slice 3: a
base class whose methods throw naming themselves, extended by
the system manager (off Windows), the embedded manager
(Windows) and each side's stub. The one surface addition is
`ResolveTool`, exported so the beta consumer resolves through
the same path a build does instead of reimplementing it.

The large embed, decided with numbers: the Android platform
(21,500,314 bytes) is embedded in every build, because its
consumer is real now (`SDKJar` plus the beta `tools`
preflight) and every target needs it. The Windows set
(101,785,972 bytes: apksigner.jar, d8.jar, kotlinc.zip) is
embedded only in the Windows build, in a `//go:build windows`
file — per-OS conditional embed, unexercised until this slice,
works: the linux beta is 33,578,287 bytes and the android
beta 33,661,335, while the windows beta is 135,498,240, a
delta of 101,919,953 over linux, the Windows set plus its
manager code. The slice 4 fallback (embed everything
everywhere, a ~104 MB beta on every target) is not needed.
The embedded binaries are byte-identical copies of the Go
tree's, kept honest by a drift test that hashes both trees
(it reads ~123 MB and takes ~1.1 s; identical copies share
git blobs, so the cost is working-tree size, not history).

The consumer is real: `tamk-beta tools` resolves all 10
catalog tools the way a build does, extracts the Android
platform to its one managed home, names missing tools with
platform guidance and exits 1; `--setup` provisions the pinned
copies and only reports ready when every tool actually runs.
Proven on the built binary: with no JDK or tools present, 10
missing, the extracted `android.jar` byte-identical to the
embed, desktop guidance, exit 1; with tools present, 10 found,
exit 0. What did not move, named: devices/adb (resolver,
two-port pairing flow, `~/.tamk/devices.json`) and the per-RAM
Java heap live in `internal/usecase` in the Go line too, so
they belong to slice 10, not here; the setup wizard and the
rest of the CLI stay in slice 11. No Windows or Termux device
ran this slice: Windows is proven by cross-build plus the
embedded/stub managers compiling on both sides of the tag,
Termux by the layout/shebang/jars-only cases against fixtures
and loopback downloads.

| Measure | Go | Gecko | Reading |
| --- | ---: | ---: | --- |
| Production lines (`internal/tools`) | 3,457 | 3,822 | +365: explicit `export`s, the base-class contract with 14 named not-implemented methods, state shapes so the system manager splits across two files like the Go original, and comments. No behavior added beyond `ResolveTool`. |
| Test lines / cases | 8 test files, 37 test functions | 1,702 lines, 52 cases | Every Go case ported, plus coverage that did not exist: shebang parsing, symlinked legacy jar left untouched, check-missing catalog order, zip symlink never materialized, byte-identical drift of both embed trees. |
| Dependencies | 0 new | 0 new | Standard library plus already-migrated `config`, `logger`, `download`, `progress`. |
| Binary size (beta, linux/amd64) | not measured (no Go toolchain here) | 33,578,287 bytes warm; 33,578,152 cold | Slice 8 beta was 11,515,795 bytes. The +22,062,492 is the embedded Android platform (21,500,314) plus the tools code. Windows 135,498,240 and android/arm64 33,661,335 prove the Windows set rides only in the Windows build. |
| Cold / warm build (beta, linux/amd64) | not measured | 62.64 s cold (fresh `GKCACHE`), 10.59 s warm | Same method, one sample each, on a machine also running CI watchers. Warm staging re-copies the 21.5 MB embed every build, the cost slice 4 priced; the staged-tree cache in the accumulated reading is the fix. |
| Test run | not measured | 248 cases, 87.3 s wall | Up from 196. The tools cases extract and hash real jars (the drift case alone reads ~123 MB) and run loopback provisioning downloads; compilation of 17 packages dominates the rest. |

What this slice loses, honestly: `ToolManager` was the last
behavioral interface, and it is now a base class — inversion
and virtual dispatch survive, structural satisfaction,
composition and compile-time completeness do not, exactly as
slice 3 recorded for the repository contracts; a manager that
forgets a method fails at call time naming the method, and the
test suite pins that. The race detector and benchmark harness
gaps from slices 6–8 stand. The duplicated embed copies are a
real cost until the Go line retires: ~123 MB more working tree,
guarded by the drift test. And the Windows embedded manager
has never run on Windows in either line's Gecko form; the
official Go release remains the only supported binary, which
is the cover.

Friction found in slice 9:

- A toolchain limit, found by this slice and fixed at the
  root: the driver's build metadata (package graph, exported
  fields, package globals/vars, import aliases) traveled to
  the compiler in environment variables, and a single
  environment string is capped at 128 KiB on Linux. At 17
  packages the whole-project `gecko test` crossed it and the
  driver fork failed with "argument list too long" before
  compiling anything, while single-package tests and builds
  still fit. The metadata now travels in one file in the
  staged tree named by `GECKO_BUILD_METADATA`, read by the
  compiler parser (migrated frontend and stage0 overlay) and
  the shared import-alias package, with the legacy variables
  as fallback for direct invocations. Gates: distribution
  rebuild, `security-check`, `make test` (smoke + examples);
  this suite then ran 248/248. Shrinking the tools surface to
  duck under the cap was rejected: slice 10 is 58.9% of the
  program and would cross it again.
- Two files of one package cannot both blank-import `embed`,
  even on opposite sides of a build tag; the Windows file uses
  a named import kept alive by a package variable.
- Per-OS constructors returning different concrete types
  confuse the frontend across the tag; both sides now return
  the `*ToolManager` base with one signature.
- `error(someString)` does not compile; `` error(`${...}`) ``
  is the spelling. Template strings do not interpret `\n`;
  guidance text joins with an explicit newline string. Both
  were caught by running the consumer, not by tests alone.
- The 512 MB tmpfs `/tmp` cannot stage the Windows embed set;
  cross-builds need a roomier `TMPDIR`, same as slice 4.



### Slice 10 — use cases in pieces (`internal/usecase`, 16,757 lines)

The monolith migrates as one Gecko package, `gecko/src/usecase/`,
piece by piece in dependency order: leaf helpers first, the build
pipeline and hardening last. A piece is done only when its Gecko
form builds, its ported test cases pass with the same assertions
as the Go original (plus new coverage where Go had none), and the
measured comparative for the piece is recorded below. Increments
proven on `test` promote to `beta` by merge; the official Go
`main` is untouched and the experimental warning stands.

`hmr_server.go` (257 lines) already migrated in slice 8 as
`gecko/src/devserver/`; in this slice it is wiring only — the
development piece consumes `devserver.NewHMRServer` instead of a
second copy. `internal/repository/update_repository.go` (335
lines), the last repository implementation left by slice 7,
migrates with the update piece as `gecko/src/updaterepo/`, a
class extending the slice 3 update contract.

Test method, named once: Gecko tests take no `testing.T`
parameter, so the ported cases run against a small harness type
in the package's test files that records `Error`/`Errorf`,
panics a sentinel on `Fatal`/`Fatalf`/`Skip` (recovered by the
case wrapper, which also runs cleanups and restores the
environment), and provides `TempDir`, `Setenv`, `Cleanup`,
`Run` and `Context` with the same meaning. The assertions are
the Go ones, unchanged; what is lost is the standard runner's
reporting, parallelism and `-run` filtering, covered by
`gecko test -name` and by the official line keeping the
standard suite until the migration completes.

| # | Piece | Go lines | Status |
| --- | --- | ---: | --- |
| 10.1 | Leaf helpers: `parallel`, `zip`, `apk_finder`, `tool_versions`, `compile_sdk`, `auth_return`, `app_log`, `run`, `keytool_preflight` | 1,620 | done |
| 10.2 | Libraries, setup, install, update: `library_manager`, `environment_setup`, `install`, `update` (+ `updaterepo` 335) | 1,199 | done |
| 10.3 | Logs: `logs` | 795 | done |
| 10.4 | Devices: `device`, `device_registry`, `device_adb`, `device_enable_code` | 2,355 | done |
| 10.5 | Development: `development` (+ devserver wiring) | 743 | done |
| 10.6 | Project creation: `project_create`, `icon`, `favicon`, `site_icon_refresh` | 1,678 | done |
| 10.7 | Maven, AAR, Compose, WebApp runtime: `maven_resolver`, `aar`, `compose`, `webapp_runtime`, `webapp_runtime_kotlin` | 3,584 | done |
| 10.8 | Build and hardening: `build_env`, `build_governor`, `project_build`, `hardening`, `dex_strip`, `r8_metadata`, `xml_activity` | 4,526 | done |

Line counts are production lines per file on `main`; the pieces
sum to 16,500, plus the 257 already migrated as devserver =
16,757.

Measured, piece by piece (production Go → Gecko lines; ported
cases, all passing with the Go assertions unchanged):

| # | Production | Cases |
| --- | ---: | ---: |
| 10.1 | 1,620 → 1,735 | 46 |
| 10.2 | 1,199 → 1,308 (+ `updaterepo` 335 → 374) | 15 |
| 10.3 | 795 → 877 | 12 |
| 10.4 | 2,355 → 2,865 | 31 |
| 10.5 | 743 → 767 | 12 |
| 10.6 | 1,678 → 1,824 | 36 |
| 10.7 | 3,584 → 3,897 | 30 |
| 10.8 | 4,526 → 4,871 | 45 |

Totals: production 16,835 → 18,518 lines (+10%), tests
8,090 → 9,886 lines for the same 227 cases (the harness and
the explicit null checks are the difference; the 9 HMR cases
and `TestCheckLocalOrigin` already live with slice 8, and
`TestMain` became the package `init`). The beta suite went
from 248 to 475 passing cases, counted per package because
the monolithic `gecko test` still exceeds the argument list
on this toolchain.

The pieces did not land as separately compiling increments,
and the plan records why instead of pretending otherwise:
the package is one interdependent whole (`totalRAMMB` lives
in `project_build` and serves `parallel`; build, hardening
and the WebApp runtime reach into nearly every other piece),
so a piece alone does not compile without stubs that would
be thrown away. The proof is at package level — every
piece's ported cases — plus the consumer proof below.

**What improved.** Error causes are values end to end:
507 `fmt` formatting calls became template strings and
`error(message, cause)`, so a wrapped cause can no longer be
dropped by a missing verb. Null safety is checked: every
place Go dereferenced a possibly-nil value is now either a
narrowed check or an explicit force-unwrap with the same
panic behavior, named in the code. The type switch in the
AAR manifest parser became explicit type assertions. The
update repository is a class extending its contract, closing
the last repository implementation from slice 7.

**What got worse, and the plan.** The Gecko form is 10%
more production lines: explicit exports, one import alias
per file (two files of a package cannot import the same
module under the same name), wrapper blocks where Go had
`if`/`switch` initializers, and renamed private fields where
a name differed from an exported field only by case
(`name` → `nameValue` and kin). A subclass instance passed
straight as an argument does not convert to its base class
across packages yet, while a typed return does; the
filesystem and update repositories therefore expose
`*AsContract` factories that return the contract, which
keeps the dependency rule visible at the construction site.
Optional call on a recursive function value does not compile
for void functions; the two recursive closures copy
themselves to a local the checker can narrow. One runtime
format string (pairing-code errors) needed a small
`formatMessage` renderer for the verb set its callers use;
`%+v` there prints values without field names. These are
toolchain frictions to revisit when the frontend grows, not
design choices to defend.

**Better in each version.** Go: the standard test runner,
implicit interface satisfaction, one import name per package,
and 10% fewer lines. Gecko: checked nulls, causes preserved
by construction, templates instead of format verbs, and the
same assertions running against the migrated code.

**Losses and cover.** The test harness loses the standard
runner's reporting, parallelism and filtering (covered by
`gecko test -name`); `Fatal` inside a goroutine cannot stop
the case (no ported case does it). The clean-log scan parses
the Go tree; the Gecko log lines are the same strings
transcribed, and the scan keeps guarding the originals until
the CLI slice replaces it. `SiteIconFetcher.AllowPrivateHosts`
is exported where Go kept the field private, because test
files cannot set a private field of a shape; it is a test
seam and is named as one. Race detection: as recorded for
the watcher slice, there is no equivalent; the parallel
build pool and the governor are proven behaviorally by their
ported cases, and a release candidate still needs the
owner's explicit risk acceptance on that point.

**Consumer proof.** The beta gained `create` (template and
name/type flag forms), `build` (`-p`, `--target`, `--debug`,
`--guardian`, `--parallel`; keystore password by masked
asterisk prompt or `--password`, never echoed or logged) and
`device --list`. With a JDK 21 present, `tools --setup`
provisioned the pinned tools, the beta created a `simple`
template project and release-built it: APK signed (v2+v3
verified), badging `com.developer.proofapp` 1.0.0, and the
manifest shows only unreadable component names (guard
provider, app component factory and activity all obfuscated).
A `webLab` project release-built the same way. The APK was
then tampered with and re-signed under a different key: the
certificate digest differs from the original, which is what
the embedded guard fingerprint compares at runtime (the
comparison itself is covered by the ported hardening cases;
no Android runtime was available here to watch it fire).
Cross-builds: linux/amd64 36,662,900 bytes, android/arm64
36,736,035, windows/amd64 138,786,816 (the embedded Windows
compiler set). The android/arm64 binary ran on the owner's
Termux over SSH: version banner, environment detected as
termux, and `device --list` showed his known device; the
proof binary was removed afterwards and no project of his
was touched.

### Slice 11 — command line (`internal/delivery/cli`, 4,966 lines)

**Decision: cobra + pflag via `gpm`, not a Gecko-native CLI.**
Measured on 2026-12-21 with two probe programs built by the
same toolchain: an empty native program is 2,390,631 bytes; the
same program with cobra (one root command, one flag with
`NoOptDefVal`, bash completion generation) is 3,794,606 bytes.
Cobra therefore costs 1,403,975 bytes of binary (~3.4% of the
finished beta), two direct dependencies pinned to the official
versions (cobra v1.10.2, pflag v1.1.0) plus five indirect
lockfile entries (mousetrap, go-md2man, blackfriday, yaml,
check.v1; 2,161,128 bytes of package cache in the probe), and
zero foundation lines of our own. The native alternative saves
that size and those dependencies, but must reimplement what
pflag and cobra already decide identically in the official
binary: shorthand bundling, interspersed arguments, `--`,
optional flag values (`--connect` with `NoOptDefVal`), deprecated
and hidden flags, `Changed` tracking, help formatting, unknown
command/flag plumbing, and four completion generators (the
generated scripts total 43,982 bytes: bash 16,033, zsh 7,676,
fish 9,509, powershell 10,764). That foundation is an estimated
1,500–2,500 new lines whose only job is parity, and every
divergence would land exactly where the surface must be
identical. The official CLI already carries a 508-line
customization layer on top of cobra (`errors.go` 332 +
`help_completion.go` 176) that humanizes the library text; that
layer migrated as-is in spirit, so help, completions and error
shapes stay byte-identical by construction instead of by
reimplementation. Senior verdict: 1.4 MB and five indirect
entries are cheaper than a parity-critical parser of our own.
Revisit only if the toolchain grows a first-class CLI package
with the same semantics proven against this surface.

What migrated: the whole package as `gecko/src/cli/` (5,050
production lines vs 4,966 Go, +1.7%; entry point 38 vs 37) —
root with create/build/dev/setup/run/install/update/version/
libs, templates, device with the canonical flag forms
(`--list`/`--connect`/`--remove`), subcommands
pair/disconnect/use/methods and removed spellings answering
with the canonical form, logs, the staged wizard (template →
engine → keytool preflight → details → framework/web/icon →
asterisk-masked password → success, clean screen per stage),
the shell delegating to the same cobra commands, hyphen help
for every subcommand (`help device-use` = `help device use`),
humanized errors with suggestion and correct form, and
completions for the four shells. `config.Version` is stamped
`2.0.0-beta` and every surface that names a version also says
experimental / not the official release. The beta-only subset
commands of slices 1–10 (`validate`, `qr`, `download`,
`project`, `tools`, dev-assets) were removed with the old
entry point: the final surface is the official one only.

Tests: 29 new cases in `cli.test.gk` (413 lines) porting the
official CLI cases — an invalid-invocation sweep of ~47 forms
asserting a human error, no date line, no raw library text and
no literal `\n`; suggestions; removed device spellings;
build-flag scoping; the `-p` migration note without echoing
the given value; hyphen help byte-identical to spaced help for
all 26 topics; the four completions; templates both ways;
device methods/status; create flag conflicts; 44-column
rendering of banner, device list/matrix/overview, templates,
success screen and install offer; the masked-secret state
machine; shell delegation and history masking; project-flag
resolution; the wizard on closed stdin. Beta suite: 475 →
504 passed, 0 failed (`gecko test`, 1m31s of test time).

Measured: linux/amd64 binary 36,657,806 → 41,566,568 bytes
(+4,908,762, +13.4%: cobra's 1.4 MB plus the full CLI pulling
the remaining use cases — dev, install, logs, libs, update,
templates — into the binary); android/arm64 41,488,044;
windows/amd64 143,796,736 (embedded Windows tool set). Warm
build ~41 s on this machine, dominated by staging the embedded
platform set, as recorded since slice 9. Clean-copy proof:
fresh copy without caches, `gpm install` (110 s, network-bound)
then build (40 s) and `version` answering experimental.

**What improved.** The surface is now whole and identical, so
the beta can be exercised exactly like the official binary —
same commands, flags, help topics, completions and error
forms — which no earlier slice could claim. Error causes stay
values end to end through the CLI layer. Two deliberate
44-column fixes ride along: the device overview heading wraps
instead of overflowing at 45 columns, and the wizard/shell
banner captions fit under the compact art
(`Wizard · v2.0.0-beta (experimental)`).

**What got worse, and the plan.** +84 production lines (+1.7%),
the smallest growth of any slice, from per-file import aliases
and explicit exports. Function literals in composite literals
must use the `func` form (the arrow form does not parse there),
and `error(someVariable)` is rejected, so dynamic messages go
through a template — both named frictions, neither blocking.
Binary size grew 13.4% in this slice and warm builds stay
~41 s; the staged-tree cache named in slice 9 remains the
toolchain plan. `libs classpath`/`installed` print to stdout
directly, as the official code does.

**Better in each version.** Go: the standard test runner and
the race detector behind the official release, 1.7% fewer CLI
lines, and a decade of cobra/pflag edge cases already paid
for. Gecko: checked nulls and preserved causes in the layer
that formats every user-facing error, templates instead of
format verbs, and one manifest/lockfile pair pinning the exact
cobra/pflag versions the official binary ships.

**Losses and cover.** No race-detector equivalent exists yet:
the shell, wizard input loop, guided device flow and parallel
build pool are proven behaviorally (ported cases, PTY proof,
signed-APK proof), not race-checked; a release candidate
needs the owner's explicit risk acceptance or a toolchain race
mode. Version stamping is a constant (`2.0.0-beta`), not a
build-time stamp; the release process owns replacing it.
`tamk update` runs against the official release feed with the
beta version stamped — sane comparison was not proven against
a real newer release, so update behavior is a candidate gap,
not a parity claim. Windows and macOS are cross-built, not
run on real systems in this slice.

**Consumer proof.** With an isolated scratch directory and a
JDK 21 present, the beta created `ProofApp` from the `simple`
template and release-built it: `proofapp-1.0.0-release.apk`
(169,907 bytes), signature verified (v3 signer, certificate
digest recorded), clean log lines with no internal tool names
outside `-V`. The wizard ran in a 44-column pseudo-terminal:
4 stage clears, password shown only as `**********` (the typed
password never appears in the capture), no rendered line over
44 columns, project created. The shell delegated `templates`,
`device methods`, `help device-use`, `version`, `pwd` and
`history` to the same commands. All four completions were
generated. `device --list` on this machine (no adb) exits 1
with clean install guidance; on the owner's Termux over SSH
the android/arm64 beta answered `version` experimental,
detected the termux environment, and `device --list` showed
his known Wi-Fi device with the canonical reconnect/remove
forms; `help device-use` and `templates` answered there too.
No project of his was touched; the proof binary was left at
`~/tamk-beta-slice11` for his own test.

### Final balance of the migration (slices 1–11)

The whole program now exists in Gecko: 31,511 production lines
and 15,948 test lines under `gecko/src/`, 504 passing cases,
one binary per target (linux/amd64 41,566,568 bytes,
android/arm64 41,488,044, windows/amd64 143,796,736 with the
embedded Windows set), built with no Go installed for the end
user. Every official command, flag, help topic, completion
and error form is present; the experimental warning is on
every version surface. The official Go `main` remains the
only supported release until the owner promotes the beta.

**What improved, overall.** Checked null safety and error
causes preserved by construction across ~31.5k lines; template
strings instead of format-verb plumbing; a manifest that shows
only declared dependencies with a lockfile whose checksums the
build verifies; embed proven byte-identical up to the
101,785,972-byte Windows set with per-OS conditional embedding;
cross-compilation to Termux and Windows from one command;
output surfaces asserted exactly, including on a real
pseudo-terminal; several security rules tightened where the
Go version followed symlinks.

**What got worse, overall.** ~10% more production lines in the
large packages (explicit exports, per-file import aliases,
wrapper blocks, renamed private fields); warm builds ~41 s
because staging and checksum verification run every time;
binary 41.6 MB on linux/amd64; test reporting without the
standard runner's parallelism and filtering.

**Better in each version.** Go today: race detector, `go vet`,
coverage tooling, editor support, compile-cache maturity,
implicit interface satisfaction. Gecko today: null safety,
causes as values, honest names enforced by the frontend,
dependency manifest/lockfile discipline, and a single
toolchain that builds every target without a Go install.

**What remains for the beta to be a release candidate.**
(1) Race risk accepted explicitly by the owner, or a toolchain
race mode — concurrency proof is behavioral today.
(2) Real version stamping and a release process (no tag or
release without the owner's approval; the stamped version is
still the `2.0.0-beta` constant). (3) The owner's device proof,
run 2026-12-21 and recorded below: create and build proven
for simple and webLab, network/DNS on Termux found broken,
and the remaining phases interrupted when the phone became
unreachable. (4) Windows and macOS run
on real systems, not only cross-built. (5) `tamk update`
proven against a real newer release with beta versioning.
(6) The staged-tree build cache, if ~41 s warm builds are not
acceptable for the release pipeline. Until then the beta
stays experimental and the official Go release stays
supported.

### Device proof of the beta on the owner's Termux (2026-12-21)

Run on the owner's phone (Termux, android/arm64 beta binary
41,488,044 bytes; official binary 35,651,878 bytes) with
throwaway proof projects only. No project, device registration
or library state of the owner's was changed: the known Wi-Fi
device stayed registered as default and disconnected, and no
pairing code or owner password was used. The proof was
interrupted partway when the phone became unreachable over
SSH during a comparison build (see the end of this section);
what follows is only what actually ran on the device.

**Surface sweep.** 188 scripted cases over every command and
subcommand: valid forms, missing arguments, extra arguments,
invalid flags and values, nonexistent projects, removed
device spellings answering with the canonical form, unknown
commands with suggestions, help for all 26 topics in both
spaced and hyphen form (byte-identical), `--help` for every
command and subcommand, and completion generation for the
four shells. 186 matched the expected exit shape directly;
the other 2 (`completion` with no shell, `device use` with no
argument) print help / the remembered device with exit 0,
exactly like the official binary on the same phone. No output
carried a date line.

| Command | Cases run | Result |
| --- | ---: | --- |
| root / version / help / templates | 45 | pass (26 help topics spaced = hyphen) |
| create (invalid forms) | 19 | pass, clean errors, nothing created |
| `--help` every command/subcommand | 27 | pass |
| completion bash/zsh/fish/powershell + invalid | 8 | pass |
| device + pair/disconnect/use/methods | 34 | pass; removed spellings name the canonical form; pairing itself not run (needs the code on the phone) |
| libs list/installed/classpath/install/remove (invalid) | 14 | pass; a real install/remove round-trip not run yet |
| build / dev / install / logs (invalid, no project) | 30 | pass, clean errors |
| run / setup / update / shell (invalid forms) | 11 | pass; real setup/update/shell sessions not run yet (update ran and failed on DNS, below) |

At 44 columns in a real pseudo-terminal, templates, device
list, device methods and device status fit (max line 40-44);
help and `libs list` do not wrap, identically in the official
binary; the beta's experimental line adds one over-width line
to `version`.

**Creation.** By flags: simple, counter, webLab internal,
webLab external (case-insensitive template name), console,
plain ui_apk xml, plain ui_apk compose, plain webapp, and
simple with the default name — 9 projects, plus a duplicate
name refused cleanly. Wizard in a 44-column pseudo-terminal:
simple (invalid template and invalid version re-asked, short
password re-asked, password shown only as asterisks, never in
the capture), console, and custom (engine + framework stages)
all created; closed stdin cancels with guidance. Wizard
field-error lines do not wrap at 44 columns (82 and 55
characters); menus and the success screen do.

**Release builds on device (beta).** simple: APK 169,907
bytes, compile 42 s + optimize 24 s, clean log (no internal
tool names), password prompt masked, signature verified
(v2+v3, 1 signer), badging package/version/min 24/target 36,
manifest components obfuscated (`o.*`, no readable guard
name), debuggable false, zipalign verified. webLab internal:
APK 325,503 bytes in 111 s. Wizard-created simple: APK
169,907 bytes in 119 s with the wizard-chosen password.
counter (Compose): **failed in 4.3 s** — see network below.

**Network on Termux is broken in the beta binary.** Any beta
command that resolves a hostname fails with
`lookup <host> on [::1]:53: read: connection refused`:
counter build fetching the SDK repository index to resolve
platform 37.1, and `update` fetching the release list. The
phone's network is fine (curl reaches both hosts), and the
official binary passed the same resource-preparation step of
the same counter project. Root cause: the cross-built beta
uses the pure resolver, which reads `/etc/resolv.conf`;
Android has none (Termux keeps its own under `$PREFIX/etc`),
so it falls back to `[::1]:53`. The official binary on the
phone resolves through the system. Everything that needs the
network from inside the beta on Termux is affected: Compose
builds that must fetch a platform, `update`, `libs install`,
`setup` downloads, site-icon fetch. Builds whose inputs are
already cached (simple, webLab) work. This is a release
candidate blocker: the beta needs a resolver that works on
Android/Termux (system resolver, or reading the Termux
resolv.conf), proven by a counter build and an update check
on device.

**Interruption.** During the official-binary counter build
used as the comparison above, the phone stopped answering
SSH (proxy closed during CONNECT) and stayed unreachable
through repeated reconnect attempts over the next half hour,
so the remaining proof phases did not run: install QR page
served and downloaded byte-identical, `install --device`
against the disconnected known device, logs/dev/run sessions,
libs install/remove round-trip, real `setup`, shell session,
build variants (debug, aab, wrong password, verbose, `-p`),
and cleanup of the proof directory
(`~/tamk-beta-proof-20261221` on the phone, still there).
The official counter build had passed resource preparation
when contact was lost; whether it finished is unknown. These
phases must run before the device proof can be called
complete; nothing above claims them.

**What remains for a release candidate after this proof.**
(1) The Termux network/DNS fix above, re-proven on device
(counter build, update, libs install, setup). (2) The
interrupted proof phases listed above, including cleanup.
(3) Race risk accepted explicitly by the owner, or a
toolchain race mode. (4) Real version stamping and a release
process (no tag or release without the owner's approval).
(5) Windows and macOS run on real systems. (6) `tamk update`
proven against a real newer release with beta versioning
(blocked by (1) today). (7) The staged-tree build cache, if
~41 s warm builds are not acceptable for the release
pipeline. Install to the known device also still needs it
connected (it was disconnected during this proof;
reconnecting needs the wireless-debugging screen on the
phone).

### DNS fix and resumed device proof (2026-12-21, later)

The network blocker above is fixed at the root, in the Gecko
toolchain, not in tamk: it affected every cross-built Gecko binary
running in a terminal environment on Android, so a tamk-local
workaround would have duplicated the mechanism in every program.
Root cause, measured on the device: the official binary is
dynamically linked and resolves through the system; the beta,
built without the system resolver, uses the pure resolver, which
read only `/etc/resolv.conf`. Android has no such file (the
terminal environment keeps its copy under `$PREFIX/etc`), so
lookups fell back to `[::1]:53` and were refused. The toolchain
`net` package now reads `resolv.conf` and `hosts` from
`$PREFIX/etc` on Android when the `/etc` file is absent; `/etc`
always wins and other systems never consult `PREFIX`, so desktop
behavior is unchanged. Regression tests cover the path choice
(etc wins, prefix fallback, relative prefix refused, missing
files). Gates: security-check, smoke and examples green locally;
CI green on the fix branch (10m35s) and merged to toolchain
master. Before/after on the device with a minimal lookup program
(1 sample each): before, `lookup example.com on [::1]:53:
connection refused`; after, the resolver reads the environment's
nameservers and resolves the hosts tamk needs (SDK index, release
list, library repositories, all measured OK). One honest limit:
on this network `example.com` itself times out through those
nameservers, and the system's own lookup tool fails the same way
there, so that is the network filtering that name, not the
binary; the system resolver uses the network's DNS, which a
pure-resolver binary cannot ask for. First lookup can also pay
one nameserver timeout when the first configured server is
filtered on the current network (measured ~4 s once, then fast).

Re-proven on the device with the corrected beta (41,486,422
bytes; official binary untouched):

| Phase | Result |
| --- | --- |
| counter release build (Compose, platform fetch over network) | pass: APK 1,558,547 bytes, compile 46 s + optimize 4m41s, clean log, masked password, signature v2+v3, 1 signer, badging min 24 / target 36 / compile 37, manifest components obfuscated |
| `update` | pass: reached the release list, "No updates available", 0.7 s, nothing installed |
| install QR page | pass: page 200 (3,747 bytes), APK download byte-identical (sha256 equal, 1,558,547 bytes), no-token request 403 |
| `install --device 1` (known device disconnected) | clean error after 3 bounded attempts (4 s), guidance names wireless debugging and pairing; no pairing code used |
| `logs --no-follow` (same disconnected device) | clean error, same guidance (3 s); real log session still needs the device connected |
| `dev` preview | pass: root 200 (3,060 bytes), health endpoint `{"ok":true}` |
| `run` snippet | pass: compiled and printed the expected result, 17 s |
| `shell` delegation | pass: version/templates/pwd delegated, clean exit |
| `libs` round-trip | pass: install gson (download 1 s), installed/classpath list it, remove restores "No libraries installed" |
| `setup` real | pass: tools and platform ready, debug key present, 8 s |
| build `--debug` | pass: APK 2,804,410 bytes, debuggable true, 94 s |
| build `--target aab` | pass: AAB 149,750 bytes, 106 s |
| build wrong password | clean refusal in 1.5 s, password only as asterisks |
| build `-V` verbose (forced rebuild) | pass: tool names/versions only in verbose, 99 s |
| build `-p ProofNotify` from parent (forced rebuild) | pass: APK in the project folder, 90 s, clean log |

The official-binary counter build interrupted earlier had **not**
finished: no final APK existed, only the linked proto in the
build scratch. Cleanup done at the end: the whole proof
directory (32 MB) and the proof binaries were removed from the
phone; the owner's projects, device registration (still the one
known device, disconnected) and library state (none installed)
are unchanged, and the previous beta binary was left as found.

**What remains for a release candidate after this proof.**
(1) Race risk accepted explicitly by the owner, or a toolchain
race mode. (2) Real version stamping and a release process (no
tag or release without the owner's approval). (3) Windows and
macOS run on real systems. (4) `tamk update` proven against a
real newer release with beta versioning (reachability is proven;
there is no newer beta release to install). (5) Install and log
sessions against the known device connected (needs the
wireless-debugging screen on the phone; the disconnected error
paths are proven). (6) The staged-tree build cache, if warm
builds are not acceptable for the release pipeline. The DNS
blocker and the interrupted proof phases from the previous
section are closed.

### Accumulated reading

**What improved.** The output surface survived migration intact
— clean labeled lines, color only on a real terminal, verbose
gating, an honest spinner — and is now asserted exactly,
including on a real pseudo-terminal, where the Go line had no
animated-path test at all. Test ergonomics (same cases, ~half the lines
in slice 1; later slices spend the saving on coverage Go never
had), a configuration package whose security rules — refused
roots, `0700` owned temp directories with a write probe, no
`/tmp` inside Termux — are proven case by case and tightened
where the Go version followed symlinks, error values with preserved
causes without formatting helpers, template strings instead of
`fmt.Sprintf` plumbing, a manifest that shows only declared
dependencies while the lockfile carries the full graph with
checksums the build actually verifies, and cross-compilation to
the Termux target (android/arm64) and Windows from one command
with no Go installed.

**What got worse, and the plan.** Warm builds are ~2.7x slower on
this sample because staging and checksum verification run every
time; if that stays true at full-program scale, the toolchain
needs a staged-tree cache keyed by the lockfile sums it already
computes. The duplicate-import-name friction from slice 1 hit
again in slice 2 (`os` in a package and its test file), worked
around with per-file aliases; it needs a toolchain fix before the
large packages move. `gecko test` also depends on finding the
distribution toolchain; since Gecko `master` `42331538e` that no
longer needs `GECKO_HOME` for a standard install (`$PREFIX`,
`~/.local`, system prefixes and `lib/`/`share/` splits are
discovered, and a bare `bin/gecko` in a prefix `bin/` resolves the
distribution installed into that prefix).

**What is better in Go today.** The ecosystem around the language:
`go vet`, race detector, coverage tooling, editor support, and a
decade of module-graph edge cases (graph pruning, test-only
requirements, pre-modules packages) that `gpm` is still meeting
one by one — slice 2 fixed three of them. Compile-cache maturity
shows in the warm-build number.

**What the migration loses, and how it is covered.** Behavioral
interfaces have no direct Gecko spelling; the 4 repository contracts
became base classes in slice 3, keeping inversion and dispatch and
losing structural satisfaction, composition and compile-time
completeness (details and cover in the slice 3 section).
`tools.ToolManager` was the last one and joined them in slice 9. Build-time version
stamping (`-ldflags -X`) has no proven Gecko equivalent yet
(slice 5); the release slice owns it.
The race detector has no Gecko equivalent yet (slice 6):
concurrency is proven behaviorally, and the official Go release
remains the only race-checked line until the toolchain grows a
race mode. Benchmarks have no Gecko harness yet either
(slices 7–8): the build-hash fingerprint and the watcher
debounce are proven correct and deterministic, not measured
against the Go benchmark numbers. Slice 8 also leaves the
`DevModeUseCase` orchestration inside the monolith: the beta
`dev` is the proven preview leaf, not the official dev session. `go:embed` needed no equivalent invented: the same directive
works in `.gk` and is proven byte-identical up to the
101,785,972-byte Windows set (slice 4); per-OS conditional embed
for that set is proven in slice 9 (the Windows set rides only
in the Windows build); its warm-build staging cost remains,
now measured on the 21.5 MB platform embed every warm build
re-copies. Anything the beta cannot do yet stays in
the official Go release, which remains the only supported binary
until the migration is proven whole — that is the cover for every
loss above.

## Friction found in slice 2

- The three toolchain layers under "Blocker resolved" above; each
  was invisible until a real dependency exercised it, which is the
  argument for migrating leaf packages with real dependencies
  early instead of last.
- Duplicate import name again (`os` in `terminal.gk` and
  `terminal.test.gk`); alias in the test file, same workaround as
  slice 1.

### Release candidate preparation (2026-12-21)

**Race-risk acceptance.** On 2026-12-21 the owner explicitly
accepted the risk of shipping this prerelease without a
race-detector equivalent and ordered the release candidate
prepared. Concurrency proof remains behavioral (ported
cases, pseudo-terminal and device proofs above); the
official Go release on `main` remains the race-checked,
supported line. This acceptance covers the experimental
prerelease only, not a stable promotion.

**Version stamping.** The beta no longer forces a version
constant at startup. Version, commit and build date live in
the config package and are stamped at build time through
the linker's `-X` flag carried in `GKFLAGS` — the Gecko
equivalent of the official line's `-ldflags -X`, proven
first on a probe project, then on the real binary:

```sh
GKFLAGS='-ldflags="-X=tamk/config.Version=2.0.0-beta \
  -X=tamk/config.Commit=<short sha> \
  -X=tamk/config.Date=<UTC RFC3339>"' gecko build .
```

The quoted form is required (a repeated `-ldflags` keeps
only the last one). An unstamped development build reports
`2.0.0-beta` with no commit or date, and says nothing
instead of inventing one. `tamk version` shows the stamp
when present; the experimental notice stays on `version`,
`--version`, root help, shell and wizard surfaces.

**Update parses its own version.** The official line stamped
git-describe versions (`1.0.0-55-g7f7cdd3`) its parser
rejected, breaking `tamk update` on those builds. The beta
parser accepts git-describe tails (treated as build
metadata, so a stamped build compares equal to its tag),
build metadata and hyphenated prereleases, and ordering is
full semantic-version prerelease ordering (`2.0.0` >
`2.0.0-beta.1` > `2.0.0-beta` > `2.0.0-alpha`; previously
prereleases compared equal). Update selection is now a pure,
tested function: drafts never count, prereleases count only
for a prerelease build (the beta sees the next beta; a
stable build never sees one), and a downgrade, reinstall or
unparseable tag is never offered. Eight new cases cover
this (512 total, all passing).

**Release process.** `scripts/release-beta.sh` builds the
candidate locally and never publishes: it refuses a stable
version and a dirty tree (proof builds may pass
`--allow-dirty`, stamping the commit `-dirty`), stamps
version/commit/date, builds the five official asset names
(linux/amd64, linux/arm64, android/arm64, darwin/arm64,
windows/amd64), proves the stamp on the linux binary before
checksumming, writes `SHA256SUMS.txt` and renders the
honest notes from `documentation/BETA_RELEASE_NOTES.md`
(experimental, race-risk acceptance, device proof, named
limits). Local, not CI, because the Gecko toolchain is not
published for CI runners to fetch; the official tag-driven
workflows on `main` are untouched. One measured friction:
the Windows link stages over 500 MB through the temp
directory and failed on a 512 MB tmpfs `/tmp`, so the script
builds through a temp directory next to the artifacts.

Measured candidate build (clean tree, this machine):
5 artifacts in 4m33s wall — linux/amd64 41,570,876 bytes,
linux/arm64 40,246,401, android/arm64 41,553,253,
darwin/arm64 40,937,730, windows/amd64 143,804,416 (the
embedded Windows tool set), checksums verified. The
android/arm64 artifact ran on the owner's Termux reporting
the stamped version, commit and date, and was removed
afterwards. Clean-copy proof from a fresh clone of `beta`:
`gpm install` (30.4s), full suite 512/512, stamped build
answering `version` experimental.

**Comparative reading.** Go today: tag-driven CI releases
with the race detector behind them. Gecko today: the same
`-X` stamp semantics and asset names, so `tamk update`
works across the line, but artifacts are built where the
toolchain is installed and concurrency is behaviorally
proven under the owner's accepted risk. What improved: the
beta's own version now parses and orders correctly where
the official stamp broke update, and prerelease update
selection exists at all. What is worse: no CI release path
until the toolchain is published, and ~55s per target of
staging on every artifact build.

**Candidate state and the exact publishing step.** The
candidate is ready and unpublished: no tag, no release,
`main` untouched. Publishing waits for the owner's final
go-ahead, then is exactly:

```sh
scripts/release-beta.sh 2.0.0-beta
gh release create v2.0.0-beta --prerelease --target <beta sha> \
  --title "tamk v2.0.0-beta (experimental Gecko beta)" \
  --notes-file dist-beta/2.0.0-beta/RELEASE_NOTES.md \
  dist-beta/2.0.0-beta/tamk-linux-amd64 \
  dist-beta/2.0.0-beta/tamk-linux-arm64 \
  dist-beta/2.0.0-beta/tamk-android-arm64 \
  dist-beta/2.0.0-beta/tamk-darwin-arm64 \
  dist-beta/2.0.0-beta/tamk-windows-amd64.exe \
  dist-beta/2.0.0-beta/SHA256SUMS.txt
```

The script prints this command with the real target filled
in. Remaining honest limits after publishing: Windows and
macOS still need a run on real systems, install/logs still
need a connected device, and `tamk update` end-to-end
against a newer beta can only be proven when the next
prerelease exists.

### Prerelease published (2026-12-21)

On 2026-12-21 the owner gave the final go-ahead and the
candidate was published exactly as prepared above:
<https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta>,
marked prerelease (not draft), tag `v2.0.0-beta` pointing at
beta commit `54f062e`, title "tamk v2.0.0-beta (experimental
Gecko beta)", notes rendered from
`documentation/BETA_RELEASE_NOTES.md`. Artifacts were rebuilt
from the clean final beta head with
`scripts/release-beta.sh 2.0.0-beta` (4m04s wall, stamped
`2.0.0-beta` / commit `54f062e` / built
`2026-12-21T23:47:31Z`): linux/amd64 41,570,867 bytes,
linux/arm64 40,247,091, android/arm64 41,552,490,
darwin/arm64 40,937,714, windows/amd64 143,804,928, plus
`SHA256SUMS.txt` (424 bytes). The official Go line on `main`
was not touched by the publication and remains the supported
release.

Verified live after publishing: the release is a prerelease,
the tag resolves to `54f062e`, all six assets are present with
the sizes above and digests matching `SHA256SUMS.txt`; a real
download of `tamk-linux-amd64` + `SHA256SUMS.txt` checksummed
OK and the downloaded binary reports `v2.0.0-beta
(experimental)` with commit `54f062e`. The release list the
updater reads contains exactly this prerelease, equal to the
running version, so selection offers nothing — no downgrade,
no reinstall (selection rules unit-tested; see above). The
downloaded binary's own unauthenticated `tamk update` check
from the build machine was refused with HTTP 403 by the
GitHub API rate limit on that machine's shared egress address
(remaining 0), installing nothing; the same check from a
normal connection (for example the owner's phone) is the
remaining live confirmation. End-to-end self-update still
needs the next prerelease to exist, and the other limits
above (race-risk acceptance, Windows/macOS real runs,
connected-device install/logs) stand as written.

The beta README now documents the prerelease for testers —
what changed and why, what is proven, what is pending, the
ready-made download and building from a `beta` clone — and
the official `main` README carries a short pointer to it
(documentation only; no official code changed).

### Mirror slice — new official CLI surface in Gecko (2026-12-22)

The official Go line grew a second command surface after the
beta was published: `doctor`, `lock`, `lint`, `test`, `analyze`,
`launch`, `export`, `import`, `ci generate`,
`ota keygen|pack|verify`, `template keygen|pack|install|list`,
`build --profile/--locked/--report-json`,
`create --template author/name@version`, and the keystore
password from `TAMK_KEYSTORE_PASSWORD` (order: `--password`,
environment, masked prompt; non-interactive create without any
of them keeps the well-known default with its loud warning).
This slice mirrors that surface in the experimental Gecko tree
only; the official release and the published v2.0.0-beta binary
are untouched, and the new commands reach a downloadable binary
only with a next, explicitly approved prerelease.

What landed in `gecko/src/cli/`: `commands.gk` (917 lines vs
876 for the Go `commands.go`, +41, +4.7% — the usual per-file
import aliases) with every command above, human reports
wrapped to the terminal width, `--json` at `schemaVersion: 1`,
and doctor returning an error after printing its report when a
check fails, in JSON mode too, so the exit code CI gates on is
honest. `root.gk` registers the eleven new command groups,
carries the build flags and the community-template branch of
`create`, resolves the build password through the one shared
`keystorePassword` order, prints `.tamk/build-report.json` for
`--report-json`, and passes the environment password into
`dev`. `shell.gk` delegates the new commands to the very same
cobra commands (no shell reimplementation) and lists them in
shell help. `wizard.gk` reads `TAMK_KEYSTORE_PASSWORD` between
the flag and the prompt in the interactive wizard, and between
the flag and the default-password warning in flag-driven
create. CLI production lines: 5,056 → 6,071 (+1,015; root
673 → 713, shell 350 → 402, wizard 954 → 960).

Tests: `cli.test.gk` 413 → 588 lines, 29 → 39 cases. The
invalid-invocation sweep grows 47 → 78 forms (every new command
with extra args, unknown flags, missing values, wrong
`--format`, community-template conflicts), still asserting a
human error with no date line and no raw library text. Help
topics grow 27 → 46, each asserted byte-identical in hyphen
and spaced spelling (`help ci-generate` = `help ci generate`,
`help ota-verify`, `help template-list`, …). New cases pin the
build/community/doctor help surface, doctor `--json` at
`schemaVersion: 1` with report/exit agreement, the password
order flag-then-environment without a prompt, an empty
`template list` in a fresh home, shell delegation and typo
suggestion for the new words, and doctor/lint/analyze rendering
inside 44 columns from fabricated reports.

**What improved.** Two deliberate 44-column fixes beyond the Go
original: the doctor header line wraps instead of overflowing
a phone screen, and one-line confirmations (lockfile written,
Gradle project written, manifest verified, …) wrap through the
same `printHuman` path as the reports. Keys, fingerprints and
the OTA config snippet deliberately print unwrapped — wrapping
copy-paste material would corrupt it — which is named here
instead of hidden. Rendering is width-injected
(`renderDoctorWidth`, `renderLintFindings`, `analyzeLines`), so
the 44-column proof is a unit test, not a terminal resize.

**What got worse, and the plan.** +4.7% lines in the new file,
same alias tax as every slice. Gecko has no unexported-but-
field-accessible return shape across packages the way Go's
`otaPayload`/`communityManifest` work, so the use-case slice
must export those report/manifest shapes (and every report
type the CLI renders: doctor, lint, analyze, test result,
launch options, import report) — a wider exported API than the
Go original, accepted because the alternative is the CLI
re-declaring shadow shapes that drift. `error(someVariable)`
stays rejected, so dynamic messages keep going through
templates.

**Losses and cover, named.** This slice was written against
the Go use-case API while the entity/tools and use-case mirror
slices land in parallel; at writing time `gecko build` fails
only on the not-yet-landed use-case symbols (`DoctorReport`,
`LintProject`, `AnalyzePackage`, `RunProjectTests`,
`NewLaunchUseCase`, `LockProject`/`CheckLock`, `ExportGradle`,
`ImportGradle`/`AnalyzeGradleImport`, `GenerateCI`,
`OTAKeygen`/`OTAPack`/`OTAVerify`,
`TemplateKeygen`/`TemplatePack`/`TemplateInstall`/
`TemplateList`, `CreateFromCommunityTemplate`,
`GenerateProjectKeystore`, `BuildInput.Profile`/`Locked`,
`LockFileName`), with no syntax or type error in the CLI files
themselves — so the 39 CLI cases and the help smoke of the new
commands are **not yet run** and must be run, with numbers,
once the use-case slice lands; nothing in this section claims
they passed. Binary size delta is likewise unmeasured until
the integrated build exists. No race-detector equivalent
covers `launch`'s signal context or shell delegation of the
new commands; proof stays behavioral. Device proof of the new
commands on the owner's Termux is still owed, and the
published prerelease binary does not contain them.

## Prerelease v2.0.0-beta.1 published (2026-12-22)

With the owner's explicit approval, `v2.0.0-beta.1` was
published as a prerelease (not draft) at
<https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.1>,
tag pointing at beta commit `469f893`. Artifacts were built
from a clean tree with `scripts/release-beta.sh 2.0.0-beta.1`,
stamped version `2.0.0-beta.1`, commit `469f893`, built
`2026-12-22T18:29:53Z`: linux-amd64 42,281,097 bytes,
linux-arm64 40,881,118, android-arm64 42,250,820,
darwin-arm64 41,575,826, windows-amd64.exe 150,182,400 and
`SHA256SUMS.txt` 424. This prerelease carries doctor,
lockfile/checksums, build profiles/reports, Gradle
export/import, lint/analyze/test, launch, WebApp
capabilities, signed community templates, generated CI and
signed OTA for internal WebApp assets; the Gecko suite is
611/611.

The tag workflow then ran the official Go release job and
overwrote the Gecko assets and notes with Go builds. The
correct Gecko assets and notes were restored and verified by
download and checksum, and `tags.yml` now excludes `-beta`
tags from the Go release workflow on `main`, `test` and
`beta`, so a future beta tag cannot repeat the overwrite.

`tamk update` from the downloaded v2.0.0-beta linux binary
failed with HTTP 403 from the GitHub API on this machine
(rate limit), installing nothing and leaving the old binary
intact. The real release list shows v2.0.0-beta.1 as the
newer prerelease and the update-selection tests pin that a
2.0.0-beta build selects it without downgrade; end-to-end
self-update still needs a connection that is not rate-limited.
Windows/macOS beta artifacts remain cross-built only.

## Toolchain upgrade to Gecko master e4c53d66e (2026-12-22)

The v2.0.0-beta.1 artifacts recorded no toolchain identity.
Rebuilding the distribution from Gecko master `e4c53d66e`
(bootstrap go1.28rc1) and re-proving the beta against it
closed that gap; `scripts/release-beta.sh` now prints the
toolchain version and path, warns when the toolchain predates
`e4c53d66e` (probed through the `cache` command, never
blocking), and the recommended toolchain is recorded in
`gecko/README.md`.

What the newer toolchain brings, evaluated one by one:

- **Runtime mutex spin fix** (`660a03cef`): automatic. A
  contended low-latency mutex no longer active-spins forever.
  The full beta suite passes on it (611/611, 1m59s wall on
  this machine, one sample).
- **Trimpath by default** (`936f9814f`): warm builds reuse
  compile and link results. Measured here, linux/amd64, one
  sample each: cold build 42.3s before, 44.2s after (noise);
  warm build 12.3s before, 9.6s after. Binary 42,282,124 →
  42,280,633 bytes. Absolute source paths still appear in
  the binary through the staged `//line` directives (113
  occurrences before and after): panic traces name the
  original files on purpose, so trimpath is a cache and
  determinism win here, not a path-hiding one. Two builds of
  the same tree differed in 250 bytes (build ID) only.
- **Cached run/test links and seeded stdlib cache**
  (`936f9814f`): the distribution seed measured 146.4 MiB
  and active. `gecko cache info` on this machine reported
  13.1 GiB total (build 4.9 GiB, direct 7.1 GiB, bootstrap
  1.1 GiB, seed 146.4 MiB), which is exactly why
  `gecko cache clean` belongs in the contributor docs: it
  empties build and direct caches, leaves bootstrap and gpm
  modules alone, and the seed reseeds on the next build. A
  stale cache also produced one spurious `make build`
  failure in the Gecko checkout itself (an undefined-method
  error for a method that exists), cured by a fresh cache;
  that is a cache-invalidation residue in the toolchain,
  named here instead of worked around silently in tamk.
- **Structured diagnostics** (`727b3addc`): `gecko build
  -json` proven against a deliberate error, one JSON line
  with `schemaVersion: 1` and stable code `GK1008`. Useful
  for scripts/CI; documented in `gecko/README.md`, no second
  source of truth created in tamk.
- **LSP diagnostics, hover, definition** (`43b0cd64b`,
  `4914f8f69`): the toolchain's own `lsp-check.sh` protocol
  gate passes against the rebuilt `bin/`; documented for
  contributors in `gecko/README.md`.
- **`cache info/clean` and `build -strip`** (`e4c53d66e`):
  strip measured on the beta linux/amd64 binary:
  42,280,633 → 35,877,024 bytes (−15.1%), version and
  doctor unchanged, startup 20ms → 6ms in one sample each
  (noise-level). It does not remove the embedded source
  paths. Decision: release artifacts stay unstripped,
  because an experimental beta needs symbol names in panic
  traces more than 6.4 MB; `TAMK_BETA_STRIP=1` opts in
  explicitly in `scripts/release-beta.sh`.

Journey proof on the rebuilt toolchain: the beta binary
created a `simple` project and built its signed release APK
(169,907 bytes, same size as the beta.1-era proof), and
android/arm64 cross-builds (42,251,233 bytes, aarch64 ELF).
No `.gk` source changed: nothing in the new toolchain
required a code change, and no syntax or stdlib novelty
offered a proven gain worth rewriting working code for.

## Prerelease v2.0.0-beta.2 published (2026-12-22)

With the owner's explicit approval, `v2.0.0-beta.2` was
published as a prerelease (not draft) at
<https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.2>,
tag on beta commit `30bd2b9`. Same command surface as
v2.0.0-beta.1; what changed is the toolchain identity: the
artifacts were built unstripped with Gecko master
`e4c53d66e` built from a clean isolated worktree (the four
uncommitted LSP-completion files in the main Gecko checkout
were not included), after the full beta suite passed
611/611 on that clean toolchain. Six assets with
`SHA256SUMS.txt`; the downloaded linux/amd64 artifact
verified by checksum, reported `v2.0.0-beta.2
(experimental)` with commit `30bd2b9`, and `doctor --json`
returned valid schemaVersion 1 output. The `Tags` workflow
validated the tag and skipped the Go release job, so no
asset was overwritten this time.

`tamk update` from the downloaded v2.0.0-beta.1 linux
binary again failed with HTTP 403 from the GitHub API on
this machine (rate limit), installing nothing and leaving
the old binary intact. The real release list shows
v2.0.0-beta.2 as the newer prerelease and the
update-selection tests pin that a 2.0.0-beta.1 build selects
it without downgrade; end-to-end self-update still needs a
connection that is not rate-limited. Windows/macOS beta
artifacts remain cross-built only.

## MCP server parity (2026-12-28)

The experimental line serves the same MCP surface as the
official release: `tamk mcp` on stdio, protocol 2026-07-28
stateless plus the legacy initialize handshake, 18 typed tools
confined to a workspace root, password only from the server
environment. The adapter lives in `gecko/src/mcp/` over the
same use cases; it is not a port of the Go files line by line,
but the wire protocol, catalog, schemas and error wording
match, and the journey (create, signed build, analyze, doctor,
list_devices) was proven against the beta binary. See
documentation/MCP.md.

## Pinned scan tools parity (2026-12-28)

The experimental line provisions the same optional deep-scan
tools as the official release: `tamk setup --scan-tools`
downloads jadx 1.5.7 and apktool 3.0.3 from their official
releases against the same pinned SHA-256 digests, into
`tools/<platform>/scan/`, atomically and idempotently, with a
JDK preflight; `--force` re-downloads intact copies. Scan and
doctor share one resolution (explicit path,
`TAMK_JADX`/`TAMK_APKTOOL`, pinned managed copy, `PATH`) with
version and origin reported, and doctor treats absence as
optional info. The Gecko implementation is
`gecko/src/tools/scan_tools.gk`, written in Gecko idiom (no
shell wrappers: jadx runs through its CLI class on the JDK,
apktool through `java -jar`), with the same fixture-server
tests as the official line. No new MCP tool; `scan_app` deep
uses the managed copies when installed. Windows/macOS/Android
arm64 remain cross-built only for this slice; the real journey
ran on linux/amd64.

## Prerelease v2.0.0-beta.3 published (2026-12-28)

With the owner's explicit approval, `v2.0.0-beta.3` was
published as a prerelease (not draft) at
<https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.3>,
tag on beta commit `264c5b9`. New since v2.0.0-beta.2: the
MCP server (`tamk mcp`, 21 workspace-confined tools), PNG app
preview without installing (`tamk preview`, honest fidelity
per app type), the full security scan (`tamk scan`, deep
jadx/apktool) and pinned scan tools in setup
(`tamk setup --scan-tools`, jadx 1.5.7 / apktool 3.0.3,
SHA-256-pinned official artifacts). Artifacts were built
unstripped with Gecko master `e4c53d66e` built from a clean
isolated worktree (the four uncommitted LSP-completion files
in the main Gecko checkout were not included), after the full
beta suite passed 631/631 on that clean toolchain. Six assets
with `SHA256SUMS.txt`; the downloaded linux/amd64 artifact
verified by checksum, reported `v2.0.0-beta.3
(experimental)` with commit `264c5b9`, `doctor --json`
returned valid schemaVersion 1 output, MCP `tools/list`
answered the 21 tools over stdio and a `simple` project
preview rendered a labeled approximate PNG. The `Tags`
workflow validated the tag and skipped the Go release jobs,
so no asset was overwritten.

`tamk update` from the downloaded v2.0.0-beta.2 linux binary
did not update: it saw v2.0.0-beta.3 in the release list but
refused it as non-installable (the installable check rejects
a prerelease target), installing nothing and leaving the old
binary intact. Updating between prereleases is a manual
download until that check is fixed on both lines.
Windows/macOS beta artifacts remain cross-built only, and
the deep-scan tools are proven on linux/amd64 only (apktool's
embedded native `aapt2` may not run on Termux/arm64).

## Termux validation findings fixed (2026-12-28)

The real-device validation of v2.0.0-beta.3 with opencode over
MCP found five defects, fixed on both lines in this slice.
`list_previews` promised `faithful` for Compose and WebApp
regardless of the environment while generation delivered a
wireframe or an error on Termux: listing and generation now
share one plan that probes Chromium (`PATH`/`TAMK_CHROME`) and
the Android CLI (`PATH`/`TAMK_ANDROID_CLI`) and reports the
fidelity, engine and setup warning generation will actually
deliver here. An internal WebApp without a browser falls back
to a labeled approximate wireframe drawn statically from the
local HTML (no JavaScript, nothing fetched); an external
WebApp without a browser lists `unavailable` and refuses
instead of inventing a picture. The wireframe footer label
was clipped at the bottom edge (descenders cut, and too wide
at narrow sizes); it now fits every supported size, proven by
pixel bounds in tests. `documentation/MCP.md` documents the
opencode registration proven on the device. And
`tamk update` is channel-aware on both lines: the beta
installable check no longer rejects a prerelease target for a
prerelease build, the official line gained the same channel
selection plus full semver prerelease ordering, and the
matrix (stable->stable, stable->prerelease refused,
beta->beta, beta->stable, same version, downgrade, draft) is
pinned in tests on both lines. A proof binary stamped
v2.0.0-beta.2 with the fix updated itself to the real
published v2.0.0-beta.3 artifact (checksum verified, atomic
swap, 21s); a stable-stamped proof binary was offered
nothing. The fix takes effect for users from the next
publication of each line; already-published binaries need one
last manual download. No new release was published in this
slice. Beta suite: 635/635.

## Prerelease v2.0.0-beta.4 published (2026-12-28)

With the owner's explicit approval, `v2.0.0-beta.4` was
published as a prerelease (not draft) at
<https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.4>,
tag on beta commit `8e8dec0`. New since v2.0.0-beta.3: the
Termux-validation fixes above — one preview plan probing the
engines actually installed so `list_previews` promises only
the fidelity generation delivers, internal WebApp wireframe
fallback without Chromium (external `unavailable`, never
invented), wireframe footer fully inside the PNG, opencode
MCP setup documented, and channel-aware `tamk update`.
Artifacts were built unstripped with Gecko master `e4c53d66e`
built from a clean isolated worktree (the four uncommitted
LSP-completion files in the main Gecko checkout were not
included), after the full beta suite passed 635/635 on that
clean toolchain. Six assets with `SHA256SUMS.txt`; the
downloaded linux/amd64 artifact verified by checksum,
reported `v2.0.0-beta.4 (experimental)` with commit
`8e8dec0`, `doctor --json` returned valid schemaVersion 1
output, MCP `tools/list` answered the 21 tools over stdio,
and without Chromium/Android CLI on `PATH` the preview
listing and generation agreed on labeled approximate
wireframes, including the internal WebApp fallback PNG.
The `Tags` workflow validated the tag and skipped the Go
release jobs, so no asset or note was overwritten.

Update behavior against the real release: the downloaded
v2.0.0-beta.4 binary reported no updates available (no
downgrade, no reinstall), while the published v2.0.0-beta.3
binary also reported no updates available even with
v2.0.0-beta.4 published — it still refuses prerelease
targets, so reaching beta.4 from beta.2/beta.3 is one last
manual download, and from beta.4 on beta-to-beta is
`tamk update`. Windows/macOS beta artifacts remain
cross-built only.

## 16 KB page alignment gate (2026-12-29)

Mirrored from the official line: APKs with native libraries align
to 16 KB pages (`zipalign -P 16`, Build-Tools 35+), the signed
APK's entry offsets and every 64-bit library's ELF/RELRO
alignment are verified on the artifact, and the AAB carries an
explicit `PAGE_ALIGNMENT_16K` bundle configuration verified
against the produced bundle. A packaging tool without `-P` is
probed by capability and stops a distribution build targeting
API 35+ instead of silently approving it; doctor/setup name it,
debug and older targets warn, and apps without native libraries
are untouched. Proven with a real project carrying a native
library AAR on both lines (`.so` at offset 163840, independent
`zipalign -c -P 16` verification successful, bundle config
`PAGE_ALIGNMENT_16K`; a 4 KB-aligned ELF fails the preflight in
about a second). Beta suite: 641/641; linux/amd64, android/arm64
and windows/amd64 builds produced. No new release was published
in this slice.

## Java first-class support (2026-12-29)

Mirrored from the official line (main `c58a6db`): Java is a
first-class project language next to Kotlin, with the `javaLab`
named template (XML task list in pure Java), `--language
kotlin|java|mixed` on create by flag and wizard, mixed
Kotlin+Java compilation in both directions (Kotlin first with
Java as symbols, then `javac` 17; D8/R8 desugar for the manifest
minSdk), no Kotlin compiler or kotlin-stdlib for a pure-Java XML
app, generated `TamkLog`/`TamkBuildProfile`/signature guard in
Java for Java-only builds, and the language carried through
test, lint, preview, doctor, Gradle export/import, the library
catalog and MCP. Compose and the WebApp runtime stay Kotlin
(`java` there records `mixed`); Guardian stays a Kotlin module
and the build log says so. Reference:
[documentation/JAVA.md](JAVA.md). Beta suite: 643/643;
linux/amd64, android/arm64 and windows/amd64 builds produced;
the linux binary created javaLab, ran its JUnit tests and lint,
and built signed release APK (141.9 KB, no kotlin-stdlib in the
DEX) and AAB, with analyze/scan/preview agreeing. No new release
was published in this slice.

## Prerelease v2.0.0-beta.5 published (2026-12-30)

With the owner's explicit approval, `v2.0.0-beta.5` was
published as a prerelease (not draft) at
<https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.5>,
tag on beta commit `ce5ac08`. New since v2.0.0-beta.4: Java
as a first-class project language with the `javaLab`
template, the hard 16 KB page-alignment gate, and the Windows
test-fixture and artifact-collection fixes. Artifacts were
built unstripped with the clean Gecko master `e4c53d66e`
toolchain after the full beta suite passed 643/643 on it.
Six assets with `SHA256SUMS.txt`; the downloaded linux/amd64
artifact verified by checksum, reported
`v2.0.0-beta.5 (experimental)` with commit `ce5ac08`,
`doctor --json` returned valid schemaVersion 1 output, MCP
`tools/list` answered the 21 tools over stdio, templates
listed `javaLab`, and the downloaded binary created JavaLab,
passed its lint and 2/2 JUnit tests, and rendered the labeled
approximate preview PNG. The `Tags` workflow validated the
tag and skipped the Go release jobs, so no asset or note was
overwritten.

Update behavior against the real releases, proven end to
end: a disposable copy of the published v2.0.0-beta.4
linux/amd64 binary ran `tamk update`, found
2.0.0-beta.4 -> 2.0.0-beta.5, downloaded it with checksum
verification and the atomic swap, and afterwards reported
`v2.0.0-beta.5 (experimental)` commit `ce5ac08` — the first
published-beta to published-beta update. Reaching beta.5
from beta.2/beta.3 remains one last manual download.
Windows/macOS beta artifacts remain cross-built only.

## Toolchain evaluation: Gecko master 6c45553 (2026-12-30)

With the owner's explicit approval, the current Gecko master
was evaluated as the beta's next toolchain. The master had
advanced past the `b713ae5` first named, so the evaluated
commit is fixed here: **`6c45553`** (merge of PR #8), built
as a clean distribution from an isolated checkout with the
pinned `go1.28rc1` bootstrap; the main Gecko checkout and
its uncommitted LSP work were not touched. No release was
published in this step; `6c45553` becomes the floor in
`scripts/release-beta.sh` for the next beta, and the
then-published v2.0.0-beta.5 still carried `e4c53d66e`.
v2.0.0-beta.6 is the release built on this toolchain.

What the new master brings since `e4c53d66e` (25 commits)
that matters to tamk:

- **Network confinement** (PR #5): `gpm` installs and
  verifies the dependency graph, manifest/lockfile git
  clones are confined against config, redirect and DNS
  rebinding, and the build driver never fetches — build,
  run and test consume only installed, verified
  dependencies. Proven here: `gpm install` closed the tamk
  graph in 67.7s, and a bare `gecko test` without installed
  dependencies refused naming `gpm install` instead of
  fetching silently.
- **Checksum-database transparency** (PR #8): `gpm`
  verifies the sumdb transparency log under both pinned
  keys, closing the earlier "no signature/Merkle
  verification" residue for tamk's dependency installs.
- **`crypto/tls` cross-signature fix** (PR #7, the
  CVE-2026-78666 class): cached-session revalidation
  rejects cross-signatures in `anyValidVerifiedChain`, so
  the tamk binary's own HTTPS (update checks, downloads)
  carries the fix the pinned Go reference does not have
  yet.
- **Audit waves** (PRs #1–#4): cache confinement, manifest
  symlink/embed refusal, credential redaction in `gpm`,
  strict test counts with a global deadline, and `lib/`
  rewritten in current Gecko syntax (PR #6). Neutral to
  positive for tamk; nothing in the beta had to change.

Proof on the new toolchain, against the beta line including
the git-describe update fix: full suite **646/646** (the
643 of beta.5 plus the three new update cases), builds for
linux/amd64 (43,311,826 bytes), android/arm64 (43,210,107)
and windows/amd64 (151,221,760) — within ~12 KB of the
beta.5 artifacts — and a real journey with the linux
binary: `version` experimental, `doctor --json`
schemaVersion 1, templates listing `javaLab`, JavaLab
created, lint clean, JUnit 2/2, preview listing its
layouts, MCP `tools/list` with the 21 tools, `tamk setup`
in an isolated home and a signed release APK of JavaLab
(149,369 bytes). Verdict: **approved as the next release's
toolchain**. Residues unchanged: Windows/macOS artifacts
cross-built only, no race detector on the experimental
line, and the toolchain binary still reports only `v1.0.0`,
so the release script's floor probe catches only
pre-`cache` toolchains — the builder points it at the
evaluated distribution explicitly.

## Prerelease v2.0.0-beta.6 published (2026-12-30)

At the owner's explicit request, `v2.0.0-beta.6` was
published as a prerelease (not a draft) at
<https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.6>,
tag on beta commit `79f72a1`, with the five platform
artifacts plus `SHA256SUMS.txt`, built unstripped from a
clean tree with the evaluated Gecko master `6c45553`
distribution pointed at explicitly (`GECKO_BIN`/`GPM_BIN`).
The full suite ran green on that toolchain before
publishing: **646/646**. The Tags workflow validated the
tag and skipped the Go release job, so no asset or note
was overwritten.

Proof from the published release, not the build tree: the
downloaded linux/amd64 artifact verified against the
published `SHA256SUMS.txt`, reported
`v2.0.0-beta.6 (experimental)` commit `79f72a1`,
`doctor --json` answered schemaVersion 1, templates listed
`javaLab`, and MCP `tools/list` returned the 21 tools. A
disposable copy of the published v2.0.0-beta.5 updated
itself to v2.0.0-beta.6 through `tamk update` (checksum
verification and the atomic swap; final hash matching the
published sums) — beta-to-beta by command, as designed.
Reaching beta.6 from beta.2/beta.3 remains one last manual
download. Windows/macOS beta artifacts remain cross-built
only.

## Child-process Landlock confinement (beta ahead of official)

The beta confines its untrusted-input and project-code child
processes — the deep-scan tools (jadx, apktool), the downloaded
update binary probed before install, and the compilers/JVM
behind `tamk test` — with Landlock on Linux through the `syscall.SysProcAttr` fields the
Gecko standard library inherits from its go1.28rc1 pin
(`UseLandlock`/`LandlockFD`/`LandlockFlags`/`NoNewPrivs`),
building the ruleset with the raw Landlock syscalls. The
official line builds with Go 1.26, which does not have the
fields, so it ships the same allowlisted environment and
scratch home and names each child unconfined in the report,
result or log until the Go 1.28 move. The update probe is
granted read/execute on the staged binary itself, not its
directory; the test children read the project and classpath
and write only inside the test scratch. This is a deliberate beta-ahead capability,
not a parity break: the surface, report shape and tool
behavior are identical, only the kernel confinement differs.
Landlock's TCP rights do not cover MPTCP, so neither line
claims a network barrier for these children.

## Dead-surface cleanup parity

The beta mirrors the official line's dead-surface cleanup: dead
bundled templates, write-only fields and uncalled contracts are
removed from the Gecko tree (and the bundled asset copies stay
byte-identical to the Go tree), unknown top-level fields in
`tamk.config`/`libraries.json` are refused with legacy keys
still loading, built-in `debug`/`release` profiles cannot be
redefined, community creation refuses `--version`/`--language`,
the HMR bridge handles `js-update`, doctor reports the recorded
`template_origin`, `--guardian` warns when the app never starts
the security modules, and MCP `list_libraries` carries the
official catalog shape (display `category`, `group`/`artifact`,
no `categoryName`). The unconnected duplicate dev server that
only the Gecko tree carried is removed; the live dev session in
the use-case layer is the one HTTP/HMR surface, covered by its
own tests. The beta Go tree remains a reference copy, not a
built line (CI builds Go only on `main`); its template catalog
compiles again with the minimum `Language` surface it uses.
`documentation/DOCTOR_PROFILES_QUALITY.md` is ported from the
official line.
