package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/mind/prompt"
	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
	"github.com/AhmiDarrow/RemedyAI/native/go/tokens"
)

// What a one-word message costs before the model reads a word of it: the
// tool definitions, the system prompt and the turn context, as sent. "hi"
// was about 6,700 input tokens on a local model and 10,000 on a cloud one
// before these limits; the limits leave room to grow, not to double.
const (
	// A cloud model keeps its tools on small talk (they are the cached prefix
	// of every request, and she may react or look something up).
	hiBudgetCloudTotal   = 8_000
	hiBudgetCloudPrompt  = 2_800 // system + turn context
	hiBudgetScriptTool   = 3_000 // the run tool and its catalog
	hiBudgetLocalRequest = 300   // a local model's small talk: slim system, no tools
)

func promptBudgetServer(t *testing.T, config string) (*CognitionTurnRunner, string) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	cr := NewCognitionTurnRunner(nil)
	cr.HomeDir = home
	s, err := New(Config{DBPath: filepath.Join(home, "m.db"), HomeDir: home, TurnRunner: cr})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return cr, home
}

func TestPromptBudgetForACloudHi(t *testing.T) {
	cr, home := promptBudgetServer(t, "llm_provider = \"anthropic\"\nllm_model = \"claude-sonnet-4-5\"\nsetup_completed = true\n")
	toolTokens, runTokens := 0, 0
	for _, d := range cr.shapeToolSurface(nil, cr.registryToolSurface(false)) {
		n := tokens.Count(d.ID) + tokens.Count(d.Description) + tokens.Count(string(d.InputSchema))
		toolTokens += n
		if d.ID == codeRunTool {
			runTokens = n
		}
	}
	for _, chat := range []bool{false, true} {
		n, err := prompt.AssembleNative(cr.nativePromptEnv(LoadConfig(home)),
			map[string]any{"message": "hi", "session_id": "s1", "chat_mode": chat})
		if err != nil {
			t.Fatal(err)
		}
		promptTokens := tokens.Count(n.System) + tokens.Count(n.Context)
		t.Logf("chat=%v: system+context %d, tools %d (run %d), total %d", chat, promptTokens, toolTokens, runTokens, promptTokens+toolTokens)
		if n.NoTools {
			t.Errorf("chat=%v: a cloud model keeps its tools on small talk", chat)
		}
		if promptTokens > hiBudgetCloudPrompt {
			t.Errorf("chat=%v: system + turn context for \"hi\" is %d tokens, over %d", chat, promptTokens, hiBudgetCloudPrompt)
		}
		if total := promptTokens + toolTokens; total > hiBudgetCloudTotal {
			t.Errorf("chat=%v: \"hi\" costs %d input tokens before the message, over %d", chat, total, hiBudgetCloudTotal)
		}
		for _, s := range n.Sections {
			if s.Name == "skills" {
				t.Errorf("chat=%v: small talk carries the skills catalog", chat)
			}
		}
	}
	if runTokens == 0 || runTokens > hiBudgetScriptTool {
		t.Errorf("the run tool is %d tokens, want 1..%d", runTokens, hiBudgetScriptTool)
	}
}

// The whole request, as a local model receives it, for "hi": the slim
// system says to answer without tools, so no tool definitions go with it.
func TestPromptBudgetForALocalHi(t *testing.T) {
	var (
		mu     sync.Mutex
		bodies [][]byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"recorded"}}`))
	}))
	defer srv.Close()
	cr, home := promptBudgetServer(t, "llm_provider = \"anthropic\"\nllm_model = \"claude-sonnet-4-5\"\nllm_base_url = \""+
		srv.URL+"\"\nsetup_completed = true\n")
	if err := secret.SetProviderSecret(home, "anthropic", "sk-ant-test"); err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{"hi", "fix the failing test in main.go"} {
		mu.Lock()
		bodies = nil
		mu.Unlock()
		_ = cr.RunTurn(context.Background(), TurnRequest{Prompt: msg, SessionID: "s1"}, func(string) error { return nil })
		mu.Lock()
		if len(bodies) == 0 {
			mu.Unlock()
			t.Fatalf("%q: no request reached the model", msg)
		}
		body := bodies[0]
		mu.Unlock()
		var req struct {
			Tools []json.RawMessage `json:"tools"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		n := tokens.Count(string(body))
		t.Logf("%q: request %d tokens, %d tools", msg, n, len(req.Tools))
		if msg == "hi" {
			if len(req.Tools) != 0 || n > hiBudgetLocalRequest {
				t.Errorf("a local \"hi\" sent %d tools and %d tokens, want none and at most %d", len(req.Tools), n, hiBudgetLocalRequest)
			}
		} else if len(req.Tools) == 0 {
			t.Errorf("a local work turn must keep its tools")
		}
	}
}
