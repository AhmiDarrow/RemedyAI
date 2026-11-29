package httpapi

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"filippo.io/age"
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
	if _, err := chats.db.Exec("PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	session, err := chats.Create(createSessionRequest{Title: "Private chat fixture abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	const messageText = "saved chat message from the write-ahead log"
	message, err := chats.insertMessage(session.ID, "fixture-request", "user", messageText, nil, nil, nil, nil, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(source.Path() + "-wal"); err != nil || info.Size() <= 32 {
		t.Fatalf("test database has no live write-ahead frames: %v", err)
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
	if err != nil || bytes.Contains(raw, []byte(memoryText)) || bytes.Contains(raw, []byte(session.Title)) ||
		bytes.Contains(raw, []byte(messageText)) {
		t.Fatalf("backup failed to encrypt data: %v", err)
	}
	dest := filepath.Join(dir, "recovered #1.db")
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
	if err := restored.db.QueryRow("SELECT content FROM chat_messages WHERE id = ? AND session_id = ?", message.ID, session.ID).Scan(&found); err != nil || found != messageText {
		t.Fatalf("recovered WAL message differs: %q %v", found, err)
	}
}

func TestEncryptedBackupRecoveryRejectsCorruptionAndStaleSidecars(t *testing.T) {
	dir := t.TempDir()
	encrypted := filepath.Join(dir, "bad.db.age")
	out, err := os.Create(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	const passphrase = "integrity fixture phrase"
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := age.Encrypt(out, recipient)
	if err != nil {
		t.Fatal(err)
	}
	db := make([]byte, 4096)
	copy(db, "SQLite format 3\x00")
	db[16], db[18], db[19] = 16, 1, 1
	if _, err := writer.Write(db); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(writer.Close(), out.Close()); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "recovered.db")
	if err := RecoverEncryptedBackup(encrypted, dest, passphrase); err == nil {
		t.Fatal("published an authenticated but corrupt SQLite file")
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt recovery created an output: %v", err)
	}
	const sidecar = "preexisting SQLite sidecar fixture"
	if err := os.WriteFile(dest+"-wal", []byte(sidecar), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverEncryptedBackup(encrypted, dest, passphrase); !errors.Is(err, os.ErrExist) {
		t.Fatalf("recovery accepted a destination with a preexisting WAL: %v", err)
	}
	if got, err := os.ReadFile(dest + "-wal"); err != nil || string(got) != sidecar {
		t.Fatalf("existing WAL was changed: %v", err)
	}
	staged, err := filepath.Glob(filepath.Join(dir, ".remedy-recovery-*.partial"))
	if err != nil || len(staged) != 0 {
		t.Fatalf("recovery left temporary plaintext: %v %v", staged, err)
	}
}

func TestEncryptedBackupConcurrentRecoveryPublicationDoesNotClobber(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "recovered.db")
	type attempt struct {
		content string
		err     error
	}
	start := make(chan struct{})
	results := make(chan attempt, 2)
	for _, content := range []string{"first complete copy", "second complete copy"} {
		file, err := createRecoveryFile(dir)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := file.WriteString(content)
		if err := errors.Join(writeErr, file.Close()); err != nil {
			t.Fatal(err)
		}
		go func(name, content string) {
			<-start
			results <- attempt{content, publishRecoveryFile(name, dest)}
		}(file.Name(), content)
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || !errors.Is(loser.err, os.ErrExist) {
		t.Fatalf("want one success and one refusal, got %v and %v", winner.err, loser.err)
	}
	if contents, err := os.ReadFile(dest); err != nil || string(contents) != winner.content {
		t.Fatalf("destination differs from the winning copy: %q %v", contents, err)
	}
}
