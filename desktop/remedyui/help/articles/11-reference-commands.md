# Slash commands reference

Type `/` in the composer for autocomplete. Commands also work via  
`POST /api/sessions/{id}/command`.

| Command | Arguments | Description |
|---------|-----------|-------------|
| `/help` | `command?` | Command card, or help for one command |
| `/house-rules` | `/houserules` | Read the house rules you set |
| `/commands` | | Every command, grouped |
| `/new` | | New chat session |
| `/reset` | alias `/clear` | **Full reset** of this session (history, plans, brief, goals buffer, checkpoints, attachments). Same tab — does not open another. Durable `/remember` memory kept. |
| `/sessions` | | List recent sessions |
| `/model` | `name?` · aliases `/models`, `/m` | Show this conversation's model, list the others, or switch |
| `/memory` | `query` | Search memory |
| `/skills` | | List available skills |
| `/export` | | Export this session as `.txt` (desktop) |
| `/whoami` | | Show what Remedy knows about you |
| `/goals` | | List open goals |
| `/plans` | | List structured task plans |
| `/agents` | | Your agents: specialists Remedy can hand a job to |
| `/security-status` | aliases `/security`, `/secstatus` | Show partner control settings |
| `/stop` | alias `/abort` | Stop the reply being written |
| `/status` | | What this conversation is on and whether Remedy is working |
| `/think` | `off`·`low`·`medium`·`high` · alias `/thinking` | Show or set how much she thinks before answering |
| `/search` | `words` · alias `/find` | Find earlier conversations by what was said |
| `/rename` | `title` | Give this conversation a title |
| `/remember` | `text` | Save a fact to memory |
| `/forget` | `text` | Remove something from memory |
| `/goal` | `title` | Add a goal |
| `/plan` | `approve` · `cancel` · (empty = show latest) | Show the latest plan, approve it or cancel it |
| `/approve` | `id?` · alias `/yes` | Say yes to what Remedy is waiting to do |
| `/deny` | `id?` · alias `/no` | Say no to what Remedy is waiting to do |
| `/harness` | | Show this session's context figures |
| `/connectors` | `/mcp` | List your connectors, their state and tools |
| `/settings` | `filter?` · alias `/config` | List settings and their values |
| `/set` | `name value` | Change a setting (names from `/settings`) |
| `/get` | `name` | Show one setting |
| `/theme` | `name?` | Show or set the look |
| `/name` | `name?` | What she calls you |
| `/partner` | `name?` | Her name |
| `/persona` | `style?` | How she talks |
| `/language` | `code?` · alias `/lang` | The language of the menus |
| `/web` | `on`·`off` | Let her search and read the web |
| `/privacy` | `on`·`off` | Privacy mode |
| `/approvals` | `ask`·`auto`·`full` · alias `/mode` | When she asks before acting |
| `/scope` | `project`·`workspace`·`full` | Which folders her tools may use |
| `/effort` | `level?` | Reasoning effort, for models that take one |
| `/learning` | `on`·`off` | Let her write new skills from what works |
| `/vigil` | `on`·`off` | Night work while you are away |
| `/safeguards` | alias `/guards` | The four safeguards and their values |
| `/usage` | `days?` · alias `/cost` | Tokens used by each model round |
| `/context` | | How full this conversation's context is |
| `/providers` | | Model providers and which are connected |
| `/tools` | `filter?` | The tools she can use |
| `/todos` | | Her checklist in this conversation |
| `/routines` | | Her standing routines and when they next run |
| `/jobs` | alias `/children` | Background jobs she has running |
| `/notifications` | alias `/inbox` | What she left for you while you were away |
| `/connect` | `pause`·`resume` · alias `/phone` | Phone access |
| `/voice` | | Speaking and listening: what is installed and switched on |
| `/doctor` | alias `/diagnostics` | A health check of Remedy and this PC |
| `/version` | | The version that is running |
| `/update` | alias `/updates` | Check whether a newer version is out |

## Your own commands

**Settings → Make it yours** lists your rules, commands, agents and hooks
(yours and the open chat's project's), opens each in your editor, and starts
new ones from a template.

A markdown file is a command. Its file name is the name you type, its text is
the prompt, and what you type after the name fills `$ARGUMENTS` (or `$1`, `$2`
… word by word). A file in a subfolder is `/folder:name`. A `description:` line
in a `---` block at the top shows in autocomplete.

| Folder | Applies to |
|--------|------------|
| `~/.remedy/commands/` | Every project |
| `<project>/.remedy/commands/` | That project |
| `<project>/.claude/commands/`, `<project>/.opencode/command/` | That project (the same files Claude Code and OpenCode use, so an existing library works as it is) |

A project's command wins over yours of the same name. Built-in commands keep
their names; `/help` lists any file a built-in hides so you can rename it.

## Your agents

An agent is a specialist Remedy can hand a job to: a reviewer, a test
writer, a docs writer. It is a markdown file; its text is how that agent
works, and a `---` block at the top can give `name:`, `description:` and
`model:` (as `provider/model`, e.g. `anthropic/claude-sonnet-5-5`; a bare
name like `sonnet` runs on the usual model and Remedy says so).

| Folder | Applies to |
|--------|------------|
| `~/.remedy/agents/` | Every project |
| `<project>/.remedy/agents/` | That project |
| `<project>/.claude/agents/`, `<project>/.opencode/agent/` | That project (Claude Code and OpenCode agents work as they are) |

`/agents` lists them. Ask Remedy to give a job to one by name ("have the
reviewer look at my last change"); it runs as a session you can open in
Studio and reports back when done.

## Your rules

Remedy follows rule files in full, in every mode:
`~/.remedy/AGENTS.md` for all projects, then the project's `REMEDY.md`,
`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `.github/copilot-instructions.md`,
`.cursorrules` and `.cursor/rules/*.mdc`. The project's rules come first when
they disagree with yours.

## Your hooks

Commands of yours that run around Remedy's tool calls, set in
`~/.remedy/config.toml`:

```toml
[[hooks]]
event = "after_tool"            # or "before_tool"
match = "workspace.write*"      # tool name pattern; "*" or left out = every tool
run = 'gofmt -w "$REMEDY_TOOL_PATH"'
timeout_s = 60
```

A hook runs in the same shell as Remedy's own commands (Git Bash on Windows
when it is installed), so `$VARIABLES` and quoting work the same everywhere.
It runs in the project folder and sees `REMEDY_HOOK_EVENT`, `REMEDY_TOOL`,
`REMEDY_TOOL_PATH` (when the call names a file), `REMEDY_PROJECT`,
`REMEDY_SESSION`, and the files `REMEDY_TOOL_INPUT_FILE` /
`REMEDY_TOOL_OUTPUT_FILE` (the call's JSON input and its result).

- `before_tool` exiting **2** stops the call; what it printed is the reason
  Remedy reads.
- `after_tool` output is added to the result Remedy reads; exit **2** marks the
  call failed.
- Any other exit code is reported to Remedy and stops nothing.

See [Security & data](04-security-and-data.md) for what hooks may do.

## Tips

- Prefer **F1** for the full owner’s manual; `/help` is the quick card.  
- Prefer natural language (“I prefer TypeScript”); `/remember` pins hard; `/forget` fixes mistakes.  
- `/commands` lists every command, grouped. Commands also work in Grove and on a paired phone.

## Related

- [Memory & harness](06-memory-and-harness.md) · [Shortcuts](12-reference-shortcuts.md)
