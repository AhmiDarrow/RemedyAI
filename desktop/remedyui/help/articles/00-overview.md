# Remedy — Owner’s Manual Overview

![Remedy wordmark](assets/hero_logo_color_on_dark.png)

**Remedy** is a personal assistant for people of **any ability level**. Type or speak a goal in your own words. She can help you shop, handle paperwork, research, or work on a project by using tools on **this computer**. You can follow along as she works and make the decisions that need your approval.

**Feel of the product:** easy, sleek, familiar, and powerful — **Grove** by default, **Studio** / Advanced when you want full rails.

Offline Help: **F1** or **Ctrl+/** · Same chapters live in the repo under `docs/manual/`.
The agent can read them anytime with **`help_list`** / **`help_read`** (not limited by
project access scope).

![How Remedy fits together](assets/remedy-partner-architecture.jpg)

---

## About

| | |
|--|--|
| **Product** | Windows + Linux desktop partner + local API (`127.0.0.1:7400`) |
| **Home surface** | **Grove** (partner). **Studio** is one tap away (workbench). |
| **Data home** | `~/.remedy` (config, memory, voice, Vault, skills; DPAPI on Windows) |
| **Models** | *Your* provider keys or Ollama / RMB — continuity stays on disk |
| **This build** | **v2.1.20** · [GitHub Releases](https://github.com/AhmiDarrow/RemedyAI/releases) |
| **Install** | [Windows](01-install-windows.md) · [Linux](01-install-linux.md) · [GitHub Releases](https://github.com/AhmiDarrow/RemedyAI/releases/latest) · no desktop: `scripts/install.sh` / `scripts/install.ps1` |

In-app: title-bar / tray → **About Remedy** · **Settings → About**.  
Creator note: *My name is Ahmi, I hope you enjoy my Remedy.*

---

## What’s new (start here)

**2.1.19** adds a separately unlocked Windows profile vault, encrypted profile recovery, and protected Studio tools. RemedyConnect ships as a signed Android APK. [Security & data](04-security-and-data.md#windows-profile-vault)

Remedy's desktop uses RemedyUI in Rust. The Go runtime runs chat, tools, and
the `remedy` CLI. The Zig core handles platform operations, and Rust helpers
provide voice and device connectivity. The desktop and CLI installers no longer
ship the Python application or tool worker. ClaimIDX is an optional companion
with its own environment when enabled.

On desktop, Grove keeps Remedy's face, status, and quick actions beside the
conversation. Ask to browse together and **Alongside** opens the page so you
can follow the work. A request that needs Studio can run in the background
with a card in Grove.

Full notes: **[What’s new](13-whats-new.md)** · engineering: repo `CHANGELOG.md`.

---

## Contents

| | Topic |
|--|--------|
| [About](#about) · [What’s new](#whats-new-start-here) | Who / version / highlights |
| [What you get](#what-you-get) | Product at a glance |
| [Life on this computer](#life-on-this-computer) | Goals, checkpoints, Vault |
| [Grove and voice](#grove-and-voice) | Partner home |
| [Workspace tools](#workspace-tools) | Files, Terminal, Browser, Scratch, Computer |
| [Local brain](#local-brain) | Optional local model and exact text sources |
| [Partner metabolism](#partner-metabolism) | L0–L3 speed / accuracy / trust |
| [Always ready](#always-ready-desktop) | Close → tray / taskbar |
| [Quick start](#quick-start-60-seconds) | First hour |
| [How pieces fit](#how-the-pieces-fit) | Architecture sketch |
| [Manual map](#manual-map) | All chapters |
| [Day-1 tips](#day-1-tips) | Habits |
| [License](#license-apache-20) · [From the creator](#from-the-creator) | |

---

## What you get

| Area | Meaning |
|------|---------|
| **Grove** | Default partner surface — speakable, one question at a time |
| **Voice** | Speaks and hears on this PC. One voice; you can hold it. |
| **Life tasks** | Shop nearby, compare offers, fill forms, and manage appointments with your approval where needed |
| **Vault** | Cards and logins; typed only into verified fields |
| **Hive** | Silent daughters; they report packets, never extra chats |
| **Research** | Literature, citations that resolve, analysis ledger, field packs |
| **Game studio** | Godot-first engine verify, playtest, export |
| **Workspace** | **Files** · **Terminal** · **Browser** · **Scratch** · **Computer use** |
| **Local model** | Optional **RMB** with a GGUF you choose, or an existing local provider such as Ollama |
| **Continuity** | Session Brief, partner memory, skills, context harness |
| **Metabolism** | Turn tiers L0–L3, evidence ledger, governor, portable identity |
| **Messengers** | Telegram (live) + Discord / Slack / Mattermost / Matrix / WhatsApp / Teams / Google Chat / Signal |
| **Skills** | Bundled + learned + **Library** (signed catalog) |
| **Web** | Fetch and search on after install; robots.txt; OpenSERP on loopback |
| **Safety** | Loopback API + Bearer, non-waivable money/send, write jail, SSRF |
| **Web UI** | Same SPA at `http://127.0.0.1:7400/` |

No Remedy cloud account is required for core use. Choose your own cloud or local chat model. Remedy stores its continuity, voice assets, Vault, and managed local model files under `~/.remedy`. See [Security & data](04-security-and-data.md) for what cloud providers and connected services receive.

---

## Life on this computer

```text
GOAL  →  PLAN  →  DRIVE  →  HANDOFF (sometimes)  →  DONE
```

Tell Remedy a goal and any constraints that matter. She can browse, use local apps, and prepare forms or an order. Ask to **take me along** if you want to follow in the embedded browser. Remedy pauses for payment, credentials, protected submissions, sends, and deletions. Sign-in checks and CAPTCHAs may also need your help.

See [Personal assistant](21-personal-assistant.md) · [Vault](23-vault.md).

---

## Grove and voice

**Grove** is the partner home (default). **Studio** is the workbench. The same status bar lives on both. She speaks and hears on this PC. A small native helper, `remedy-voice`, runs the speech models (sherpa-onnx). The models download once, when you first use voice. No Python is needed.

See [Grove](22-grove.md).

---

## Workspace tools

Icon rails open real tools on this PC — not separate apps to juggle.

| Tool | Role |
|------|------|
| **Files** | Browse the project / session tree; open; drag into chat |
| **Terminal** | In-app shell: pick PowerShell, Command Prompt, Git Bash or WSL from **Shell** in its toolbar |
| **Browser** | Embedded Chromium (WebView2 / WebKitGTK); **↗** for full system browser |
| **Scratch** | Session-linked notes |
| **Computer** | Optional desktop/computer-use path (navigate, click, type) with host bridge + safety |

Sessions, Settings, and these tools live on the left/right rails. See [Chat & sessions](05-chat-and-sessions.md).

---

## Local brain

Open **Settings → Models → Local models** to install llama.cpp and choose a
GGUF if you want to use RMB for chat on this computer. Model downloads are
optional. An image-capable GGUF and its matching projector can describe
pictures. For exact text, use the original file, browser page, or application
accessibility text when available.

See [Exact text and image descriptions](14-visual-decoder.md), [RMB setup](20-rmb-local-agent.md), and [Context harness](17-nanoswarm.md).

---

## Partner metabolism

**Since 0.20.0.** Silent local “partner OS” so any frontier model acts faster, leaner, and safer — still **one voice**.

| Tier | When | Behavior |
|------|------|----------|
| **L0** | “What model…?”, skills list, version, whoami | Instant **local** answer — no provider tokens |
| **L1** | Pure chat | Lean context; tools off unless the message needs them |
| **L2** | Review / implement / files / shell / browse | Full tools, evidence ledger, shadow on high-blast |
| **L3** | Work alone / full suite / partitionable work | Deep agency + force-spread muscle |

Also: evidence/decision currency, machine map, Action IR, Time Crystal, skill genome, quality governor, portable encrypted identity export. Operator: `/harness` · **F1 → Partner Metabolism** · [19-metabolism](19-metabolism.md).

---

## Always-ready desktop

**Since 0.20.0** (title-bar ✕ is always hide-to-tray on Windows — not a Settings opt-out).

| Action | Result |
|--------|--------|
| **✕ / Alt+F4** (Windows) | **Always hides to the system tray** — local API stays up (Web UI + continuity warm) |
| **✕** (Linux / WSLg) | Minimizes to the **taskbar** (WSLg has no tray) |
| **Tray → Show** (or click tray icon) | Restores the window |
| **Tray → Quit** | Full exit — stops the local server (browser WebUI dies). Warning dialog unless you opted out |

On Windows you cannot turn “close kills the app” back on for the title-bar ✕ — full stop is intentionally **Quit only**. See [Desktop notes](../DESKTOP.md).

---

## Quick start (60 seconds)

1. Install from [GitHub Releases](https://github.com/AhmiDarrow/RemedyAI/releases/latest) (Windows NSIS or Linux `.deb` / AppImage).
2. Choose a provider and workspace in setup. You can explore Grove first and add a provider or install an optional model later.
3. Chat from **Grove** — try **“what model am I using?”** or **“review this project”**.
4. **F1** anytime for this wiki. Bottom bar: **Simple UI** / **Advanced UI**. Studio is one tap away.
5. Windows: close with ✕ to tray. Linux: ✕ minimizes. **Quit** only when you want a full stop.

---

## How the pieces fit

```text
You → Grove / Studio (chat + Files / Terminal / Browser / Scratch)
         → API 127.0.0.1:7400
              → Continuity (brief, memory, skills, budget)
              → Voice · Vault · hive
              → optional on-device RMB
              → Your LLM provider (chat + tool results)
              → Tools, messengers, Google APIs (if connected)
         → ~/.remedy
```

---

## Manual map

| Chapter | Topic |
|---------|--------|
| [How Remedy works](16-continuity-philosophy.md) | Continuity philosophy |
| [Grove](22-grove.md) | Partner home (default surface) |
| [RemedyConnect](29-remedy-connect.md) | Phone remote for this PC (default off) |
| [Personal assistant](21-personal-assistant.md) | Reminders, mail, calendar, life tasks |
| [Vault](23-vault.md) | Cards and credentials |
| [Hive](28-hive.md) | Silent daughters |
| [Research](27-research.md) | Papers, analysis, citations |
| [Game dev](26-game-dev.md) | Godot, web, Bevy, Pygame, Love2D studio |
| [Exact text and image descriptions](14-visual-decoder.md) | Text from files, browser pages, and app accessibility trees |
| [RMB](20-rmb-local-agent.md) | Local llama.cpp chat |
| [Context harness](17-nanoswarm.md) | Context window and token counting (operators) |
| [Install (Windows)](01-install-windows.md) | Installer & SmartScreen |
| [Install (Linux)](01-install-linux.md) | `.deb` / AppImage / WSLg |
| [First run](02-first-run.md) | Setup wizard |
| [Providers & auth](03-providers-and-auth.md) | Keys, OAuth, Ollama |
| [Security & data](04-security-and-data.md) | Tokens, scope, approvals |
| [Chat & sessions](05-chat-and-sessions.md) | UI, rails, Plan/Build |
| [Memory & harness](06-memory-and-harness.md) | `/harness`, Progress |
| [Coding agency](18-agency.md) | Build-class tools |
| [Skills](07-skills.md) | Trust, Library |
| [Updates & uninstall](08-updates-and-uninstall.md) | Updates, wipe |
| [Troubleshooting](09-troubleshooting.md) | When things fail |
| [CLI & API](10-cli-and-api.md) | Power users |
| [Commands](11-reference-commands.md) | Slash reference |
| [Shortcuts](12-reference-shortcuts.md) | Keyboard |
| [What’s new](13-whats-new.md) | Recent changes |
| [Free providers](15-free-providers.md) | Free / demo options |
| [Telephony](24-telephony.md) | Phase 0 bench |
| [Coordination](25-coordination.md) | Several sessions, one repo |

---

## Day-1 tips

- **Enter** send · **Shift+Enter** new line · **↑/↓** prompt history
- **@** files · **/** commands · rails for **Files / Terminal / Browser / Scratch**
- **Plan** explores · **Build** can change the machine (approvals)
- **Grove** for partner talk · **Studio** for the workbench
- **Skills → Library** for the catalog · **Installed** for what’s already trusted
- **Settings → Messengers** for Telegram and friends
- Data: `C:\Users\<you>\.remedy` on Windows · `~/.remedy` on Linux

---

## License (Apache-2.0)

Remedy is open source under the Apache License 2.0: free to use, modify, and
redistribute, including commercially, subject to the notice terms in `LICENSE`
(shown by the Windows installer and under Settings → License). The "Remedy" and
"RemedyAI" names are not licensed. You are responsible for how you use Remedy,
including sites and accounts you point it at.

---

## From the creator

My name is Ahmi, I hope you enjoy my Remedy.

(App: title-bar menu → **About Remedy** · **Settings → About**.)
