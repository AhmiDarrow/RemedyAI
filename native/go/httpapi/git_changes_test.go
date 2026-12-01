package httpapi

import "testing"

func TestParseGitStatusPorcelainZ(t *testing.T) {
	out := "## main...origin/main\x00 M src/a.go\x00R  new.go\x00old.go\x00?? notes.md\x00 D gone.txt\x00"
	branch, changes := parseGitStatus(out)
	if branch != "main...origin/main" {
		t.Fatalf("branch %q", branch)
	}
	want := []gitChange{
		{"src/a.go", " M", "modified"},
		{"new.go", "R ", "renamed"},
		{"notes.md", "??", "new file"},
		{"gone.txt", " D", "deleted"},
	}
	if len(changes) != len(want) {
		t.Fatalf("got %+v", changes)
	}
	for i := range want {
		if changes[i] != want[i] {
			t.Fatalf("row %d: got %+v want %+v", i, changes[i], want[i])
		}
	}
}
