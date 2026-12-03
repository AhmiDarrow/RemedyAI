package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheDailyCopyIsKeptAndPutBack(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(home, "memory.db")
	store, err := openOwnerStore(db, home)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.Create(createSessionRequest{Title: "Garden"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage(sess.ID, "user", "plant the tomatoes", nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx, now := context.Background(), time.Now()
	copies := func(n int) {
		t.Helper()
		if have := autoBackups(db); len(have) != n {
			t.Fatalf("%d copies, want %d: %v", len(have), n, have)
		}
	}
	for _, step := range []struct {
		after time.Duration
		keep  int
		want  int
	}{{0, 0, 0}, {0, 2, 1}, {time.Hour, 2, 1}, {25 * time.Hour, 2, 2}, {50 * time.Hour, 2, 2}} {
		at := now.Add(step.after)
		if err := autoBackup(ctx, db, step.keep, at); err != nil { // the store stays open
			t.Fatal(err)
		}
		if have := autoBackups(db); len(have) > 0 && strings.Contains(have[0], at.UTC().Format("20060102_150405")) {
			_ = os.Chtimes(have[0], at, at)
		}
		copies(step.want)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(db, []byte(strings.Repeat("not a database at all ", 400)), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err = openOwnerStore(db, home)
	if err != nil {
		t.Fatalf("Remedy does not start: %v", err)
	}
	defer store.Close()
	msgs, err := store.ListMessages(sess.ID, 10, 0)
	if err != nil || len(msgs) != 1 || msgs[0].Content != "plant the tomatoes" {
		t.Fatalf("messages %+v, %v", msgs, err)
	}
	if aside, _ := filepath.Glob(db + ".damaged-*"); len(aside) != 1 {
		t.Fatalf("the damaged file was not kept: %v", aside)
	}
	if n := listNotifications(home, true, 5); len(n) != 1 || !strings.Contains(n[0].Text, "put back the copy") {
		t.Fatalf("the owner is not told: %+v", n)
	}
}

func TestADamagedFileWithNoCopyStillStarts(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(home, "memory.db")
	if err := os.WriteFile(db, []byte(strings.Repeat("x", 9000)), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := openOwnerStore(db, home)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if n := listNotifications(home, true, 5); len(n) != 1 || !strings.Contains(n[0].Text, "no copy") {
		t.Fatalf("notice %+v", n)
	}
}
