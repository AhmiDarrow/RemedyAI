package httpapi

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

func TestVaultStudioTurnUsesScopedModelToolsAndProfile(t *testing.T) {
	var rounds atomic.Int32
	model := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ToolChoice string           `json:"tool_choice"`
			Messages   []map[string]any `json:"messages"`
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("invalid model adapter request")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch rounds.Add(1) {
		case 1:
			if request.ToolChoice != "required" {
				t.Error("calculator selection did not require a tool")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"tool-fixture","function":{"name":"multiply","arguments":"{\"left\":19,\"right\":23}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
		case 2:
			wire, _ := json.Marshal(request.Messages)
			if !strings.Contains(string(wire), `"content":"437"`) || request.ToolChoice != "" {
				t.Error("second model round lacked the actual tool result")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"The product is 437."},"finish_reason":"stop"}]}`+"\n\n")
		default:
			t.Error("unexpected model round")
			w.WriteHeader(400)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer model.Close()

	profile := t.TempDir()
	fallback := filepath.Join(t.TempDir(), "ordinary")
	t.Setenv("REMEDY_HOME", fallback)
	original, err := OpenCLIStore(filepath.Join(profile, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	original.Close()
	roots := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: model.Certificate().Raw})
	conf, _ := json.Marshal(vaultLocalModel{Origin: model.URL, Certificate: string(roots), Model: "fixture"})
	if err := os.WriteFile(filepath.Join(profile, "vault-local-model.json"), conf, 0o600); err != nil {
		t.Fatal(err)
	}
	protected, closeProfile, err := OpenVaultProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer closeProfile()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		protected.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	create := call("POST", "/api/sessions", `{"title":"Protected turn fixture"}`)
	var session ChatSession
	if create.Code != http.StatusOK || json.Unmarshal(create.Body.Bytes(), &session) != nil || session.ID == "" {
		t.Fatalf("could not create protected session: %d %s", create.Code, create.Body)
	}
	base := "/api/sessions/" + session.ID
	turn := call("POST", base+"/messages/stream", `{"message":"Multiply 19 and 23","vault_calculator":true}`)
	stream := turn.Body.String()
	if turn.Code != http.StatusOK || !strings.Contains(stream, "The product is 437.") ||
		!strings.Contains(stream, `"status":"ok"`) || !strings.Contains(stream, "tool_result") {
		t.Fatalf("protected turn did not complete: %d %s", turn.Code, stream)
	}
	history := call("GET", base+"/messages", "")
	if !strings.Contains(history.Body.String(), "Multiply 19 and 23") ||
		!strings.Contains(history.Body.String(), "The product is 437.") ||
		!strings.Contains(history.Body.String(), "tool-fixture") {
		t.Fatalf("protected turn did not persist: %s", history.Body)
	}
	turns, _ := filepath.Glob(filepath.Join(profile, "sessions", session.ID, "turns", "*.jsonl"))
	if len(turns) != 1 {
		t.Fatalf("expected one protected turn log: %v", turns)
	}
	foundEvidence := false
	if err := readTurnRecords(turns[0], func(rec turnRecord) bool {
		for _, block := range rec.Blocks {
			if rec.T == "message" && block.Type == "tool_result" && block.Name == "multiply" &&
				len(block.Content) == 1 && block.Content[0].Text == "437" {
				foundEvidence = true
				return false
			}
		}
		return true
	}); err != nil || !foundEvidence {
		t.Fatalf("protected turn log is missing its tool evidence: %v", err)
	}
	if _, err := os.Stat(fallback); !os.IsNotExist(err) {
		t.Fatalf("ordinary profile was created or accessed: %v", err)
	}
	if (vaultTools{}).Decide(t.Context(), cognition.ToolCall{Name: "shell.exec"}) != cognition.Deny {
		t.Fatal("protected execution accepted an ordinary host tool")
	}
}

func TestVaultStudioTurnNeverResolvesOrdinaryProvider(t *testing.T) {
	profile := t.TempDir()
	fallback := filepath.Join(t.TempDir(), "ordinary-provider")
	t.Setenv("REMEDY_HOME", fallback)
	t.Setenv("REMEDY_LLM_PROVIDER", "openai")
	t.Setenv("REMEDY_LLM_BASE_URL", "http://127.0.0.1:1/v1")
	store, err := OpenCLIStore(filepath.Join(profile, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	protected, closeProfile, err := OpenVaultProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer closeProfile()
	w := httptest.NewRecorder()
	protected.ServeHTTP(w, httptest.NewRequest("POST", "/api/sessions/disposable/messages/stream",
		strings.NewReader(`{"message":"do not open the ordinary profile"}`)))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured vault accepted a turn: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(fallback); !os.IsNotExist(err) {
		t.Fatalf("ordinary profile was initialized: %v", err)
	}
}
