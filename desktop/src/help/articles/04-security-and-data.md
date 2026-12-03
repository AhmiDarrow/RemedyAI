# Security & data map

Remedy is **local-first**. Understand what is stored where and what leaves your machine.

## What stays on your PC

| Path | Contents |
|------|----------|
| `~/.remedy/config.toml` | Non-secret settings (provider id, model, persona, paths, flags) |
| `~/.remedy/auth/` | Local API token, provider keys (DPAPI when available), xAI OAuth, Google OAuth |
| `~/.remedy/memory.db` | Chat sessions, messages, tool results, memories, profile (SQLite) |
| `~/.remedy/assistant.json` | PA prefs, budget/debts/bills (local; not OAuth tokens) |
| `~/.remedy/rmb/` | Managed llama.cpp runtime and GGUFs you choose to download |
| `~/.remedy/vision/` | Legacy model files, if present from an older install |
| `~/.remedy/skills/` | User / learned skill packs |
| `~/.remedy/skill_stats.json` | Skill success / lifecycle stats |
| `~/.remedy/backups/` | A copy of `memory.db` for each of the last 7 days (`chat_backup_days` in `config.toml`, 0 turns it off), and the backups you make yourself. If `memory.db` is ever too damaged to open, Remedy keeps it aside and puts the newest good copy back. A chat or memory you delete stays in these copies until they are replaced |

On Windows, `~` is your user profile (`C:\Users\<you>`).  
The standard profile stores chats and memory in SQLite under your Windows account. Programs running as that user can read files that the account can access.

## Windows profile vault

With v2.1.19, you can enroll a Windows profile in the separate-identity vault. Keep your Windows sign-in and unlock Remedy with a separate vault passphrase. A dedicated Windows service account controls the live SQLite database, attachments, and turn logs through Windows file permissions. Encrypted exports cover these records and can be recovered into a fresh private directory.

