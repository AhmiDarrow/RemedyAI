# Remedy Owner’s Manual

This folder is the **canonical technical owner’s manual** for Remedy Desktop.

**Browse on GitHub:** [Overview](https://github.com/AhmiDarrow/RemedyAI/blob/master/docs/manual/00-overview.md) · [this index](https://github.com/AhmiDarrow/RemedyAI/blob/master/docs/manual/README.md) · [folder](https://github.com/AhmiDarrow/RemedyAI/tree/master/docs/manual)

## In the app

Open **Help** ( **F1** or **Ctrl+/** ) for a searchable wiki UI that loads these chapters offline.

## Chapters

| File | Title |
|------|--------|
| [00-overview.md](00-overview.md) | Overview — a partner for any ability level |
| [16-continuity-philosophy.md](16-continuity-philosophy.md) | How Remedy works (continuity) |
| [14-visual-decoder.md](14-visual-decoder.md) | Exact text and optional image descriptions |
| [20-rmb-local-agent.md](20-rmb-local-agent.md) | Optional local chat with RMB |
| [17-nanoswarm.md](17-nanoswarm.md) | Context harness and token counting (operators) |
| [01-install-windows.md](01-install-windows.md) | Install (Windows) |
| [01-install-linux.md](01-install-linux.md) | Install (Linux / WSLg) |
| [02-first-run.md](02-first-run.md) | First run & setup |
| [03-providers-and-auth.md](03-providers-and-auth.md) | Providers & auth |
| [04-security-and-data.md](04-security-and-data.md) | Security & data (✕→tray, SSRF, jails) |
| [05-chat-and-sessions.md](05-chat-and-sessions.md) | Chat, rails, Plan/Build |
| [06-memory-and-harness.md](06-memory-and-harness.md) | Memory & harness |
| [22-grove.md](22-grove.md) | Grove — the partner home (default surface) |
| [21-personal-assistant.md](21-personal-assistant.md) | Personal assistant (reminders, mail, calendar, money, paperwork) |
| [23-vault.md](23-vault.md) | Remedy Vault — card details & credentials |
| [24-telephony.md](24-telephony.md) | Telephony (Phase 0 bench) |
| [25-coordination.md](25-coordination.md) | Coordination — several sessions, one repo |
| [26-game-dev.md](26-game-dev.md) | Game dev — Remedy as a studio (Godot, web, Bevy, Pygame, Love2D; Unity/Unreal knowledge) |
| [27-research.md](27-research.md) | Research — papers, analysis, citations (notebooks, R, Julia, literature, ledger) |
| [28-hive.md](28-hive.md) | Hive — daughters that report to Remedy |
| [18-agency.md](18-agency.md) | Coding agency (Build-class tools) |
| [19-metabolism.md](19-metabolism.md) | Partner Metabolism L0–L3 (**0.20.0**, Advanced) |
| [07-skills.md](07-skills.md) | Skills & Library |
| [08-updates-and-uninstall.md](08-updates-and-uninstall.md) | Updates & uninstall |
| [09-troubleshooting.md](09-troubleshooting.md) | Troubleshooting |
| [10-cli-and-api.md](10-cli-and-api.md) | CLI & API |
| [11-reference-commands.md](11-reference-commands.md) | Slash commands |
| [12-reference-shortcuts.md](12-reference-shortcuts.md) | Shortcuts |
| [13-whats-new.md](13-whats-new.md) | What’s new |
| [15-free-providers.md](15-free-providers.md) | Free providers & demo |

## Keeping docs in sync

This folder is the **canonical** source for Help wiki chapter bodies. After edits:

```bash
python scripts/sync_help_manual.py   # sync native and Web UI Help copies
python scripts/check_docs.py         # CI gate: help, versions, slash cmds, hotkeys, catalog, test count
```

If you add a chapter file, also add a matching `META` entry in `desktop/src/help/catalog.ts`.

## Related maintainer docs

- `../USAGE.md` — extended CLI reference  
- `../DESKTOP.md` — desktop architecture / build  
- `../SKILL_LIFECYCLE.md` — skills design  
- `../WINDOWS_SIGNING.md` — signing  
