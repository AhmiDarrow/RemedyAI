# Security model and safeguards

This page says what Remedy protects, which settings control it, and what each protection does not cover. It is written so you can decide for yourself; nothing here is hidden behind a default.

Remedy runs on your PC with your account's rights. One risk is a **hidden instruction**: text in a web page, a file, an email or a message that tells the model to do something you did not ask for. Required approvals cover sensitive actions. The approval mode determines which routine actions can run automatically.

## Who counts as you

| Where a turn comes from | Treated as |
|---|---|
| The desktop app, the web UI on this PC, the command line | You |
| Your paired phone (Remedy Connect) | You. It reaches the PC through an encrypted, authenticated tunnel. |
| A messenger chat (Telegram, Signal and so on) | Outside, even when the sender is on that channel's allow list |
| Another agent (A2A and other interop protocols) | Outside |
| A routine or background job **you** had Remedy create | You |
| A routine or background job created because someone **outside** asked | Outside, for as long as it exists |

A turn from outside asks before every change, whatever the approval mode, never uses your standing approvals, cannot change settings or house rules, does not teach Remedy new skills, and stops after 200 model rounds.

## Approval modes

- **Ask**: changes wait for your yes.
- **Auto**: routine work inside your project runs without asking. The safeguards below still ask, and so does handing a mission to another coding agent (delegate), because that agent's own commands and web fetches are outside Remedy's checks.
- **Full**: routine actions run without asking. Owner checkpoints still apply.

In every mode, the owner must approve payments, credentials, sending mail or messages, sensitive settings, external helpers, and data-carrying web and connector tools. The card shows the request and the destination Remedy can identify. Browser controls can submit data that is already present in the page.

Approving **Just this once** covers the one call you were shown. An approval is tied to the whole request, not to the part that fits on the card.

## Safeguards and their settings

Each of these only ever adds a question. None of them lets through what the approval mode would have stopped. You change them in Settings → Security & power → Safeguards (desktop) or Settings → Advanced → Safeguards (web UI), or in `config.toml`. Remedy cannot change them by herself, and a paired phone cannot change them.

### Shell commands and external helpers

The Windows scratch sandbox runs Command Prompt commands without network or project access. Full mode authorizes routine host shell commands for owner turns within the configured access scope. Ask, Auto, and the Conservative trust profile still require approval for unsandboxed commands. Sensitive shell actions and external coding helpers require one-time approval. Built-in file editing in the selected project keeps its existing Ask and Auto behavior.

### Approval for web requests

An address or search query can send data even when it is short. Model-initiated web requests and browser actions that can submit text or page contents need one-time approval in every mode. This checkpoint takes priority over the legacy `web_fetch_guard` option. Web search goes to the configured search provider. Fetching this PC, the home network, and cloud metadata addresses is always refused.

`web_requests` (Settings → Safeguards) decides whether your own chats ask for web searches and page reads:

| Value | Without asking you |
|---|---|
| `ask` (default) | Nothing: every search and every page waits for your yes. |
| `search` | Web searches. Opening a page still asks. |
| `read` | Web searches and page reads. |

What it does not cover: a search query or page address can carry text out of the PC, and with `search` or `read` Remedy can send it without asking. Choose them only if that is fine with you. In Ask and Auto, a page address with room to carry data still asks under `web_fetch_guard`; Full waives that, as it does for the rest of `web_fetch_guard`. Browser typing, clicks on pages, connectors and the clipboard always ask. Turns from messengers, other agents, the phone and background work started from outside always ask, whatever this is set to.

### What people on your messenger allow lists may read: `messenger_tools`

| Value | Without asking you, they can have Remedy use |
|---|---|
| `safe` (default) | Only tools that show nothing of yours: web search and fetch, text helpers, her skills. |
| `all` | Every read-only tool: your files, memory, mail list, calendar, other conversations, clipboard, screen. |
| `none` | Nothing. Every tool call waits for you. |

