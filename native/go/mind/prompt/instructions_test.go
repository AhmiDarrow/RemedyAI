package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstructionsBlockReadsEveryToolsRules(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	write := func(dir, name, body string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(home, "AGENTS.md", "Always answer in British English.")
	write(proj, "CLAUDE.md", "Run go vet before committing.")
	write(proj, filepath.Join(".cursor", "rules", "style.mdc"), "---\nalwaysApply: true\n---\nTabs, not spaces.")
	got := instructionsBlock(proj, home)
	for _, want := range []string{"British English", "go vet", "Tabs, not spaces.", "### CLAUDE.md", ".cursor/rules/style.mdc"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "alwaysApply") {
		t.Fatalf("front matter leaked:\n%s", got)
	}
	write(proj, "AGENTS.md", strings.Repeat("x", instructionsBudget+1))
	if got := instructionsBlock(proj, home); !strings.Contains(got, "too long to include") {
		t.Fatalf("an oversized file must be named for file_read:\n%s", got)
	}
	if instructionsBlock("", "") != "" {
		t.Fatal("no files, no block")
	}
}
