package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/AhmiDarrow/RemedyAI/native/go/servelock"
)

// VerifyVaultMigration compares the supported data in a stopped legacy profile
// with a recovered export from the protected service. It does not alter either
// directory or create either database.
func VerifyVaultMigration(ctx context.Context, source, recovered string) error {
	lock := servelock.New(source)
	if ok, detail := lock.TryAcquire(); !ok || !lock.Held() {
		return fmt.Errorf("stop the old runtime before verifying the migration: %s", detail)
	}
	defer lock.Release()
	if err := verifyMigratedDatabase(ctx, source, recovered, "memory.db"); err != nil {
		return err
	}
	casPath := filepath.Join("cas", "eternal.db")
	_, legacyCAS := os.Lstat(filepath.Join(source, casPath))
	_, protectedCAS := os.Lstat(filepath.Join(recovered, casPath))
	if !errors.Is(legacyCAS, os.ErrNotExist) || !errors.Is(protectedCAS, os.ErrNotExist) {
		if err := verifyMigratedDatabase(ctx, source, recovered, casPath); err != nil {
			return err
		}
	}
	left, err := profileFileHashes(ctx, source)
	if err != nil {
		return err
	}
	right, err := profileFileHashes(ctx, recovered)
	if err != nil {
		return err
	}
	if len(left) != len(right) {
		return errors.New("vault migration changed the number of attachments, turn files or memory sidecars")
	}
	for name, hash := range left {
		if got, ok := right[name]; !ok || got != hash {
			return fmt.Errorf("vault migration did not preserve %q", name)
		}
	}
	return nil
}

func verifyMigratedDatabase(ctx context.Context, source, recovered, relative string) error {
	left, err := openMigrationDB(ctx, filepath.Join(source, relative))
	if err != nil {
		return err
	}
	defer left.Close()
	right, err := openMigrationDB(ctx, filepath.Join(recovered, relative))
	if err != nil {
		return err
	}
	defer right.Close()
	rows, err := left.QueryContext(ctx, "SELECT name FROM pragma_table_list WHERE schema = 'main' AND type = 'table' AND substr(name, 1, 7) <> 'sqlite_' ORDER BY name")
	if err != nil {
		return err
	}
	tables, err := readMigrationNames(rows)
	if err != nil {
		return err
	}
	for _, table := range tables {
		if err := compareMigrationRows(ctx, left, right, table); err != nil {
			return fmt.Errorf("verify %s table %s: %w", relative, table, err)
		}
	}
	return nil
}

func openMigrationDB(ctx context.Context, path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("migration database must be a regular file")
	}
	db, err := sql.Open("sqlite", recoverySQLiteURL(path, false))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA query_only=ON; PRAGMA temp_store=MEMORY"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func quoteMigrationIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func compareMigrationRows(ctx context.Context, left, right *sql.DB, table string) error {
	meta, err := left.QueryContext(ctx, "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	if err != nil {
		return err
	}
	source, err := readMigrationNames(meta)
	if err != nil {
		return err
	}
	meta, err = right.QueryContext(ctx, "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	if err != nil {
		return err
	}
	destination, err := readMigrationNames(meta)
	if err != nil {
		return err
	}
	columns, order := make([]string, len(source)), make([]string, len(source))
	for i, name := range source {
		if !slices.Contains(destination, name) {
			return fmt.Errorf("expected column %q does not exist", name)
		}
		columns[i] = quoteMigrationIdentifier(name)
		order[i] = columns[i] + " COLLATE BINARY"
	}
	selection := strings.Join(columns, ",")
	query := "SELECT " + selection + " FROM " + quoteMigrationIdentifier(table) + " ORDER BY " + strings.Join(order, ",")
	a, err := left.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := right.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer b.Close()
	valuesA, valuesB := make([]any, len(columns)), make([]any, len(columns))
	argsA, argsB := make([]any, len(columns)), make([]any, len(columns))
	for i := range columns {
		argsA[i], argsB[i] = &valuesA[i], &valuesB[i]
	}
	for {
		moreA, moreB := a.Next(), b.Next()
		if err := errors.Join(a.Err(), b.Err()); err != nil {
			return err
		}
		if moreA != moreB {
			return errors.New("row counts differ")
		}
		if !moreA {
			return nil
		}
		if err := errors.Join(a.Scan(argsA...), b.Scan(argsB...)); err != nil {
			return err
		}
		if !reflect.DeepEqual(valuesA, valuesB) {
			return errors.New("row contents differ")
		}
	}
}

func readMigrationNames(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func profileFileHashes(ctx context.Context, home string) (map[string][32]byte, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	hashes := make(map[string][32]byte)
	for _, top := range []string{"attachments", "sessions", "partner_state", "facts.jsonl"} {
		info, err := root.Lstat(top)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("unexpected profile link %q", top)
		}
		err = fs.WalkDir(root.FS(), top, func(name string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			local, allowed := profileArchivePath(name)
			if !allowed {
				return nil
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("unsupported profile file %q", name)
			}
			file, err := root.Open(local)
			if err != nil {
				return err
			}
			h := sha256.New()
			_, copyErr := io.Copy(h, file)
			if err := errors.Join(copyErr, file.Close()); err != nil {
				return err
			}
			hashes[name] = [32]byte(h.Sum(nil))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return hashes, nil
}
