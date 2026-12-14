package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// The desktop sends its model picker's provider and model with every message
// and reads the picker again only on settings_updated. A saved endpoint or a
// new model that sent no event kept answering on the old endpoint until the
// app was restarted.
func TestSavedEndpointAndModelChangesTellOpenWindows(t *testing.T) {
	s, _ := newProvidersTestServer(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "qwen3"}}})
	}))
	t.Cleanup(upstream.Close)
	ch := s.events.subscribe()
	defer s.events.unsubscribe(ch)

	settingsEvent := func(want string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-ch:
				if ev.Type != "settings_updated" {
					continue
				}
				if !slices.Contains(ev.Changes, want) {
					t.Fatalf("settings_updated names %v, want %q in it", ev.Changes, want)
				}
				raw, _ := json.Marshal(ev)
				if !strings.Contains(string(raw), `"changes":[`) {
					t.Fatalf("event payload carries no changes: %s", raw)
				}
				return
			case <-deadline:
				t.Fatalf("no settings_updated naming %q", want)
			}
		}
	}

	code, body, text := doProvidersBody(t, s, http.MethodPost, "/api/providers/custom", map[string]any{
		"name": "Lab box", "base_url": upstream.URL + "/v1",
	})
	if code != http.StatusOK {
		t.Fatalf("save status=%d body=%s", code, text)
	}
	settingsEvent("custom_providers")

	code, _, text = doProvidersBody(t, s, http.MethodPut, "/api/settings", map[string]any{
		"llm_provider": body["id"], "llm_model": "qwen3",
	})
	if code != http.StatusOK {
		t.Fatalf("settings status=%d body=%s", code, text)
	}
	settingsEvent("llm_provider")

	code, _, text = doProvidersBody(t, s, http.MethodDelete, "/api/providers/custom/"+body["id"].(string), nil)
	if code != http.StatusConflict {
		t.Fatalf("active endpoint deletion status=%d body=%s", code, text)
	}

	// Move off the active endpoint before removing it. A rejected deletion
	// must not send a spurious custom_providers change to the open windows.
	code, _, text = doProvidersBody(t, s, http.MethodPut, "/api/settings", map[string]any{
		"llm_provider": "demo", "llm_model": "demo",
	})
	if code != http.StatusOK {
		t.Fatalf("switch status=%d body=%s", code, text)
	}
	settingsEvent("llm_provider")

	code, _, text = doProvidersBody(t, s, http.MethodDelete, "/api/providers/custom/"+body["id"].(string), nil)
	if code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", code, text)
	}
	settingsEvent("custom_providers")
}
