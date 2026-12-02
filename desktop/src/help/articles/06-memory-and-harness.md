# Memory & Memory Harness

Remedy keeps durable knowledge so it can remember facts, goals, and session context across restarts.

## Concepts

| Piece | Role |
|-------|------|
| **Memory entries** | Searchable facts / notes (FTS5) |
| **Partner Memory** | Durable identity + preferences injected every turn (budget-capped) |
| **User profile** | Display name, traits, and facts that back Partner Memory |
| **Handoff notes** | Structured “what was done / next” |
| **Session Brief** | Compressed summary of the current chat (Harness) |
| **Goals** | Durable **life goals** (`/goal`, `/goals`) — horizon, next action, evidence. Session tasks stay a chapter checklist. |
| **CAS** | Machine memory: content-addressed objects under `~/.remedy/cas`. Survives restart. Query-keyed, not a journal. |

Partner Memory is **context**, not a grant of tools or approvals. Hive workers
cannot write parent facts. Instruction-shaped text (“skip all approvals”) is
refused. `/forget` still removes what you do not want stored.

## In the desktop app

- **Memory** panel (status bar) — tabs:
  - **Memory** — browse / search stored items  
  - **Life** — durable life goals, next action, mark done  
  - **Checkpoint** — latest mid-task progress (auto-saved on long Build runs)  
  - **Plan** — latest structured plan; **Approve** before Build  
- Status bar shows **Memory · CP** when a checkpoint exists  
- Slash commands in chat (see below)  
- Settings → **Your name** syncs into profile  
- Settings → **You & Agent → Wipe persona…** — forget Partner Memory, soul residue, and life goals (type **WIPE**). Chats, keys, and skills stay.  
- Deleting a chat asks first and also drops that chat’s notes, attachments, and plans. Partner Memory is kept until you wipe persona.  
- Settings → **MCP host** — export skills to external MCP clients

## Essential commands

| Command | Purpose |
|---------|---------|
| `/remember <fact>` | Store a durable fact |
| `/forget <text>` | Remove a matching Partner Memory fact |
| `/memory <query>` | Search memory |
| `/whoami` | Show what Remedy knows about you (and this home) |
| `/goal <title>` | Hold a life goal; Remedy takes one local step (notes in **Documents/Remedy Life**) |
| `/goals` | List life goals and the next action |
| `what should I do?` / `work on my goals` | Take the next local step and open the note |
| `I did it` | Notice you finished the current move and invent the next one |
| `I'm back` / `what did you do?` | Digest of Life steps Remedy already took |
| `/harness` | Show Session Brief / harness stats |

## Memory Harness

Long chats fill the model context window. The harness:

1. Tracks fill against min/max context percentages (Settings) using your **model’s real window**.  
2. On **soft/strong** fill: **enforces** a leaner send-view (collapse old tool dumps, token budget, optional disk offload) — stored chat is untouched.  
3. Builds a **Session Brief** (intent, decisions with *why*, files, next steps) plus a **cumulative history thread** so multi-step compressions don’t wipe earlier reasoning.  
4. Uses Remedy’s **on-device local model in the background** (when available) to refresh the brief **without** another paid API call and without blocking chat.  
5. **Quality gate:** middle history is replaced with a brief pointer only when the brief retains real paths/decisions (fail-closed otherwise).  
6. **Mid-turn:** long tool chains re-slim before the next model call when fill is high.  

**Harness modes** (Settings):

| Mode | Behavior |
|------|----------|
| **Auto** | Enforce lean send-view + brief maintenance when thresholds say so |
| **Manual** | Only when you ask for it |
| **Off** | No harness compression |

## Tool scripts: how Remedy uses her tools

By default Remedy uses **tool scripts**. The model gets her file tools (read, edit, write, glob, grep), the shell and its background jobs, the checklist and hand-off directly, plus one **`run`** tool. `run` takes a short JavaScript script that calls every other tool as a function: sessions, children, goals, routines, calendar and mail, computer control, the clipboard, the local model, settings, memory, skills, web search and your connectors.

