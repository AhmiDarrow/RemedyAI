package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".remedy-json-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// os.Rename replaces the target on every platform Go supports. Removing
	// it first left a window where a crash lost the file entirely.
	if err := secret.ReplaceFile(tmpPath, path); err != nil {
		return fmt.Errorf("atomic replace: %w", err)
	}
	cleanup = false
	_ = os.Chmod(path, 0o600)
	return nil
}

// readJSONFile reads a state file. Most callers start afresh when it fails, and
// their next save replaces the file: so a file another program holds for a
// moment is tried again, and a damaged one is first copied to <path>.unreadable.
func readJSONFile(path string, dest any) error {
	raw, err := os.ReadFile(path)
	for try := 0; err != nil && !errors.Is(err, os.ErrNotExist) && try < 10; try++ {
		time.Sleep(20 * time.Millisecond)
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	err = json.Unmarshal(raw, dest)
	if err != nil {
		aside := path + ".unreadable"
		if _, statErr := os.Stat(aside); errors.Is(statErr, os.ErrNotExist) {
			_ = secret.WriteFileAtomic(aside, raw, 0o600)
		}
	}
	return err
}
