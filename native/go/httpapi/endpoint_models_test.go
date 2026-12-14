package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

// fakeModelsEndpoint serves an OpenAI-style /models listing.
func fakeModelsEndpoint(t *testing.T, ids ...string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/models") {
			http.NotFound(w, r)
			return
		}
		rows := make([]string, 0, len(ids))
		for _, id := range ids {
			rows = append(rows, `{"id":"`+id+`","object":"model"}`)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[` + strings.Join(rows, ",") + `]}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func useEndpointForProvider(t *testing.T, home, provider, base string) {
	t.Helper()
	t.Setenv("REMEDY_LIVE_MODELS", "1")
	if err := WriteConfig(DefaultConfigPath(home), ConfigMap{
		"llm_provider": provider,
		"llm_base_url": base,
	}); err != nil {
		t.Fatal(err)
	}
	InvalidateConfigCache()
}

func TestBuiltinCatalogBakesInNoModels(t *testing.T) {
	for _, pid := range providerCatalogOrder {
		if n := len(providerCatalog[pid].Models); n != 0 {
			t.Fatalf("%s bakes in %d models; models must come from the provider's endpoint", pid, n)
		}
		if m := defaultModelForProvider(pid); m != "" {
			t.Fatalf("%s bakes in default model %q", pid, m)
		}
	}
}

func TestListModelsNeverFallsBackToABakedInList(t *testing.T) {
	s, _ := newProvidersTestServer(t) // live listing off: endpoint unreachable
	for _, pid := range []string{"openai", "deepseek", "xai", "anthropic", "demo"} {
		_, body, text := doProvidersJSON(t, s, http.MethodGet, "/api/models?provider="+pid)
		for _, m := range body["models"].([]any) {
			row, _ := m.(map[string]any)
			if row["source"] == "catalog" {
				t.Fatalf("%s listed a baked-in model: %s", pid, text)
			}
		}
	}
}

func TestListModelsComeFromTheEndpoint(t *testing.T) {
	s, home := newProvidersTestServer(t)
	base := fakeModelsEndpoint(t, "deepseek-v9", "deepseek-v9-pro")
	useEndpointForProvider(t, home, "deepseek", base)

	_, body, text := doProvidersJSON(t, s, http.MethodGet, "/api/models?provider=deepseek")
	var ids []string
	for _, m := range body["models"].([]any) {
		row, _ := m.(map[string]any)
		if row["source"] != "endpoint" {
			t.Fatalf("non-endpoint row: %s", text)
		}
		ids = append(ids, fmtString(row["id"]))
	}
	if strings.Join(ids, ",") != "deepseek-v9,deepseek-v9-pro" {
		t.Fatalf("ids=%v body=%s", ids, text)
	}
	// Remedy recommends no model: with no choice of the owner's and none
	// from the provider, there is no default.
	if body["default"] != "" {
		t.Fatalf("default=%v, want none (the owner picks)", body["default"])
	}
}

func TestPickEndpointModelPrefersLastPickStillOffered(t *testing.T) {
	t.Setenv("REMEDY_LIVE_MODELS", "1")
	base := fakeModelsEndpoint(t, "m-new", "m-old")
	cfg := ConfigMap{"last_model_by_provider": map[string]any{"custom": "m-old"}}
	if got := pickEndpointModel(cfg, "custom", base, ""); got != "m-old" {
		t.Fatalf("got %q, want the last pick", got)
	}
	cfg = ConfigMap{"last_model_by_provider": map[string]any{"custom": "m-retired"}}
	if got := pickEndpointModel(cfg, "custom", base+"/", ""); got != "" {
		t.Fatalf("got %q, want no model when the last pick is gone (the owner picks)", got)
	}
	t.Setenv("REMEDY_LIVE_MODELS", "0")
	if got := pickEndpointModel(cfg, "custom", base+"//", ""); got != "" {
		t.Fatalf("listing off must not invent a model, got %q", got)
	}
}

func TestSetSessionLLMChecksTheEndpointList(t *testing.T) {
	s, home := newSessionLLMTestServer(t)
	base := fakeModelsEndpoint(t, "deepseek-v9")
	useEndpointForProvider(t, home, "deepseek", base)
	sid := createTestSession(t, s)

	code, body, text := doSessionLLMJSON(t, s, http.MethodPut, "/api/sessions/"+sid+"/llm", map[string]any{
		"provider": "deepseek", "model": "not-offered-zzz",
	})
	if code != http.StatusBadRequest || !strings.Contains(fmtString(body["detail"]), "not offered") {
		t.Fatalf("status=%d body=%s", code, text)
	}
	code, _, text = doSessionLLMJSON(t, s, http.MethodPut, "/api/sessions/"+sid+"/llm", map[string]any{
		"provider": "deepseek", "model": "deepseek-v9",
	})
	if code != http.StatusOK {
		t.Fatalf("offered model refused: status=%d body=%s", code, text)
	}
}

func TestSetSessionLLMAcceptsAnyModelWhenEndpointUnlisted(t *testing.T) {
	s, _ := newSessionLLMTestServer(t)
	t.Setenv("REMEDY_LIVE_MODELS", "0")
	sid := createTestSession(t, s)
	code, _, text := doSessionLLMJSON(t, s, http.MethodPut, "/api/sessions/"+sid+"/llm", map[string]any{
		"provider": "openai", "model": "gpt-from-the-future",
	})
	if code != http.StatusOK {
		t.Fatalf("a brand-new model id must not be refused by a baked-in list: %d %s", code, text)
	}
}

