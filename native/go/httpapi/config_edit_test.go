package httpapi

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestOverlappingSettingChangesAllStay(t *testing.T) {
	home := t.TempDir()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := editConfig(home, func(cfg ConfigMap) { cfg[fmt.Sprintf("k%d", i)] = int64(i) }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if cfg := LoadConfig(home); len(cfg) != 20 {
		t.Fatalf("%d of 20 changes kept: %v", len(cfg), cfg)
	}
}

// A slip while editing config.toml by hand must not cost the rest of it.
func TestABrokenSettingsFileIsNotOverwritten(t *testing.T) {
	home := t.TempDir()
	if err := editConfig(home, func(cfg ConfigMap) { cfg["user_name"] = "Ahmi" }); err != nil {
		t.Fatal(err)
	}
	broken := `user_name = "Ahmi` + "\n" + `theme = "sun"` + "\n"
	path := DefaultConfigPath(home)
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cfgString(LoadConfig(home), "user_name", ""); got != "Ahmi" {
		t.Errorf("the last good settings are not used: %q", got)
	}
	s := &Server{homeDir: home}
	_, applied := s.applySettingsUpdate(map[string]any{"user_name": "Test User"})
	for name, err := range map[string]error{
		"edit":     editConfig(home, func(cfg ConfigMap) { cfg["theme"] = "moon" }),
		"settings": applied,
	} {
		if err == nil || !strings.Contains(err.Error(), "could not be read") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if raw, _ := os.ReadFile(path); string(raw) != broken {
		t.Fatalf("the file was rewritten: %s", raw)
	}
}
