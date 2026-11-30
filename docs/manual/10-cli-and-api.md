# CLI & HTTP API (power users)

Desktop is recommended for daily use. CLI and API share the same home data when `--home` / `REMEDY_HOME` match.

## Install CLI

Desktop installers (from the releases page) include the `remedy` command. On a machine without a desktop, run `sh scripts/install.sh` (Linux, macOS) or `scripts/install.ps1` (Windows) from the repository.

From source:

```bash
git clone https://github.com/AhmiDarrow/RemedyAI.git
cd RemedyAI
cd native/go && go build -o remedy ./cmd/remedy-runtime
./remedy --version
```

## Core commands

```bash
remedy config init
remedy config show
remedy auth login xai
remedy serve --host 127.0.0.1 --port 7400
remedy open                    # WebUI of a running serve, with a one-time link
remedy skill list              # hides learned probation; --all / --learned
remedy memory search "query"
remedy mcp serve          # MCP stdio host (skills + talk-to-Remedy tools)
```

Desktop sidecar already runs `serve` with `--skip-setup`. Do not start a second server on 7400 while Desktop is open unless you know what you are doing.

### MCP host (export skills and talk-to-Remedy)

```bash
remedy mcp serve
# optional Streamable HTTP on loopback (never port 7400; that is remedy serve):
remedy mcp serve --http --host 127.0.0.1 --port 7401
```

`remedy mcp serve` exposes this machine's skills **and** talk-to-Remedy tools
(`remedy_ask`, `remedy_delegate`, `remedy_task_status`, `remedy_share_context`)
so Claude, ChatGPT, Cursor, or another MCP app can talk to her as a peer.
Inbound A2A and MCP on `remedy serve` (`:7400`) stay off until you enable
them in Settings → Advanced. Details: `docs/AGENT_INTEROP.md`.

Configure any MCP-compatible client with a stdio MCP server (the `remedy` command):

```json
{
  "mcpServers": {
    "remedy": {
      "command": "remedy",
      "args": ["mcp", "serve"]
    }
  }
}
```

Tools: `remedy_skill_list`, `remedy_skill_search`, `remedy_skill_get`, `remedy_skill_run` (opt-in), `remedy_plan_list`, `remedy_plan_show`. Bundled skills (including **github**) are discoverable via `remedy_skill_list`.

- Quarantined skills cannot load full bodies or run scripts until **Trust** in Remedy.
- Script run requires `REMEDY_MCP_ALLOW_RUN=1` (owner opt-in).
- Local-only — no multi-tenant / cloud gateway.

## Local API (default port 7400)

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/api/status` | Health |
| GET | `/api/auth/local-bootstrap` | Loopback token bootstrap (same OS user, or `?nonce=` from a one-time link) |
| POST | `/api/auth/bootstrap-link` | Mint a one-time WebUI link (needs the token) |
| GET/PUT | `/api/settings` | Settings |
| GET/POST | `/api/sessions` | Sessions |
| POST | `/api/sessions/{id}/messages/stream` | SSE chat |
| POST | `/api/sessions/{id}/command` | Slash commands |
| GET | `/api/models` | Models for active provider |
| GET | `/api/providers` | Provider catalog |
| GET | `/api/skills` | Skills list |
| GET | `/api/skills/learning/summary` | Recently learned skills |
| GET | `/api/skills/metrics/reuse` | Skill re-use (activations) |
| GET | `/api/plans` · `/api/plans/latest` | Structured task plans |
| GET | `/api/checkpoints` · `/latest` | Mid-task checkpoints |
| GET | `/docs` | OpenAPI (Swagger) |
| POST | `/api/rmb/hf/search` | Resolve a Hugging Face name / `owner/repo` / file URL (lists hosts when a name matches more than one) |
| POST | `/api/rmb/hf/files` | List `.gguf` files in a Hugging Face repo |
| POST | `/api/rmb/hf/pull` | Download a GGUF into `~/.remedy/rmb/models/` (background; optional load) |
| GET | `/api/rmb/hf/progress` | Pull progress |
| POST | `/api/rmb/hf/cancel` | Cancel an in-flight pull |

Auth header when enabled:

```http
Authorization: Bearer <local_api_token>
```

## SSE events (stream)

`token`, `thinking`, `tool_call`, `tool_result`, `done`, `error`

## CLI safety

| Rule | Default |
|------|---------|
| Bind | `remedy serve` is loopback only (`127.0.0.1` / `::1`). Non-loopback and `0.0.0.0` are **refused**. `REMEDY_ALLOW_INSECURE_BIND` does not open the local API. |
| `--home` | Refuses drive roots and OS trees (`C:\Windows`, `/etc`, …). |
| `remedy exec` | Dangerous commands are blocked (exit **2**). Failed commands propagate the process exit code. |
| `remedy config show` | Secret keys (`api_key`, tokens, passwords) are redacted. |
| Gateway tokens | Prefer `TELEGRAM_BOT_TOKEN` / `DISCORD_BOT_TOKEN` / `SLACK_BOT_TOKEN`. CLI `--*-token` flags are visible in process lists. |
| Exit codes | No subcommand → **2**. Unknown / invalid input → **2**. Not found / tool failure → **1**. |

## Connectors

A connector gives Remedy the tools of an outside service through MCP, the
common protocol for this. GitHub, issue trackers, databases and many other
services publish an MCP server; Remedy can use any of them. No connector is
built in and none is contacted until you add it.

**Add one:** Settings → Connections → Connectors. Give it a short name and
either a URL (a hosted server) or the command that starts it on this computer
(for example `npx -y some-mcp-server`). If the service needs a token, type it
there: a URL connector gets it as a bearer header, a command connector reads
it from the variable you name. The token is kept in Remedy's secret store,
not in `config.toml`.

**What Remedy sees:** each of the connector's tools, named
`mcp.<connector>.<tool>`. `/connectors` lists your connectors, whether each is
connected, and how many tools it gives her. At most 64 tools are taken from
one connector; the list says when more were left out.

**When she may use them:**

| Approval mode | A connector's tool |
|---|---|
| Ask | waits for you, like everything else |
| Auto | waits for you, unless you set that connector to "Run without asking" |
| Full | runs |

A message that came from outside (a messenger contact, another bot) can never
use a connector.

In `config.toml` the list is `mcp_servers`; each entry has `name`, then `url`
or `command` and `args`, and optionally `token_env`, `approval` (`ask` or
`auto`) and `enabled`.

## Channels & plugins

CLI can enable Telegram / Discord / Slack gateways and load plugins — see repo `docs/USAGE.md` for full flags. Desktop chat does not require those channels. Prefer env vars for bot tokens (do not pass `--telegram-token` on shared machines).

## Related

- [Commands](11-reference-commands.md) · [Providers](03-providers-and-auth.md) · repo `docs/DESKTOP.md` for build details
