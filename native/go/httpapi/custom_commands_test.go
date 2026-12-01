package httpapi

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCustomCommandsFromEveryToolsFolder(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, "commands", "review.md"), "Review my last change.")
	write(filepath.Join(proj, ".claude", "commands", "git", "commit.md"), "---\ndescription: Commit staged work\n---\nCommit with message $ARGUMENTS")
	write(filepath.Join(proj, ".remedy", "commands", "review.md"), "Review $1 then $2.")
	cmds := loadCustomCommands(home, proj)
	byName := map[string]customCommand{}
	for _, c := range cmds {
		byName[c.Name] = c
	}
	if c, ok := byName["/git:commit"]; !ok || c.Description != "Commit staged work" || c.Scope != "project" {
		t.Fatalf("claude command in a folder: %+v", byName)
	}
	if byName["/review"].Body != "Review $1 then $2." {
		t.Fatalf("the project's command must win over the owner's: %q", byName["/review"].Body)
	}
	if got := expandCustomCommand("Review $1 then $2.", "a.go b.go"); got != "Review a.go then b.go." {
		t.Fatalf("positional: %q", got)
	}
	if got := expandCustomCommand("Commit with message $ARGUMENTS", "fix login"); got != "Commit with message fix login" {
		t.Fatalf("arguments: %q", got)
	}
	if got := expandCustomCommand("Summarise this.", "the plan"); got != "Summarise this.\n\nthe plan" {
		t.Fatalf("input must reach a command without placeholders: %q", got)
	}
}

func TestCustomCommandKeepsDollarsTheOwnerTyped(t *testing.T) {
	if got := expandCustomCommand("Fix: $ARGUMENTS", "price is $5"); got != "Fix: price is $5" {
		t.Fatalf("got %q", got)
	}
}
