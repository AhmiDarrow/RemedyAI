---
name: memory-backup
description: Create a dated full backup copy of the memory store. Useful before major changes.
version: 1.1.0
author: Remedy
tags:
  - memory
  - backup
  - utility
requires: []
tools: []
---

# Memory Backup

Creates a timestamped backup of the Remedy memory store, preserving all entries,
handoff notes, and session summaries.

## Instructions

1. Locate the current memory database at `~/.remedy/memory.db` (or `$REMEDY_HOME/memory.db`).
2. Run `scripts/backup.py`. It copies one consistent snapshot with SQLite's own backup,
   recent writes included, to `backups/memory_backup_{date}_{time}.db`, and checks the copy.
3. Report the backup location and file size.

`remedy memory backup` does the same without Python, and makes an encrypted copy unless
`--plaintext` is given.

## Safety

- Read-only on the source database.
- Never copies `memory.db` byte by byte: while Remedy runs, such a copy can miss the newest
  chats or be torn halfway through a write.
- Does not modify or delete any data.
- Creates the `backups/` directory if it doesn't exist; the copy is readable by you only.
