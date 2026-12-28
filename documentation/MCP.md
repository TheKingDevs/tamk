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
| `list_templates` | read | Named templates (`simple`, `counter`, `webLab`) with default name, type, framework |
| `list_apps` | read | Tamk projects under the workspace (bounded scan, no symlink following) |
| `create_app` | write | Create a project by template or type; refuses to overwrite |
| `build_app` | write | Signed APK/AAB, hardened by default; returns paths, sizes, SHA-256, duration |
| `analyze_app` | read | Inspect an APK/AAB: package, permissions, components, sizes, signature |
| `lint_app` | read | Tamk's own project rules (not Android Lint) |
| `test_app` | write | Run JUnit 5 JVM tests from `src/test/kotlin` |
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
| `list_libraries` | read | Library catalog with install state |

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