It starts at `safe` so that nothing of yours is readable from a chat until you decide it should be. With `safe`, asking her from a messenger about your calendar, files or memory raises an approval on the PC. If you use a messenger to reach your own assistant and only you are on that channel's allow list, `all` is the convenient choice. Leave it at `safe` if anyone else is on an allow list.

### Whether a messenger chat joins the conversation on your PC: `messenger_join_desktop`

Off by default. Each allowed sender gets a separate conversation. An existing link to a desktop conversation stops receiving replies from that conversation when joining is off. Turn joining on in Settings → Advanced → Messengers only for a private messenger you use yourself. While it is on, an allowed sender can join your open desktop conversation, and its replies can be sent to that chat.

### What other agents may read: `peer_tools`

Same three values. The default is `safe`. It also applies to routines and background jobs that were created because someone outside asked.

What these two do not cover: whatever is allowed comes back in the reply to the sender. `all` means the sender can ask for anything Remedy can read.

### Connectors: `approval` on each connector

A connector (an MCP server you add in Settings → Connections → Connectors)
acts as you on an outside service, with whatever its token allows.

| Value | What happens in Auto mode |
|---|---|
| `ask` (default) | Connector tools require explicit approval. |
| `auto` | Routine connector actions follow the current approval mode. |

Model-initiated connector calls also pass the one-time data-sharing checkpoint in every mode. The connector's approval option cannot waive that checkpoint.

What does not depend on the setting:

- A turn that came from outside (a messenger contact, another bot, a hive daughter) cannot use a connector at all.
- Remedy has no tool that adds a connector, changes one or reads a token. Only you can, in Settings or `config.toml`.
- The token is in the secret store, never in `config.toml`, and is never shown back.
- A URL connector must be `https` (plain `http` only to this computer).

What it does not cover:

- A connector is code or a service you chose to trust. A command connector runs on your computer with your account's rights; nothing sandboxes it.
- What a connector returns is content from outside. It is labelled that way for the model, but a page or an issue body can still contain text written to steer it. This is the same limit as web pages.
- A connector's own description of a tool ("read only") is the server's word. Remedy treats every connector tool as one that can change things.

### Largest request to the local API: `api_max_body_mb`

Default `128`. A request that says it is larger is refused with HTTP 413; one that does not say is cut off at the limit. `0` removes the limit. File uploads follow the same setting: the largest file is what fits in one request (about three quarters of it, since uploads travel as base64).

### Outside servers for reaching the PC from mobile data: `connect_rdv_brokers`, `connect_stun_servers`

Both only matter once you turn on rendezvous (`connect_rdv_enabled`) or hole punching (`connect_iroh_punch`); both are off by default, and then pairing contacts no third party.

- `connect_rdv_brokers`: the MQTT brokers that pass the encrypted meeting message between phone and PC, as `host:port;host:port`. Empty uses the public brokers (`broker.emqx.io`, `broker.hivemq.com`, `test.mosquitto.org`). A broker you run yourself keeps even the meeting off other people's machines. The brokers see that a meeting happens, never its contents.
- `connect_stun_servers`: the servers asked for this PC's public address, as `host:port;host:port`. Empty uses Google's and Cloudflare's; `none` asks no one, and the reachability check then relies on what your router reports and on IPv6.

Neither can be changed from the phone or by Remedy's own tools: like opening the PC to the internet, it is decided at the PC.

### Your hooks: `[[hooks]]` in config.toml

Hooks are commands you write that run before or after Remedy's tool calls, with no approval prompt: that is their point (a formatter after every file edit, a check that can stop a risky command). They run through the same authorized process path as Remedy's own shell commands, in the project folder.

Only you set them. Remedy's settings tools cannot change `hooks`, and the phone cannot either. Her file tools are confined to the project folder in the default scope, so writing `~/.remedy/config.toml` takes the access you would have to grant for any other lasting change (full scope, or a shell command you approve). Read a hook before you add it, as you would a script.

### How tools are offered: `tool_surface`

`scripts` (tool scripts, the default) lets Remedy write short JavaScript scripts that call her tools, through her `run` tool; `direct` offers one tool per action. A script runs inside the runtime in an interpreter with no file, network or process access of its own: it can only call Remedy's tools, and every call goes through the same approval mode, safeguards, hooks and project jail as a direct call. Declining a call stops the script; Stop ends it at once.

