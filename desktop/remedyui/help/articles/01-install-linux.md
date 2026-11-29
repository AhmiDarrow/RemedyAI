# Install (Linux)

Remedy Desktop now runs on Linux (including WSLg) as well as Windows. Same partner, same `~/.remedy` home, same local API on `127.0.0.1:7400`.

## Requirements

- 64-bit Linux with a desktop session (GNOME, KDE, XFCE, or **WSL2 + WSLg**)
- A network connection for cloud chat or a local provider such as RMB or Ollama
- Packaged desktop **includes** the Go `remedy-runtime` local API (same as Windows).
  You do **not** need Python for the `.deb` or AppImage. Voice runs in the
  native `remedy-voice` helper; its speech models download on first use.

## Ways to run

| Path | Who it is for |
|------|----------------|
| **`.deb` / AppImage** | [GitHub Releases](https://github.com/AhmiDarrow/RemedyAI/releases/latest) — **v0.26.0+** |
| **No desktop (server, headless)** | Run `sh scripts/install.sh` from the repository. It downloads the Go `remedy-runtime` and Zig `remedy_core` for this OS from the `runtime-v<version>` GitHub release, verifies both against `remedy-native-SHA256SUMS.txt`, installs them for the current user (no root) and adds the `remedy` command. Run it again to update. |
| **Dev / source** | This repo: build the desktop with cargo in `desktop/remedyui` (see `desktop/remedyui/packaging/README.md`) |

### Packaged desktop (v0.26.0+)

1. Open [RemedyAI Releases](https://github.com/AhmiDarrow/RemedyAI/releases/latest).
2. Download either:
   - **`Remedy.Desktop_*_amd64.deb`** — Debian/Ubuntu: `sudo apt install ./Remedy.Desktop_*_amd64.deb`
   - **`Remedy.Desktop_*.AppImage`** — `chmod +x` then run it
3. Launch **Remedy Desktop** from the app menu (deb) or the AppImage.

The **`.deb`** asks apt for the same class of deps Windows bundles or assumes:
`libwebkit2gtk-4.1-0`, `libgtk-3-0`, `libayatana-appindicator3-1`, `librsvg2-2`,
`xdg-utils`, `libvulkan1`, `libgomp1`. `sudo apt install ./Remedy.Desktop_*_amd64.deb`
pulls them. Computer-use hands are **Recommends** (not hard Depends): `grim`,
`xdotool` or `ydotool`, `wmctrl`, and `scrot`. Install them so click/type/scroll
and region screenshots work:

```bash
sudo apt install grim xdotool wmctrl scrot
# Wayland extra: sudo apt install ydotool
```

The **AppImage** is more self-contained (media framework included);
you still need FUSE to run it (`libfuse2` / `libfuse2t64` on Ubuntu).

Choose **Settings → Models → Local models** if you want to install llama.cpp
and a GGUF for chat on this computer. Setup does not download a model.

If you enable ClaimIDX, Remedy verifies and installs it separately as a
private loopback helper. Setup is independent of ClaimIDX.

## WSLg (Windows host, Linux UI)

The Linux build talks to the **Windows work area** of the monitor the window is on (not a fake maximize that covers the taskbar). Close (✕) **minimizes to the Windows taskbar** — WSLg has no system tray. There is no “Start with Windows” toggle on Linux.

Do **not** launch a Windows `remedy.exe` via `/mnt/c` as the sidecar. The Linux app rejects PE/`.exe` shebangs so `:7400` actually binds.

## First launch

1. Start the app (or `remedy serve` + open the WebUI).
2. On a fresh desktop install without an active local model, complete **Traditional setup** or skip to Grove. See [First run](02-first-run.md).
3. Add a provider key during setup or later in **Settings → Models**. You can also connect an existing local provider or install a model for RMB.

Data stays in `~/.remedy` on the Linux filesystem. If you share a home with Windows (`/mnt/c/Users/…/.remedy`), Linux will **not** overwrite the Windows DPAPI token; it writes `local_api_token.posix` beside it.

## Where files live

| What | Typical path |
|------|----------------|
| User data | `~/.remedy/` |
| Config | `~/.remedy/config.toml` |
| Memory DB | `~/.remedy/memory.db` |
| Auth / keys | `~/.remedy/auth/` |
| Managed Claimidx | `~/.remedy/claimidx/` |

## See also

- [Install (Windows)](01-install-windows.md)
- [SETUP.md](../SETUP.md)
- [First run](02-first-run.md)
- [Troubleshooting](09-troubleshooting.md)
