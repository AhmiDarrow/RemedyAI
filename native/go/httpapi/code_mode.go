package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/metrics"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/providers"
	"github.com/AhmiDarrow/RemedyAI/native/go/sysres"
	"github.com/AhmiDarrow/RemedyAI/native/go/tools"
)

// Code mode: instead of one tool definition per action, the model gets the
// file tools directly and one `run` tool that executes JavaScript calling
// every other tool as a function. Chained calls happen inside the script and
// only what it returns enters the context.
//
// File reading and editing stay direct tools on purpose: writing file
// contents inside code strings needs escaping, which makes models worse, and
// each model is trained against its own edit format (see apply_patch).
const codeRunTool = "run"

// codeDirectTools are advertised as themselves in code mode.
var codeDirectTools = map[string]struct{}{
	"read": {}, "edit": {}, "apply_patch": {}, "write": {}, "glob": {}, "grep": {},
	"bash": {}, "jobs": {}, "todo": {}, "delegate": {},
}

// toolSurfaceCode reports the tool_surface setting: "code" (the default, for
// every model) or "direct" (one tool definition per action, as before).
func toolSurfaceCode(cfg ConfigMap) bool {
	return normalizeToolSurface(cfg["tool_surface"]) == "code"
}

// normalizeToolSurface is "direct" when asked for, else "code".
func normalizeToolSurface(v any) string {
	if s, _ := v.(string); strings.ToLower(strings.TrimSpace(s)) == "direct" {
		return "direct"
	}
	return "code"
}

