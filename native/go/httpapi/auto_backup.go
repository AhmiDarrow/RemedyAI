package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
	"github.com/AhmiDarrow/RemedyAI/native/go/sysres"
)

// Chats and memories are one file. A checked copy of it is kept each day beside
// the manual backups, and a file too damaged to open is replaced by the newest
// good copy instead of keeping Remedy from starting.

const (
	autoBackupPrefix = "memory_auto_"
	// autoBackupEvery is a little under a day, so a PC switched on at the same
	// time each morning gets one each morning.
	autoBackupEvery = 20 * time.Hour
	autoBackupDelay = time.Minute // after start: nothing else waits for it
)

var errDatabaseDamaged = errors.New("the chat database did not pass its check")

// chatBackupDays is chat_backup_days: how many daily copies are kept (default 7,
// 0 makes none).
func chatBackupDays(cfg ConfigMap) int { return max(0, cfgInt(cfg, "chat_backup_days", 7)) }

// autoBackups is the kept copies, newest first.
func autoBackups(dbPath string) []string {
	found, _ := filepath.Glob(filepath.Join(filepath.Dir(dbPath), "backups", autoBackupPrefix+"*.db"))
	sort.Sort(sort.Reverse(sort.StringSlice(found))) // the name is the time
	return found
}

// autoBackup makes today's copy when there is none and keeps the newest keep.
func autoBackup(ctx context.Context, dbPath string, keep int, now time.Time) error {
	info, err := os.Stat(dbPath)
	if keep <= 0 || dbPath == ":memory:" || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	have := autoBackups(dbPath)
	if len(have) > 0 {
		if last, err := os.Stat(have[0]); err == nil && now.Sub(last.ModTime()) < autoBackupEvery {
			return nil
		}
	}
	dir := filepath.Join(filepath.Dir(dbPath), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if free, _ := sysres.DiskSpace(dir); free > 0 && free < 3*uint64(info.Size()) {
		return fmt.Errorf("not enough free disk space (%d MB)", free>>20)
	}
	// A connection of its own: chats go on while it reads.
	db, err := sql.Open("sqlite", sqliteFileURL(dbPath, "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return err
	}
	defer db.Close()
	var verdict string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&verdict); err != nil || verdict != "ok" {
		if err == nil || databaseDamaged(err) {
			return errDatabaseDamaged // and the good copies stay
		}
		return err
	}
	path := filepath.Join(dir, autoBackupPrefix+now.UTC().Format("20060102_150405")+".db")
	tmp := path + ".partial"
	_ = os.Remove(tmp)
	defer os.Remove(tmp)
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	if err := verifyRecoveredSQLite(tmp); err != nil {
		return err
	}
	if err := secret.ReplaceFile(tmp, path); err != nil {
		return err
	}
	if all := autoBackups(dbPath); len(all) > keep {
		for _, old := range all[keep:] {
			_ = os.Remove(old)
		}
	}
	return nil
}

// startAutoBackups makes the daily copy a little after start and then each day.
func (s *Server) startAutoBackups(ctx context.Context) {
	if s.protectedProfile {
		return // the vault has its own encrypted backup
	}
	go func() {
		t := time.NewTimer(autoBackupDelay)
		defer t.Stop()
		warned := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			err := autoBackup(ctx, s.dbPath, chatBackupDays(LoadConfig(s.homeDir)), time.Now())
			if err != nil && ctx.Err() == nil {
				log.Printf("daily chat backup: %v", err)
				if errors.Is(err, errDatabaseDamaged) && !warned {
					warned = true
					text := "Part of the file with your chats and memories is damaged. Remedy keeps working with it."
					if have := autoBackups(s.dbPath); len(have) > 0 {
						text += " The last good copy is " + have[0] + "."
					}
					addNotice(s.homeDir, text)
				}
			}
			t.Reset(time.Hour) // makes one only when the last is old enough
		}
	}()
}

// databaseDamaged reports SQLite's "malformed" and "not a database".
func databaseDamaged(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "malformed") || strings.Contains(low, "not a database")
}

// openOwnerStore opens the chat database. One too damaged to open is set aside,
// whole, and the newest good daily copy takes its place.
func openOwnerStore(dbPath, home string) (*sessionStore, error) {
	store, err := openSessionStore(dbPath)
	if err == nil || dbPath == ":memory:" || !databaseDamaged(err) {
		return store, err
	}
	aside := fmt.Sprintf("%s.damaged-%d", dbPath, time.Now().Unix())
	// The sidecars go first: left behind, they would be applied to the copy.
	for _, suffix := range []string{"-wal", "-shm", ""} {
		if mvErr := os.Rename(dbPath+suffix, aside+suffix); mvErr != nil && !errors.Is(mvErr, os.ErrNotExist) {
			return nil, fmt.Errorf("%w (and the damaged file could not be set aside: %v)", err, mvErr)
		}
	}
	text := "The file with your chats and memories was damaged and could not be opened. "
	restored := false
	for _, copyPath := range autoBackups(dbPath) {
		if verifyRecoveredSQLite(copyPath) != nil {
			continue
		}
		made := "an earlier day"
		if info, statErr := os.Stat(copyPath); statErr == nil {
			made = info.ModTime().Format("2 January 15:04")
		}
		if cpErr := copyInPlace(copyPath, dbPath); cpErr != nil {
			return nil, fmt.Errorf("%w (and the copy could not be put back: %v)", err, cpErr)
		}
		text += "Remedy put back the copy from " + made + ". What came after it is missing."
		restored = true
		break
	}
	if !restored {
		text += "There was no copy, so Remedy started with an empty one."
	}
	text += " The damaged file is kept as " + aside + "."
	log.Printf("chats: %v. %s", err, text)
	store, err = openSessionStore(dbPath)
	if err == nil && home != "" {
		addNotice(home, text)
	}
	return store, err
}

func copyInPlace(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to + ".restoring"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err == nil {
		err = secret.ReplaceFile(tmp, to)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// addNotice leaves a message for the owner in the notification list.
func addNotice(homeDir, text string) {
	notificationsMu.Lock()
	defer notificationsMu.Unlock()
	items := append(readNotifications(homeDir), normalizeNotification(notification{Text: text, Source: "runtime", Importance: "high"}))
	if err := writeNotifications(homeDir, items); err != nil {
		log.Printf("notice not saved: %v", err)
	}
}
