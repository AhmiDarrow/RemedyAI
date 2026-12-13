---
name: memory-backup
description: Create a dated full backup of the Remedy memory database before risky changes.
version: 1.1.0
author: Remedy
tags: [memory, backup, utility]
---

# Memory Backup

## When to use
User asks to backup memory, before major migrations, or before destructive cleanup.

## Steps
1. Remedy already keeps a checked copy of chats and memories for each of the last days
   (`chat_backup_days`, in `~/.remedy/backups/memory_auto_*.db`). Say so: often that is enough.
2. For a copy made now, run `remedy memory backup --plaintext`. It writes
   `~/.remedy/backups/memory_backup_YYYYMMDD_HHMMSS.db` from one consistent snapshot, checks it,
   and prints the path.
3. For an encrypted copy, ask the owner to run `remedy memory backup` in their own terminal: it
   asks for a passphrase of at least 12 characters, which only they should type.
4. Report the path and size. Never copy `memory.db` by hand: while Remedy runs, a plain file copy
   can miss the newest chats or be torn halfway through a write. Do not delete the original.
