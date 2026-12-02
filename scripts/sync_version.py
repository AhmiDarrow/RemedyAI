"""Version synchronization script for Remedy AI.

Updates version numbers consistently across all package manifests:
- pyproject.toml          (Python package)
- desktop/package.json    (Node frontend)
- desktop/src-tauri/tauri.conf.json  (Tauri app)
- desktop/src-tauri/Cargo.toml, desktop/remedyui/Cargo.toml, connect/app/Cargo.toml

Usage:
    python scripts/sync_version.py          # check current version
    python scripts/sync_version.py 0.9.1    # bump to specific version
    python scripts/sync_version.py patch    # bump patch version
    python scripts/sync_version.py minor    # bump minor version
    python scripts/sync_version.py major    # bump major version
"""

from __future__ import annotations

import json
import re
import sys
from datetime import UTC
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

PATHS = {
    "pyproject": ROOT / "pyproject.toml",
    "package": ROOT / "desktop" / "package.json",
    "package_lock": ROOT / "desktop" / "package-lock.json",
    "tauri": ROOT / "desktop" / "src-tauri" / "tauri.conf.json",
    "cargo": ROOT / "desktop" / "src-tauri" / "Cargo.toml",
    "cargo_lock": ROOT / "desktop" / "src-tauri" / "Cargo.lock",
    "latest_json": ROOT / "scripts" / "latest.json",
    "remedyui_latest_json": ROOT / "desktop" / "remedyui" / "packaging" / "latest.json",
    "cargo_remedyui": ROOT / "desktop" / "remedyui" / "Cargo.toml",
    "cargo_connect": ROOT / "connect" / "app" / "Cargo.toml",
    "go_api_version": ROOT / "native" / "go" / "httpapi" / "api.go",
}
LOCK_PACKAGES = {
    PATHS["cargo_lock"]: ("app",),
    PATHS["cargo_remedyui"].with_name("Cargo.lock"): ("remedy-desktop",),
    PATHS["cargo_connect"].with_name("Cargo.lock"): ("remedy-connect", "remedy-desktop"),
}


def _lock_version_pattern(package: str) -> str:
    return rf'(?m)^(name = "{re.escape(package)}"\nversion = ")([^"\n]+)(")'

def _pyproject_version() -> str:
    text = PATHS["pyproject"].read_text(encoding="utf-8")
    m = re.search(r'^version\s*=\s*"([^"]+)"', text, re.MULTILINE)
    return m.group(1) if m else "0.0.0"


def _bump_pyproject(ver: str) -> None:
    text = PATHS["pyproject"].read_text(encoding="utf-8")
    text = re.sub(r'^(version\s*=\s*)"[^"]*"', rf'\1"{ver}"', text, flags=re.MULTILINE)
    PATHS["pyproject"].write_text(text, encoding="utf-8")


def _bump_package_json(ver: str) -> None:
    data = json.loads(PATHS["package"].read_text(encoding="utf-8"))
    data["version"] = ver
    PATHS["package"].write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")


def _bump_package_lock(ver: str) -> None:
    """Keep package-lock.json root version aligned with package.json."""
    path = PATHS["package_lock"]
    if not path.exists():
        return
    data = json.loads(path.read_text(encoding="utf-8"))
    data["version"] = ver
    packages = data.get("packages")
    if isinstance(packages, dict) and "" in packages and isinstance(packages[""], dict):
        packages[""]["version"] = ver
    path.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")


def _bump_cargo_locks(ver: str) -> None:
    for path, packages in LOCK_PACKAGES.items():
        text = path.read_text(encoding="utf-8")
        for package in packages:
            text, count = re.subn(_lock_version_pattern(package), rf'\g<1>{ver}\g<3>', text)
            if count != 1:
                raise SystemExit(f"Expected one {package!r} package in {path}")
        path.write_text(text, encoding="utf-8")


def _bump_tauri_conf(ver: str) -> None:
    text = PATHS["tauri"].read_text(encoding="utf-8")
    text = re.sub(r'"version":\s*"[^"]*"', f'"version": "{ver}"', text, count=1)
    PATHS["tauri"].write_text(text, encoding="utf-8")


def _bump_cargo_toml(ver: str) -> None:
    for key in ("cargo", "cargo_remedyui", "cargo_connect"):
        if not PATHS[key].exists():
            continue
        text = PATHS[key].read_text(encoding="utf-8")
        # Only the package version line under [package]
        text = re.sub(
            r'(?m)^(version\s*=\s*)"[^"]*"',
            rf'\1"{ver}"',
            text,
            count=1,
        )
        PATHS[key].write_text(text, encoding="utf-8")


