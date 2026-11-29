package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"
	"modernc.org/sqlite"
)

// Keep the consistent snapshot in RAM so an encrypted backup never creates
// a plaintext staging file. Bound the memory required by the SQLite copy.
const maxEncryptedSnapshot = 256 << 20

func (s *CLIStore) encryptedBackupSnapshot(ctx context.Context) ([]byte, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var pageSize int
	if err := conn.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return nil, err
	}
	var snapshot []byte
	err = conn.Raw(func(value any) error {
		raw, ok := value.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok || pageSize <= 0 {
			return errors.New("SQLite online backup is unavailable")
		}
		backup, err := raw.NewBackup(":memory:")
		if err != nil {
			return err
		}
		for {
			if err := ctx.Err(); err != nil {
				_ = backup.Finish()
				return err
			}
			more, err := backup.Step(128)
			if err != nil || backup.PageCount() > maxEncryptedSnapshot/pageSize {
				_ = backup.Finish()
				if err != nil {
					return err
				}
				return errors.New("database exceeds the 256 MiB encrypted snapshot limit")
			}
			if !more {
				break
			}
		}
		destination, err := backup.Commit()
		if err != nil {
			return err
		}
		defer destination.Close()
		serialize, ok := destination.(interface{ Serialize() ([]byte, error) })
		if !ok {
			return errors.New("SQLite in-memory snapshot serialization is unavailable")
		}
		snapshot, err = serialize.Serialize()
		return err
	})
	return snapshot, err
}

// BackupEncrypted writes a portable age-encrypted SQLite snapshot. It includes
// committed WAL data and contains both saved memory and chats.
func (s *CLIStore) BackupEncrypted(ctx context.Context, passphrase string) (string, error) {
	if len([]rune(passphrase)) < 12 {
		return "", errors.New("use a backup passphrase of at least 12 characters")
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return "", err
	}
	snapshot, err := s.encryptedBackupSnapshot(ctx)
	defer clear(snapshot)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(s.path), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "memory_backup_"+time.Now().Format("20060102_150405")+"_*.db.age.partial")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	writer, err := age.Encrypt(file, recipient)
	if err != nil {
		return "", err
	}
	if _, err := writer.Write(snapshot); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	path := strings.TrimSuffix(file.Name(), ".partial")
	return path, os.Rename(file.Name(), path)
}

// RecoverEncryptedBackup authenticates the whole file before writing a new
// plaintext SQLite database. Existing files, including a running database,
// are left intact.
func RecoverEncryptedBackup(source, destination, passphrase string) error {
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return err
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	reader, err := age.Decrypt(input, identity)
	if err != nil {
		return fmt.Errorf("open encrypted backup: %w", err)
	}
	plain, err := io.ReadAll(io.LimitReader(reader, maxEncryptedSnapshot+1))
	defer clear(plain)
	if err != nil {
		return fmt.Errorf("authenticate encrypted backup: %w", err)
	}
	if len(plain) > maxEncryptedSnapshot || !bytes.HasPrefix(plain, []byte("SQLite format 3\x00")) {
		return errors.New("backup is not a supported SQLite snapshot")
	}
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := out.Write(plain)
	err = errors.Join(writeErr, out.Sync(), out.Close())
	if err != nil {
		_ = os.Remove(destination)
	}
	return err
}
