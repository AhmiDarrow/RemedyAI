# Install (Windows)

## Requirements

- Windows 10/11 **x64**
- A cloud provider connection or a local model such as RMB or Ollama for chat
- Additional disk space if you choose to install a local model
- No Python required. Voice runs in the native `remedy-voice` helper; its
  speech models download on first use.

## Download

1. Open [RemedyAI Releases](https://github.com/AhmiDarrow/RemedyAI/releases/latest).
2. Download the **`Remedy.Desktop_*_x64-setup.exe`** installer (not source zips).
3. Prefer the latest signed **Remedy.Desktop_*** release (see What’s new for the current version).

> **SmartScreen / Windows Security**  
> Solo builds may not be Authenticode-signed yet. If Windows says **Unknown publisher**, use **More info → Run anyway**.  
> Rarely, Defender’s ML may mislabel a **new** install (generic “trojan” names, or **Execution.A!ml** on a first launch). That is a **false positive** — download **only** from this GitHub repo’s Releases, then **Protection history → Allow on this device** if needed. **0.23.2+** names the UI `Remedy Desktop.exe` (not generic `app.exe`). In-app updates are **minisign**-verified.

## Install steps

1. Run the setup `.exe`.
2. Choose the install location (default is under your user Local App Data).
3. On the **finish page**:
   - Optional: create a desktop shortcut
   - Optional: **Run Remedy Desktop** (recommended on first install)
4. Interactive installs **do not** auto-launch before that finish page (so you can choose).

Silent/passive/update installs may relaunch automatically.

## Without the desktop app (optional)

```powershell
.\scripts\install.ps1
remedy serve
```

Run the script from a clone of the repository. It downloads
`remedy-runtime.exe` plus `remedy_core.dll` from this version's
`runtime-v<version>` GitHub release, verifies them against
`remedy-native-SHA256SUMS.txt`, and installs them for the current user. Prefer
the Desktop installer above if you want a Start Menu app; it already includes
both binaries.


## Where files live

| What | Typical path |
|------|----------------|
| App install | `%LOCALAPPDATA%\Remedy Desktop\` |
| Main EXE | `%LOCALAPPDATA%\Remedy Desktop\Remedy Desktop.exe` |
| Local API | `remedy-runtime.exe` next to the main app (`127.0.0.1:7400`) |
| User data | `%USERPROFILE%\.remedy\` |
| Config | `%USERPROFILE%\.remedy\config.toml` |
| Memory DB | `%USERPROFILE%\.remedy\memory.db` |
| Auth / keys | `%USERPROFILE%\.remedy\auth\` |
| Managed Claimidx | `%USERPROFILE%\.remedy\claimidx\` |
| Desktop prefs | `%USERPROFILE%\.remedy\desktop.json` (and app data under `com.remedy.desktop` if present) |

## First launch

1. Splash screen waits for the local API (`http://127.0.0.1:7400`).
2. On a fresh install without an active local model, complete **Traditional setup** or skip to Grove. See [First run](02-first-run.md).
3. Configure a cloud provider, connect an existing local provider, or install an optional GGUF from **Settings → Models → Local models**.

If you enable ClaimIDX, Remedy verifies and installs it separately as a
private loopback helper. Setup is independent of ClaimIDX.

## Always-ready (optional)

In setup finish or **Settings**:

- **Start with Windows** uses a **Startup folder** shortcut only (not the registry Run key).
- Tray: Show, Settings, Updates, About, Quit.
- Close-to-tray keeps the local server warm.

## Verify install

- Start Menu → **Remedy Desktop**
- Status bar shows connection / model once the server is up
- **F1** opens this Help wiki
- `~/.remedy` exists after first successful start

## Related

- [First run](02-first-run) · [Updates & uninstall](08-updates-and-uninstall) · [Troubleshooting](09-troubleshooting)