def _bump_latest_json(path: Path, ver: str) -> None:
    from datetime import datetime

    data = json.loads(path.read_text(encoding="utf-8"))
    old_raw = str(data.get("version", "")).lstrip("v")
    data["version"] = f"v{ver}"
    data["notes"] = f"Remedy Desktop v{ver} — Windows installer, Linux AppImage, and macOS app"
    data["pub_date"] = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")

    # Prefer rewriting known GitHub release URL shape so notes/URL/version stay aligned.
    # Real NSIS assets use dots for spaces: "Remedy Desktop" → "Remedy.Desktop_…".
    platforms = data.setdefault("platforms", {})
    if "windows-x86_64" not in platforms:
        platforms["windows-x86_64"] = {"signature": "", "url": ""}
    if "linux-x86_64" not in platforms:
        platforms["linux-x86_64"] = {"signature": "", "url": ""}
    if "darwin-aarch64" not in platforms:
        platforms["darwin-aarch64"] = {"signature": "", "url": ""}
    if "darwin-x86_64" not in platforms:
        platforms["darwin-x86_64"] = {"signature": "", "url": ""}

    def _asset_url(name: str) -> str:
        key = str(name)
        if key.startswith("linux"):
            asset = f"Remedy.Desktop_{ver}_amd64.AppImage"
        elif key.startswith("darwin-aarch64") or key in {"darwin-arm64", "darwin-aarch-64"}:
            asset = f"Remedy.Desktop_{ver}_aarch64.app.tar.gz"
        elif key.startswith("darwin"):
            asset = f"Remedy.Desktop_{ver}_x64.app.tar.gz"
        else:
            asset = f"Remedy.Desktop_{ver}_x64-setup.exe"
        # macOS updater tarballs live on the runtime-v<ver> companion release;
        # the installers the updater also uses stay on the main v<ver> release.
        tag = f"runtime-v{ver}" if key.startswith("darwin") else f"v{ver}"
        return f"https://github.com/AhmiDarrow/RemedyAI/releases/download/{tag}/{asset}"

    version_changed = bool(old_raw and old_raw != ver)
    for name, plat in platforms.items():
        plat["url"] = _asset_url(name)
        # Signature is per-installer file. Clear when version changes OR when the
        # trusted comment / URL still mentions a different version (stale).
        sig = str(plat.get("signature") or "")
        stale_sig = bool(sig) and (
            version_changed
            or (old_raw and old_raw in sig and old_raw != ver)
            or (f"_{ver}_" not in sig and ver not in sig and bool(sig))
        )
        # Heuristic: if signature blob mentions another setup version, drop it.
        if sig:
            m = re.search(r"(\d+\.\d+\.\d+)_(?:x64-setup|amd64|aarch64|x64)", sig)
            if m and m.group(1) != ver:
                stale_sig = True
        if stale_sig or version_changed:
            plat["signature"] = ""
        else:
            plat.setdefault("signature", "")

    path.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")


_SEMVER = re.compile(r"^\d+\.\d+\.\d+$")


# The owner's manual names the build it describes; the docs test and the
# in-app help check it against pyproject.
MANUAL_VERSION_LINES = (
    (ROOT / "docs" / "manual" / "00-overview.md", r"(\*\*This build\*\* \| \*\*v)[^*]+(\*\*)"),
    (ROOT / "docs" / "manual" / "13-whats-new.md", r"(This build is \*\*v)[^*]+(\*\*\.)"),
)


def _manual_versions() -> list[tuple[str, str]]:
    rows = []
    for path, pattern in MANUAL_VERSION_LINES:
        m = re.search(pattern.replace("[^*]+", "([^*]+)", 1), path.read_text(encoding="utf-8")) if path.exists() else None
        rows.append((f"manual {path.name}", m.group(2) if m else "?"))
    return rows


def _bump_manual(ver: str) -> None:
    for path, pattern in MANUAL_VERSION_LINES:
        if not path.exists():
            continue
        text = path.read_text(encoding="utf-8")
        new, count = re.subn(pattern, lambda m: f"{m.group(1)}{ver}{m.group(2)}", text, count=1)
        if count != 1:
            raise SystemExit(f"Expected the build version line in {path}")
        path.write_text(new, encoding="utf-8", newline="")


def _bump_version(current: str, target: str) -> str:
    if target in ("-h", "--help", "help"):
        print(__doc__.strip(), file=sys.stderr)
        raise SystemExit(0)
    if target in ("patch", "minor", "major"):
        parts = [int(x) for x in current.split(".")]
        if target == "major":
            parts = [parts[0] + 1, 0, 0]
        elif target == "minor":
            parts = [parts[0], parts[1] + 1, 0]
        else:
            parts = [parts[0], parts[1], parts[2] + 1]
        return ".".join(str(p) for p in parts)
    if not _SEMVER.match(target):
        raise SystemExit(
            f"Invalid version {target!r}. Use X.Y.Z, or patch|minor|major."
        )
    return target


