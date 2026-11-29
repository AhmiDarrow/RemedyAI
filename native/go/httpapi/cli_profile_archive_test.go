package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/servelock"
)

func TestProfileArchiveRoundTrip(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "original #1")
	db, err := OpenCLIStore(filepath.Join(home, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	memory := NewCLIMemoryEntry("note", "Saved note", "ultramarine archive fixture", nil, 0.5)
	if err := db.Upsert(memory); err != nil {
		t.Fatal(err)
	}
	chats, err := openSessionStore(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer chats.Close()
	if _, err := chats.db.Exec("PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	session, err := chats.Create(createSessionRequest{Title: "Archive fixture chat"})
	if err != nil {
		t.Fatal(err)
	}
	const requestID = "profile-archive-turn"
	const messageText = "chat message in the write-ahead log"
	message, err := chats.insertMessage(session.ID, requestID, "user", messageText, nil, nil, nil, nil, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(db.Path() + "-wal"); err != nil || info.Size() <= 32 {
		t.Fatalf("expected committed WAL data: %v", err)
	}
	attachment, err := saveUpload(session.ID, "note.txt", []byte("fixture attachment"), "text/plain", home)
	if err != nil {
		t.Fatal(err)
	}
	log, err := openTurnLog(home, session.ID, requestID)
	if err != nil {
		t.Fatal(err)
	}
	log.append(&turnRecord{T: "status"})
	image, err := log.storeImage("image/png", []byte("fixture turn image bytes"))
	if err != nil {
		t.Fatal(err)
	}
	log.Close()
	if err := log.Err(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("fixture configuration secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "sessions", session.ID, "workspace", "other")
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}

	casPath := filepath.Join(home, "cas", "eternal.db")
	if err := os.Mkdir(filepath.Dir(casPath), 0o700); err != nil {
		t.Fatal(err)
	}
	cas, err := sql.Open("sqlite", casPath)
	if err != nil {
		t.Fatal(err)
	}
	defer cas.Close()
	if _, err := cas.Exec("PRAGMA journal_mode=WAL; CREATE TABLE objects (id TEXT PRIMARY KEY, content TEXT); INSERT INTO objects VALUES ('legacy', 'legacy fact')"); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join("partner_state", "chapter.json")
	if err := os.Mkdir(filepath.Join(home, "partner_state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, state), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	archive := filepath.Join(root, "backup.age")
	const passphrase = "disposable profile fixture"
	lock := servelock.New(home)
	if ok, detail := lock.TryAcquire(); !ok {
		t.Fatal(detail)
	}
	lockedErr := BackupProfileArchive(ctx, home, archive, passphrase)
	lock.Release()
	if lockedErr == nil {
		t.Fatal("profile backup accepted a held runtime lock")
	}
	if err := BackupProfileArchive(ctx, home, archive, passphrase); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(root, "restored #2")
	if err := RecoverProfileArchive(ctx, archive, restored, passphrase); err != nil {
		t.Fatal(err)
	}
	if err := RecoverProfileArchive(ctx, archive, restored, passphrase); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected no overwrite: %v", err)
	}
	recovered, err := OpenCLIStore(filepath.Join(restored, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	notes, err := recovered.Search("ultramarine", 10)
	if err != nil || len(notes) != 1 || notes[0].ID != memory.ID || notes[0].Content != memory.Content {
		t.Fatalf("searchable memory was not restored: %v %v", notes, err)
	}
	var title, content string
	if err := recovered.db.QueryRow("SELECT title FROM chat_sessions WHERE id = ?", session.ID).Scan(&title); err != nil || title != session.Title {
		t.Fatalf("session was not restored: %q %v", title, err)
	}
	if err := recovered.db.QueryRow("SELECT content FROM chat_messages WHERE id = ? AND session_id = ?", message.ID, session.ID).Scan(&content); err != nil || content != messageText {
		t.Fatalf("message was not restored: %q %v", content, err)
	}
	recoveredCAS, err := sql.Open("sqlite", recoverySQLiteURL(filepath.Join(restored, "cas", "eternal.db"), true))
	if err != nil {
		t.Fatal(err)
	}
	defer recoveredCAS.Close()
	if err := recoveredCAS.QueryRow("SELECT content FROM objects WHERE id = 'legacy'").Scan(&content); err != nil || content != "legacy fact" {
		t.Fatalf("legacy memory was not restored: %q %v", content, err)
	}
	gotAttachment, notFound, err := resolveAttachmentFile(session.ID, "note.txt", restored)
	if err != nil || notFound {
		t.Fatalf("restored attachment is unavailable: %v", err)
	}
	for source, output := range map[string]string{
		filepath.Join(home, state):                                                filepath.Join(restored, state),
		attachment["path"].(string):                                               gotAttachment,
		turnLogPath(home, session.ID, requestID):                                  turnLogPath(restored, session.ID, requestID),
		filepath.Join(turnsDir(home, session.ID), filepath.FromSlash(image.Path)): filepath.Join(turnsDir(restored, session.ID), filepath.FromSlash(image.Path)),
	} {
		want, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(output)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("restored file differs: %s: %v", output, err)
		}
	}
	for _, omitted := range []string{"config.toml", filepath.Join("sessions", session.ID, "workspace", "other")} {
		if _, err := os.Stat(filepath.Join(restored, omitted)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unrelated file %q was restored: %v", omitted, err)
		}
	}
	if err := VerifyVaultMigration(ctx, home, restored); err != nil {
		t.Fatalf("verified profile differs from its source: %v", err)
	}
	if err := os.WriteFile(gotAttachment, []byte("changed attachment"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyVaultMigration(ctx, home, restored); err == nil {
		t.Fatal("migration verification accepted a changed attachment")
	}
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	corrupt := filepath.Join(root, "corrupt.age")
	if err := os.WriteFile(corrupt, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	badDest := filepath.Join(root, "must-not-publish")
	if err := RecoverProfileArchive(ctx, corrupt, badDest, passphrase); err == nil {
		t.Fatal("published a corrupted archive")
	}
	if _, err := os.Stat(badDest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published a failed recovery: %v", err)
	}
	if partials, err := filepath.Glob(filepath.Join(root, ".remedy-*.partial")); err != nil || len(partials) > 0 {
		t.Fatalf("recovery left staging files: %v %v", partials, err)
	}
}