Protected Studio uses a locally configured model. It can use scoped workspace tools, isolated scratch commands, public-page previews in Alongside, and read-only Google tools with the permissions you select. Vault enrollment requires a Windows administrator. The setup tools are installed in `vault-tools`. Quit Remedy before enrollment. The administrator verifies a recovered copy, then moves the old profile into a private holding directory before enabling the vault. The installed `remedy-vault backup` command exports sessions, memory, attachments, and turn logs. Keep the backup passphrase separately. An administrator can recover the archive into a fresh private directory and configure the service to use that profile. [Technical security guide](https://github.com/AhmiDarrow/RemedyAI/blob/master/docs/SECURITY.md#protected-studio-on-windows)

## What leaves your machine (30-second version)

| Leaves? | What | When |
|---------|------|------|
| **Yes → your LLM provider** | Chat text + **tool results** for that turn | Every cloud-model reply |
| **Yes → Google (if connected)** | Mail/calendar API traffic | When PA tools run |
| **Yes → messenger platforms** | Messages you enable | When channels are on |
| **Yes → public web** | Addresses and search queries | Browser navigation, web tools, or a public-page preview in Alongside |
| **Yes → GitHub** | Version check / update download | Update UI |
| **No Remedy cloud** | No multi-tenant Remedy mailbox or chat cloud | — |
| **Local only** | Credential storage and local model inference | Remedy uses credentials only with the corresponding service |

**Outbound chat sanitization:** before each provider HTTP call, Remedy **redacts secret-like strings/keys** and **caps oversized tool payloads**. This reduces accidental key leakage; it does **not** remove mail subjects or code you asked the agent to handle.

### Privacy mode (opt-in)

| Control | Where |
|---------|--------|
| **Privacy** chip | Bottom status bar (Simple **and** Advanced UI) |
| **Privacy** section | Settings (Simple + Advanced) |
| Also | Settings → Advanced → Security & power |

| Mode | Behavior |
|------|----------|
| **Off** (default) | Lightning path — secret scrub + normal tool caps. Best for capable coding. |
| **On** | Email / phone / SSN shapes redacted · shorter tool results (especially mail/page/computer) · still secret-safe |

API keys and OAuth tokens never leave as model input either way. Env override: `REMEDY_PRIVACY_MODE=1`.

## Personal assistant (Gmail / Calendar)

| Item | Where it goes |
|------|----------------|
| OAuth tokens | Encrypted locally using the platform credential store |
| Client secrets | Local credential storage |
| Mail/calendar **API** calls | This PC ↔ Google (official APIs) |
| Mail/calendar **content in chat** | Tool results you trigger → **chosen LLM provider** (snippets preferred) |
| Remedy cloud mailbox | **None** |

**Consent:** Select the Google permissions you want and open sign-in in your system browser. Protected Studio offers read-only Gmail and Calendar access. Disconnect clears the local tokens.

## Computer-use (Browser rail)

| Item | Where it goes |
|------|----------------|
| Page text / DOM actions | On this PC via desktop host (loopback) |
| Tool results to the model | May include page text → **LLM provider** for that turn |
| Password fields | Snapshot **does not** send password/OTP values (shows `[filled]`) |
| Prefer | DOM/UIA over screenshots; confirm form with snapshot before typing secrets |

## Simple / Advanced (UI)

| Control | Where | Meaning |
|---------|--------|---------|
| **Simple UI / Advanced UI** | Bottom status bar | How busy the **chrome** is (Memory, Skills, Think, …) |
| **Simple \| Advanced** | Settings header | How many **settings knobs** are listed |
| **Privacy** | Status bar + Settings | Always available — not buried in Advanced-only chrome |

## Design goal

**Maximum power for you on this PC** — shell, files, skills, full scope when you enable them.  
**Not a doorway for others** — no open LAN API by default, no website token theft, no untrusted skill packs until you Trust them.

## Safeguards against hidden instructions

Text in a web page, a file or a message can try to tell Remedy what to do. The safeguards that stop it from acting on that, the setting for each one, and what each does not cover are in [SECURITY.md](../SECURITY.md): shell commands in Auto, web fetches that could carry data out, whether your own chats ask before web searches and page reads, what messenger senders and other agents may read, and the request size limit. You change them in Settings → Security & power → Safeguards.

## Local API protection

- The local API requires a bearer token by default and refuses protected requests if token initialization fails. See [Providers & auth](03-providers-and-auth.md).
- Bound to **127.0.0.1** — not exposed to your LAN by default.  
- Token file is ACL-hardened (no “Everyone” write).  
- Desktop prefers OS/IPC token; browser WebUI uses loopback bootstrap only.  
- **Browser token bootstrap** (Settings → Security & power, or `http_bootstrap` / `REMEDY_HTTP_BOOTSTRAP`):  
  - The desktop sidecar disables automatic browser bootstrap by default. Open **WebUI** from the desktop to use a short-lived sign-in link.
  - A standalone `remedy serve` enables loopback bootstrap by default. A browser must be running as your OS user (Windows and Linux) or use the one-time link from `remedy serve` or `remedy open`. Use the one-time link on macOS.
  - Setting `REMEDY_HTTP_BOOTSTRAP=0` disables both paths. Protected Studio uses its own vault unlock.
- CORS `*` is **refused** while auth is on.  
- The local API (`remedy serve` / `:7400`) is loopback only. Non-loopback and wildcard binds are refused; `REMEDY_ALLOW_INSECURE_BIND` does not open `:7400`.  

## Grove Connect (phone remote, default off)

Grove Connect is a **second listener** on a chosen IPv4 you pick — **not** the
messenger gateway, and **not** `:7400`. The local API stays on loopback. The
computer-use poller and browser token bootstrap are refused on Connect. Pairing
uses a 60-second QR on this PC; the phone is a remote, not another Remedy.
Wildcard binds (`0.0.0.0` / `*` / `::`) are refused. An optional owner-run
relay (`remedy connect-relay`) copies framed bytes and cannot decrypt them.
See [RemedyConnect](29-remedy-connect.md).

## Web tools (`web_fetch` / `web_search`)

- **On by default** after install (`web_tools_enabled = true`). Turn off in Settings → Security & power if you want her offline.
- First run downloads **OpenSERP** (~10 MB) to `~/.remedy/bin` and runs it on `127.0.0.1` only. Until it is ready, search uses DuckDuckGo's no-JavaScript results page.
- **SSRF protection**: private/localhost/metadata hosts blocked for fetched pages; DNS is resolved once and the connection is **pinned** to a public IP (mitigates DNS rebinding). Redirects re-validated per hop. The managed OpenSERP is a separate loopback process, not a general private-host bypass.  

## WebUI vs quit (always-ready · **0.20.0+**)

| Action | Server | Notes |
|--------|--------|--------|
| **✕ / Alt+F4** | **Stays up** | Hides to tray by default, so continuity stays warm. Turn off **Settings → Always ready → Close window (✕) hides to tray** to make ✕ quit. |
| **Switch to WebUI** | **Stays up** | Opens `http://127.0.0.1:7400/` and hides desktop. |
| **Tray → Quit** | **Stops** | Full exit. Warning dialog unless you disabled it in Settings. |

Secrets stay under `~/.remedy/auth` (DPAPI-sealed tokens where applicable). Tools cannot
write into auth paths via shell or file tools (**0.20.0+** jail). `web_fetch` / `web_search`
block private and metadata targets (SSRF fail-closed).

## Access scope

Settings → **Access scope** limits where tools may operate:

| Scope | Meaning |
|-------|---------|
| **Project** (default when a folder is set) | Project folder **plus** Desktop / Documents / Downloads |
| **Home** | Full user home profile |
| **Full** | Broader user-machine access (opt-in) |
| **Untrusted** | Project root only (strict) |

**No project folder** (empty / `.`): tools use **full** access automatically so you are not jailed to the install directory. Settings shows a warning — pick a project folder for focused coding (narrower jail + clearer defaults).

Always prefer the narrowest scope that still works for your task.

## Approvals

High-impact tools (shell, file write/edit, skill scripts) use **approval mode**.  
**Power is never stripped for the owner** — only the default prompt surface changes:

| Mode | Behavior |
|------|----------|
| **Ask** (default, safe) | Banner: Approve / Deny for high-impact tools; soft-risk shell patterns are labeled |
| **Auto** | **Work until done** — no prompts on trusted scopes (project/home/full). Remedy runs shell/write/skills to finish. |
| **Full** | No write jail (auth secrets stay closed). Warns when a path would have been blocked. |

**Untrusted** access scope still always asks, even in Auto (downloaded folders).  
Hard wipe/privilege blocks (`check_dangerous_command`) still apply in every mode — those are safety rails, not “power stripped.”

Commands: `/approve`, `/deny` (when an id is shown). Status bar thumbs toggle Ask/Auto.

## Trust

Settings → **Security & power** → **Trust** is a second knob. Approvals is when
the write jail and prompt surface change. Trust is how many extra “are you
sure?” prompts you get inside that surface. **No profile waives mail or
payment.**

| Profile | Behavior |
|---------|----------|
| **Conservative** | Even Auto still asks before shell, files, and skills. Full stays Full. |
| **Balanced** (default) | Follows Approvals. |
| **Autonomous** | Skip in-project high-impact asks the same way Auto does, even if Approvals is Ask. |

Config key: `trust_profile` (`conservative` / `balanced` / `autonomous`).

## License (not a security control)

Remedy is open source under the **Apache License 2.0** (see repo `LICENSE`): free to use, modify, and redistribute, including commercially. There are no license keys. You are responsible for how you use Remedy, including sites and accounts you point it at.

## Skills security

- Imported skill zips are checked for **Zip Slip**, path escape, and **streamed size caps** (decompression bombs).  
- Quarantined skills **cannot** run until you **Trust** them in the Skills panel.  
- Prefer bundled / reviewed skills for production workflows.  

## Secrets hygiene

- Never paste long-lived keys into chat if you can use Settings.  
- `config.toml` should not contain raw API keys after modern saves.  
- Rotate provider keys if a machine is shared or compromised.  
- Full uninstall wipe removes `~/.remedy` when you choose **full wipe**.  
- In-app **Wipe persona** (Settings → You & Agent) forgets facts about you only — not chats, keys, or the app. Type **WIPE** to confirm.

## Plan vs Build

- **Plan mode** — explore and answer without applying project edits.  
- **Build mode** — tools may edit files / run commands (subject to approvals).  

Toggle from the status bar or **Ctrl+B**.

## Related

- [Providers & auth](03-providers-and-auth.md) · [Skills](07-skills.md) · [Updates & uninstall](08-updates-and-uninstall.md) · [RemedyConnect](29-remedy-connect.md)
