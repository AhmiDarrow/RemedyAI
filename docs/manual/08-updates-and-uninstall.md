# Updates & uninstall

## Check for updates

Check for updates in Remedy or download one from [GitHub Releases](https://github.com/AhmiDarrow/RemedyAI/releases). `update_check = auto` enables automatic checks. Choose `ask` for manual checks from the logo menu, Settings, or the tray.

| Where | Action |
|-------|--------|
| **On launch** | One automatic check after the local server is ready (silent unless an update exists); skipped when `update_check = ask` |
| Logo menu | **Check for updates…** |
| Settings → About | **Check for Updates** |
| Tray | Updates entry |
| Status bar | **Update** badge when available |
| Background | Re-checks about every **30 minutes** while the app is open |

The updater reads `latest.json` on the project’s GitHub release and verifies the downloaded installer or application archive against its **minisign** signature. Staged desktop updates are checked again at install time. Rollback uses the saved signature from a previous update.

**Installer filename on the release:** `Remedy.Desktop_{version}_x64-setup.exe`
(dots where the product name has spaces — e.g. `Remedy.Desktop_0.14.4_x64-setup.exe`).
That name must match the URL inside `latest.json` exactly.

## Switch to WebUI (not an uninstall)

Logo menu / status bar **WebUI** / Settings → **Switch to WebUI**:

1. Desktop window hides to the **tray** (server keeps running).  
2. Remedy opens the browser using a short-lived sign-in link to the same local profile and sessions.
3. Tray → **Show Remedy** returns to the desktop shell.  

**Windows title-bar ✕** hides to the tray (server stays up). Full **Quit** from
the tray (or app menu) stops the server — the WebUI will stop working.

**Linux / WSLg ✕** minimizes to the taskbar (there is no tray). Quit from the
app menu or the quit dialog. In-app Update on Linux replaces an **AppImage**
install (minisign-verified). A `.deb` install cannot replace itself without
sudo — the update screen gives you the GitHub download URL instead.

## Install an update

Two-stage progress (by design):

1. **In-app** update screen shows **download** progress only.  
2. When download finishes, **Remedy closes** (that screen closes with it).  
3. A **new** **Remedy Install Progress** popup appears for silent install + relaunch  
   (so you are not left on a blank desktop after the app exits).  
   The host is a hidden PowerShell process — you should **not** see black CMD windows.  
4. Update-mode uninstall keeps your **user data** (`/UPDATE` path).  
5. App **relaunches once** when the pipeline succeeds (the installer does **not** also
   auto-start - that used to open two Remedy windows); the install popup closes.  

If download fails, use the release page manually:  
https://github.com/AhmiDarrow/RemedyAI/releases

## What updates preserve

| Kept | Removed / replaced |
|------|---------------------|
| `~/.remedy` config, memory, skills, auth | Old app binaries under install dir |
| Your provider settings | Previous EXE/sidecar versions |

Silent updates keep user data. A Windows profile registered for the separate vault continues to use its service-owned files and independent unlock.

## Uninstall

1. Windows **Apps & features** → Remedy Desktop → Uninstall  
   *or* the uninstaller from the install folder.  
2. Interactive uninstall shows **data options**:

| Option | Effect |
|--------|--------|
| Keep all (default on cancel/error) | Remove app only |
| Remove config | Deletes config, desktop preferences, auth, and legacy image models in `~/.remedy/vision`. Optional RMB model files are kept. |
| Remove skills | Deletes user skills tree |
| Full wipe | Removes the entire `~/.remedy` folder, including managed RMB models, memory, and sessions, plus related app data |

Uninstall stops managed model processes before removing model files so their weights are released.

3. Cancel aborts uninstall.  
4. Dialog/script errors **soft-fail**: app still uninstalls, data kept.

## After uninstall

- Reinstalling without wipe restores a clean app against existing `~/.remedy`.  
- On a standard profile, full wipe followed by reinstall starts Setup again. A registered Windows vault keeps its own service files and registration. An administrator manages vault recovery or removal.

## Defender / Startup notes

- Autostart uses **Startup folder** shortcuts only (not registry Run).  
- Older builds that wrote Run keys are cleaned on install.  
- See [Troubleshooting](09-troubleshooting.md) if Defender flagged a legacy build.

## Related

- [Install](01-install-windows.md) · [Security & data](04-security-and-data.md) · [What’s new](13-whats-new.md)
