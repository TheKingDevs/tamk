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
| `spf13/cobra` (+ `pflag`, `mousetrap`) | 7 files, the whole CLI tree | Go module via `gpm`, or a Gecko-native CLI. Structural: the CLI does not migrate without one of the two. **Blocked today** (see blockers). |
| `golang.org/x/term` (+ `x/sys`) | 6 files: terminal detection, size, masked password | Go module via `gpm`. Encapsulates termios; no direct termios in tamk. **Blocked today.** |
| `gorilla/websocket` | 1 file (HMR server) | Go module via `gpm`, confined. **Blocked today.** |
| `fsnotify/fsnotify` | 1 file (`pkg/watcher`) | Go module via `gpm`, confined. **Blocked today.** |
| `skip2/go-qrcode` | 1 file, 21 lines | Go module via `gpm`. **Blocked today** (proven, see below). |
| `golang.org/x/image` | 1 file (icon resize, WebP) | Go module via `gpm`, confined. **Blocked today.** |

### Blocker: external Go modules do not build yet

Proven during the first slice: `gpm add` resolves and downloads a
module and `gpm verify` passes, but `gecko build` then fails with a
checksum mismatch between the lockfile sum and the sum it computes
(reproduced with both `github.com/skip2/go-qrcode` and
`golang.org/x/term@v0.49.0`; reinstalling does not change it).
Until that is fixed in the toolchain, every slice that needs an
external dependency stays on `test`. Slices using only the
standard library are unaffected.

## Hard points

| Point | Size | Verdict |
| --- | --- | --- |
| `go:embed` | 6 directives, 4 files; templates/pages/catalog (~688 KB), `android.jar` (21 MB), Windows-only jars/zip (~98 MB) | Needs a Gecko embed story proven per asset class: small text first, then the template tree, then large binaries. Unproven; own slice. |
| Behavioral interfaces | 5 declarations, 30 methods (`domain/repository` x4, `tools.ToolManager` x14) | Gecko `interface` is a data shape, not a method set. Each contract needs a redesign (class/concrete type), not a translation. |
| `os/exec` | 39 calls, 16 files; heart of the build pipeline | Standard library; viable, but the build pipeline migrates late and needs device proof. |
| `archive/zip` | 8 files | Standard library; viable with the build slice. |
| HTTP server/client | 2 servers (dev/HMR, install page), 3 clients | Standard library; viable. WebSocket handler needs `gorilla/websocket` (blocked) or a rewrite. |
| Concurrency | 15 goroutines, 19 channels, 12 selects | Gecko supports `go`/channels/`select`; prove with `pkg/progress` + `pkg/watcher`. |
| `context.Context` | 208 signatures, 44 files | Standard library; mechanical. |
| Terminal | only through `x/term` | Blocked with external modules; masked password prompt is the sensitive part. |
| Platform split | build tags only for Windows (`internal/tools`); 37 `runtime.GOOS/GOARCH` checks | `GKOS`/`GKARCH` cross-build proven for android/arm64 in slice 1; Windows embed set needs its own proof. |
| Generics, reflection, cgo, unsafe | 0 in production | Nothing to migrate. |

## Slices

Status: `done` = proven on `test` and promoted to `beta`;
`test` = attempted, stays on `test` with the reason named;
`next` = queued in order.

| # | Slice | Status | Notes |
| --- | --- | --- | --- |
| 1 | `internal/domain/valueobject` → `gecko/src/valueobject/` + beta entry point (`version`/`help`/`validate`) | done | Same behavior and test cases; 9 Gecko tests pass; linux/amd64 and android/arm64 builds proven. |
| 2 | External dependency proof (`pkg/qrcode`, `x/term` via `gpm`) | test | Blocked: `gecko build` checksum mismatch on external modules (above). Retry when the toolchain fixes it. |
| 3 | `pkg/errors` + `internal/domain/entity` + `internal/domain/repository` | next | Pure domain, stdlib only; repository contracts need the interface redesign. |
| 4 | `assets` + `internal/bundled` (embed proof) | next | Small text embed first, then the 99-file template tree. |
| 5 | `internal/config` | next | Platform paths/env; high fan-in, stdlib only. |
| 6 | `pkg/logger` + `pkg/progress` | next | Terminal + concurrency proof; needs `x/term` or a native replacement. |
| 7 | `pkg/download` + `internal/repository` | next | HTTP client, update checks. |
| 8 | `pkg/watcher` + HMR | next | Needs `fsnotify` + `gorilla/websocket` or rewrites. |
| 9 | `internal/tools` | next | Tool resolution, Windows embed set, exec. |
| 10 | `internal/usecase`, in pieces | next | The monolith; build pipeline and hardening last, with device proof per piece. |
| 11 | `internal/delivery/cli` | next | Needs cobra via `gpm` or a Gecko-native CLI; wizard and shell included. |

## Friction found in slice 1

- Two files of the same package cannot import the same module
  under the same name (`duplicate import name "regexp"`), while
  imports are still per-file. Workaround used: distinct import
  aliases per file (`nameRegexp`, `versionRegexp`). Worth a
  toolchain fix or a documented rule before larger packages move.
- Everything else in the slice — regex, sentinel errors with cause
  chains (`errors.Is` works), methods on shapes, template strings,
  `gecko/test` — behaved as documented.
