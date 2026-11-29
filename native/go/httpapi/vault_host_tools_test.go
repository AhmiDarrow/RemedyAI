package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

func TestVaultHostReplyRequiresPendingSessionAndIsSingleUse(t *testing.T) {
	host := &vaultHostTools{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	events := make(chan string, 1)
	results := make(chan cognition.ToolResult, 1)
	go func() {
		results <- host.execute(ctx, "session-a", cognition.ToolCall{
			ID: "call-a", Name: "workspace_read", Input: json.RawMessage(`{"path":"fixture.txt"}`),
		}, func(event string) { events <- event })
	}()
	var pending vaultHostRequest
	select {
	case event := <-events:
		if err := json.Unmarshal([]byte(strings.TrimPrefix(event, "@@vault_host_request:")), &pending); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	reply := func(session, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.SetPathValue("id", session)
		req.SetPathValue("call", pending.ID)
		out := httptest.NewRecorder()
		host.receive(out, req)
		return out.Code
	}
	if got := reply("session-b", `{"output":"wrong session"}`); got != http.StatusNotFound {
		t.Fatalf("wrong session accepted: %d", got)
	}
	if got := reply("session-a", `{"output":"`+strings.Repeat("a", vaultHostResultLimit+1)+`"}`); got != http.StatusBadRequest {
		t.Fatalf("oversized reply accepted: %d", got)
	}
	if got := reply("session-a", `{"output":"approved result"}`); got != http.StatusNoContent {
		t.Fatalf("pending reply rejected: %d", got)
	}
	got := <-results
	if string(got.Output) != "approved result" || got.Err != "" {
		t.Fatalf("unexpected tool result: %+v", got)
	}
	if got := reply("session-a", `{"output":"replay"}`); got != http.StatusNotFound {
		t.Fatalf("replay accepted: %d", got)
	}
}

func TestVaultHostReadSelectionCannotDispatchOtherHostTools(t *testing.T) {
	ctx := context.Background()
	tools := vaultTurnTools{host: &vaultHostTools{}, selection: "workspace_read"}
	if tools.Decide(ctx, cognition.ToolCall{Name: "workspace_read"}) != cognition.Allow {
		t.Fatal("read selection did not admit the read tool")
	}
	for _, name := range []string{"workspace_git_status", "browser_open", "github_public_issue"} {
		call := cognition.ToolCall{Name: name}
		if tools.Decide(ctx, call) == cognition.Allow || tools.Execute(ctx, call).Err == "" {
			t.Errorf("read selection admitted %q", name)
		}
	}
}
