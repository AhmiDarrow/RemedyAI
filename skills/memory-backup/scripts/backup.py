#!/usr/bin/env python3
"""Backup script for the memory-backup skill.

The memory database is in WAL mode and stays open while Remedy runs, so a
plain file copy can miss the newest chats or catch a write halfway. SQLite's
own backup copies one consistent snapshot, recent writes included.
"""

import os
import sqlite3
import sys
from datetime import datetime
from pathlib import Path


def remedy_home() -> Path:
    env = os.environ.get("REMEDY_HOME", "").strip().strip("\"'")
    return Path(env).expanduser() if env else Path.home() / ".remedy"


def backup_memory(home_dir: Path) -> Path:
    db_path = home_dir / "memory.db"
    if not db_path.exists():
        print(f"Error: No memory database found at {db_path}", file=sys.stderr)
        sys.exit(1)

    backups_dir = home_dir / "backups"
    backups_dir.mkdir(mode=0o700, parents=True, exist_ok=True)

    timestamp = datetime.now().strftime("%Y%m%d_%H%M%S")
    backup_path = backups_dir / f"memory_backup_{timestamp}.db"
    partial = backup_path.with_suffix(".db.partial")

    try:
        source = sqlite3.connect(f"{db_path.as_uri()}?mode=ro", uri=True, timeout=10)
        try:
            target = sqlite3.connect(partial)
            try:
                source.backup(target)
                verdict = target.execute("PRAGMA quick_check").fetchone()[0]
            finally:
                target.close()
        finally:
            source.close()
    except BaseException:
        partial.unlink(missing_ok=True)
        raise
    if verdict != "ok":
        partial.unlink(missing_ok=True)
        print(f"Error: the copy failed its check ({verdict})", file=sys.stderr)
        sys.exit(1)
    os.chmod(partial, 0o600)
    os.replace(partial, backup_path)

    size = backup_path.stat().st_size
    print(f"Backup created: {backup_path} ({size} bytes)")
    return backup_path


if __name__ == "__main__":
    backup_memory(remedy_home())