A script cannot edit files, run shell commands, start background jobs or hand work off: those stay direct tool calls, so every change is a step you can see on its own. Scripts may read, list and search files.

Limits:
- **Your own chats:** a script that keeps calling tools has no time limit. A script that computes for 2 minutes without calling a tool (a loop that never ends) is stopped and Remedy is told why; change it with `tool_scripts_compute_seconds` in config.toml (0 = never stop, then only Stop ends it).
- **Saved state:** `state`, the notes a script keeps between scripts, is saved in the chat's own folder under Remedy's home (`sessions/<chat>/script_state.json`, readable only by you) and deleted with the chat, together with its turn logs.
- **Turns from outside your own chat** (a messenger contact, another agent, a hive helper): these already stop after a set number of steps. Calls made inside scripts count toward that limit, and one script may run for at most 10 minutes, since nobody is there to press Stop.
- **Memory:** a script shares the runtime's memory. The runtime stops a script if this PC runs nearly out of memory (under 5% free) while the script is the one growing.
- **What's recorded:** every call a script makes is in the turn log; the chat folds them into the script's card as a count, and the conversation keeps only the script and its result.
- **Concurrency:** calls that only read run side by side, up to the parallel-tool limit (`REMEDY_MAX_PARALLEL_TOOLS`, 32 by default). A call that changes something waits for every other call in the script and runs alone, in the order the script made it.

## Protections with no off switch

- **Remedy's own secrets** (`.remedy/auth`): file tools never open them and searches never walk into them, including when your project folder is your home folder, in full access scope, and through Windows short names and alternate spellings.
- **Other assistant profiles**: Remedy's built-in file tools skip account-level Codex and Claude profiles, including custom locations configured with `CODEX_HOME` or `CLAUDE_CONFIG_DIR`. To share a chat, choose a text or Markdown export with **Import Session**. Shell commands and external programs still run with their own operating-system permissions.
- **Local profile data**: Built-in file tools block the internal databases, their SQLite sidecars, backups, attachments, saved turn logs and memory state. Use the conversation, memory, or explicit export controls to work with that data.
- **The local API** listens on `127.0.0.1` only, requires a token by default, and refuses protected requests if token initialization fails. It also refuses token requests from other web sites. The RemedyUI desktop checks it is talking to Remedy's own runtime before sending the token; the Tauri desktop does not make that check yet, so a program that takes the API port before Remedy starts could receive the token from it.
- **Phone**: a new phone can be paired only from this PC or the home network. Removing a phone cuts it off on every path. A phone cannot change the model address, approval mode, access scope, project folder or the safeguards.
- **Downloads Remedy makes herself** (voice and listening models) are checked against pinned checksums.

## Known limits

We would rather you read these here than find them out.

- **Windows scratch sandbox.** A command with `sandbox: true` runs in a fresh AppContainer with its own scratch directory and no network capability. Workspace files remain outside the container. Full mode authorizes routine host shell commands from the owner. External coding helpers still require one-time approval. Host commands still run as your user and can reach what that account can reach.
- **Full mode permits routine actions automatically.** A hidden instruction can still steer local actions that fall outside the required owner checkpoints.
- **Ordinary reads can happen without a prompt.** In your own turns, Remedy may read project files automatically. Outbound browser, web and connector actions that could disclose their contents still need one-time approval. Model providers receive the context needed to answer your request.
- **Other programs running as you** can read the standard profile with your account's file permissions. The native runtime stores standard chats and memory in unencrypted SQLite. The legacy `memory_encrypt` option does not encrypt them. On Windows the optional profile vault uses a separate service identity and independent unlock.
- **A messenger sender, once you set `messenger_tools` to `all`,** can read whatever Remedy can.

## Encrypted database backups

Run `remedy memory backup` for a passphrase-protected snapshot of saved chats and memory. It uses SQLite's online backup API and writes encrypted output without a plaintext staging file. The snapshot is held in memory while it is encrypted, so it may use up to half of the memory this PC has free; a larger database asks you to free some memory first. Restoring streams straight to the new file and has no size limit. Attachments and other profile files live separately.

