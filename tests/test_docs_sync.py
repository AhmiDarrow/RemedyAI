"""Smoke tests for the documentation sync pipeline.

The full aggregator (same gate as CI) is exercised once here; pure parsers
are covered by loading scripts/check_docs.py as a module.
"""

from __future__ import annotations

import importlib.util
import re
import subprocess
import sys
import tomllib
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts" / "check_docs.py"


def _load_check_docs():
    """Load scripts/check_docs.py without requiring it to be a package."""
    name = "remedy_check_docs"
    if name in sys.modules:
        return sys.modules[name]
    spec = importlib.util.spec_from_file_location(name, SCRIPT)
    assert spec and spec.loader
    mod = importlib.util.module_from_spec(spec)
    # Register before exec so @dataclass can resolve the module namespace.
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod


def test_check_docs_script_exists() -> None:
    assert SCRIPT.is_file()


def test_parse_builtin_commands() -> None:
    mod = _load_check_docs()
    cmds = mod._parse_builtin_commands()
    names = {c["name"] for c in cmds}
    assert "/help" in names
    assert "/usage" in names  # defined in session_command_more.go or _full.go
    assert "/clear" in {a for c in cmds for a in c["aliases"]}


def test_parse_hotkeys() -> None:
    mod = _load_check_docs()
    keys = mod._parse_hotkey_keys()
    assert "Ctrl+N" in keys
    assert "F1" in keys
    assert "Enter" in keys


def test_parse_catalog_ids() -> None:
    mod = _load_check_docs()
    ids = mod._parse_catalog_ids()
    assert "00-overview" in ids
    assert "11-reference-commands" in ids


def test_manual_covers_the_current_release() -> None:
    version = tomllib.loads((ROOT / "pyproject.toml").read_text("utf-8"))["project"]["version"]
    manual = ROOT / "docs" / "manual"
    overview = (manual / "00-overview.md").read_text("utf-8")
    whats_new = (manual / "13-whats-new.md").read_text("utf-8")

    assert f"**This build** | **v{version}**" in overview
    assert f"This build is **v{version}**." in whats_new
    assert any(line.startswith(f"## {version} - ") for line in whats_new.splitlines())
    assert f"[{version} — " in whats_new


def test_manual_chapter_links_work_on_github() -> None:
    manual = ROOT / "docs" / "manual"
    for chapter in manual.glob("*.md"):
        source = chapter.read_text(encoding="utf-8")
        for target in re.findall(r"\]\((?:\./)?((?:[0-9]{2}-[\w-]+|computer-use-soak)(?:\.md)?)(?:#[^)]*)?\)", source):
            assert (manual / target).is_file(), f"{chapter.name}: invalid chapter link {target}"


def test_check_docs_full_passes() -> None:
    """Full aggregator must exit 0 on a clean tree (same gate as CI)."""
    import os

    env = os.environ.copy()
    # Windows runners/local consoles may default to cp1252; script also
    # reconfigures stdio, but force UTF-8 for captured output stability.
    env.setdefault("PYTHONIOENCODING", "utf-8")
    proc = subprocess.run(
        [sys.executable, str(SCRIPT)],
        cwd=ROOT,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=180,
        env=env,
    )
    assert proc.returncode == 0, proc.stdout + "\n" + proc.stderr
