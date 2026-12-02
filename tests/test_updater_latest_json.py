"""Contracts a 0.41.5 Desktop client still needs from current latest.json / CI."""

from __future__ import annotations

import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
LATEST = ROOT / "scripts" / "latest.json"
LIB_RS = ROOT / "desktop" / "src-tauri" / "src" / "lib.rs"
RELEASE_YML = ROOT / ".github" / "workflows" / "desktop-release.yml"
RELEASE_LOCAL = ROOT / "scripts" / "release_local.py"


def _release_pipeline_text() -> str:
    """GitHub builds and signs (desktop-release.yml, and mac-release.yml for the
    Mac build on its own run); this machine publishes (scripts/release_local.py).
    Together they are the release pipeline."""
    mac = RELEASE_YML.with_name("mac-release.yml")
    return "\n".join(p.read_text(encoding="utf-8") for p in (RELEASE_YML, mac, RELEASE_LOCAL))
PYPROJECT = ROOT / "pyproject.toml"


def test_latest_json_uses_dot_asset_names_and_stable_platform_keys() -> None:
    data = json.loads(LATEST.read_text(encoding="utf-8"))
    platforms = data["platforms"]
    assert "windows-x86_64" in platforms
    assert "linux-x86_64" in platforms
    win = platforms["windows-x86_64"]["url"]
    linux = platforms["linux-x86_64"]["url"]
    assert "Remedy.Desktop_" in win
    assert "Remedy_Desktop_" not in win
    assert "Remedy Desktop_" not in win
    assert win.endswith("-setup.exe")
    assert "Remedy.Desktop_" in linux
    assert linux.endswith(".AppImage")


def test_rust_updater_still_accepts_0415_platform_keys() -> None:
    text = LIB_RS.read_text(encoding="utf-8")
    assert "windows-x86_64" in text
    assert "linux-x86_64" in text
    assert "darwin-aarch64" in text
    assert "darwin-x86_64" in text
    # Older aliases kept so a typo in a historic latest.json still resolves.
    assert "windows-x86-64" in text
    assert "linux-x86-64" in text
    assert "releases/latest/download/latest.json" in text
    # Unsigned GitHub API asset URLs must not be treated as installable.
    assert "never installable" in text.lower()


def test_release_workflow_publishes_native_cli_checksums() -> None:
    text = _release_pipeline_text()
    assert "remedy-native-SHA256SUMS.txt" in text
    assert '"dist-native"' in text
    assert "remedy-runtime-x86_64-unknown-linux-gnu" in text
    assert "remedy_core-x86_64-pc-windows-msvc.dll" in text
    assert "libremedy_core-x86_64-unknown-linux-gnu.so" in text


def test_pyproject_license_is_apache_2() -> None:
    text = PYPROJECT.read_text(encoding="utf-8")
    assert 'license = { text = "Apache-2.0" }' in text
    assert "LicenseRef-Proprietary" not in text


def test_release_workflow_publishes_unsigned_macos_desktop() -> None:
    text = _release_pipeline_text()
    assert "build-desktop-macos" in text
    assert "darwin-aarch64" in text
    assert "darwin-x86_64" in text
    assert "signingIdentity" in text or 'codesign --force --deep --sign -' in text
    # Ad-hoc / unsigned: no claim of Apple Developer credentials or notarization.
    assert "Apple Developer credentials" in text
