# MCP server — tamk for AI clients

`tamk mcp` runs tamk as a [Model Context Protocol](https://modelcontextprotocol.io)
server on stdio, so an AI client (an MCP host) can create, build,
analyze, install and diagnose Android apps through typed tools
instead of shelling out to the CLI and scraping text.

The server is a delivery adapter, not a second implementation:
every tool calls the same use cases the CLI calls, with the same
validation, hardening and error wording. It adds exactly three
things of its own: the JSON-RPC transport, strict argument
schemas, and workspace confinement.

## Starting the server

```sh
tamk mcp --workspace /path/to/projects
```

- `--workspace` chooses the one directory tree the tools may
  touch. Without it, `TAMK_MCP_WORKSPACE` is used, then the
  current folder. The root must exist.
- Stdout carries JSON-RPC only, one message per line. Logs go to
  stderr. The server is launched by the MCP host as a subprocess;
  it is not interactive and is deliberately absent from
  `tamk shell`.
- The keystore password comes from the `TAMK_KEYSTORE_PASSWORD`
  environment variable of the server process. It is never a tool
  argument, so it never lands in model context or host
  transcripts. Without it, `create_app`/`import_gradle` fall back
  to the well-known default password and say so in the result,
  and `build_app`/`launch_app` refuse with the fix named.

Generic host configuration (the `mcpServers` shape most hosts
accept):

```json
{
  "mcpServers": {
    "tamk": {
      "command": "tamk",
      "args": ["mcp", "--workspace", "/path/to/projects"],
      "env": { "TAMK_KEYSTORE_PASSWORD": "your-keystore-password" }
    }
  }
}
```

On Termux the command is the same once `tamk` is on the `PATH`
(`$PREFIX/bin/tamk`); point `--workspace` at the folder holding
your projects, for example `/data/data/com.termux/files/home/projects`.
Shared storage (`/sdcard`) works as a workspace but degrades
chmod/exec/rename, the same limitation projects there already
have.

### opencode

With [opencode](https://opencode.ai) (proven on a real Termux
device), register the server from the folder that should hold
the configuration — a project folder keeps it scoped to that
project instead of your global opencode config:

```sh
opencode mcp add tamk \
  --env TAMK_HOME=/path/to/tamk-home \
  --env TAMK_KEYSTORE_PASSWORD=your-keystore-password \
  -- /path/to/tamk mcp --workspace /path/to/projects
opencode mcp list
```

`opencode mcp list` must show `tamk` connected before you ask
the agent to use it. The command writes this equivalent
`opencode.json` in that folder, which you may also write by
hand:

```json
{
  "mcp": {
    "servers": {
      "tamk": {
        "type": "local",
        "command": ["/path/to/tamk", "mcp", "--workspace", "/path/to/projects"],
        "environment": { "TAMK_KEYSTORE_PASSWORD": "your-keystore-password" }
      }
    }
  }
}
``` `TAMK_HOME` is only needed when tamk keeps
its tools somewhere non-default (for example a test install
beside the official one); drop that `--env` otherwise. The
password stays in the host configuration, never in a tool
argument.

## Protocol

- Revision **2026-07-28** (stateless): every request carries
  `params._meta` with `io.modelcontextprotocol/protocolVersion`
  and `io.modelcontextprotocol/clientCapabilities`;
  `server/discover` reports supported versions, capabilities and
  instructions; results carry `resultType`, and `tools/list` /
  `server/discover` carry `ttlMs`/`cacheScope` cache hints.
- Legacy revisions **2025-11-25, 2025-06-18, 2025-03-26 and
  2024-11-05** keep working through the `initialize` handshake
  and `notifications/initialized`, including `ping`.
- JSON-RPC batches are refused (removed from MCP in 2025-06-18).
  Notifications are never answered. `notifications/cancelled`
  cancels the named in-flight request. One message is capped at
  1 MiB; an oversized line is refused and the stream
  resynchronizes at the next newline.
- A tool that ran and failed (bad path, build error, no device)
  returns a normal result with `isError: true` and an actionable
  message, so the model can correct itself. Unknown tools and
  malformed requests are JSON-RPC errors.
- The adapter is hand-rolled on the standard library: no SDK
  dependency enters the binary, and the experimental Gecko line
  speaks the identical wire protocol.

## Tools

All paths are relative to the workspace root and cannot escape
it (traversal and symlinks pointing out are refused after
resolution). Results report paths relative to the root.

| Tool | Kind | What it does |
| :--- | :--- | :--- |
| `list_templates` | read | Named templates (`simple`, `counter`, `javaLab`, `webLab`) with default name, type, framework, language, plus the `languages` list |
| `list_apps` | read | Tamk projects under the workspace (bounded scan, no symlink following) |
| `create_app` | write | Create a project by template or type, with optional `language` (`kotlin`/`java`/`mixed`); refuses to overwrite |
| `build_app` | write | Signed APK/AAB, hardened by default; returns paths, sizes, SHA-256, duration |
| `analyze_app` | read | Inspect an APK/AAB: package, permissions, components, sizes, signature |
| `list_previews` | read | Screens `preview_app` can render, with the fidelity and engine generation would deliver in this environment right now, plus the setup step when degraded |
| `preview_app` | write | Render a screen to PNG and return it as image content, without installing the app |
| `scan_app` | read | Security audit of an APK/AAB with findings and an ordered correction plan; `deep` adds jadx/apktool |
| `lint_app` | read | Tamk's own project rules (not Android Lint) |
| `test_app` | write | Run JUnit 5 JVM tests from `src/test/kotlin` and/or `src/test/java` |
| `doctor` | read | Machine/project diagnosis, changes nothing |
| `list_devices` | read | Known devices with ids and real adb states |
| `adb_connect` | write | Connect a paired Wi-Fi device, emulator, USB serial or known id; remembers it |
| `install_app` | write | Install the built APK to an explicit or unambiguous device |
| `launch_app` | write | Build, install, open the app; reports component and pid (no log following) |
| `get_logs` | read | Bounded, sanitized snapshot of recent app logs |
| `export_gradle` | write | Write a Gradle/Android Studio project (never copies signing keys) |
| `import_gradle` | write | Import a simple Gradle project without executing it; `report_only` previews |
| `lock_project` | write | Write `tamk.lock.json` (SHA-256 dependency pins) |
| `check_lock` | read | Verify dependencies against the lockfile |
| `list_libraries` | read | Library catalog with install state and the languages each entry serves |

Annotations (`readOnlyHint`, `destructiveHint`,
`idempotentHint`, `openWorldHint`) are honest per tool; hosts
that gate destructive or open-world calls on user approval get
the signal they need. Build/install/launch calls are serialized
inside the server, and each tool has a timeout (builds share the
build use case's own ceiling).

## Safety model

- **Workspace confinement.** Every project, artifact, export and
  import path resolves inside the root after symlink resolution.
  A prompt-injected `../../` or a symlink pointing out is
  refused before any use case runs.
- **No secrets in arguments.** There is no password or pairing
  code parameter anywhere in the catalog. Pairing a new device
  stays a human step (`tamk device pair`, code at a masked
  prompt); `adb_connect` only reaches paired or known devices.
- **No generic power.** No shell tool, no arbitrary file read or
  delete, no OTA publishing, no template installation, no
  self-update, no silent tool downloads: when build tools are
  missing, `build_app` names `tamk setup` instead of fetching
  anything. Setup and update stay human CLI steps.
- **Unambiguous devices.** `install_app`/`launch_app` refuse an
  ambiguous target instead of guessing a phone.
- **Clean stdout.** Build logs and progress go to stderr; a host
  parsing stdout sees only JSON-RPC.

## Limits

- Stdio only. There is no HTTP transport, so there is no network
  surface or auth story to get wrong; a remote MCP gateway can
  front the stdio server if ever needed.
- `launch_app` does not follow logs and `get_logs` is a snapshot:
  a tool call must finish. Call `get_logs` again for newer lines.
- Console projects can be created and listed, but not built,
  installed or launched (they have no APK); the tools say so.
- The beta Gecko line serves the identical catalog; it remains
  experimental, without a race detector, exactly like the rest
  of that line.

## Preview fidelity

`preview_app` exists so the agent can show the user the app
before asking them to install anything. The result carries the
PNG as MCP image content plus structured metadata (path,
dimensions, size, SHA-256, engine, fidelity). Fidelity is a
contract, not decoration:

| Project | Engine | Fidelity |
| :--- | :--- | :--- |
| WebApp internal, browser installed | Headless Chromium screenshot of the local assets, network off by default | `faithful` |
| WebApp internal, no browser | Wireframe drawn statically from the local HTML (no JavaScript runs, nothing is fetched) | `approximate` |
| WebApp external, browser installed | Headless Chromium, only with `allow_network=true`; private/loopback/metadata targets refused | `faithful` |
| WebApp external, no browser | No image: tamk will not invent a picture of a site it has not seen | `unavailable` |
| Compose `@Preview`, Android CLI installed | Android CLI `android preview render` (uses the exported Gradle bridge beside the project when present) | `faithful` |
| Compose without that engine | Wireframe drawn from the composable source | `approximate` |
| XML layout | Wireframe drawn from the layout tree, strings resolved | `approximate` |
| Console | Wireframe of the printed lines | `approximate` |

`list_previews` probes the environment and reports the same
plan `preview_app` executes — fidelity, engine and, when
degraded, a warning naming the setup step — so the listing
never promises a screenshot the machine cannot produce (on
Termux without Chromium/Android CLI that means `approximate`
for internal WebApps and Compose, `unavailable` for external
WebApps). An approximate PNG says so in the image itself.
`faithful=true` refuses the wireframe and names the setup step. Chromium is
found on `PATH` or via `TAMK_CHROME`; the Android CLI on `PATH`
or via `TAMK_ANDROID_CLI`. Tamk never downloads a browser or a
preview engine silently. Previews are cached by source hash
under `.tamk/preview-cache`, so a changed screen never serves a
stale image. The same rendering is on the CLI:
`tamk preview -p <project> [--list] [--screen <name>]`.

## Security scan

`scan_app` (CLI: `tamk scan <file> [--deep] [--json]`) is the
audit counterpart of `analyze_app`'s inventory. The embedded
pass always runs without executing package code or uploading the
artifact: manifest components and exported surface, permissions,
deep links, debuggable/backup/cleartext, network config,
signature schemes, native libraries, DEX indicators (WebView
bridges, dynamic loading, weak crypto, TLS bypass, SQL/shell
patterns), secret-shaped values reported by fingerprint only,
endpoints, source metadata, obfuscation coverage and the tamk
signature guard. Severity and confidence are separate fields;
there is no aggregate score to hide behind. The report ends
with an ordered correction plan naming the owner of each fix
(project, template, tamk, platform).

`deep=true` additionally runs jadx (decompiled logic) and
apktool (resources/smali) in an isolated scratch directory
inside the workspace when they are installed. Resolution
precedence is the same everywhere: an explicit path, the
`TAMK_JADX`/`TAMK_APKTOOL` environment override, the managed
pinned copy under `$TAMK_HOME/tools/scan/`, then `PATH`; the
report names the origin each copy came from. The pinned copies
(jadx 1.5.7, apktool 3.0.3, SHA-256 verified) are provisioned
only by the human running `tamk setup --scan-tools` — there is
deliberately no MCP setup/download tool. Absent tools are
reported as `skipped` naming that command; tamk never downloads
them silently during a scan, and a
rebuild/resign tamper test is never run without an explicit
emulator/device target. Scan never modifies the package or the
project: the agent executes the plan with the normal tools and
rescans to prove closure.