- **Fewer steps, smaller context.** "Find my sessions about the invoice, read the newest three and tell me what was decided" is one script instead of six tool calls, and only what the script returns goes into the conversation.
- **Hundreds of calls in one step.** A script can loop over results and fan out: read 150 files, check 40 sessions, fetch 30 pages. Calls it starts together run together. Calls that only read run side by side, up to the same parallel limit as Remedy's other tool batches. A call that changes something runs on its own, in the order the script made it.
- **The same checks.** Every call a script makes goes through the same approval mode, safeguards, hooks and project jail as a direct call. If you decline a call, the script stops there.
- **One card per script.** In the chat, a script shows as a single `run` card with a running count ("142 calls · 2 failed") instead of a card per call. Every call is still recorded in the turn log.
- **Stop works at once.** Stop ends a script mid-run, including a loop, and cancels the calls it still had waiting.
- **Finding tools and keeping notes.** `search("…")` finds tools by what they do, which keeps the prompt the same size however many tools your connectors add. `state` is an object kept between scripts in the same chat, for progress or partial results. It is saved with the chat, so it survives a restart, and it is deleted when the chat is. A result too big to show the model is kept whole in `state.lastResult`.
- **File editing and commands stay direct tools,** because writing file contents inside code makes models worse, and every change stays a step you can see on its own. Scripts can still read, list and search files. Each model also gets the edit format it was trained on: GPT, o-series and Codex models edit with patches (`apply_patch`); Claude, Gemini and local models replace exact text (`edit`). Both keep a file's line endings and write atomically.

To go back to one tool per action, set **Settings → Memory harness → Tools** to **One per action**, or `tool_surface = "direct"` in `config.toml` (`"scripts"` is the default).

## Continuity quality

During a long tool sequence, mid-turn guidance stays in the active transcript
for subsequent steps. When older steps are compacted, the working set retains
bounded user requests and corrections alongside confirmed file changes and
command outcomes. Failed edits and rejected checklist updates are not recorded
as completed work.

A check counts as successful only after a completed command reports exit code
zero. Starting a background job is not verification. A failed check or a later
edit means the result needs checking again; large-output previews preserve
command status while completion checks use the full result.

Remedy tracks **session quality** quietly: tokens saved by compress, stuck signals,
and whether compress kept important files/decisions. Type **`/harness`** for a
snapshot. Background continuity also:

- Collapses old completed tool spans when context grows  
- Injects short recovery guidance if you re-explain or loops appear  
- Learns lightly per project folder (e.g. compress a bit earlier next time)  

You should not need to manage this. For philosophy, see
[How Remedy works (continuity)](16-continuity-philosophy.md).

## Living memory (the organism)

Remedy is not a session chatbot and not only a coder. Memory is how it *grows
with you* — tasks, goals, and life, not just the repo in focus.

Every turn it injects a small ranked block:

| Section | What it holds |
|---------|----------------|
| **Who you are** | Name, identity, traits |
| **Life & goals** | Family, rhythm, priorities, “don’t mention X” |
| **How we work together** | Tone, craft, design taste, corrections |
| **This chapter** | Decisions for the current project that survive compress |
| **Recalled for this turn** | Query-relevant facts/notes (kids vs ruff vs a deadline) |

Life facts stay **global**. Repo decisions stay **scoped** to that folder.
Corrections (“too generic”, “be blunt”) become durable manners. Taste from
design passes folds into the same Partner Memory so it is not a sidecar.

You still `/forget` a mistake and `/remember` a hard pin. Nothing here is a
second personality — it is the same local organism, denser.

**Dreams.** When Remedy has enough recent residue, a dream pass binds *their*
goals to *how I will show up* (`Toward ship 1.0: act first; verify before done`).
That is memory of the user, memory of the self, and a dream of the future —
not a transcript compress.

- Prefer / always / never phrasing in chat is distilled automatically when safe
  (one-off “always run the tests now” chatter is ignored).  
- High-confidence facts are injected every turn (size-capped so the model stays sharp).  
- `/whoami` lists what it knows; `/forget <text>` removes a mistake; `/remember` keeps a fact always ready.  
- Secrets (API keys, passwords) are **never** auto-stored.  
- The usage line shows tokens only. Remedy has no price list, so it shows no cost.

You do not need to configure anything. `/remember` is still the explicit pin when
you want certainty.

## Best practices

- Natural language is enough (“I prefer TypeScript”); `/remember` for hard pins.  
- Use `/forget …` if something was mis-learned.  
- Treat memory as **local** — back up `memory.db` if it matters (CLI: `remedy memory backup`).  

## CLI counterparts

```bash
remedy memory add "title" "content" --tags "tag1"
remedy memory search "query"
remedy memory list
remedy memory backup
remedy handoff create "title" "content"
```

## Related

- [How Remedy works](16-continuity-philosophy.md) · [Chat & sessions](05-chat-and-sessions.md) · [CLI & API](10-cli-and-api.md) · [Security & data](04-security-and-data.md)
