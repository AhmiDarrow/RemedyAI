package httpapi

import (
	"archive/tar"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
)

const (
	profileArchiveFormat         = "remedy-profile-v1"
	maxProfileArchiveBytes int64 = 64 << 30
	maxProfileArchiveFiles       = 100000
)

func profileArchivePath(name string) (string, bool) {
	local, err := filepath.Localize(name)
	if err != nil || name == "." || strings.ContainsAny(name, `\:`) {
		return "", false
	}
	parts := strings.Split(name, "/")
	switch {
	case name == "memory.db":
		return local, true
	case len(parts) == 3 && parts[0] == "attachments":
		return local, true
	case (len(parts) == 4 || len(parts) == 5) && parts[0] == "sessions" && parts[2] == "turns":
		return local, true
	default:
		return "", false
	}
}

// BackupProfileArchive writes an encrypted archive of chats, memory, attachments
// and turn logs. Keep all profile writers stopped until this call returns.
func BackupProfileArchive(ctx context.Context, home, destination, passphrase string) error {
	if len([]rune(passphrase)) < 12 {
		return errors.New("use a backup passphrase of at least 12 characters")
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat("memory.db")
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("profile memory.db must be a regular file")
	}
	db, err := sql.Open("sqlite", recoverySQLiteURL(filepath.Join(home, "memory.db"), false))
	if err != nil {
		return err
	}
	defer db.Close()
	snapshot, err := (&CLIStore{db: db}).encryptedBackupSnapshot(ctx)
	defer clear(snapshot)
	if err != nil {
		return err
	}

	file, err := createRecoveryFile(filepath.Dir(destination))
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	encrypted, err := age.Encrypt(file, recipient)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(encrypted)
	if err := writeProfileEntry(archive, profileArchiveFormat, 0, strings.NewReader("")); err != nil {
		return err
	}
	if err := archive.WriteHeader(&tar.Header{Name: "memory.db", Mode: 0o600, Size: int64(len(snapshot))}); err != nil {
		return err
	}
	if _, err := archive.Write(snapshot); err != nil {
		return err
	}
	bytesLeft, filesLeft := maxProfileArchiveBytes-int64(len(snapshot)), maxProfileArchiveFiles-1
	for _, top := range []string{"attachments", "sessions"} {
		if _, err := root.Lstat(top); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		err := fs.WalkDir(root.FS(), top, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			parts := strings.Split(name, "/")
			if top == "sessions" && len(parts) >= 3 && parts[2] != "turns" {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			local, allowed := profileArchivePath(name)
			if !allowed || !entry.Type().IsRegular() {
				return fmt.Errorf("unsupported profile entry %q", name)
			}
			input, err := root.Open(local)
			if err != nil {
				return err
			}
			defer input.Close()
			info, err := input.Stat()
			if err != nil {
				return err
			}
			size := info.Size()
			if !info.Mode().IsRegular() || size < 0 || size > bytesLeft || filesLeft == 0 {
				return fmt.Errorf("profile archive limits exceeded at %q", name)
			}
			bytesLeft -= size
			filesLeft--
			return writeProfileEntry(archive, name, size, input)
		})
		if err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	if err := encrypted.Close(); err != nil {
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	return publishRecoveryFile(file.Name(), destination)
}

func writeProfileEntry(archive *tar.Writer, name string, size int64, input io.Reader) error {
	if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size}); err != nil {
		return err
	}
	_, err := io.CopyN(archive, input, size)
	return err
}

// RecoverProfileArchive restores an authenticated backup into a fresh directory.
// It keeps the unpublished profile private and verifies SQLite before publication.
func RecoverProfileArchive(ctx context.Context, source, destination, passphrase string) error {
	destination, err := filepath.Abs(destination)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(destination); err == nil {
		return &os.PathError{Op: "recover profile", Path: destination, Err: os.ErrExist}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return err
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	plain, err := age.Decrypt(input, identity)
	if err != nil {
		return fmt.Errorf("open encrypted profile: %w", err)
	}
	archive := tar.NewReader(plain)
	header, err := archive.Next()
	if err != nil || header.Name != profileArchiveFormat || header.Size != 0 || header.Typeflag != tar.TypeReg {
		return errors.New("unsupported Remedy profile archive")
	}
	staging, err := createProfileRecoveryDir(filepath.Dir(destination))
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := extractProfileArchive(ctx, archive, staging); err != nil {
		return err
	}
	// tar can reach its end marker before age authenticates the final chunk.
	tail, err := io.Copy(io.Discard, io.LimitReader(plain, 1))
	if err != nil {
		return fmt.Errorf("authenticate encrypted profile: %w", err)
	}
	if tail != 0 {
		return errors.New("unexpected data after the profile archive")
	}
	if err := verifyRecoveredSQLite(filepath.Join(staging, "memory.db")); err != nil {
		return err
	}
	return publishRecoveryDirectory(staging, destination)
}

func extractProfileArchive(ctx context.Context, archive *tar.Reader, staging string) error {
	root, err := os.OpenRoot(staging)
	if err != nil {
		return err
	}
	defer root.Close()
	bytesLeft, filesLeft := maxProfileArchiveBytes, maxProfileArchiveFiles
	foundDatabase := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		local, allowed := profileArchivePath(header.Name)
		if !allowed || header.Typeflag != tar.TypeReg {
			return fmt.Errorf("unsupported profile entry %q", header.Name)
		}
		if header.Size < 0 || header.Size > bytesLeft || filesLeft == 0 {
			return errors.New("profile archive limits exceeded")
		}
		bytesLeft -= header.Size
		filesLeft--
		if header.Name == "memory.db" {
			if header.Size > maxEncryptedSnapshot {
				return errors.New("profile database exceeds the snapshot limit")
			}
			foundDatabase = true
		}
		if err := root.MkdirAll(filepath.Dir(local), 0o700); err != nil {
			return err
		}
		output, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, copyErr := io.CopyN(output, archive, header.Size)
		if err := errors.Join(copyErr, output.Sync(), output.Close()); err != nil {
			return err
		}
	}
	if !foundDatabase {
		return errors.New("profile archive is missing memory.db")
	}
	return nil
}
