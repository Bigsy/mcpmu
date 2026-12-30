<p align="center">
  <img src="docs/mcp-icon.png" alt="mcpmu" width="96">
</p>

<h1 align="center">mcpmu (μ)</h1>
<p align="center"><strong>Share MCP servers across Claude Code, Codex, Cursor and other agents.</strong></p>
<p align="center">
  <a href="https://mcpmu.bigsy.uk/">Interactive demo</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#see-which-tools-get-used">Usage metrics</a> ·
  <a href="docs/CLI.md">CLI reference</a> ·
  <a href="LICENSE">MIT license</a>
</p>

If three agents each launch the same three local MCP servers, you end up with
nine server instances. With mcpmu they can share three. Change a server’s
command, credentials or tool permissions in one place.

mcpmu is a local MCP gateway packaged as a single Go binary. Each client connects
to it over stdio or Streamable HTTP. You can keep browser sessions private,
give each project a different [set of tools](#give-each-agent-the-right-tools)
and [load schemas on demand](#reduce-tool-schema-context-costs).

## Installation

### Homebrew (macOS/Linux)

```bash
brew install Bigsy/tap/mcpmu
```

### From source (Go 1.26+)

```bash
go install github.com/Bigsy/mcpmu/cmd/mcpmu@latest
```

You can also download a binary from [GitHub Releases](https://github.com/Bigsy/mcpmu/releases).

## Quick start

**1. Add one server.** This example uses [Context7](https://github.com/upstash/context7)
and requires Node.js with `npx`. It assumes a new configuration. For an existing
setup, see [migration tips](#moving-an-existing-setup).

```bash
mcpmu add context7 -- npx -y @upstash/context7-mcp
```

**2. Connect your agents.** Run the line for each client you use. You only need
to register mcpmu once per client configuration.

```bash
claude mcp add mcpmu -- mcpmu serve --stdio
codex mcp add mcpmu -- mcpmu serve --stdio
```

<details>
<summary>Cursor, Claude Desktop and other clients that use <code>mcpServers</code></summary>

Merge the `mcpmu` entry into the client’s existing `mcpServers` object.

```json
{
  "mcpServers": {
    "mcpmu": {
      "command": "mcpmu",
      "args": ["serve", "--stdio"]
    }
  }
}
```

</details>

**3. Check sharing.** Open two connected clients and ask each to use Context7
to look up the same library. While both are connected, run `mcpmu status`. On macOS or
Linux with the default shared daemon, look for two sessions and one running
`context7` instance. Each client still runs its own lightweight mcpmu process.

On Windows, use a [shared HTTP endpoint](#choose-a-client-transport) for process sharing.

### Moving an existing setup

Add one existing server to mcpmu. Register mcpmu in each client, verify a call
through the gateway, then disable the original direct entry to stop launching
a second copy. For help importing existing settings, run `mcpmu skill install`
and ask your agent to use the bundled skill.

The shared daemon inherits the first client’s environment. If an editor and
your shell see different paths, use absolute paths and configure server
environment variables explicitly. See [shared daemon mode](docs/CLI.md#shared-daemon-mode).

## Manage servers and permissions

Run `mcpmu` for the terminal UI or `mcpmu web` for the browser UI. Both let you
browse the official registry, test a server and edit tool permissions.

<table>
  <tr>
    <td width="50%"><img alt="Web UI showing configured servers" src="site/assets/web-servers.png"></td>
    <td width="50%"><img alt="Terminal UI showing namespace permissions" src="site/assets/terminal-permissions.png"></td>
  </tr>
</table>

<details>
<summary>More screenshots</summary>

### Terminal UI

<table>
  <tr>
    <td><img width="467" height="360" alt="Terminal UI server list" src="https://github.com/user-attachments/assets/481cebb2-c3de-4c4b-8b01-81f43ab06c54" /></td>
    <td><img width="467" height="359" alt="Terminal UI server detail" src="https://github.com/user-attachments/assets/127f1ccd-4882-4676-876a-4f7cb067769e" /></td>
    <td><img width="467" height="359" alt="Terminal UI namespace view" src="https://github.com/user-attachments/assets/9378dff4-14b1-49a1-bfe6-4c5a00d73bfc" /></td>
  </tr>
</table>

### Web UI

<table>
  <tr>
    <td><img width="467" height="313" alt="Web UI server detail" src="https://github.com/user-attachments/assets/7ec8f3b1-7bab-4433-a21d-9b720baaf737" /></td>
    <td><img width="467" height="313" alt="Web UI namespaces" src="https://github.com/user-attachments/assets/a3b1a8eb-be48-47cc-8fe8-eaa37a22e9d8" /></td>
    <td><img width="467" height="313" alt="Web UI registry" src="https://github.com/user-attachments/assets/e62457c7-70a1-4674-9640-1e6c0136f53d" /></td>
  </tr>
</table>

</details>

### Restore an earlier configuration

mcpmu keeps the five previous valid configurations beside the active file
when you edit through the CLI, TUI or web UI. Repeating an edit that leaves
the configuration unchanged preserves all five backup slots. Backups contain
any inline secrets. Keep the backup directory private.

```bash
mcpmu backup list
mcpmu backup restore latest   # prompts before replacing the active file
```

You can also restore a specific ID from the list. See
[configuration backups](docs/CLI.md#configuration-backups) for recovery
from an invalid edit and custom config paths.

## See which tools get used

Run `mcpmu web` and open [Metrics](http://127.0.0.1:8080/metrics). Select a
namespace and time window to see call counts, latency, errors and tools with
zero calls. The unused list compares recorded calls with the last discovered
tools allowed in that namespace. A server needs to run once for discovery.

Try a week of normal work, then move rarely used servers into a separate
namespace. If you need only a few tools from a large server, allowlist those
tools in your everyday profile.

**What stays on disk.** Metrics are on by default and flush to `metrics.json`
in `~/.local/state/mcpmu/` about every 30 seconds. Successful calls never store inputs
or responses. Click an error count to inspect failed responses, including
diagnostic text that may contain sensitive data. Error history lasts 60 days,
independent of counter retention. Disable collection with `"metrics": {"enabled": false}`
in the config.

Failed inputs are off by default. Enable **Record inputs for failed tool calls**
or set `recordErrorInputs: true` per server to retain them for the same 60 days.
Common secret fields are redacted recursively. Free text and other fields remain
unchanged. Expired responses are hidden on read and pruned while serving.
Older counts may have no response history.

## Give each agent the right tools

A namespace is a named set of servers and tool rules. This example uses
Context7 from the quick start and adds a remote server with OAuth.

```bash
mcpmu add atlassian https://mcp.atlassian.com/mcp --scopes read,write
mcpmu mcp login atlassian
```

Use `--namespace work` to select this profile. If the client already has the
`mcpmu` entry from the quick start, replace it or disable it first.

```bash
mcpmu namespace add work --description "Work tools"
mcpmu namespace assign work atlassian
mcpmu namespace assign work context7

claude mcp add work -- mcpmu serve --stdio --namespace work
```

mcpmu checks permissions before it forwards a call. Use the tool names
reported by your server. The global deny example assumes you also have a
server named `filesystem` with a `delete_file` tool.

```bash
# This cannot be overridden by a namespace
mcpmu server deny-tool filesystem delete_file

# Expose only selected tools in this namespace
mcpmu namespace set-deny-default work true
mcpmu permission set work context7 resolve-library-id allow
```

The first matching rule wins, in order of **global deny → tool rule →
server default → namespace default → allow**. See [Tool permissions](docs/permissions.md) for
recipes, the full resolution model, and the interaction with compression.

`mcpmu permission list work` shows the configured and effective permissions
for each explicit rule. If a global deny overrides an allow, the table explains why.
If an imported config repeats a rule for the same namespace, server and tool,
the first entry wins. Clearing that rule removes all its duplicates.

Permission edits submitted together in the TUI save as one batch. If a referenced
server or namespace was removed while the editor was open, the save fails and
reports the error without saving any of the batch.

### Preview a namespace

```bash
mcpmu namespace preview work
mcpmu ns preview work --compress medium --json
```

Preview lists available tools, explains denials and estimates the size of the
tool definitions an agent would receive. Try a compression level without
saving it. Preview uses the last cached discovery and never starts a server.
Each cached server shows when its tools were discovered.
A partial result lists which servers still need discovery. The JSON
`tools` array shows the client-facing definitions, including wrappers when
compression is enabled.

## Reduce tool-schema context costs

If your client loads every tool schema up front, try compression on a large
namespace. It replaces the full listing with `list_tools`,
`get_tool_schema`, and `invoke_tool`, allowing an agent to fetch full schemas
only when it needs them.

```bash
# Recommended starting point for a large namespace
mcpmu namespace set-compression work medium
```

Compression is opt-in and works with stdio and HTTP. Denied tools stay out of
the compact listing, and calls through `invoke_tool` still use the real target
tool for mcpmu permissions and metrics.

Clients that already load tools on demand may see little benefit. Fetching
schemas can add calls, and client-side rules see only the wrappers. Set rules
for individual tools in mcpmu.

See [Tool-surface compression](docs/compression.md) for level selection,
flag overrides, client-side permission caveats, and operational details.

## Choose a client transport

| Transport | Best fit | Namespace | Process model |
|---|---|---|---|
| stdio | Local agents and editor integrations | `--namespace work` | Per-client shim; shared daemon by default on Unix |
| Streamable HTTP | Persistent or networked endpoints | `/mcp/work` | One long-running HTTP process |

For HTTP clients, start the endpoint and point the client at the namespace URL:

```bash
mcpmu serve --http
```

```json
{
  "mcpmu": {
    "url": "http://127.0.0.1:8081/mcp/work"
  }
}
```

`/mcp` selects the default namespace; `/mcp/{namespace}` selects a named one.
A non-loopback bind requires a bearer token:

```bash
mcpmu serve --http --addr 0.0.0.0:8081 --token "$MCPMU_TOKEN"
```

Servers are shared by default. For stateful servers such as browser automation
or REPLs, turn off **Share between agent connections** in the TUI or web server
form, add with `mcpmu add browser --shared=false -- browser-command`,
or set `"shared": false` in the config to give each client session a private instance.
Changing sharing takes effect when serving processes reload the config. The [CLI reference](docs/CLI.md) covers
daemon controls, HTTP security, OAuth, custom headers, and all serve flags.

## Runtime status and diagnostics

Run `mcpmu web` and open [Sessions](http://127.0.0.1:8080/sessions)
to watch agents on the shared stdio daemon. Check which upstreams are
shared, who owns private instances and whether discovery or reload failed.
The page refreshes every three seconds and lets you pause.

The TUI and web Servers page describe **this management session**. Their start/stop
controls use a separate supervisor from the daemon serving agent connections.
A stopped server in a manager may still be running for an agent.

```bash
mcpmu status           # resolved config, daemon availability and running instances
mcpmu status --json
mcpmu status --watch  # refresh connected clients and active calls every two seconds
mcpmu doctor          # config, executable, working-directory and env checks
mcpmu doctor --json
```

Both commands are read-only and support `--config`. They never start upstreams,
perform OAuth login, or start a daemon. Doctor checks the current CLI environment
plus server overrides; a running daemon may have inherited a different environment.
For bare commands, a server's `PATH` override replaces the inherited search path.
Use absolute directories in it, or specify a command like `./bin/server` relative to `cwd`.
HTTP bearer and header variables also honour server overrides. Keep secrets
in the inherited environment because `--env` values are saved in the config.
Missing configs use empty defaults. Status succeeds for a determined absent daemon;
doctor exits 1 for invalid config or failed local prerequisite checks. Environment
checks show variable names and outcomes, never values.

Status shows each daemon client's namespace, connection duration and tool
call counts. It identifies private and shared upstreams, discovery failures
and the last applied configuration. If a bad edit breaks reload, status can
still show what the daemon is serving. Use `--watch --json` for one JSON
report per line. The web UI also reports failed permission saves in place.

Serve reloads keep unaffected upstreams running. Permission/compression edits
retain instances; runtime edits restart affected servers. Invalid external edits
retain the previous valid config, and the web UI shows a warning until recovery.
Global settings such as metrics and OAuth still use a full reload.

## More features

- Authenticate remote servers with OAuth 2.1, PKCE, dynamic client
  registration, bearer tokens, or custom headers.
- Hot-reload configuration without restarting serve mode.
- Start servers lazily or pre-start them with `--eager`.
- Pass through upstream resources and prompts.
- Negotiate MCP protocol revisions through 2025-11-25 and relay cancellation
  and progress in both directions. Upstream pings are answered, and the
  `instructions` of running upstreams are surfaced in the initialize result.
- Relay an upstream's elicitation requests (forms and sign-in URLs) to the
  client that caused them, for servers that opt in (`--elicitation`). Routing
  is certain for `"shared": false` servers and strong for HTTP upstreams that
  send the request on the call's own response stream; an opt-in single-caller
  heuristic covers the rest. Anything that cannot be routed is answered
  `cancel`, and a tool's timeout pauses while it waits on the user.
  Upstream JSON-RPC errors such as `URLElicitationRequiredError` pass through
  intact. See [Client features](docs/CLI.md#client-features-elicitation).
- Relay sampling requests for servers that opt in (`--sampling`), only where
  the request is certainly or strongly tied to one client. See
  [Sampling](docs/CLI.md#sampling).
- Tell servers their roots (`--root`, `mcpmu server set-roots`): mcpmu answers
  `roots/list` itself and announces edits with `roots/list_changed`. See
  [Roots](docs/CLI.md#roots).

## Documentation

- [Tool permissions](docs/permissions.md) — access rules, precedence, and
  practical allowlist and denylist patterns
- [Tool-surface compression](docs/compression.md) — reduce tool-schema context
  while preserving gateway enforcement
- [CLI reference](docs/CLI.md) — commands, flags, configuration fields, HTTP,
  and shared-daemon operation
- [Shell completions](docs/completions.md) — zsh, bash, fish, and PowerShell
- [Architecture](ARCHITECTURE.md) — implementation and protocol details

## Building and testing

```bash
git clone https://github.com/Bigsy/mcpmu.git
cd mcpmu
go build -o mcpmu ./cmd/mcpmu
./mcpmu
```

```bash
go test ./...
make check
make test-integration
```

`make lint` runs the [CI linter version](.github/workflows/test.yml) through
`go run` with Go 1.26.2. The first run downloads the toolchain and linter
dependencies if they're missing from the Go cache. No global install is required.
Run `make check` and `make test-integration` sequentially because a legacy OAuth
callback fixture uses a fixed port. Run `./scripts/smoke.sh smoke_selective_reload`
for a self-contained reload and diagnostics check.
Performance fixtures and measured baselines are in [docs/performance.md](docs/performance.md).
