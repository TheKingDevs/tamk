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
| `gorilla/websocket` | 1 file (HMR server) | Go module via `gpm`, confined. Unblocked in slice 2; not yet migrated. |
| `fsnotify/fsnotify` | 1 file (`pkg/watcher`) | Go module via `gpm`, confined. Unblocked in slice 2; not yet migrated. |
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
fix itself is committed locally on the Gecko repository's `fix`
branch and not yet pushed there, so a fresh clone of tamk needs a
toolchain built with that fix until it lands upstream.

## Hard points

| Point | Size | Verdict |
| --- | --- | --- |
| `go:embed` | 6 directives, 4 files; templates/pages/catalog (~688 KB), `android.jar` (21 MB), Windows-only jars/zip (~98 MB) | Needs a Gecko embed story proven per asset class: small text first, then the template tree, then large binaries. Unproven; own slice. |
| Behavioral interfaces | 5 declarations, 30 methods (`domain/repository` x4, `tools.ToolManager` x14) | Gecko `interface` is a data shape, not a method set. Each contract needs a redesign (class/concrete type), not a translation. |
| `os/exec` | 39 calls, 16 files; heart of the build pipeline | Standard library; viable, but the build pipeline migrates late and needs device proof. |
| `archive/zip` | 8 files | Standard library; viable with the build slice. |
| HTTP server/client | 2 servers (dev/HMR, install page), 3 clients | Standard library; viable. WebSocket handler needs `gorilla/websocket` via `gpm` (unblocked) or a rewrite. |
| Concurrency | 15 goroutines, 19 channels, 12 selects | Gecko supports `go`/channels/`select`; prove with `pkg/progress` + `pkg/watcher`. |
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
| 3 | `pkg/errors` + `internal/domain/entity` + `internal/domain/repository` | next | Pure domain, stdlib only; repository contracts need the interface redesign. |
| 4 | `assets` + `internal/bundled` (embed proof) | next | Small text embed first, then the 99-file template tree. |
| 5 | `internal/config` | next | Platform paths/env; high fan-in, stdlib only. |
| 6 | `pkg/logger` + `pkg/progress` | next | Terminal + concurrency proof; `x/term` leaf already migrated in slice 2. |
| 7 | `pkg/download` + `internal/repository` | next | HTTP client, update checks. |
| 8 | `pkg/watcher` + HMR | next | Needs `fsnotify` + `gorilla/websocket` or rewrites. |
| 9 | `internal/tools` | next | Tool resolution, Windows embed set, exec. |
| 10 | `internal/usecase`, in pieces | next | The monolith; build pipeline and hardening last, with device proof per piece. |
| 11 | `internal/delivery/cli` | next | Cobra via `gpm` proven in slice 2; wizard and shell included. |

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

### Accumulated reading

**What improved.** Test ergonomics (same cases, ~half the lines,
coverage added where Go had none), error values with preserved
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
distribution toolchain (`GECKO_HOME` or a sibling `dist/`); a bare
`bin/gecko` builds but cannot resolve `gecko/test`.

**What is better in Go today.** The ecosystem around the language:
`go vet`, race detector, coverage tooling, editor support, and a
decade of module-graph edge cases (graph pruning, test-only
requirements, pre-modules packages) that `gpm` is still meeting
one by one — slice 2 fixed three of them. Compile-cache maturity
shows in the warm-build number.

**What the migration loses, and how it is covered.** Behavioral
interfaces (5 declarations) have no direct Gecko spelling; each
contract is redesigned per slice instead of translated.
`go:embed` has no proven Gecko equivalent yet; it gets its own
slice, small text first. Anything the beta cannot do yet stays in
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
