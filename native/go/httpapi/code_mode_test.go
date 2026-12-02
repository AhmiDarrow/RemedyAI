package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/providers"
)

type fakeExec struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeExec) Execute(_ context.Context, call cognition.ToolCall) cognition.ToolResult {
	f.mu.Lock()
	f.calls = append(f.calls, call.Name)
	f.mu.Unlock()
	switch call.Name {
	case "sessions.search":
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Output: []byte(`{"sessions":[{"title":"alpha"},{"title":"beta"}]}`)}
	case "computer.screenshot":
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Output: []byte(`{"ok":true}`),
			Blocks: []cognition.Block{cognition.ImageBlock("image/png", []byte{1, 2, 3})}}
	case "broken":
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Err: "it broke", IsError: true}
	case "goals.update":
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Output: []byte(`{"ok":false,"error":"no goal with that id"}`)}
	}
	return cognition.ToolResult{ID: call.ID, Name: call.Name, Output: []byte(`"ok"`)}
}

type fakePolicy struct{ ask map[string]bool }

func (p fakePolicy) Decide(_ context.Context, call cognition.ToolCall) cognition.Decision {
	if p.ask[call.Name] {
		return cognition.Ask
	}
	return cognition.Allow
}

func (p fakePolicy) Concurrent(call cognition.ToolCall) bool { return call.Name != "mail.send" }

func newCodeMode(exec *fakeExec, policy fakePolicy, gate cognition.ApprovalGate) *codeModeTools {
	var emitted []string
	var mu sync.Mutex
	return &codeModeTools{
		direct: exec, nested: exec, policy: policy, gate: gate,
		emit: func(s string) { mu.Lock(); emitted = append(emitted, s); mu.Unlock() },
		ids:  []string{"sessions.search", "computer.screenshot", "broken", "mail.send", "goals.update"},
	}
}

func runScript(t *testing.T, c *codeModeTools, ctx context.Context, code string) cognition.ToolResult {
	t.Helper()
	in, _ := json.Marshal(map[string]string{"code": code})
	return c.Execute(ctx, cognition.ToolCall{ID: "call_1", Name: codeRunTool, Input: in})
}

func TestCodeModeChainsCallsAndReturnsOnlyTheResult(t *testing.T) {
	exec := &fakeExec{}
	c := newCodeMode(exec, fakePolicy{}, nil)
	res := runScript(t, c, context.Background(), `
		const r = await tools.sessions.search({query: "x"});
		let caught = "";
		try { tools.broken({}); } catch (e) { caught = e.message; }
		const shot = tools.computer.screenshot();
		const both = parallel([{tool: "sessions.search", args: {}}, {tool: "broken"}]);
		print("found", r.sessions.length);
		return {titles: r.sessions.map(s => s.title), caught, shot: shot.ok, second: both[1].error};`)
	if res.IsError {
		t.Fatalf("script failed: %s", res.Output)
	}
	out := string(res.Output)
	for _, want := range []string{"found 2", `"alpha"`, `"broken: it broke"`, `"second": "it broke"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
	if len(res.Blocks) != 1 {
		t.Fatalf("the screenshot image must come back with the result, got %d blocks", len(res.Blocks))
	}
}

func TestCodeModeOwnerDeclineStopsTheScript(t *testing.T) {
	exec := &fakeExec{}
	gate := func(context.Context, []cognition.ToolCall) error { return cognition.ErrOwnerDenied }
	c := newCodeMode(exec, fakePolicy{ask: map[string]bool{"mail.send": true}}, gate)
	res := runScript(t, c, context.Background(), `
		try { tools.mail.send({to: "x"}); } catch (e) {}
		tools.sessions.search({});
		return "carried on";`)
	if !res.IsError || !strings.Contains(string(res.Output), "declined") {
		t.Fatalf("a declined call must stop the script: %s", res.Output)
	}
	for _, name := range exec.calls {
		if name == "mail.send" || name == "sessions.search" {
			t.Fatalf("nothing may run after the owner declines: %v", exec.calls)
		}
	}
}

func TestCodeModeStopInterruptsALoop(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	res := runScript(t, c, ctx, `while (true) {}`)
	if !res.IsError || !strings.Contains(string(res.Output), "stopped") {
		t.Fatalf("Stop must interrupt the script: %s", res.Output)
	}
}

func TestCodeSignature(t *testing.T) {
	got := codeSignature("sessions.search", json.RawMessage(`{"type":"object","required":["query"],"properties":{"query":{"type":"string"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["a","b"]}}}`))
	want := `sessions.search({query: string, limit?: integer, mode?: "a"|"b"})`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

// The surface code mode advertises, and its size against the direct one.
func TestCodeModeSurfaceSize(t *testing.T) {
	home := t.TempDir()
	cr := NewCognitionTurnRunner(nil)
	cr.HomeDir = home
	s, err := New(Config{DBPath: home + "/m.db", HomeDir: home, TurnRunner: cr})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	size := func(list []providers.RegistryTool) int {
		n := 0
		for _, t := range list {
			n += len(t.ID) + len(t.Description) + len(t.InputSchema)
		}
		return n
	}
	direct := cr.registryToolSurface(false)
	code := cr.shapeToolSurface(nil, direct)
	var ids []string
	for _, t := range code {
		ids = append(ids, t.ID)
	}
	t.Logf("direct: %d tools, %d bytes; code: %d tools, %d bytes %v",
		len(direct), size(direct), len(code), size(code), ids)
	if size(code) >= size(direct) {
		t.Fatal("code mode must advertise less than the direct surface")
	}
}

// Live testing found both: models call tools by their plain names, and many
// tools report failure as {ok:false, error}, which must reach try/catch.
func TestCodeModePlainNamesAndSoftFailures(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	res := runScript(t, c, context.Background(), `
		const r = sessions.search({query: "x"});
		let caught = "";
		try { goals.update({goal_id: "nope"}); } catch (e) { caught = e.message; }
		return {n: r.sessions.length, caught};`)
	if res.IsError {
		t.Fatalf("script failed: %s", res.Output)
	}
	out := string(res.Output)
	if !strings.Contains(out, `"n": 2`) || !strings.Contains(out, "goals.update: no goal with that id") {
		t.Fatalf("plain names must work and {ok:false} must throw: %s", out)
	}
}
