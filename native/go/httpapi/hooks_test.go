package httpapi

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHooksLoadFromConfigToml(t *testing.T) {
	home := t.TempDir()
	cfg := "[[hooks]]\nevent = \"after_tool\"\nmatch = \"workspace.write*\"\nrun = \"gofmt -w x.go\"\n\n" +
		"[[hooks]]\nevent = \"before_tool\"\nrun = \"check.cmd\"\ntimeout_s = 5\n\n" +
		"[[hooks]]\nevent = \"whenever\"\nrun = \"ignored\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	hooks := loadHooks(LoadConfig(home))
	if len(hooks) != 2 {
		t.Fatalf("want 2 hooks (unknown event dropped), got %+v", hooks)
	}
	if !hooks[0].matches("workspace.write") || hooks[0].matches("shell.exec") {
		t.Fatalf("pattern match: %+v", hooks[0])
	}
	if !hooks[1].matches("anything.at_all") || hooks[1].Timeout.Seconds() != 5 {
		t.Fatalf("empty match means every tool; timeout: %+v", hooks[1])
	}
}
