package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCustomAgentsAndTheirModels(t *testing.T) {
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
	write(filepath.Join(home, "agents", "reviewer.md"), "Review for bugs.")
	write(filepath.Join(proj, ".claude", "agents", "tests.md"), "---\nname: test-writer\ndescription: Writes tests\nmodel: sonnet\n---\nWrite table tests.")
	write(filepath.Join(proj, ".opencode", "agent", "docs.md"), "---\nmodel: anthropic/claude-sonnet-5-5\n---\nWrite docs.")
	agents := loadCustomAgents(home, proj)
	byName := map[string]customAgent{}
	for _, a := range agents {
		byName[a.Name] = a
	}
	if byName["reviewer"].Scope != "you" || byName["test-writer"].Description != "Writes tests" || byName["docs"].Body != "Write docs." {
		t.Fatalf("agents: %+v", byName)
	}
	if p, m, note := agentModel(byName["docs"].Model); p != "anthropic" || m != "claude-sonnet-5-5" || note != "" {
		t.Fatalf("provider/model: %q %q %q", p, m, note)
	}
	if _, _, note := agentModel("sonnet"); note == "" {
		t.Fatal("a bare alias must say it was not applied")
	}
	if task := agentTask(byName["reviewer"], "look at main.go"); !strings.Contains(task, "Review for bugs.") || !strings.HasSuffix(task, "look at main.go") {
		t.Fatalf("task: %q", task)
	}
}
