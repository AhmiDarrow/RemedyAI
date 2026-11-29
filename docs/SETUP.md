# Install and first-run setup

The Windows NSIS, Linux `.deb` and AppImage, and macOS installers include Remedy
Desktop, the Go runtime, and the native helpers. You can complete setup without
downloading a model. Updates preserve your existing setup.

## Set up a fresh install

1. Launch Remedy Desktop. When the local runtime is ready, Remedy opens
   **Traditional setup** on a fresh install without an active local model.
2. Choose the recommended path to enter a workspace and name, or open **More
   options** to connect a provider. You can also **Skip** and explore Grove.
3. To start chatting, connect a cloud provider, choose an existing local
   provider, or open **Settings → Models → Local models** to install llama.cpp
   and select a GGUF for RMB. Model files are downloaded when you choose them.

API keys go to the secure store when you save them. The setup draft holds
ordinary form entries. A working model lets you revisit
[house rules](HOUSE_RULES.md) by asking in Grove or running `/house-rules`.
House rules cover tone, privacy, how proactive Remedy should be, and when to
ask before acting.

The in-app voice uses the native speech helper and downloads speech assets
when needed. Optional local image descriptions use a compatible RMB model and
its matching projector. For exact text, use the source file, browser content,
or application accessibility text when available.

## Settings and updates

The default language follows the computer. Change it under **Settings →
General → You & Agent**. Use **Settings → Models** to change providers.
Use **Check for updates** in Remedy or download a build from the release page.
See [Updates & uninstall](manual/08-updates-and-uninstall.md).

If Remedy cannot start the runtime or read settings, use **Retry**,
**Open setup**, or **Open data folder** on the error screen. See
[Troubleshooting](manual/09-troubleshooting.md).

## CLI

`remedy setup` runs the terminal wizard. `remedy setup --quick` applies the
defaults without prompts. The desktop starts its runtime with terminal setup
skipped so it can open the graphical wizard.

## Files

| Path | Role |
|------|------|
| App install | Platform-specific files and native helpers |
| `~/.remedy/config.toml` | Live settings, including `setup_completed` |
| `~/.remedy/setup_session.json` | Setup draft |
| `~/.remedy/house_rules.toml` | Confirmed house rules |
| `~/.remedy/auth/` | Secure store for API keys |
| `~/.remedy/rmb/models/` | GGUFs downloaded through Local models |

## Related

- [Install on Windows](manual/01-install-windows.md)
- [Install on Linux](manual/01-install-linux.md)
- [First run](manual/02-first-run.md)
- [RMB local agent](manual/20-rmb-local-agent.md)
- [Exact text and image descriptions](manual/14-visual-decoder.md)
