package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

const vaultHostResultLimit = 32 << 10

type vaultHostRequest struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type vaultHostResult struct {
	Output string `json:"output"`
	Error  string `json:"error"`
}

type vaultPendingTool struct {
	ctx       context.Context
	sessionID string
	response  chan vaultHostResult
}

type vaultHostTools struct {
	mu      sync.Mutex
	pending map[string]vaultPendingTool
}

func isVaultHostTool(name string) bool {
	switch name {
	case "workspace_read", "workspace_write", "workspace_edit", "workspace_glob", "workspace_grep", "sandbox_command", "alongside_fetch", "workspace_git_status", "browser_open", "github_public_issue":
		return true
	default:
		return false
	}
}

func vaultHostSchema(name, description string, fields ...string) map[string]any {
	properties := make(map[string]any, len(fields))
	for _, field := range fields {
		properties[field] = map[string]any{"type": "string"}
	}
	return map[string]any{"type": "function", "function": map[string]any{
		"name": name, "description": description,
		"parameters": map[string]any{
			"type": "object", "properties": properties, "required": append([]string{}, fields...), "additionalProperties": false,
		},
	}}
}

func (host *vaultHostTools) execute(ctx context.Context, sessionID string, call cognition.ToolCall, emit func(string)) cognition.ToolResult {
	result := cognition.ToolResult{ID: call.ID, Name: call.Name}
	if !isVaultHostTool(call.Name) || len(call.Input) > 32<<10 {
		result.Err = "this host tool request is outside the supported scope"
		return result
	}
	id := newSessionID()
	wire, err := json.Marshal(vaultHostRequest{ID: id, Name: call.Name, Args: call.Input})
	if err != nil {
		result.Err = "the host tool arguments are invalid"
		return result
	}
	response := make(chan vaultHostResult, 1)
	host.mu.Lock()
	if host.pending == nil {
		host.pending = make(map[string]vaultPendingTool)
	}
	host.pending[id] = vaultPendingTool{ctx: ctx, sessionID: sessionID, response: response}
	host.mu.Unlock()
	defer func() {
		host.mu.Lock()
		delete(host.pending, id)
		host.mu.Unlock()
	}()

	emit("@@vault_host_request:" + string(wire))
	select {
	case reply := <-response:
		result.Output = []byte(reply.Output)
		result.Err = reply.Error
	case <-ctx.Done():
		result.Err = "the protected turn ended before the desktop returned a tool result"
	}
	return result
}

func (host *vaultHostTools) receive(w http.ResponseWriter, r *http.Request) {
	var reply vaultHostResult
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*vaultHostResultLimit+4096)).Decode(&reply); err != nil ||
		len(reply.Output)+len(reply.Error) > vaultHostResultLimit {
		http.Error(w, "invalid host tool result", http.StatusBadRequest)
		return
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	id := r.PathValue("call")
	pending, ok := host.pending[id]
	if !ok || pending.sessionID != r.PathValue("id") || pending.ctx.Err() != nil {
		http.NotFound(w, r)
		return
	}
	delete(host.pending, id)
	pending.response <- reply
	w.WriteHeader(http.StatusNoContent)
}

func protectedHostSelection(protectedProfile bool, req sendMessageRequest) string {
	if !protectedProfile || req.VaultCalculator {
		return ""
	}
	if req.VaultHostTools == "workspace_read" || req.VaultHostTools == "all" {
		return req.VaultHostTools
	}
	return ""
}
