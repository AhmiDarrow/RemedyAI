# Chat & sessions

## Main window map

```
┌ Title bar (logo menu · min / max / close→tray) ─────┐
├ rail ┬ left slide ┬─ Message feed (landing when empty) ┬ right ─┤
│ icons│ sessions   │                                    │ slide  │
│ thin │ …          │  usage ticker                      │        │
│      │            │  composer (bottom)                 │        │
├──────┴────────────┴────────────────────────────────────┴────────┤
│ Status: model · think · ask · Proc · Plan · panels             │
└────────────────────────────────────────────────────────────────┘
```

**F1** / **Ctrl+/** open this Help wiki (not only a chat dump).
Minimize / maximize / close are the **OS** title-bar buttons. On Windows,
**✕ hides to the system tray** and keeps the local API running. On Linux and
WSLg, **✕ minimizes to the taskbar**. Fully exit from **Quit** in the app menu
(or the Windows tray menu); this also stops the server and browser WebUI.

The default **Simple** view keeps common actions visible. **Advanced** adds
usage, process, memory, and other workbench controls. Settings has its own
Simple/Advanced switch; searching Settings finds matching sections in either
mode. Text size, density, contrast, and theme are available in Appearance.


## Language

Remedy is for everyone. **Settings → You & Agent → Language** (default **Auto**)
matches this computer and the language you type. First-run setup also has a
language pick. Pick a language to pin the buttons *and* Remedy's replies. Tools,
code, and file paths stay as written. Help in this wiki is still English.

## Sending messages

| Input | Action |
|-------|--------|
| **Enter** | Send or steer the current turn while Remedy works |
| **Ctrl+Enter** | Interrupt a running turn with your message |
| **Alt+Enter** | Queue a message after the current turn |
| **Shift+Enter** | New line |
| **↑ / ↓** | Previous / next prompt (composer history) |
| **@** | Search project files to attach references |
| **/** | Slash command menu |
| Drag / paste | Attach files or images |
| **Click any chat image** | Open the **image viewer** |

When you steer, Remedy confirms that she received your message. She can answer
while a background job keeps running. A foreground step may need to return
first. Ask for an update or correct course in the same conversation.

### Conversation history

Studio shows a slim history strip for the full saved session. Hover a mark to preview
your message and Remedy’s response. Click the mark, or focus it and press Enter,
to jump back. Older turns open with nearby messages. Scroll the strip to find
earlier turns, and select **Latest** when you want to follow new messages again.

### Image viewer & markup

Any image in the session (markdown, Comfy, local path via `/api/media`, or URL)
scales in the bubble. **Hover** for **Edit · Copy · Save**. **Click** or **Edit**
opens the full viewer:

| Tool | Shortcut | Purpose |
|------|----------|---------|
| **Pen** | `P` | Freehand draw |
| **Highlight** | `H` | Semi-transparent marker |
| **Arrow** | `A` | Point at a region |
| **Box** | `R` | Rectangle callout |
| **Text** | `T` | Place a short label |
| **Undo** | `Ctrl+Z` | Remove last stroke |
| **Zoom** | `+` / `−` / `0` | Enlarge / shrink / reset |

**Save & attach to prompt** exports the (annotated) PNG, closes the editor, and
puts the file on the composer rail so you can point things out to Remedy.

## Sessions

- **New session** — Ctrl+N, logo menu, or `/new` (root session — no project)
- **Reset this session** — `/reset` or `/clear` full clean slate **in place** (history, plans, brief, attachments; same session id; does not open another). Durable memory kept.
- **Delete a chat** — sidebar × warns first, then removes the transcript plus that chat’s notes, attachments, plans, and undo. Partner Memory stays until **Wipe persona**.
- **Click a session** — loads that chat in the middle pane
- **Add project folder** — paste a path or **Browse…** (native folder picker)
- **Archive** — filter + auto-hide after 30 days (not pinned); row toggle
- **Auto-title** — from the first prompt
- **Rename / pin / search / tags** — session sidebar features
- **Export** — sidebar **Session options**, `/export`, or command palette → `.txt`
- **Import** — sidebar **Session options** or palette → `.txt` / `.md`

## Three-frame workspace

```
[ left slide ] | chat | [ right slide ]
```

Remedy is a **workbench**: chat in the center, real tools on the rails.

Studio’s **Tool activity** pane follows new work. Scroll up to read earlier
commands or results without losing your place. Choose **Latest activity** or
press **End** with the pane focused to follow new output again.

Long messages from either speaker can use the full conversation width.
**Settings → Appearance → Message style** lets you choose **Square cards**,
**Rounded bubbles**, or **Plain text** for Studio and Grove.
**Settings → Appearance → Workspace theme** changes panels, tabs, menus, and spacing.
Choose **Workbench** for framed panes, **Open canvas** for flush surfaces with
underlined tabs, or **Notebook** for inset pages and rounded panels.
The layout applies to Grove Home, Alongside, and Storyline as well as Studio.

