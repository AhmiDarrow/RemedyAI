package httpapi

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptedBackupRecoversMemoryAndChatWithoutPlaintextCopies(t *testing.T) {
	dir := t.TempDir()
	source, err := OpenCLIStore(filepath.Join(dir, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	const memoryText = "private database memory fixture abcdef"
	if err := source.Upsert(NewCLIMemoryEntry("note", "Private memory", memoryText, nil, 0.5)); err != nil {
		t.Fatal(err)
	}
	chats, err := openSessionStore(source.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer chats.Close()
	session, err := chats.Create(createSessionRequest{Title: "Private chat fixture abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	const passphrase = "local backup test passphrase"
	encrypted, err := source.BackupEncrypted(context.Background(), passphrase)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(encrypted))
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(encrypted) {
		t.Fatalf("backup staging left extra files: %v %v", entries, err)
	}
	raw, err := os.ReadFile(encrypted)
	if err != nil || bytes.Contains(raw, []byte(memoryText)) || bytes.Contains(raw, []byte(session.Title)) {
		t.Fatalf("backup failed to encrypt data: %v", err)
	}
	dest := filepath.Join(dir, "recovered.db")
	if err := RecoverEncryptedBackup(encrypted, dest, "wrong fixture passphrase"); err == nil {
		t.Fatal("accepted the wrong passphrase")
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery with the wrong passphrase created an output: %v", err)
	}
	if err := RecoverEncryptedBackup(encrypted, dest, passphrase); err != nil {
		t.Fatal(err)
	}
	if err := RecoverEncryptedBackup(encrypted, dest, passphrase); !errors.Is(err, os.ErrExist) {
		t.Fatalf("recovery was allowed to overwrite an existing database: %v", err)
	}
	restored, err := openSessionStore(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if got, ok, err := restored.Get(session.ID); err != nil || !ok || got.Title != session.Title {
		t.Fatalf("recovered session differs: %v %v", got, err)
	}
	var found string
	if err := restored.db.QueryRow("SELECT content FROM memory_entries LIMIT 1").Scan(&found); err != nil || found != memoryText {
		t.Fatalf("recovered memory differs: %q %v", found, err)
	}
}