Run `remedy memory recover <backup.db.age> <new.db>` to recover to a new plaintext SQLite file. Recovery authenticates the backup, checks SQLite integrity in a private staging file, and publishes the verified copy atomically. Choose a fresh filename with no existing database or SQLite sidecars. Keep the passphrase separately from the backup. For existing scripts that explicitly need the legacy format, `remedy memory backup --plaintext` writes an unencrypted snapshot.

For a backup that also includes uploaded attachments, turn logs and their image files, stop Remedy and any other process writing to its profile. Run `remedy memory backup-profile <archive.age>`. The archive includes chats and memory from `memory.db`, including committed WAL transactions, plus legacy Eternal memory, facts and partner-state files where present. It excludes configuration, credentials and other profile files. Keep any separate memory encryption keys available through their existing recovery process.

Run `remedy memory recover-profile <archive.age> <new-directory>` from the account that should own the recovered files. Choose a fresh directory on a filesystem that supports private permissions and atomic directory publication. Recovery uses the archive passphrase to authenticate the full archive and checks the database before making the directory available. The restored files are usable data in that account's filesystem.

### Protected Studio on Windows

The registered Windows account opens Studio through the separate vault unlock. The vault service can run turns against a separately configured loopback HTTPS model with a pinned certificate. The calculator and protected memory search run within the service's limited tool set. You can enable host tools for an individual turn. Ask mode shows the arguments and waits for approval before each action. Sending in Full mode approves the listed host tools for that turn, including follow-up tool calls. A host-tool turn uses the current request and its own tool results to select actions. The Windows desktop runs the approved action as the signed-in, non-elevated user. The vault service saves the result with the protected turn.

Protected Studio can read, write, edit, and search files in a chosen workspace. Workspace reads apply the shared credential and private-profile checks and verify the opened file’s location before returning text. It can check Git status and run short commands in a Windows AppContainer with no project or network access. Alongside renders public pages as text without starting a browser profile. Protected Studio can also open an HTTPS address in the system browser and read a public GitHub issue. A browser visit or GitHub lookup can reveal its request to that service. The model can see the approved tool result during the turn. Protected Studio can connect read-only Gmail and Google Calendar through the system browser. Choose the account permissions in the Google panel. The service uses the vault profile’s secure credential store, and replies can save connector results in the protected turn history.

The live profile uses SQLite and turn files under the dedicated Windows service identity and its directory permissions. The archive export is encrypted separately. Protected Studio uses its configured local model without consulting the ordinary provider settings or credentials.

### Windows profile enrollment and recovery

Enrollment uses an elevated operator and a dedicated `NT SERVICE\RemedyVault` service. Keep the desktop on your existing Windows sign-in. Use a private profile directory owned by Administrators or SYSTEM, with the service identity granted access. Place the service executable and TLS materials in administrator-controlled paths. Start the service against a restored copy of the standard profile and enroll its independent unlock passphrase before cutover.

Quit Remedy and stop writes to the standard profile. The installed `vault-tools/activate-vault.ps1` takes the signed-in user’s SID, the legacy and holding-directory paths, the running service’s registered loopback HTTPS origin and certificate, both executable paths, and both passphrases as PowerShell secure strings. It verifies an encrypted backup and compares the restored data before registering the new profile. Keep the retained encrypted archive and backup passphrase available.

The installed `remedy-vault backup <https-origin> <trusted-cert> <archive.age>` accepts the vault unlock and backup passphrases on standard input, on separate lines. Keep them out of the command line and shell history. Recover with `remedy memory recover-profile <archive.age> <new-directory>` under the Windows account that will own the recovered data. Recovery writes usable SQLite and profile files, so choose a fresh administrator-controlled location. An administrator can verify recovery and re-enroll the service against that private copy. The archive excludes credentials and service registration.

## Reporting a problem

Open an issue on the repository. For something that should not be public yet, say only that you have a security report and ask the maintainer for a private way to send it.