| Rail tool | What it is |
|-----------|------------|
| **Sessions** | Chats, projects, messenger threads |
| **Settings** | Provider, optional local models, messengers, appearance |
| **Files** | In-app file browser for the session/project |
| **Terminal** | In-app shell: pick PowerShell, Command Prompt, Git Bash or WSL from **Shell** in its toolbar on this PC |
| **Browser** | Embedded WebView2 research pane (**↗** = system browser) |
| **Scratch** | Session-linked notepad with local save and server sync |
| **Automations** | Background tasks that run once or repeat |

Each side: **thin strip** → **icon rail** → **open panel** (× collapses).
**⇄ Swap sides** · Terminal / Browser / Scratch: popout (↗) or fullscreen (⛶).
The Chat and Coding / Actions panes have **Pop out** (its own window, with
**Dock back**) and **Fullscreen** too.
Fullscreen: **Exit fullscreen** / **Close** on the top bar, or **Esc** when
an inner control is not using it. Escape closes a nested dialog first.

Scratch preserves unsynced notes on this device and retries server sync when
you reopen the pad. Its text field waits for the selected session's notes to
load, so a late response cannot replace text you have already started typing.

Dropdowns support arrow keys, Home/End, and typing an option's name. Dialogs
keep Tab navigation inside the active dialog and return focus when dismissed.
Delete confirmations start on **Cancel**; Enter alone does not approve deletion.

## Plan vs Build

| Mode | Use when |
|------|----------|
| **Plan** | Research & design only: **read/search/list/fetch OK**; **writes/shell blocked**. Ask clarifying questions; save a structured plan (`plan_save`); ASCII outline in chat. |
| **Build** | Implement changes, run tools, write files — follows the latest plan when present. |

The Chat / Plan / Build badge at the top of the chat, or **Ctrl+B** / Shift+Tab in the composer. Desktop sends `plan_mode` so the server enforces the allowlist.

**Plan banner** (above chat): **Approve → Build**, **Request changes**, **Cancel plan**.

| Action | Effect |
|--------|--------|
| **Approve → Build** | Sets plan status to `approved`, leaves Plan mode, seeds a Build kickoff prompt |
| **Continue → Build** | When already approved/active — leaves Plan mode and continues |
| **Request changes** | Stays in Plan mode; seeds a revise prompt |
| **Cancel plan** | Sets status to `cancelled` (durable). Banner does **not** reappear after reload |
| **Quit plan mode** | When there is no saved plan yet — just leaves Plan mode |

Finished (`done`) or cancelled plans **do not stick** in Build mode. Only **draft / approved / active** plans show the sticky card outside Plan mode. There is no cosmetic “Hide” — use **Cancel plan** to quit for good.

Steps may include what Remedy **meant to do**, what she **saw**, and why a step
**stopped** (needs you, could not verify, environment changed, tool failed).
A tool returning ok is not the same as your goal being done. “Could not verify”
is a valid finish. Trivial chat still does not build a plan.

**Structured plans** live under `~/.remedy/plans/`. Slash commands:

| Command | Action |
|---------|--------|
| `/plans` | List plans |
| `/plan` | Show latest plan |
| `/plan new <title>` | Create an empty draft |
| `/plan approve` | Mark latest plan approved before Build |
| `/plan cancel` | Cancel latest actionable plan (`/plan cancel <id>` optional) |

API: `GET/POST /api/plans`, `GET /api/plans/latest` (`?actionable=1` skips done/cancelled), `POST /api/plans/{id}/status`.

## Time Travel (undo browser)

Long multi-step runs can go wrong mid-way. Use **⏱ Time travel** on the status bar
(or Command Palette → *Time Travel*):

1. Open the timeline of user/assistant steps for this session.
2. Click the step you want to return to (e.g. step 3 of 6).
3. Confirm **Restore here**.

Remedy soft-deletes later chat messages, best-effort restores workspace files
touched via `file_write` (undo log under `~/.remedy/undo/`), drops mid-task
checkpoints after that point, and clears the live session brief.

API: `GET /api/sessions/{id}/timeline`, `POST /api/sessions/{id}/time-travel`
with `{ "message_id": "…" }`.

## Token ticker

A small **Usage** line tracks tokens for the current run and the session:
tokens in and out, and how much the provider served from its prompt cache.
It prefers the counts the provider reports and estimates from the text until
they arrive. It shows no cost: Remedy has no price list, and what a provider
bills is on the provider's own usage page.

## Mid-task checkpoints (Build)

On long tool runs, Remedy auto-saves **checkpoints** under `~/.remedy/checkpoints/` (every few tool steps, after recovery, and at turn end). Tools: `checkpoint_save`, `checkpoint_show`. API: `GET /api/checkpoints`, `GET /api/checkpoints/latest`.

