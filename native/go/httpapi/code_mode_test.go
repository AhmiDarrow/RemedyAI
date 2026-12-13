package httpapi

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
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
		maxParallel:  32,
		states:       &codeScriptStates{},
		sessionID:    "s1",
		computeLimit: 120 * time.Second,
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

// Found live with Grok: a variable named after a tool group hides it, and the
// bare JavaScript error does not say why. The result must name the clash.
func TestCodeModeNamesAShadowedToolGroup(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	// The pattern Grok writes: the variable shares the tool group's name.
	res := runScript(t, c, context.Background(), `
		const [sessions] = await Promise.all([sessions.search({query: "x"})]);
		return {n: sessions.sessions.length};`)
	if res.IsError || !strings.Contains(string(res.Output), `"n": 2`) {
		t.Fatalf("a variable named after a tool group must not break its tools: %s", res.Output)
	}
	if hint := c.shadowHint("const { goals: g, web } = x; let items = 1;"); !strings.Contains(hint, "`web`") || strings.Contains(hint, "goals") {
		t.Fatalf("destructured names: %q", hint)
	}
}

func TestCodeReturnsShowsTheShape(t *testing.T) {
	got := codeReturns(json.RawMessage(`{"type":"object","required":["files","count"],"properties":{"files":{"type":"array","items":{"type":"string"}},"count":{"type":"integer"},"note":{"type":"string"}},"additionalProperties":false}`))
	if got != " → {count: integer, files: string[], note: string}" {
		t.Fatalf("got %q", got)
	}
	if got := codeReturns(json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"},"error":{"type":"string"}},"additionalProperties":true}`)); got != "" {
		t.Fatalf("an {ok, error} schema says nothing new: %q", got)
	}
}

// Found live with Grok 4.20: a script that loops without calling a tool runs
// until someone presses Stop. The watchdog ends it.
func TestCodeModeStopsAStuckLoop(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	c.computeLimit = 1500 * time.Millisecond
	start := time.Now()
	res := runScript(t, c, context.Background(), `await sessions.search({query: "x"}); while (true) {}`)
	if !res.IsError || !strings.Contains(string(res.Output), "without calling a tool") {
		t.Fatalf("a stuck loop must be stopped: %s", res.Output)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the watchdog took %s", took)
	}
	// Waiting on slow tools is not computing.
	exec := &fakeExec{slow: 2 * time.Second}
	c = newCodeMode(exec, fakePolicy{}, nil)
	c.computeLimit = 1500 * time.Millisecond
	if res := runScript(t, c, context.Background(), `return (await web.fetch({url: "a"})).url;`); res.IsError {
		t.Fatalf("a slow tool is not a stuck loop: %s", res.Output)
	}
}

func TestCodeModeExplainsTheSandbox(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	res := runScript(t, c, context.Background(), `const fs = require("fs"); return fs.readFileSync("x");`)
	if !res.IsError || !strings.Contains(string(res.Output), "not Node") {
		t.Fatalf("require must get a plain answer: %s", res.Output)
	}
}

// A script result larger than the model can be shown is kept whole in state,
// and the next script can read the rest.
func TestCodeModeKeepsABigResultInState(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	c.resultLimit = 2000
	res := runScript(t, c, context.Background(), `return "x".repeat(9000) + "END";`)
	if res.IsError || len(res.Output) > 2100 || !strings.Contains(string(res.Output), "state.lastResult") {
		t.Fatalf("a big result must be cut with a note: %d bytes", len(res.Output))
	}
	res = runScript(t, c, context.Background(), `return state.lastResult.slice(-3);`)
	if strings.TrimSpace(string(res.Output)) != "END" {
		t.Fatalf("the next script must read the rest: %s", res.Output)
	}
}

// state lives in the chat's folder: a fresh runtime (new runner) reads it back.
func TestCodeModeStateSurvivesARestart(t *testing.T) {
	home := t.TempDir()
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	c.states = &codeScriptStates{home: home}
	if res := runScript(t, c, context.Background(), `state.seen = ["a", "b"]; return "ok";`); res.IsError {
		t.Fatalf("first script: %s", res.Output)
	}
	again := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	again.states = &codeScriptStates{home: home}
	res := runScript(t, again, context.Background(), `return state.seen.join(",");`)
	if strings.TrimSpace(string(res.Output)) != "a,b" {
		t.Fatalf("state must come back after a restart: %s", res.Output)
	}
}