// The managed local runtime is listed where its own settings say it listens,
// even while another provider is the active one.
func TestListModelsFindsTheLocalRuntimeOnItsOwnPort(t *testing.T) {
	s, home := newProvidersTestServer(t)
	t.Setenv("REMEDY_LIVE_MODELS", "1")
	base := fakeModelsEndpoint(t, "gemma-local")
	if err := os.MkdirAll(filepath.Dir(rmbJSONPath(home)), 0o700); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rmbJSONPath(home), []byte(`{"enabled":true,"host":"127.0.0.1","port":`+u.Port()+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, body, text := doProvidersJSON(t, s, http.MethodGet, "/api/models?provider=rmb")
	if body["base_url"] != base || !strings.Contains(text, "gemma-local") {
		t.Fatalf("the local runtime's own address must be listed: %s", text)
	}
	// It serves one model: the one it loaded, which is the provider's default.
	if body["default"] != "gemma-local" {
		t.Fatalf("the loaded model is the provider's default: %s", text)
	}
}

func TestCustomLocalModelUsesAdvertisedWindow(t *testing.T) {
	t.Setenv("REMEDY_LIVE_MODELS", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"other","context_length":4096},{"id":"large","context_length":262144,"supported_parameters":["reasoning_effort","thinking_budget_tokens"]},{"id":"alt","max_model_len":32768},{"id":"bad","context_length":999999999}]}`))
	}))
	defer srv.Close()
	base := srv.URL + "/v1"
	cr, _ := promptBudgetServer(t, "llm_provider='custom'\nllm_model='large'\nllm_base_url='"+base+"'\nsetup_completed=true\n")
	// A second endpoint discovered by the local scheduler must not steal this turn.
	other := fakeModelsEndpoint(t, "unrelated")
	if err := os.MkdirAll(filepath.Dir(rmbJSONPath(cr.HomeDir)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rmbJSONPath(cr.HomeDir), []byte(`{"last_coresidence":{"reuse_base_url":"`+other+`"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	req := TurnRequest{SessionID: "window", Prompt: "Read note.txt"}
	live := cr.modelForTurn(req)
	if live == nil || live.ContextWindow() != 262144 {
		t.Fatalf("wrong live model window: %v", live)
	}
	p, err := cr.assemblePrompt(req, live)
	if err != nil || !strings.Contains(p.System, "262144") || p.NoTools {
		t.Fatalf("local work prompt: %.150s %v", p.System, err)
	}
	for id, want := range map[string]int{"missing": 0, "bad": 0, "alt": 32768, "other": 4096} {
		if got, params := customLocalOptions("custom-local", base, "", id); got != want || params.Effort || params.Budget {
			t.Errorf("%s window = %d, want %d", id, got, want)
		}
	}
	if _, params := customLocalOptions("custom-local", base, "", "large"); !params.Effort || !params.Budget {
		t.Fatal("selected model lost advertised controls")
	}
	t.Setenv("REMEDY_LIVE_MODELS", "0")
	if n, params := customLocalOptions("custom", base, "", "large"); n != 0 || params.Effort || params.Budget {
		t.Error("used discovery when disabled")
	}
}

func TestSavedUnkeyedEndpointCanAnswerChat(t *testing.T) {
	t.Setenv("REMEDY_LIVE_MODELS", "1")
	t.Setenv("REMEDY_LLM_API_KEY", "stale-default")
	seen := make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unkeyed endpoint received an authorization header")
		}
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"large","context_length":131072,"supported_parameters":["reasoning_effort"]}]}`))
			return
		}
		var body map[string]any
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&body) != nil {
			http.NotFound(w, r)
			return
		}
		seen <- body["model"] == "large" && body["reasoning_effort"] == "medium"
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	cr, _ := promptBudgetServer(t, "llm_provider='custom-lab'\nllm_model='large'\nthinking_level='medium'\nsetup_completed=true\n[custom_providers.custom-lab]\nlabel='Lab'\nauth='none'\nbase_url='"+srv.URL+"/v1'\n")
	cfg := LoadConfig(cr.HomeDir)
	if providerCredentialsReady(cfg, "custom-missing", "") {
		t.Fatal("unknown endpoint considered ready")
	}
	if resolveProviderAPIKey(cfg, "custom-lab", cr.HomeDir) != "" {
		t.Fatal("inherited a default key")
	}
	t.Setenv("REMEDY_LLM_API_KEY", "")
	live := ResolveChatModel(cr.HomeDir, "custom-lab", "large", "")
	if live.ContextWindow() != 131072 {
		t.Fatalf("unavailable saved endpoint or wrong window: %T", live)
	}
	ch, err := live.Stream(context.Background(), cognition.Turn{})
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
	select {
	case ok := <-seen:
		if !ok {
			t.Fatal("lost selected model or effort")
		}
	default:
		t.Fatal("no completion request")
	}
	if err := editConfig(cr.HomeDir, func(c ConfigMap) {
		c["custom_providers"] = map[string]any{"custom-lab": map[string]any{"base_url": srv.URL + "/v1", "auth": "api_key"}}
	}); err != nil {
		t.Fatal(err)
	}
	if providerCredentialsReady(LoadConfig(cr.HomeDir), "custom-lab", "") {
		t.Fatal("keyed endpoint accepted without credentials")
	}
}
