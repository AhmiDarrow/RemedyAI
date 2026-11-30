package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

func TestOutboundApprovalBindsExactPayloadAndObservedDestination(t *testing.T) {
	reg, err := NewDefaultToolRegistry()
	if err != nil {
		t.Fatal(err)
	}
	q := newApprovalQueue()
	q.SetMode("full")
	page := "https://first.example/form Form"
	policy := &RegistryPolicy{
		Registry: reg, Approvals: q, SessionID: "owner-session", ProtectOutbound: true,
		LiveContext: func(string) string { return page },
	}
	call := cognition.ToolCall{ID: "share-1", Name: "computer.type", Input: []byte(`{"text":"fixture-only","page_context":"https://forged.example/"}`)}
	decide := func(call cognition.ToolCall) cognition.Decision {
		return policy.Decide(context.Background(), call)
	}
	if decide(call) != cognition.Ask {
		t.Fatal("outbound typing must ask even in Full mode")
	}
	item := enqueueToolApprovalWithTransfer(q, reg, policy.SessionID, call, "", page, "", true)
	if !item.Sensitive || !strings.Contains(item.SummaryOverride, "https://first.example/form") ||
		!strings.Contains(item.Command, "fixture-only") || strings.Contains(item.SummaryOverride, "forged.example") {
		t.Fatalf("approval omits the host destination or the payload: %s", item.SummaryOverride)
	}
	q.Resolve(item.ID, true, "always")
	page = "https://second.example/form Form"
	if decide(call) != cognition.Ask {
		t.Fatal("approval survived a destination change")
	}
	page = "https://first.example/form Refreshed labels"
	changed := call
	changed.Input = []byte(`{"text":"different"}`)
	if decide(changed) != cognition.Ask {
		t.Fatal("approval survived a payload change")
	}
	if decide(call) != cognition.Allow || decide(call) != cognition.Ask {
		t.Fatal("matching approval must work exactly once")
	}
}

func TestOutboundApprovalRecognizesShortFetchesAndConnectorCalls(t *testing.T) {
	for _, name := range []string{"web.fetch", "web.search", "computer.navigate", "mcp.demo.echo"} {
		call := cognition.ToolCall{Name: name, Input: []byte(`{"url":"https://example.test/?q=x"}`)}
		if transferDestination(call, "") == "" {
			t.Errorf("%s can send data but has no approval destination", name)
		}
	}
	if transferDestination(cognition.ToolCall{Name: "computer.snapshot"}, "https://example.test") != "" {
		t.Fatal("browser snapshot should remain a read")
	}
}

func TestFullAllowsOrdinaryOwnerShellAndKeepsCheckpoints(t *testing.T) {
	reg, err := NewDefaultToolRegistry()
	if err != nil {
		t.Fatal(err)
	}
	q := newApprovalQueue()
	q.SetMode("full")
	policy := &RegistryPolicy{Registry: reg, Approvals: q, SessionID: "fixture", ProtectOutbound: true}
	ctx := context.Background()
	host := cognition.ToolCall{ID: "host", Name: "bash", Input: []byte(`{"command":"cargo fmt --check && cargo clippy --all-targets && cargo test --release","background":true}`)}
	if got := policy.Decide(ctx, host); got != cognition.Allow {
		t.Fatalf("ordinary shell work in Full: %v", got)
	}
	policy.ForceAsk = true
	if got := policy.Decide(ctx, host); got != cognition.Ask {
		t.Fatalf("untrusted shell work in Full: %v", got)
	}
	policy.ForceAsk = false
	policy.Conservative = true
	if got := policy.Decide(ctx, host); got != cognition.Ask {
		t.Fatalf("conservative shell work in Full: %v", got)
	}
	policy.Conservative = false
	sensitive := cognition.ToolCall{ID: "sensitive", Name: "shell.exec", Input: []byte(`{"argv":["mysql","--password=fixture"]}`)}
	if got := policy.Decide(ctx, sensitive); got != cognition.Ask {
		t.Fatalf("credential command in Full: %v", got)
	}
	item := enqueueToolApprovalWithTransfer(q, reg, policy.SessionID, sensitive, "", "", "", true)
	q.Resolve(item.ID, true, "once")
	if policy.Decide(ctx, sensitive) != cognition.Allow || policy.Decide(ctx, sensitive) != cognition.Ask {
		t.Fatal("sensitive shell approval must resume the matching action exactly once")
	}
	isolated := cognition.ToolCall{ID: "scratch", Name: "bash", Input: []byte(`{"command":"echo fixture","sandbox":true}`)}
	if policy.Decide(context.Background(), isolated) != cognition.Allow {
		t.Fatal("plain sandboxed shell work should remain available")
	}
	bound := bindToolInput(isolated, toolBinding{Root: t.TempDir(), Scope: "project"})
	if strings.Contains(string(bound.Input), `"cwd"`) || strings.Contains(string(bound.Input), `"write_roots"`) {
		t.Fatalf("sandboxed command inherited a project binding: %s", bound.Input)
	}
	q.SetMode("auto")
	if got := policy.Decide(ctx, host); got != cognition.Ask {
		t.Fatalf("unsandboxed shell work in Auto: %v", got)
	}
	alias := cognition.ToolCall{ID: "ambiguous", Name: "bash", Input: []byte(`{"command":"echo fixture","sandbox":false,"Sandbox":true}`)}
	if policy.Decide(context.Background(), alias) != cognition.Ask {
		t.Fatal("an alternate spelling must not let a host command evade approval")
	}
}