// Remedy's own list tools say what they return, so a count is one call.
func TestPartnerListToolsShowTheirShape(t *testing.T) {
	got := codeReturns(partnerOutputSchema(`"sessions":` + objectRows + `,"shown":{"type":"integer"},"total":{"type":"integer"}`))
	if !strings.Contains(got, "sessions: object[]") || !strings.Contains(got, "total: integer") {
		t.Fatalf("shape: %q", got)
	}
}

// A script that changes state says what state now holds; one that only reads
// it adds nothing.
func TestCodeModeSaysWhatStateHolds(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	res := runScript(t, c, context.Background(), `state.files = {a: 1, b: 2}; state.seen = [1, 2, 3]; return "ok";`)
	if !strings.Contains(string(res.Output), "[state now holds: files (object, 2 keys), seen (array of 3)]") {
		t.Fatalf("summary: %s", res.Output)
	}
	res = runScript(t, c, context.Background(), `return Object.keys(state.files).length;`)
	if strings.Contains(string(res.Output), "state now holds") {
		t.Fatalf("an unchanged state adds no note: %s", res.Output)
	}
}

// parallel() takes any name, but edits and shell stay direct calls.
func TestCodeModeRefusesDirectToolsByName(t *testing.T) {
	ex := &fakeExec{}
	c := newCodeMode(ex, fakePolicy{}, nil)
	res := runScript(t, c, context.Background(), `const [r] = await parallel([{tool: "bash", args: {command: "echo hi"}}]); return r.error || "ran";`)
	if !strings.Contains(string(res.Output), "not callable from a script") {
		t.Fatalf("bash must be refused inside a script: %s", res.Output)
	}
	for _, name := range ex.calls {
		if name == "bash" {
			t.Fatal("bash was executed")
		}
	}
}

// The read-on offsets are in JavaScript units, and printed lines count too.
func TestCodeModeBigResultOffsetsAreJavaScriptUnits(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	c.resultLimit = 2000
	res := runScript(t, c, context.Background(), `print("p".repeat(1000)); return "ж".repeat(3000);`)
	out := string(res.Output)
	if len(out) > 2100 || !strings.Contains(out, "state.lastResult.slice(") {
		t.Fatalf("printed lines must count toward the limit: %d bytes", len(out))
	}
	m := regexp.MustCompile(`only the first (\d+) are shown`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no note: %s", out[len(out)-300:])
	}
	shown, _ := strconv.Atoi(m[1])
	cyr := strings.Count(out, "ж")
	if shown != cyr {
		t.Fatalf("note says %d shown, the model saw %d characters", shown, cyr)
	}
}

// The run description lists each tool's arguments and a few words; help()
// carries what the list leaves out, the return shape included.
func TestCodeModeHelpGivesTheReturnShape(t *testing.T) {
	c := newCodeMode(&fakeExec{}, fakePolicy{}, nil)
	c.registry = NewCognitionTurnRunner(nil).Registry
	res := runScript(t, c, context.Background(), `return help("glob")`)
	out := string(res.Output)
	if res.IsError || !strings.Contains(out, "Arguments (JSON schema)") || !strings.Contains(out, "Returns {") || !strings.Contains(out, "files: string[]") {
		t.Fatalf("help must give the arguments and the return shape: %s", out)
	}
	for in, want := range map[string]string{
		"Click at virtual-screen physical pixels via Zig SendInput/X11 (fail closed)":               "Click at virtual-screen physical pixels",
		"Drag from (x1,y1) to (x2,y2) via Zig interpolated mouse path":                              "Drag from (x1,y1) to (x2,y2)",
		"Fetch a public HTTP(S) URL as readable text (public addresses only; robots.txt respected)": "Fetch a public HTTP(S) URL as readable text",
	} {
		if got := briefDescription(in); got != want {
			t.Errorf("briefDescription(%q) = %q, want %q", in, got, want)
		}
	}
}
