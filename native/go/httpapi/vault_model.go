package httpapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/providers"
)

// vaultLocalModel is read only from the Windows service's private profile.
// It has no configured-provider, environment, proxy or cloud fallback.
type vaultLocalModel struct {
	Origin      string `json:"origin"`
	Certificate string `json:"certificate"`
	Model       string `json:"model"`
	APIKey      string `json:"api_key"`
}

type vaultRunner struct {
	adapter providers.OpenAICompat
	tools   vaultTools
	host    vaultHostTools
}

func openVaultModel(home string) (*vaultRunner, error) {
	file, err := os.Open(filepath.Join(home, "vault-local-model.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var cfg vaultLocalModel
	if err := json.NewDecoder(io.LimitReader(file, 32<<10)).Decode(&cfg); err != nil {
		return nil, fmt.Errorf("read local vault model: %w", err)
	}
	base, err := url.Parse(cfg.Origin)
	if err != nil || base.Scheme != "https" || base.User != nil || base.Port() == "" ||
		(base.Path != "" && base.Path != "/") || base.RawQuery != "" || base.Fragment != "" ||
		strings.TrimSpace(cfg.Model) == "" {
		return nil, errors.New("vault model requires a loopback HTTPS origin and a model id")
	}
	ip := net.ParseIP(base.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, errors.New("vault model must use a loopback address")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(cfg.Certificate)) {
		return nil, errors.New("vault model requires a pinned TLS certificate")
	}
	client := &http.Client{
		Timeout: 120 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots},
			ResponseHeaderTimeout: 45 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("local vault model returned a redirect")
		},
	}
	tool := map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "multiply",
			"description": "Multiply two integers. Use it when asked to calculate a product.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"left":  map[string]any{"type": "integer"},
					"right": map[string]any{"type": "integer"},
				},
				"required":             []string{"left", "right"},
				"additionalProperties": false,
			},
		},
	}
	memory := map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "search_vault_memory",
			"description": "Find previously saved notes about a topic inside the current protected profile.",
			"parameters": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"query": map[string]any{"type": "string"}},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
	}
	return &vaultRunner{adapter: providers.OpenAICompat{
		BaseURL: strings.TrimSuffix(base.String(), "/") + "/v1", Model: cfg.Model,
		HTTPClient: client, APIKey: cfg.APIKey, Tools: []map[string]any{tool, memory}, NCtx: 4096, LocalFit: true,
		Gen: providers.GenerationOptions{MaxOutputTokens: 512},
	}}, nil
}

func (runner *vaultRunner) RunTurn(parent context.Context, req TurnRequest, emit func(string) error) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	var emission sync.Mutex
	var emitErr error
	hasHostEvidence := req.VaultHostTools == ""
	safeEmit := func(token string) {
		emission.Lock()
		defer emission.Unlock()
		if !hasHostEvidence {
			if strings.HasPrefix(token, "@@text:") {
				return
			}
			if strings.HasPrefix(token, "@@tool_result:") && isVaultHostTool(parseToolResultToken(token).Name) {
				hasHostEvidence = true
			}
		}
		if emitErr == nil {
			emitErr = emit(token)
			if emitErr != nil {
				cancel()
			}
		}
	}
	adapter := runner.adapter
	if !req.VaultCalculator && req.VaultHostTools == "" {
		adapter.Tools = append(append([]map[string]any(nil), adapter.Tools...), runner.tools.googleSchemas()...)
	}
	model := &emittingModel{inner: vaultModelRounds{adapter: adapter, requireTool: req.VaultCalculator, hostTools: req.VaultHostTools}, emit: safeEmit}
	toolset := vaultTurnTools{local: runner.tools, selection: req.VaultHostTools}
	if req.VaultHostTools != "" {
		toolset.host = &runner.host
		toolset.sessionID = req.SessionID
		toolset.emit = safeEmit
	}
	engine := cognition.Engine{
		Model: model, Tools: &emittingTools{inner: toolset, emit: safeEmit}, Policy: toolset,
		Config: cognition.Config{MaxIterations: 6, MaxToolCalls: 4, MaxLengthContinues: 1},
	}
	history := req.History
	if req.VaultHostTools != "" {
		// Host execution starts from the current request. Replaying prior replies
		// can cause small models to reuse an earlier result instead of acting.
		history = nil
	}
	messages := append(historyMessages(history), cognition.UserText(req.Prompt))
	outcome := engine.RunTurn(ctx, cognition.Turn{
		System: "You are Remedy in the protected Studio. Respond to the current user. " +
			"To multiply two integers, call multiply with integer arguments left and right. " +
			"To find previously saved notes, call search_vault_memory. For a host action, use the appropriate tool and ground your answer in its result. Continue using tools as needed to finish the request. /no_think",
		Messages: messages,
	})
	if emitErr != nil {
		return emitErr
	}
	if errors.Is(outcome.Err, context.DeadlineExceeded) && parent.Err() == nil {
		return errors.New("the local vault model timed out")
	}
	if outcome.Err == nil && req.VaultHostTools != "" {
		for _, result := range outcome.Results {
			if toolset.allowsHost(result.Name) {
				return nil
			}
		}
		return errors.New("the local model did not use a host tool for this request")
	}
	return outcome.Err
}

type vaultModelRounds struct {
	adapter     providers.OpenAICompat
	requireTool bool
	hostTools   string
}

func (m vaultModelRounds) ContextWindow() int { return m.adapter.ContextWindow() }

