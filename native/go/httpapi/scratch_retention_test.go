package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScratchKeepsWhatIsFreshOrARepository(t *testing.T) {
	home := t.TempDir()
	tmp := filepath.Join(home, "sessions", "s1", "tmp")
	// Everything is made now; the cleanup runs nine days later.
	later := time.Now().Add(9 * 24 * time.Hour)
	put := func(rel string, written time.Time) {
		t.Helper()
		p := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, written, written); err != nil {
			t.Fatal(err)
		}
	}
	old, fresh := time.Now().AddDate(-5, 0, 0), later.Add(-time.Hour)
	put("target/debug/app.pdb", old)
	put("target/"+strings.Repeat(strings.Repeat("d", 60)+"/", 5)+"deep.o", old)
	put("notes.md", old)
	put("repo/.git/HEAD", old)
	put("busy/old.txt", old)
	put("busy/new.txt", fresh)
	put("today.log", fresh)
	pruneScratch(home, time.Now())
	if _, err := os.Stat(filepath.Join(tmp, "notes.md")); err != nil {
		t.Fatal("a file that arrived today with an old date was removed")
	}
	pruneScratch(home, later)
	for name, want := range map[string]bool{"target": false, "notes.md": false, "repo": true, "busy": true, "today.log": true} {
		_, err := os.Stat(filepath.Join(tmp, name))
		if (err == nil) != want {
			t.Errorf("%s: kept %v, want %v", name, err == nil, want)
		}
	}
}