If a long task soft-fails, open the latest checkpoint (or ask “show last checkpoint”) to resume without losing done/next context.

## Tool process (Min / Med / Full)

Controls the **tool trail** under assistant messages. The model’s **chat answer is always complete** — process mode never hides or truncates what the model said to you.

| Mode | You see |
|------|---------|
| **Min** (default) | Process step names + status |
| **Med** | Same list + path/command one-liners and short results |
| **Full** | Same list + complete args/results (expanded by default) |

Change via status bar or Settings. Full keeps process expanded after the turn so nothing important is buried.

## A conversation while she works

Remedy talks with you while she works, the way a colleague would. Her reply is one
message: what she says, and between her sentences a quiet line for the steps she
ran (**▸ Bash ×3 · Read**). While a step runs the line says what it is
(**Running Bash: cargo build**). A **Thinking** line shows the thought she is on;
click it for all of it. The actions pane on the left follows the work as it
happens.

**Settings → You & Agent → While she works** controls how often Remedy checks in.
**Regular updates** shares findings as work progresses. **Key moments** covers
milestones and changes of plan. **Mostly at the end** keeps the chat quiet until
the outcome, unless you ask a question or Remedy needs your input.

**Communication style** (You & Agent) is how she talks: **Balanced**, **Warm**,
**Candid**, **Efficient**, **Detailed** or **Playful**. Every style keeps you posted.

## Pictures, tables and charts

Her replies can carry tables, lists, headings and quotes, images (a web link or a
file on this computer) and charts. A chart is a fenced block named `chart`:

```text
```chart
{"type": "bar", "title": "Builds per day", "labels": ["Mon", "Tue"], "series": [{"name": "builds", "values": [3, 5]}]}
```
```

`type` is `bar` or `line`. Links open in Remedy's browser; only web links open.

## Thinking & approvals

- **Think** level (Off–High) — how much reasoning detail the UI emphasizes
- **Ask / Auto** — approval policy for high-impact tools
- Live approvals appear as a banner above the feed

## Streaming & stick-to-bottom

- Tokens stream into the assistant bubble.
- Feed follows the bottom unless you scroll up; **↓** resumes follow.
- **Stop** aborts the current generation.

## Sessions by project

The left sidebar groups chats:

| Group | Contents |
|-------|----------|
| **No project** | Sessions not attached to a folder (tools use full access that turn) |
| **📁 Project name** | Sessions under that directory; tools are jailed to that project for the turn |

- **+** on a project header — new session in that project
- **+ Add project folder** — register a folder (browse or type path) even before any chats
- **📁** on a session row — move the chat to another project / No project
- **Checkbox** multi-select + toolbar move; **Shift+click** range; **drag** sessions onto a folder
- **Load more** when you have many sessions (paginated)
- **New-in-project sets default** — optional checkbox to also write Settings → project path

Default **New Session** still uses Settings → default project folder when set.
A new chat started while you are in a project's chat lands in that project.

The project list, which groups are collapsed, and the order you set are kept
by Remedy herself, so the desktop and the web page show the same sidebar. A
project whose folder was moved or deleted says **(folder missing)** instead of
quietly getting a new empty folder.

## Changes (git)

In the **Files** rail, switch to **Changes** to see what git sees as changed in
the open chat's project: each file with what happened to it (modified, new
file, deleted, renamed). Pick one to read its diff, added lines in green and
removed in red. **Refresh** looks again after Remedy or you changed something.

## Editing & regenerate

- Edit a prior user message (when available) to branch the conversation.
- Regenerate an assistant reply when the UI offers refresh.

## Appearance

Settings → **Appearance**: theme, text size (S–XL), density, **corners** (Square or Rounded), higher contrast, reduce motion, optional accent, and **Drawing** (Automatic, Graphics card or Processor; it applies the next time Remedy starts). Ctrl+= / Ctrl+- / Ctrl+0 resize text. Every size, corner, colour and space follows the theme, so text size, density and corners reach the whole window. Does not change provider or data.

## Related

- [Commands](11-reference-commands.md) · [Shortcuts](12-reference-shortcuts.md) · [Memory & harness](06-memory-and-harness.md)

## Three-frame workspace

`
[ left slide ] | chat | [ right slide ]
`

- **Left / right rails:** Sessions · Settings · Files · Terminal · Browser · Scratch
- **⇄ Swap sides** centers above chat
- Hide a side with **×**; reopen from the edge strip
- Terminal / Browser / Scratch support **pop out** (↗) and **fullscreen** (⛶). Exit with the top bar buttons or **Esc**.
- Browser **⌂ Home** defaults to the Remedy GitHub page (change in **Settings → Project workspace → Browser homepage**).
- **Images** in chat (attach, paste, or paths the model writes) always render as previews — independent of which model you use.
- Open **session tabs** live only inside the **Sessions** slide (not above chat)
- **Archive** filter + auto-hide sessions older than 30 days (not pinned/open)