def _check_aligned(expected: str) -> int:
    """Print all version surfaces; return 0 if aligned, 1 if mismatch."""
    rows: list[tuple[str, str]] = []
    rows.append(("pyproject.toml", expected))

    pkg = json.loads(PATHS["package"].read_text(encoding="utf-8"))
    rows.append(("package.json", str(pkg.get("version", "?"))))

    if PATHS["package_lock"].exists():
        lock = json.loads(PATHS["package_lock"].read_text(encoding="utf-8"))
        rows.append(("package-lock.json", str(lock.get("version", "?"))))

    taur = PATHS["tauri"].read_text(encoding="utf-8")
    m = re.search(r'"version":\s*"([^"]*)"', taur)
    rows.append(("tauri.conf.json", m.group(1) if m else "?"))

    if PATHS["cargo"].exists():
        cargo = PATHS["cargo"].read_text(encoding="utf-8")
        cm = re.search(r'(?m)^version\s*=\s*"([^"]*)"', cargo)
        rows.append(("Cargo.toml", cm.group(1) if cm else "?"))

    for path, packages in LOCK_PACKAGES.items():
        lock = path.read_text(encoding="utf-8") if path.is_file() else ""
        for package in packages:
            versions = re.findall(_lock_version_pattern(package), lock)
            rows.append((f"{path.relative_to(ROOT)} ({package})", versions[0][1] if len(versions) == 1 else "?"))

    for key in ("latest_json", "remedyui_latest_json"):
        path = PATHS[key]
        latest = json.loads(path.read_text(encoding="utf-8"))
        lv = str(latest.get("version", "?")).lstrip("v")
        rows.append((str(path.relative_to(ROOT)), lv))
        # Installer asset naming: Remedy.Desktop_* (not Remedy_Desktop_*)
        for plat in (latest.get("platforms") or {}).values():
            url = str(plat.get("url") or "")
            if url and "Remedy_Desktop_" in url and "Remedy.Desktop_" not in url:
                rows.append(("latest.json URL shape", "BAD_UNDERSCORE_NAME"))
                break

    for label, key in (("remedyui Cargo.toml", "cargo_remedyui"), ("connect Cargo.toml", "cargo_connect")):
        if PATHS[key].exists():
            cm = re.search(r'(?m)^version\s*=\s*"([^"]*)"', PATHS[key].read_text(encoding="utf-8"))
            rows.append((label, cm.group(1) if cm else "?"))

    print(f"Canonical version: {expected}")
    rows = list(rows) + _manual_versions()
    bad = 0
    for label, ver in rows:
        ok = ver == expected
        if not ok:
            bad += 1
        mark = "OK " if ok else "BAD"
        print(f"  [{mark}] {label:22} = {ver}")

    # The runtime reports the shipped product version, which is the RemedyUI
    # desktop's (desktop/remedyui/Cargo.toml), not the Python package's.
    desktop_toml = ROOT / "desktop" / "remedyui" / "Cargo.toml"
    if PATHS["go_api_version"].exists() and desktop_toml.exists():
        dv = re.search(r'(?m)^version\s*=\s*"([^"]*)"', desktop_toml.read_text(encoding="utf-8"))
        gv = re.search(r'const Version = "([^"]*)"', PATHS["go_api_version"].read_text(encoding="utf-8"))
        want, got = (dv.group(1) if dv else "?"), (gv.group(1) if gv else "?")
        ok = want == got
        bad += 0 if ok else 1
        print(f"  [{'OK ' if ok else 'BAD'}] {'httpapi.Version':22} = {got} (desktop {want})")
    if bad:
        print(f"\n{bad} mismatch(es). Run: python scripts/sync_version.py {expected}")
        return 1
    print("\nAll version surfaces aligned.")
    return 0


def main():
    current = _pyproject_version()

    if len(sys.argv) < 2 or sys.argv[1] in ("check", "--check", "status"):
        raise SystemExit(_check_aligned(current))

    new_ver = _bump_version(current, sys.argv[1])
    print(f"Bumping to: {new_ver}")

    _bump_pyproject(new_ver)
    print("  Updated pyproject.toml")

    _bump_package_json(new_ver)
    print("  Updated package.json")

    _bump_package_lock(new_ver)
    print("  Updated package-lock.json")

    _bump_tauri_conf(new_ver)
    print("  Updated tauri.conf.json")

    _bump_cargo_toml(new_ver)
    print("  Updated Cargo.toml (tauri, remedyui, connect)")

    _bump_cargo_locks(new_ver)
    print("  Updated Cargo locks")
    api = PATHS["go_api_version"]
    text, count = re.subn(
        r'(?m)^const Version = "[^"\n]+"$', f'const Version = "{new_ver}"', api.read_text(encoding="utf-8")
    )
    if count != 1:
        raise SystemExit(f"Expected one runtime version in {api}")
    api.write_text(text, encoding="utf-8")
    print("  Updated runtime version")

    for key in ("latest_json", "remedyui_latest_json"):
        _bump_latest_json(PATHS[key], new_ver)
    print("  Updated both updater feed templates")

    _bump_manual(new_ver)
    print("  Updated the manual's build version (run scripts/sync_help_manual.py for the help copies)")

    print(f"\nDone! Version bumped from {current} -> {new_ver}")
    # Re-check from source
    raise SystemExit(_check_aligned(new_ver))


if __name__ == "__main__":
    main()
