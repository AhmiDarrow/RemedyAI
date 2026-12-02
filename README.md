# Remedy

<p align="center">
  <img src="assets/previews/hero_banner_win_linux.png" alt="Remedy, your personal AI partner" width="800" />
</p>

<p align="center">
  <em>A personal assistant for people of any ability level.</em> Talk or type, and Remedy helps you do the work on this computer.
</p>

<p align="center">
  <a href="https://github.com/AhmiDarrow/RemedyAI/releases/latest"><strong>Download for Windows</strong></a>
  ·
  <a href="https://github.com/AhmiDarrow/RemedyAI/releases/latest">Download for macOS</a>
  ·
  <a href="docs/manual/01-install-linux.md">Install on Linux</a>
  ·
  <a href="docs/manual/00-overview.md">Owner’s manual</a>
  ·
  <a href="docs/manual/13-whats-new.md">What’s new</a>
</p>

**Not** a medical product. **F1** or **Ctrl+/** opens the owner’s manual inside the app.

---

**Grove** is home for errands, reminders, and conversation. In **Alongside**, Remedy opens pages in the app so you can browse together, compare local options, and follow what she finds. Connect mail and calendar to draft replies and organize your schedule. **Studio** is the workbench for building and editing. The Android companion pairs with your PC. Desktop voice supports speaking and listening, and the telephony bench exercises simulated and local loopback calls. Payments, sending messages, and entering credentials require your approval. [Personal assistant](docs/manual/21-personal-assistant.md) · [Grove and Alongside](docs/manual/22-grove.md) · [Telephony](docs/manual/24-telephony.md)

**2.1.21 hotfix.** Full mode runs routine build and test commands without repeated prompts. Studio now advances through queued approvals. [What’s new](docs/manual/13-whats-new.md)

**2.1.20 updates.** What’s New and the Owner’s Manual are current in desktop and Web Help. Protected workspace reads use the shared file safeguards, the local API requires its configured authentication, and the updater rechecks staged downloads. [What’s new](docs/manual/13-whats-new.md)

**Windows profile vault.** Remedy 2.1.19 adds an opt-in vault with a separate Windows service identity, an independent unlock passphrase, and encrypted profile backups. [Security & data](docs/manual/04-security-and-data.md#windows-profile-vault) · [What’s new](docs/manual/13-whats-new.md)

**Remedy’s core is now native.** The desktop runs on RemedyUI in Rust. Go runs the local API, chat, tools, and the `remedy` command. The Zig capability core checks filesystem and process access at the OS boundary. Rust helpers provide voice and device pairing. Windows, macOS, and Linux owners can install and run the core without Python. The old FastAPI server, Python tool worker, and pip distribution have retired, removing a second privileged execution path and its dependency chain. Optional ClaimIDX has its own Python environment when enabled. Python remains available for development and user workflows. [Architecture](docs/ARCHITECTURE.md) · [Security](docs/SECURITY.md) · [Changelog](CHANGELOG.md)

Bring a cloud provider or install an optional local model through **Settings → Models → Local models**. RMB includes llama.cpp setup and links to GGUF models on Hugging Face. Remedy reads exact text from files, browser pages, and accessibility trees where available. Image descriptions require a compatible provider or an RMB model configured for images. [Local models](docs/manual/20-rmb-local-agent.md) · [Images and exact text](docs/manual/14-visual-decoder.md)

| | |
|--|--|
| **Latest release** | [![Latest GitHub release](https://img.shields.io/github/v/release/AhmiDarrow/RemedyAI?label=GitHub&color=2ea44f)](https://github.com/AhmiDarrow/RemedyAI/releases/latest) |
| **Source on `master`** | [![Version on master](https://img.shields.io/badge/dynamic/toml?url=https%3A%2F%2Fraw.githubusercontent.com%2FAhmiDarrow%2FRemedyAI%2Fmaster%2Fdesktop%2Fremedyui%2FCargo.toml&query=%24.package.version&prefix=v&label=master&color=orange)](CHANGELOG.md) · [What’s new](docs/manual/13-whats-new.md) |
| **Owner’s manual** | [Overview](docs/manual/00-overview.md) · [Chapter index](docs/manual/README.md) |
| **Install** | [Windows](docs/manual/01-install-windows.md) · [Linux](docs/manual/01-install-linux.md) · macOS Desktop from [Releases](https://github.com/AhmiDarrow/RemedyAI/releases/latest) · headless with `scripts/install.sh` or `scripts/install.ps1` |
| **Security and data** | [Data and privacy](docs/manual/04-security-and-data.md) |
| **Commands and keys** | [Command reference](docs/manual/11-reference-commands.md) · [Keyboard shortcuts](docs/manual/12-reference-shortcuts.md) |

The local API listens on `127.0.0.1:7400`. Close ✕ hides to the **tray** on Windows, the **menu bar** on macOS, and **minimizes** on Linux/WSLg. Continuity lives under `~/.remedy`.

Reasoning effort, thinking budget, max output tokens, and context window can be set for all models or per model (Settings → **Reasoning and context**, `remedy settings set reasoning_effort=high`, or `config.toml`). Unset keeps each provider's default. See [Reasoning effort and context](https://github.com/AhmiDarrow/RemedyAI/blob/master/docs/USAGE.md#reasoning-effort-and-context).

From the creator: *My name is Ahmi, I hope you enjoy my Remedy.*

---

## Screenshots

Sample data throughout.

| Grove, the home screen | Studio, for building |
|---|---|
| ![Grove with Remedy’s face and the conversation beside it](docs/screenshots/desktop-grove-talking.png) | ![Studio on the desktop](docs/screenshots/desktop-studio-chat.png) |

| Phone talk screen | Phone work screen |
|---|---|
| <img src="docs/screenshots/phone-talk.png" alt="Remedy on a phone, talking" width="260"> | <img src="docs/screenshots/phone-work.png" alt="Remedy on a phone, work list" width="260"> |

## How it fits together

```mermaid
flowchart LR
  desk[RemedyUI desktop, Rust<br/>Grove · Alongside · Studio] --> rt
  phone[Remedy Connect, Rust<br/>paired phone] --> rt
  cli["remedy CLI, Go"] --> rt
  rt[remedy-runtime, Go<br/>127.0.0.1:7400] --> helpers[Rust voice and pairing helpers]
  rt --> zig[Zig capability core<br/>checks before it acts]
  rt --> home[(~/.remedy<br/>memory · state · events)]
  rt --> gw[Gateway<br/>Telegram · Discord · Slack · more]
  rt --> claim[Optional ClaimIDX<br/>separate Python environment]
  rt --> mcp[Connectors<br/>MCP servers you add]
  rt --> model{{Your model<br/>cloud key or local RMB}}
```

Read more about the [native runtime and desktop architecture](docs/ARCHITECTURE.md).

## Supported platforms

The table describes the packaging targets. Check the assets attached to the [latest GitHub release](https://github.com/AhmiDarrow/RemedyAI/releases/latest) for the builds available to download. The install scripts use the `runtime-v<version>` companion release for the CLI binaries and their checksums.

| Platform | Desktop app | Install script (no desktop) |
|----------|-------------|-----------------------------|
| Windows x64 | Yes — `Remedy.Desktop_*_x64-setup.exe` | Yes |
| Windows ARM64 | — | Yes |
| Linux x86_64 | Yes — AppImage and `.deb` | Yes |
| Linux arm64 | — | Yes |
| macOS arm64 (Apple Silicon) | Yes — the Intel `Remedy.Desktop_*_x64.dmg`, under Rosetta 2 | Yes, the Intel runtime under Rosetta 2 |
| macOS x86_64 (Intel) | Yes — unsigned `Remedy.Desktop_*_x64.dmg` | Yes |
| Android (arm64) | Phone app — `Remedy.Connect_arm64-v8a.apk`, paired with a PC running Remedy | — |

Windows ARM64 uses the CLI install script. macOS builds use ad-hoc signing. For Android sideloading, **Settings → Connect → Get the phone app** shows a QR code.

### Install

**Windows x64 (Desktop).** Download [`Remedy.Desktop_*_x64-setup.exe`](https://github.com/AhmiDarrow/RemedyAI/releases/latest), run the installer, and launch from the Start Menu or the desktop shortcut. Details: [Install on Windows](https://github.com/AhmiDarrow/RemedyAI/blob/master/docs/manual/01-install-windows.md).

**Linux x86_64 (Desktop).** From the same [Releases](https://github.com/AhmiDarrow/RemedyAI/releases/latest) page:

- **`.deb`** (Debian/Ubuntu): `sudo apt install ./Remedy.Desktop_*_amd64.deb`
- **AppImage:** `chmod +x Remedy.Desktop_*.AppImage && ./Remedy.Desktop_*.AppImage`

Details: [Install on Linux](https://github.com/AhmiDarrow/RemedyAI/blob/master/docs/manual/01-install-linux.md).

**macOS (Desktop, Apple Silicon and Intel).** From the same [Releases](https://github.com/AhmiDarrow/RemedyAI/releases/latest) page, download `Remedy.Desktop_*_x64.dmg`. Mac builds are Intel only; on Apple Silicon it runs under Rosetta 2, which macOS offers to install the first time. Open the disk image and drag Remedy Desktop to Applications. This build is unsigned (ad-hoc codesign, no Apple notarization). First launch: right-click the app and choose Open, or clear quarantine:

```bash
xattr -dr com.apple.quarantine "/Applications/Remedy Desktop.app"
```

In-app updates use the minisign-signed `.app.tar.gz` from the same release.

**CLI on Windows (x64 and ARM64), Linux (x86_64 and arm64), and macOS (arm64 and x86_64):**

```bash
sh scripts/install.sh        # Linux, macOS
.\scripts\install.ps1      # Windows (PowerShell)
remedy serve
```

The script downloads the checksum-verified `remedy-runtime` / `remedy_core` pair for this OS from the `runtime-v<version>` GitHub release (verified against `remedy-native-SHA256SUMS.txt`), installs it for the current user, and adds the `remedy` command. Then open `http://127.0.0.1:7400`. No Go or Zig toolchain is required. HQ voice reference clips download into `~/.remedy/voice/references/` on first use. Run the script again to update.

---

## Development

```bash
git clone https://github.com/AhmiDarrow/RemedyAI.git && cd RemedyAI
cd native/go && go test -race ./... && go vet ./...     # Go runtime
cd ../zig && zig build test -Doptimize=ReleaseSafe      # Zig core
cd ../../desktop/remedyui && cargo test                 # desktop app (RemedyUI)
cd ../../connect/app && cargo test                      # phone app
cargo remedy package --target android                   # build the phone app APK
```

Before a push, run the local gate: `uv run python scripts/prepush.py`
(enable the hook once per clone with `git config core.hooksPath .githooks`).
The gate runs the checks above for the parts of the tree you changed.
CI covers pull requests, desktop packaging, release builds, and release asset verification.

Version / help / docs / sanitize gates: `scripts/sync_version.py` · `scripts/sync_help_manual.py` · `scripts/check_docs.py` · `scripts/check_sanitize.py`.  
Contributing: [CONTRIBUTING.md](https://github.com/AhmiDarrow/RemedyAI/blob/master/CONTRIBUTING.md) · signing: [WINDOWS_SIGNING.md](https://github.com/AhmiDarrow/RemedyAI/blob/master/docs/WINDOWS_SIGNING.md)

---

## Support

[patreon.com/cw/AhmiDarrow](https://www.patreon.com/cw/AhmiDarrow)

## License

**Apache License 2.0** — [LICENSE](https://github.com/AhmiDarrow/RemedyAI/blob/master/LICENSE) · [NOTICE](https://github.com/AhmiDarrow/RemedyAI/blob/master/NOTICE)

Free to use, modify, and redistribute, including commercially. Use is at your own risk; see [TERMS](https://github.com/AhmiDarrow/RemedyAI/blob/master/docs/TERMS.md). Third-party notices: `desktop/public/THIRD_PARTY_NOTICES.txt`.

Copyright © 2025–2026 **Ahmi Darrow**.

"Hope this helps" - Ahmi
