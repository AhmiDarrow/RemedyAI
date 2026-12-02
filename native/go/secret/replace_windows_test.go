//go:build windows

package secret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A write to a path past 260 characters works whether or not the PC has
// enabled long paths: ReplaceFile gives Windows the \\?\ form, as os.Rename does.
func TestReplaceFileHandlesLongPaths(t *testing.T) {
	dir := t.TempDir()
	for len(dir) < 300 {
		dir = filepath.Join(dir, strings.Repeat("d", 40))
	}
	if err := os.MkdirAll(extendedPath(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "state.json")
	if err := WriteFileAtomic(dest, []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatalf("long path write: %v", err)
	}
	b, err := os.ReadFile(dest)
	if err != nil || string(b) != `{"ok":true}` {
		t.Fatalf("read back: %v %q", err, b)
	}
	if got := extendedPath(`\\server\share\` + strings.Repeat("x", 260)); !strings.HasPrefix(got, `\\?\UNC\server\share\`) {
		t.Fatalf("UNC form: %q", got[:30])
	}
	if got := extendedPath(`C:\short`); got != `C:\short` {
		t.Fatalf("short paths stay as they are: %q", got)
	}
}