// prefersPatch reports a model trained on patch edits (GPT, o-series, Codex),
// which gets apply_patch instead of edit's exact-string replace.
func prefersPatch(model cognition.Model) bool {
	oc, ok := model.(*providers.OpenAICompat)
	if !ok || oc == nil {
		return false
	}
	m := strings.ToLower(strings.TrimSpace(oc.Model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	if strings.HasPrefix(m, "gpt-") || strings.Contains(m, "codex") {
		return true
	}
	// o1, o3, o4-mini …
	return len(m) >= 2 && m[0] == 'o' && m[1] >= '1' && m[1] <= '9'
}

// shapeToolSurface gives the model the edit tool it was trained on and, in
// code mode, folds everything but the direct tools into `run`.
func (r *CognitionTurnRunner) shapeToolSurface(model cognition.Model, list []providers.RegistryTool) []providers.RegistryTool {
	drop := "apply_patch"
	if prefersPatch(model) {
		drop = "edit"
	}
	code := true
	if r.HomeDir != "" {
		code = toolSurfaceCode(LoadConfig(r.HomeDir))
	}
	out := make([]providers.RegistryTool, 0, len(list)+1)
	for _, t := range list {
		if t.ID == drop {
			continue
		}
		if code {
			if _, direct := codeDirectTools[t.ID]; !direct {
				continue
			}
		}
		out = append(out, t)
	}
	if code {
		out = append(out, r.codeRunDescriptor())
	}
	return out
}

// codeScriptReaders are the direct tools a script may also call, to scan many
// files at once. The others (editing, the shell, jobs, the checklist, the
// hand-off) stay calls the model makes itself, so the engine sees every
// change and every check it tracks.
var codeScriptReaders = map[string]struct{}{"read": {}, "glob": {}, "grep": {}}

// codeCatalogIDs are the tools a script can call.
func (r *CognitionTurnRunner) codeCatalogIDs() []string {
	if r == nil || r.Registry == nil {
		return nil
	}
	var ids []string
	for _, d := range r.Registry.List() {
		if !modelVisibleTool(d.ID) || d.ID == codeRunTool {
			continue
		}
		if _, direct := codeDirectTools[d.ID]; direct {
			if _, reader := codeScriptReaders[d.ID]; !reader {
				continue
			}
		}
		ids = append(ids, d.ID)
	}
	return ids
}

// codeCatalog is every tool a script can call, as search() returns them.
func (r *CognitionTurnRunner) codeCatalog() []codeCatalogEntry {
	if r == nil || r.Registry == nil {
		return nil
	}
	callable := map[string]bool{}
	for _, id := range r.codeCatalogIDs() {
		callable[id] = true
	}
	var out []codeCatalogEntry
	for _, d := range r.Registry.List() {
		if callable[d.ID] {
			out = append(out, codeCatalogEntry{
				ID:          d.ID,
				Signature:   codeSignature(d.ID, tools.ModelInputSchema(d.InputSchema)),
				Description: firstSentence(d.Description),
			})
		}
	}
	return out
}

func (r *CognitionTurnRunner) codeRunDescriptor() providers.RegistryTool {
	// Remedy's own tools are listed; a connector's tools are named by their
	// connector and found with search(), so the description stays the same
	// size however many tools the owner's connectors bring.
	var lines []string
	connectors := map[string]int{}
	for _, t := range r.codeCatalog() {
		if _, direct := codeDirectTools[t.ID]; direct {
			continue
		}
		if server := mcpServerOf(t.ID); server != "" {
			connectors[server]++
			continue
		}
		lines = append(lines, t.Signature+" — "+t.Description)
	}
	servers := make([]string, 0, len(connectors))
	for name := range connectors {
		servers = append(servers, name)
	}
	sort.Strings(servers)
	for _, name := range servers {
		lines = append(lines, fmt.Sprintf("%s%s.* — %d tools from the %s connector; find them with search() and help()",
			mcpToolPrefix, name, connectors[name], name))
	}
	desc := "Run JavaScript (modern syntax, async/await) that calls your other tools as functions. One script can make " +
		"hundreds of calls (loop over results, fan out, follow up), and only what you return comes back to you. Use it " +
		"for everything except editing files and running commands, which have their own tools.\n" +
		"- Call a tool: `const r = await tools.sessions.search({query: \"x\"})` (or just `await sessions.search(...)`). It " +
		"returns a Promise of the tool's result (parsed JSON) and throws an Error you can catch when the tool fails. " +
		"Every call is checked and, where needed, approved by the owner exactly like a direct tool call.\n" +
		"- Calls you start together run together: `await Promise.all(urls.map((u) => web.fetch({url: u})))`. Reads run " +
		"in parallel; a call that changes something runs alone, in the order you made it.\n" +
		"- `await parallel([{tool: \"web.fetch\", args: {...}}, ...])` does the same and gives {error} for a failed call " +
		"instead of throwing.\n" +
		"- `search(\"what you need\")` finds tools by what they do; `help(\"sessions.search\")` gives one tool's full " +
		"description and argument schema.\n" +
		"- `state` is an object kept between your run calls in this chat: store progress, partial results or a cursor.\n" +
		"- `print(...)` adds a line to the output; `return` a value to send it back (objects come back as JSON).\n" +
		"- Images a tool returns (screenshots) are attached to the result.\n" +
		"- Filter, count and summarise in code; return what you need, not whole dumps.\n" +
		"- read, glob and grep work here too, for scanning many files.\n" +
		"Tools:\n" + strings.Join(lines, "\n")
	return providers.RegistryTool{
		ID:          codeRunTool,
		Description: desc,
		InputSchema: json.RawMessage(`{"type":"object","required":["code"],"properties":{"code":{"type":"string","minLength":1,` +
			`"description":"The script body. It runs inside an async function: use await, and return the result."}},"additionalProperties":false}`),
	}
}

// codeSignature renders id({a: string, b?: integer}) from a JSON schema.
func codeSignature(id string, schema json.RawMessage) string {
	var doc struct {
		Properties map[string]struct {
			Type any   `json:"type"`
			Enum []any `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if len(schema) == 0 || json.Unmarshal(schema, &doc) != nil || len(doc.Properties) == 0 {
		return id + "()"
	}
	required := map[string]bool{}
	for _, k := range doc.Required {
		required[k] = true
	}
	keys := make([]string, 0, len(doc.Properties))
	for k := range doc.Properties {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if required[keys[i]] != required[keys[j]] {
			return required[keys[i]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		p := doc.Properties[k]
		typ := "any"
		switch t := p.Type.(type) {
		case string:
			typ = t
		case []any:
			var names []string
			for _, x := range t {
				if s, ok := x.(string); ok {
					names = append(names, s)
				}
			}
			typ = strings.Join(names, "|")
		}
		if len(p.Enum) > 0 && len(p.Enum) <= 8 {
			var vals []string
			for _, v := range p.Enum {
				b, _ := json.Marshal(v)
				vals = append(vals, string(b))
			}
			typ = strings.Join(vals, "|")
		}
		opt := "?"
		if required[k] {
			opt = ""
		}
		parts = append(parts, k+opt+": "+typ)
	}
	return id + "({" + strings.Join(parts, ", ") + "})"
}

// firstSentence keeps a description to its first sentence.
func firstSentence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return s
}

// codeModeTools runs `run` and passes every other call straight through.
type codeModeTools struct {
	direct   cognition.ToolExecutor // calls the model makes itself
	nested   cognition.ToolExecutor // calls a script makes (mirrored to the stream)
	policy   cognition.Policy
	gate     cognition.ApprovalGate
	emit     func(string)
	registry *tools.Registry
	ids      []string
	// budget, for turns that run on a ceiling (a messenger contact, another
	// agent, a budgeted hive turn), is how many calls scripts may make in the
	// whole turn: the most the engine itself would allow. 0 is the owner's
	// open-ended runway. runFor limits one script's time on those turns.
	budget int64
	used   atomic.Int64
	runFor time.Duration
	// maxParallel is how many read-only calls run at once (the engine's own
	// batch limit); catalog is what search() looks through.
	maxParallel int
	catalog     []codeCatalogEntry
	// states keeps each chat's script `state` between run calls.
	states    *codeScriptStates
	sessionID string
}

// codeCatalogEntry is one tool as search() and the run description show it.
type codeCatalogEntry struct {
	ID          string `json:"id"`
	Signature   string `json:"signature"`
	Description string `json:"description"`
}

// codeScriptStates holds each chat's script `state` (as JSON) while the
// runtime runs. shortcut: lost when the runtime restarts; persist with the
// session if owners come to rely on it across restarts.
type codeScriptStates struct {
	mu sync.Mutex
	m  map[string]string
}

func (c *codeModeTools) loadState() string {
	if c.states == nil {
		return "{}"
	}
	c.states.mu.Lock()
	defer c.states.mu.Unlock()
	if v, ok := c.states.m[c.sessionID]; ok {
		return v
	}
	return "{}"
}

func (c *codeModeTools) saveState(v string) {
	if c.states == nil {
		return
	}
	c.states.mu.Lock()
	defer c.states.mu.Unlock()
	if c.states.m == nil {
		c.states.m = map[string]string{}
	}
	c.states.m[c.sessionID] = v
}

func (c *codeModeTools) Execute(ctx context.Context, call cognition.ToolCall) cognition.ToolResult {
	if call.Name != codeRunTool {
		return c.direct.Execute(ctx, call)
	}
	return c.run(ctx, call)
}

// errScriptStopped ends a script from outside (Stop, the owner declining, the
// PC running out of memory); the message says which.
type errScriptStopped struct{ why string }

func (e errScriptStopped) Error() string { return e.why }

func (c *codeModeTools) run(ctx context.Context, call cognition.ToolCall) cognition.ToolResult {
	fail := func(msg string) cognition.ToolResult {
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Err: msg, IsError: true}
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(call.Input, &in); err != nil || strings.TrimSpace(in.Code) == "" {
		return fail("run needs {\"code\": \"...\"}: the script to execute")
	}

	vm := goja.New()
	vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))
	// Calls a script makes run under their own context: Stop, a decline or
	// the script ending cancels every call still in flight.
	callCtx, cancelCalls := context.WithCancel(ctx)
	var inflight sync.WaitGroup
	defer func() {
		cancelCalls()
		inflight.Wait()
	}()
	var (
		mu       sync.Mutex
		out      []string
		blocks   []cognition.Block
		seq      atomic.Int64
		stopped  atomic.Value // errScriptStopped
		stopOnce sync.Once
		stopCh   = make(chan struct{})
	)
	stop := func(why string) {
		if stopped.CompareAndSwap(nil, errScriptStopped{why}) {
			cancelCalls()
		}
		stopOnce.Do(func() { close(stopCh) })
		vm.Interrupt(errScriptStopped{why})
	}

	done := make(chan struct{})
	defer close(done)
	var deadline <-chan time.Time
	if c.runFor > 0 {
		t := time.NewTimer(c.runFor)
		defer t.Stop()
		deadline = t.C
	}
	go func() {
		select {
		case <-ctx.Done():
			stop("the script was stopped")
		case <-deadline:
			stop(fmt.Sprintf("the script was stopped after %s: turns from outside the owner's own chat have a time limit per script", c.runFor))
		case <-done:
		}
	}()
	go c.watchMemory(done, stop)

	envelope := func(res cognition.ToolResult) map[string]any {
		if res.Err != "" || res.IsError {
			msg := res.Err
			if msg == "" {
				msg = strings.TrimSpace(string(res.Output))
			}
			if s, ok := stopped.Load().(errScriptStopped); ok {
				msg = s.why
			}
			return map[string]any{"ok": false, "error": msg}
		}
		return map[string]any{"ok": true, "output": string(res.Output)}
	}

	// Concurrency: calls that only read run together, as many at once as the
	// engine allows a batch; a call that changes something holds the whole
	// script to itself and runs in the order the script made it, so an edit
	// never races another call and never overtakes the step before it.
	type settled struct {
		resolve func(any) error
		value   map[string]any
	}
	results := make(chan settled)
	loopDone := make(chan struct{})
	order, ordered := c.policy.(cognition.ConcurrencyPolicy)
	pool := make(chan struct{}, max(1, c.maxParallel))
	var (
		rw       sync.RWMutex
		turnMu   sync.Mutex
		turnCond = sync.NewCond(&turnMu)
		nextTurn int
		tickets  int
		pending  int
	)
	startCall := func(name, argsJSON string) *goja.Promise {
		p, resolve, _ := vm.NewPromise()
		pending++
		n := seq.Add(1)
		id := fmt.Sprintf("%s.%d", call.ID, n)
		tc := cognition.ToolCall{ID: id, Name: strings.TrimSpace(name), Input: []byte(argsJSON)}
		concurrent := ordered && order.Concurrent(tc)
		ticket := -1
		if !concurrent {
			ticket = tickets
			tickets++
		}
		if n%25 == 0 {
			c.emit(fmt.Sprintf("@@status:Script running: %d tool calls so far…\n", n))
		}
		inflight.Add(1)
		go func() {
			defer inflight.Done()
			if concurrent {
				pool <- struct{}{}
				rw.RLock()
			} else {
				turnMu.Lock()
				for nextTurn != ticket {
					turnCond.Wait()
				}
				turnMu.Unlock()
				rw.Lock()
			}
			var res cognition.ToolResult
			switch {
			case callCtx.Err() != nil:
				res = cognition.ToolResult{ID: id, Name: tc.Name, Err: "the script was stopped", IsError: true}
			case c.budget > 0 && c.used.Add(1) > c.budget:
				stop(fmt.Sprintf("the script was stopped: this turn has used all %d tool calls it may make", c.budget))
				res = cognition.ToolResult{ID: id, Name: tc.Name, Err: "tool budget used up", IsError: true}
			default:
				res = c.callTool(callCtx, call.ID, tc)
			}
			if concurrent {
				rw.RUnlock()
				<-pool
			} else {
				rw.Unlock()
				turnMu.Lock()
				nextTurn++
				turnCond.Broadcast()
				turnMu.Unlock()
			}
			if len(res.Blocks) > 0 {
				mu.Lock()
				blocks = append(blocks, res.Blocks...)
				mu.Unlock()
			}
			if why := c.declined(res); why != "" {
				stop(why)
			}
			select {
			case results <- settled{resolve, envelope(res)}:
			case <-loopDone:
			}
		}()
		return p
	}

	_ = vm.Set("__ids", c.ids)
	_ = vm.Set("__catalog", c.catalog)
	_ = vm.Set("__state", c.loadState())
	_ = vm.Set("__start", startCall)
	_ = vm.Set("__help", func(id string) string {
		if c.registry == nil {
			return "no tools"
		}
		d, err := c.registry.Latest(id)
		if err != nil || !modelVisibleTool(id) {
			return "no tool named " + id + "; search(\"...\") finds tools by what they do"
		}
		return d.ID + ": " + d.Description + "\nArguments (JSON schema): " + string(tools.ModelInputSchema(d.InputSchema))
	})
	_ = vm.Set("__print", func(s string) {
		mu.Lock()
		out = append(out, s)
		mu.Unlock()
	})
	if _, err := vm.RunString(codeModePrelude); err != nil {
		return fail("code mode could not start: " + err.Error())
	}

	finish := func(value, errMsg string, isErr bool) cognition.ToolResult {
		close(loopDone)
		vm.ClearInterrupt()
		if v, err := vm.RunString("JSON.stringify(state)"); err == nil && !goja.IsUndefined(v) {
			c.saveState(v.String())
		}
		mu.Lock()
		defer mu.Unlock()
		return c.finish(call, out, blocks, value, errMsg, isErr)
	}

	v, err := vm.RunString("(async () => {\n" + in.Code + "\n})()")
	var p *goja.Promise
	if err == nil {
		var ok bool
		if p, ok = v.Export().(*goja.Promise); !ok {
			return finish("", "the script did not run as an async function", true)
		}
	}
	// The event loop: each finished call settles its promise on this goroutine
	// (goja is single-threaded), then the script runs on until it awaits again.
	for err == nil && p.State() == goja.PromiseStatePending && pending > 0 {
		select {
		case r := <-results:
			pending--
			_ = r.resolve(r.value)
			_, err = vm.RunString("")
		case <-stopCh:
			err = errScriptStopped{}
		}
	}
	if s, ok := stopped.Load().(errScriptStopped); ok {
		return finish("", s.why, true)
	}
	if err != nil {
		return finish("", scriptError(err), true)
	}
	switch p.State() {
	case goja.PromiseStateRejected:
		return finish("", jsErrorText(vm, p.Result()), true)
	case goja.PromiseStatePending:
		return finish("", "the script ended while still waiting on something that never finished "+
			"(there are no timers or events here; await tool calls only)", true)
	}
	return finish(jsValueText(vm, p.Result()), "", false)
}

// codeModePrelude builds the `tools` tree and the helpers on top of the Go
// bindings. A tool id that is also a namespace ("a" and "a.b") keeps both.
const codeModePrelude = `
"use strict";
// Many tools report a failure as {ok: false, error} rather than as an error:
// in a script that is a thrown Error too, so try/catch sees every failure.
function __value(id, output) {
  let v;
  try { v = JSON.parse(output); } catch (_) { return output; }
  if (v && typeof v === "object" && !Array.isArray(v) && v.ok === false && v.error) {
    throw new Error(id + ": " + v.error);
  }
  return v;
}
function __args(args) { return JSON.stringify(args === undefined ? {} : args); }
const tools = {};
for (const id of __ids) {
  const parts = id.split(".");
  let node = tools;
  for (let i = 0; i < parts.length - 1; i++) {
    if (node[parts[i]] === undefined) node[parts[i]] = {};
    node = node[parts[i]];
  }
  const leaf = parts[parts.length - 1];
  const fn = async (args) => {
    const r = await __start(id, __args(args));
    if (!r.ok) throw new Error(id + ": " + r.error);
    return __value(id, r.output);
  };
  if (node[leaf] !== undefined) Object.assign(fn, node[leaf]);
  node[leaf] = fn;
}
const help = (id) => __help(String(id));
// search("send email") ranks every callable tool by the words it shares with
// the query, so tools need not all be listed up front.
const search = (query) => {
  const words = String(query).toLowerCase().split(/[^a-z0-9]+/).filter((w) => w.length > 1);
  return __catalog
    .map((t) => {
      const hay = (t.id + " " + t.description).toLowerCase();
      const score = words.reduce((n, w) => n + (t.id.toLowerCase().includes(w) ? 3 : 0) + (hay.includes(w) ? 1 : 0), 0);
      return { score, id: t.id, signature: t.signature, description: t.description };
    })
    .filter((t) => t.score > 0)
    .sort((a, b) => b.score - a.score)
    .map(({ score, ...t }) => t);
};
const print = (...xs) => __print(xs.map((x) => typeof x === "string" ? x : JSON.stringify(x, null, 2)).join(" "));
const console = { log: print, info: print, warn: print, error: print };
const parallel = (items) => Promise.all(items.map((it) =>
  __start(String(it && it.tool), __args(it && it.args)).then((r) => {
    if (!r.ok) return { error: r.error };
    try { return __value(String(it.tool), r.output); } catch (e) { return { error: e.message }; }
  })));
// state carries over between run calls in this chat (while Remedy runs):
// keep progress, partial results or a cursor across scripts.
const state = (() => { try { return JSON.parse(__state) || {}; } catch (_) { return {}; } })();
// Every tool is also reachable by its plain name (read, goals.list …) unless
// that would hide something JavaScript already has.
for (const k of Object.keys(tools)) {
  if (globalThis[k] === undefined) globalThis[k] = tools[k];
}
`

// callTool runs one call from a script through the same gate as a direct
// call: policy, the owner's approval when it asks, then the bound executor.
func (c *codeModeTools) callTool(ctx context.Context, parent string, call cognition.ToolCall) cognition.ToolResult {
	denied := func(msg string) cognition.ToolResult {
		res := cognition.ToolResult{ID: call.ID, Name: call.Name, Err: msg, IsError: true}
		c.emit(formatToolResultToken(res))
		return res
	}
	if call.Name == codeRunTool {
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Err: "run cannot call itself", IsError: true}
	}
	c.emit(formatNestedToolCallToken(call, parent))
	if c.policy == nil {
		return denied("policy denied")
	}
	decision := c.policy.Decide(ctx, call)
	for attempt := 0; decision == cognition.Ask && attempt < 2; attempt++ {
		if c.gate == nil {
			return denied("this call needs the owner's approval, and there is no one to ask in this turn")
		}
		if err := c.gate(ctx, []cognition.ToolCall{call}); err != nil {
			if errors.Is(err, cognition.ErrOwnerDenied) {
				return denied(ownerDeclinedPrefix + call.Name)
			}
			return denied(err.Error())
		}
		decision = c.policy.Decide(ctx, call)
	}
	if decision != cognition.Allow {
		return denied("policy denied")
	}
	return c.nested.Execute(ctx, call)
}

const ownerDeclinedPrefix = "the owner declined "

// declined is the stop reason when the owner said no: like a direct call, a
// refusal ends the work instead of letting the script carry on around it.
func (c *codeModeTools) declined(res cognition.ToolResult) string {
	if strings.HasPrefix(res.Err, ownerDeclinedPrefix) {
		return strings.TrimPrefix(res.Err, "the owner declined ") + " was declined by the owner, so the script was stopped. " +
			"Ask what they want instead."
	}
	return ""
}

// watchMemory stops a script when this PC itself is running out of memory
// while the script's own allocations grew: sized from the machine, so normal
// scripts are never cut short, and a runaway one cannot take the runtime down.
func (c *codeModeTools) watchMemory(done <-chan struct{}, stop func(string)) {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	start := sample[0].Value.Uint64()
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
		}
		snap := sysres.Read()
		if !snap.Known() || snap.AvailableFraction() > 0.05 {
			continue
		}
		metrics.Read(sample)
		if grew := sample[0].Value.Uint64(); grew > start && grew-start > snap.TotalBytes/16 {
			stop(fmt.Sprintf("the script was stopped: this PC was almost out of memory (%.0f%% free) while the script used %d MB",
				snap.AvailableFraction()*100, (grew-start)>>20))
			return
		}
	}
}

func (c *codeModeTools) finish(call cognition.ToolCall, out []string, blocks []cognition.Block, value, errMsg string, isErr bool) cognition.ToolResult {
	var b strings.Builder
	for _, line := range out {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if isErr {
		b.WriteString("Error: " + errMsg)
	} else {
		b.WriteString(value)
	}
	text := strings.TrimRight(b.String(), "\n")
	res := cognition.ToolResult{ID: call.ID, Name: call.Name, Output: []byte(text), Blocks: blocks}
	if isErr {
		res.Err = text
		res.IsError = true
	}
	return res
}

func scriptError(err error) string {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return ex.Error()
	}
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		if s, ok := ie.Value().(errScriptStopped); ok {
			return s.why
		}
	}
	return err.Error()
}

func jsErrorText(vm *goja.Runtime, v goja.Value) string {
	if obj, ok := v.(*goja.Object); ok {
		if stack := obj.Get("stack"); stack != nil && !goja.IsUndefined(stack) {
			return stack.String()
		}
	}
	return jsValueText(vm, v)
}

// jsValueText renders the script's result: strings as they are, everything
// else as indented JSON.
func jsValueText(vm *goja.Runtime, v goja.Value) string {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return "(the script returned nothing)"
	}
	if s, ok := v.Export().(string); ok {
		return s
	}
	stringify, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	if stringify != nil {
		if out, err := stringify(goja.Undefined(), v, goja.Null(), vm.ToValue(2)); err == nil && !goja.IsUndefined(out) {
			return out.String()
		}
	}
	return v.String()
}