func (m vaultModelRounds) Stream(ctx context.Context, turn cognition.Turn) (<-chan cognition.ModelEvent, error) {
	model := m.adapter
	if turn.Iteration > 4 || (m.hostTools != "all" && turn.Iteration > 1) {
		model.Tools = nil
	} else if m.requireTool {
		model.RequireTool = true
		model.Tools = model.Tools[:1] // The desktop explicitly selected the calculator.
	} else if m.hostTools != "" {
		hostSchemas := []map[string]any{
			vaultHostSchema("workspace_read", "Read a text file relative to the desktop-selected workspace.", "path"),
			vaultHostSchema("workspace_write", "Create or replace a UTF-8 file under the selected workspace.", "path", "content"),
			vaultHostSchema("workspace_edit", "Replace one exact match in a UTF-8 file under the selected workspace.", "path", "old_string", "new_string"),
			vaultHostSchema("workspace_glob", "Find files by glob pattern under the selected workspace.", "pattern"),
			vaultHostSchema("workspace_grep", "Search workspace files using a regular expression.", "pattern"),
			vaultHostSchema("sandbox_command", "Run a command in an isolated Windows Command Prompt with no network or project access.", "command"),
			vaultHostSchema("workspace_git_status", "Run git status in the desktop-selected workspace."),
			vaultHostSchema("alongside_fetch", "Open a public website as readable text in Alongside and share its contents with the user.", "url"),
			vaultHostSchema("browser_open", "Open an HTTPS address in the signed-in user browser.", "url"),
			vaultHostSchema("github_public_issue", "Read a public GitHub issue by repository and issue number.", "owner", "repository", "number"),
		}
		if m.hostTools == "workspace_read" {
			model.Tools = hostSchemas[:1]
			model.RequireTool = true
		} else {
			model.Tools = hostSchemas
			model.RequireTool = turn.Iteration == 1
			if model.RequireTool {
				turn.System += " The next response must call a provided host tool for the current request. A result from a previous request cannot replace a new tool call."
			}
		}
	}
	return model.Stream(ctx, turn)
}

type vaultTurnTools struct {
	local     vaultTools
	host      *vaultHostTools
	selection string
	sessionID string
	emit      func(string)
}

func (tools vaultTurnTools) allowsHost(name string) bool {
	return tools.host != nil && ((tools.selection == "all" && isVaultHostTool(name)) ||
		(tools.selection == "workspace_read" && name == "workspace_read"))
}

func (tools vaultTurnTools) Decide(ctx context.Context, call cognition.ToolCall) cognition.Decision {
	if tools.allowsHost(call.Name) {
		return cognition.Allow // The desktop applies the owner's per-turn or per-action choice.
	}
	return tools.local.Decide(ctx, call)
}

func (tools vaultTurnTools) Execute(ctx context.Context, call cognition.ToolCall) cognition.ToolResult {
	if tools.allowsHost(call.Name) {
		return tools.host.execute(ctx, tools.sessionID, call, tools.emit)
	}
	return tools.local.Execute(ctx, call)
}

// vaultTools has no project path, OS handle, network, shell, or vault token.
// The service never loads the ordinary desktop tool registry.
type vaultTools struct {
	store *sessionStore
	home  string
}

func (tools vaultTools) Decide(_ context.Context, call cognition.ToolCall) cognition.Decision {
	if tools.googlePermission(call.Name) {
		return cognition.Allow
	}
	if call.Name == "multiply" || call.Name == "search_vault_memory" {
		return cognition.Allow
	}
	return cognition.Deny
}

func (tools vaultTools) Execute(ctx context.Context, call cognition.ToolCall) cognition.ToolResult {
	result := cognition.ToolResult{ID: call.ID, Name: call.Name}
	if call.Name == "vault_gmail_list" || call.Name == "vault_calendar_list" {
		return tools.googleRead(ctx, call, result)
	}
	if call.Name == "search_vault_memory" {
		return tools.memoryLookup(call, result)
	}
	var args struct {
		Left  *int64 `json:"left"`
		Right *int64 `json:"right"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(call.Input)))
	decoder.DisallowUnknownFields()
	if call.Name != "multiply" || decoder.Decode(&args) != nil || args.Left == nil || args.Right == nil ||
		*args.Left < -1_000_000_000 || *args.Left > 1_000_000_000 || *args.Right < -1_000_000_000 || *args.Right > 1_000_000_000 {
		result.Err = "multiply requires two integers between -1000000000 and 1000000000"
		return result
	}
	result.Output = []byte(strconv.FormatInt((*args.Left)*(*args.Right), 10))
	return result
}
func (tools vaultTools) memoryLookup(call cognition.ToolCall, result cognition.ToolResult) cognition.ToolResult {
	var args struct {
		Query string `json:"query"`
	}
	if tools.store == nil || json.Unmarshal(call.Input, &args) != nil ||
		strings.TrimSpace(args.Query) == "" || len(args.Query) > 512 {
		result.Err = "memory lookup requires a query of at most 512 bytes"
		return result
	}
	rows, err := tools.store.searchMemoryWords(args.Query, 5)
	if err != nil {
		result.Err = "protected memory search failed"
		return result
	}
	type match struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	matches := make([]match, 0, len(rows))
	for _, row := range rows {
		matches = append(matches, match{Title: truncStr(row.Title, 160), Content: truncStr(row.Content, 600)})
	}
	result.Output, _ = json.Marshal(matches)
	return result
}
