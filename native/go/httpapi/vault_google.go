package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type vaultGoogle struct {
	home string
	mu   sync.Mutex
	flow *vaultGoogleFlow
}

type vaultGoogleFlow struct {
	state  string
	server *http.Server
	code   string
	denied bool
}

const vaultGoogleCallback = "/api/assistant/google/callback"

func (g *vaultGoogle) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clearLocked()
}

func (g *vaultGoogle) clearLocked() {
	if g.flow != nil {
		_ = g.flow.server.Close()
		g.flow = nil
	}
}

func (g *vaultGoogle) start(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Consent     bool     `json:"consent"`
		Permissions []string `json:"permissions"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil ||
		!body.Consent || len(body.Permissions) == 0 {
		http.Error(w, "Choose the Google read permissions and confirm account access.", http.StatusBadRequest)
		return
	}
	for _, permission := range body.Permissions {
		if permission != googleMailRead && permission != googleCalendarRead {
			http.Error(w, "This Google connector accepts read permissions only.", http.StatusBadRequest)
			return
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		http.Error(w, "Could not open the local Google callback.", http.StatusServiceUnavailable)
		return
	}
	address := listener.Addr().String()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clearLocked()
	link, err := buildGoogleOAuth(g.home, "http://"+address+vaultGoogleCallback, body.Permissions)
	if err != nil {
		listener.Close()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	flow := &vaultGoogleFlow{state: link["state"].(string)}
	flow.server = &http.Server{
		ReadHeaderTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second,
		IdleTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			if r.Method != http.MethodGet || r.Host != address || r.URL.Path != vaultGoogleCallback ||
				subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("state")), []byte(flow.state)) != 1 {
				http.NotFound(w, r)
				return
			}
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.flow != flow || flow.code != "" || flow.denied {
				http.Error(w, "This Google sign-in has ended.", http.StatusConflict)
				return
			}
			code := r.URL.Query().Get("code")
			if r.URL.Query().Get("error") != "" || strings.TrimSpace(code) == "" || len(code) > 4096 {
				flow.denied = true
				http.Error(w, "Google sign-in did not complete. Return to Remedy.", http.StatusBadRequest)
				return
			}
			flow.code = code
			_, _ = w.Write([]byte("Return to Remedy to finish Google sign-in."))
		}),
	}
	g.flow = flow
	go func() { _ = flow.server.Serve(listener) }()
	time.AfterFunc(4*time.Minute, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.flow == flow {
			g.clearLocked()
		}
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(link)
}

func (g *vaultGoogle) finish(w http.ResponseWriter, r *http.Request) {
	var body struct {
		State string `json:"state"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil {
		http.Error(w, "Invalid Google sign-in request.", http.StatusBadRequest)
		return
	}
	g.mu.Lock()
	flow := g.flow
	if flow == nil || subtle.ConstantTimeCompare([]byte(body.State), []byte(flow.state)) != 1 {
		g.mu.Unlock()
		http.Error(w, "Google sign-in expired. Start again.", http.StatusGone)
		return
	}
	if flow.code == "" && !flow.denied {
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"pending"}`))
		return
	}
	code, denied := flow.code, flow.denied
	flow.code = ""
	g.clearLocked()
	g.mu.Unlock()
	if denied {
		http.Error(w, "Google sign-in did not complete.", http.StatusBadRequest)
		return
	}
	if _, err := completeGoogleOAuthContext(r.Context(), g.home, code, body.State); err != nil {
		http.Error(w, "Google could not finish sign-in in the protected vault.", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"connected"}`))
}
func (t vaultTools) googlePermission(name string) bool {
	if t.home == "" {
		return false
	}
	switch name {
	case "vault_gmail_list":
		return googleMailCalendarAvailable(t.home, googleMailRead)
	case "vault_calendar_list":
		return googleMailCalendarAvailable(t.home, googleCalendarRead)
	default:
		return false
	}
}

func (t vaultTools) googleSchemas() []map[string]any {
	var out []map[string]any
	if t.googlePermission("vault_gmail_list") {
		out = append(out, vaultHostSchema("vault_gmail_list", "List up to five matching Gmail messages from the authorized read-only account.", "query"))
	}
	if t.googlePermission("vault_calendar_list") {
		out = append(out, vaultHostSchema("vault_calendar_list", "List upcoming events from the authorized read-only Google calendar."))
	}
	return out
}

func (t vaultTools) googleRead(ctx context.Context, call cognition.ToolCall, result cognition.ToolResult) cognition.ToolResult {
	if !t.googlePermission(call.Name) || len(call.Input) > 1024 {
		result.Err = "The necessary read permission is not enabled in protected Studio."
		return result
	}
	var input map[string]any
	if json.Unmarshal(call.Input, &input) != nil || input == nil {
		result.Err = "Google read requires an object."
		return result
	}
	var rows map[string]any
	var err error
	if call.Name == "vault_gmail_list" {
		query, _ := input["query"].(string)
		rows, err = toolMailListGoogle(ctx, t.home, map[string]any{"query": query, "limit": 5})
	} else {
		rows, err = toolCalendarListGoogle(ctx, t.home, map[string]any{"days": 7, "limit": 8})
	}
	if err != nil || rows["ok"] != true {
		result.Err = "Could not read the authorized Google account."
		return result
	}
	result.Output, _ = json.Marshal(rows)
	if len(result.Output) > 24<<10 {
		result.Output = nil
		result.Err = "The Google response exceeded the protected tool output limit."
	}
	return result
}
