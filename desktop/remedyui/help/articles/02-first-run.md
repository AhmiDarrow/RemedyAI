# First run & setup

The installer copies the app files and native helpers. On a fresh install
without an active local model, Remedy opens **Traditional setup**. You can
choose a provider, workspace, and name, or skip to Grove and make those choices
later. Setup does not download model weights. See [Setup details](../SETUP.md).

The CLI setup wizard is skipped when the desktop sidecar starts
(`--skip-setup`) so the API is always available for the UI. That marks
onboarding inherited and does not nag later.

## When setup appears

Setup opens when **any** of these is true:

- No `config.toml` yet
- `setup_completed = false`
- Config file is **corrupt / unreadable** (e.g. bad TOML after an older bug)
- Settings cannot load yet on a fresh install (setup still opens so you are not stuck)

After you finish or **Skip**, `setup_completed = true` is written and setup will not auto-show again. You can still say “let’s go over house rules again,” or run `/house-rules`. Existing installs get one pop-up after this update (Let's go / Not now) and are not asked again.

## Traditional setup (form)

The form walks you through the settings a fresh install needs. After you have
a working model, you can revisit [house rules](../HOUSE_RULES.md) from Grove.

### 1. Welcome

- Remedy greets you with a plain face. Once setup knows your name and hers, she gets a face of her own: its shape, eyes and color are drawn from the two of you and this install, and it gains detail the longer you work together. Ask her for a new face, or for the old one back.  
- **Use the recommended setup** sets up a workspace and your name without asking for cloud credentials. Chat needs a configured model.
- **More options** opens the full provider list (On this PC, Demo, Ollama, paid models, xAI, custom).  
- **Language** pick (default Auto — matches this computer). Change anytime in Settings → You & Agent.  
- **Skip for now** applies defaults and enters the Grove.  

### 2. Provider (More options)

| Choice | Notes |
|--------|--------|
| **On this PC** | Use a local model when one is available. See [RMB setup](20-rmb-local-agent.md). |
| **Demo** | Rate-limited free gateway. Switch later in Settings. |
| **Ollama** | No key if Ollama is running locally |
| OpenAI / Anthropic / Google / DeepSeek / Groq / Mistral / OpenRouter | Paste API key |
| **xAI (Grok)** | **Sign in with xAI** (OAuth) *or* console API key |
| **Custom** (Advanced) | OpenAI-compatible base URL |

- Model list follows the selected provider.  
- Local URLs (`127.0.0.1` / `localhost`) do not require a key.  
- You cannot proceed without a key (or xAI sign-in / On this PC / Ollama / Demo) unless you **Skip**.

### 3. Workspace

Optional default **project folder** — working directory for tools, shell, and `@file` search. Leave empty to use the current default later.

### 4. Persona & name

- **Your name** — what Remedy calls you (also in Settings later)  
- **Communication style** — Balanced, Warm, Candid, Efficient, Detailed, Playful  

### 5. On this PC

To install a local chat model, open **Settings → Models → Local models** after
setup. There you can install llama.cpp and choose a GGUF or use one you already
have. In-app voice uses the native `remedy-voice` helper and downloads speech
assets when needed.

ClaimIDX is an optional companion. If enabled, it uses a separate environment
under `~/.remedy/claimidx/` and listens on loopback. Public claim sharing is
off by default.

### 6. Ready

- Optional **Keep Remedy ready (Start with Windows)**  
- **Start Chatting** saves settings and closes the wizard  

**Always-ready after first run (0.20.0+):** the title-bar **✕** hides Remedy to the
**system tray** and keeps the local API running. Use **tray → Quit** for a full stop
(stops the server). Optional: **Start hidden in tray** (Settings) if you want only a
tray icon at login.

## Skip setup

**Skip** marks setup complete. If you have no working provider, explore Grove first and set one up under **Settings → Models** when you are ready.

## Error screen: Open setup

If the server fails or settings fail to load:

1. **Retry** — restarts / waits for the local API  
2. **Open setup** — opens the wizard and warms the API token  
3. **Open data folder** — jumps to user data for support  

## After setup

Open **Settings** from the Remedy menu or with **Ctrl+,**. Choose a category:

- **General** — names, language, voice, workspace, and appearance.
- **Models** — providers, API keys, and local models.
- **Connections** — devices, messengers, phone, and personal assistant accounts.
- **Privacy** — approvals, access, and information shared with your model.
- **System** — help, updates, and app preferences.

**Simple** shows everyday controls; **Advanced** reveals the full set within
each category. Search looks across all categories, including advanced settings.
Open a matching section to edit it. Switching categories keeps your unsaved
form entries; use **Save** at the bottom for settings that require it.
Persona deletion lives under **Privacy → Privacy**. Optional Sleev gateway
setup is in **Advanced → Models → Provider**; an enabled gateway remains
visible in Simple mode. Searching for **Sleev** also finds its controls.

Settings keeps everyday controls in the panel. Open a named dialog for
longer tasks such as theme palettes, fonts, provider visibility, model
downloads, engine tuning, and phone setup. The controls scroll while
**Done** stays visible. Use **Apply** inside controls with their own action,
or **Save** at the bottom of Settings for the main form. **Escape** closes
the dialog. Shared Settings drafts are kept when you close and reopen it.

The main bar has its own **Simple / Advanced** control. In Simple mode, choose
the current model to open the model picker. Advanced keeps the provider and
model selectors directly on the bar. Change the theme in **General → Appearance**.
Settings detail and main-bar detail are independent preferences.

- Empty chat shows starters and a pointer to `/help` and **F1**  
- You may be asked for your name if it was left blank  
- Secondary loads (models list) must not block the wizard  
- Remedy **stretches out** in the background: hardware (RAM / GPU), tools on
  PATH (`python`, `git`, `uv`, …), user folders (Desktop / Documents / …),
  and a few local doors (Ollama, ComfyUI, RMB). No disk crawl. The map lives
  in `~/.remedy/host/home.json` and injects as a **This home** line. `/whoami` shows it.

## Corrupt config recovery

Older builds could write root keys after TOML `[table]` sections, breaking parse. Current builds:

1. Detect unreadable config → treat as needs setup  
2. Write **scalars before tables** on every save  
3. Completing setup rewrites a healthy `config.toml`  

See [Troubleshooting](09-troubleshooting.md) if save still fails.

## Related

- [Providers & auth](03-providers-and-auth.md) · [Security & data](04-security-and-data.md)
