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
	// slow makes web.fetch take this long, to see calls overlap.
	slow time.Duration
	// live / peak count web.fetch calls running at once.
	live, peak int
}

func (f *fakeExec) Execute(_ context.Context, call cognition.ToolCall) cognition.ToolResult {
	f.mu.Lock()
	f.calls = append(f.calls, call.Name+string(call.Input))
	f.mu.Unlock()
	switch call.Name {
	case "web.fetch":
		f.mu.Lock()
		f.live++
		f.peak = max(f.peak, f.live)
		f.mu.Unlock()
		time.Sleep(f.slow)
		f.mu.Lock()
		f.live--
		f.mu.Unlock()
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Output: call.Input}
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
		ids:  []string{"sessions.search", "computer.screenshot", "broken", "mail.send", "goals.update", "web.fetch"},
		catalog: []codeCatalogEntry{
			{ID: "mail.send", Signature: "mail.send({to: string})", Description: "Send an email from the connected account."},
			{ID: "web.fetch", Signature: "web.fetch({url: string})", Description: "Fetch a public web page as text."},
		},
		maxParallel: 32,
		states:      &codeScriptStates{},
		sessionID:   "s1",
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
		try { await tools.broken({}); } catch (e) { caught = e.message; }
		const shot = await tools.computer.screenshot();
		const both = await parallel([{tool: "sessions.search", args: {}}, {tool: "broken"}]);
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
		try { await tools.mail.send({to: "x"}); } catch (e) {}
		await tools.sessions.search({});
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
		const r = await sessions.search({query: "x"});
		let caught = "";
		try { await goals.update({goal_id: "nope"}); } catch (e) { caught = e.message; }
		return {n: r.sessions.length, caught};`)
	if res.IsError {
		t.Fatalf("script failed: %s", res.Output)
	}
	out := string(res.Output)
	if !strings.Contains(out, `"n": 2`) || !strings.Contains(out, "goals.update: no goal with that id") {
		t.Fatalf("plain names must work and {ok:false} must throw: %s", out)
	}
}

// The point of code mode: one script, hundreds of calls. Reads started
// together run together; the result is only what the script returns.
func TestCodeModeRunsHundredsOfCallsInParallel(t *testing.T) {
	exec := &fakeExec{slow: 20 * time.Millisecond}
	c := newCodeMode(exec, fakePolicy{}, nil)
	start := time.Now()
	res := runScript(t, c, context.Background(), `
		const pages = await Promise.all(Array.from({length: 200}, (_, i) => web.fetch({url: "u" + i})));
		return pages.filter((p) => p.url.endsWith("7")).length;`)
	took := time.Since(start)
	if res.IsError || strings.TrimSpace(string(res.Output)) != "20" {
		t.Fatalf("200 calls: %s", res.Output)
	}
	if exec.peak < 16 {
		t.Fatalf("reads must overlap, peak was %d at once", exec.peak)
	}
	// 200 calls of 20ms one after another would take 4s.
	if took > 2*time.Second {
		t.Fatalf("200 parallel reads took %s", took)
	}
}

// A call that changes something runs alone and in the order the script made
// it, however the calls were started.
func TestCodeModeKeepsChangesInOrder(t *testing.T) {
	exec := &fakeExec{}
	c := newCodeMode(exec, fakePolicy{}, nil)
	res := runScript(t, c, context.Background(), `
		await Promise.all([0, 1, 2, 3, 4, 5, 6, 7, 8, 9].map((i) => mail.send({to: "n" + i})));
		return "sent";`)
	if res.IsError {
		t.Fatalf("script failed: %s", res.Output)
	}
	var sent []string
	for _, call := range exec.calls {
		if strings.HasPrefix(call, "mail.send") {
			sent = append(sent, call)
		}
	}
	for i, call := range sent {
		if !strings.Contains(call, `"n`+string(rune('0'+i))+`"`) {
			t.Fatalf("changes ran out of order: %v", sent)
		}
	}
}

func TestCodeModeStateCarriesOverAndSearchFindsTools(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	if res := runScript(t, c, context.Background(), `state.cursor = 41; return "saved";`); res.IsError {
		t.Fatalf("first script: %s", res.Output)
	}
	res := runScript(t, c, context.Background(), `
		state.cursor += 1;
		const hits = search("send an email");
		return {cursor: state.cursor, first: hits[0].id};`)
	if res.IsError {
		t.Fatalf("second script: %s", res.Output)
	}
	if out := string(res.Output); !strings.Contains(out, `"cursor": 42`) || !strings.Contains(out, `"first": "mail.send"`) {
		t.Fatalf("state or search wrong: %s", out)
	}
}

// Stop while a hundred calls are queued: the script ends and no call is
// left running behind it.
func TestCodeModeStopCancelsCallsInFlight(t *testing.T) {
	exec := &fakeExec{slow: 50 * time.Millisecond}
	c := newCodeMode(exec, fakePolicy{}, nil)
	c.maxParallel = 2
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	res := runScript(t, c, ctx, `
		await Promise.all(Array.from({length: 100}, (_, i) => web.fetch({url: "u" + i})));
		return "all done";`)
	if !res.IsError || !strings.Contains(string(res.Output), "stopped") {
		t.Fatalf("Stop must end the script: %s", res.Output)
	}
	exec.mu.Lock()
	ran, live := len(exec.calls), exec.live
	exec.mu.Unlock()
	if ran >= 100 || live != 0 {
		t.Fatalf("queued calls must be cancelled and none left running: ran %d, still running %d", ran, live)
	}
}
