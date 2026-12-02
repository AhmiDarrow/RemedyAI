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

func (r *CognitionTurnRunner) codeRunDescriptor() providers.RegistryTool {
	var lines []string
	if r != nil && r.Registry != nil {
		for _, d := range r.Registry.List() {
			if !modelVisibleTool(d.ID) || d.ID == codeRunTool {
				continue
			}
			if _, direct := codeDirectTools[d.ID]; direct {
				continue
			}
			lines = append(lines, codeSignature(d.ID, tools.ModelInputSchema(d.InputSchema))+" — "+firstSentence(d.Description))
		}
	}
	desc := "Run JavaScript (modern syntax, async/await) that calls your other tools as functions, so several steps " +
		"happen in one call and only what you return comes back. Use it for everything except reading and editing " +
		"files, which have their own tools.\n" +
		"- Call a tool: `const r = await tools.sessions.search({query: \"x\"})` (or just `sessions.search(...)`). It " +
		"returns the tool's result (parsed JSON) or throws an Error you can catch when the tool fails. Every call is checked and, where needed, approved by the " +
		"owner exactly like a direct tool call.\n" +
		"- `help(\"sessions.search\")` returns a tool's full description and argument schema.\n" +
		"- `print(...)` adds a line to the output; `return` a value to send it back (objects come back as JSON).\n" +
		"- `parallel([{tool: \"web.fetch\", args: {...}}, ...])` runs calls together and returns their results in " +
		"order ({error} for a call that failed).\n" +
		"- Images a tool returns (screenshots) are attached to the result.\n" +
		"- Filter and summarise in code; return what you need, not whole dumps.\n" +
		"- read, glob and grep work here too, for scanning many files; edit files and run commands with their own tools.\n" +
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
	var (
		mu      sync.Mutex
		out     []string
		blocks  []cognition.Block
		seq     atomic.Int64
		stopped atomic.Value // errScriptStopped
	)
	stop := func(why string) {
		if stopped.Load() == nil {
			stopped.Store(errScriptStopped{why})
		}
		vm.Interrupt(errScriptStopped{why})
	}

	// Stop (or the turn ending) interrupts the script at once.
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

	callOne := func(id string, args []byte) cognition.ToolResult {
		if c.budget > 0 && c.used.Add(1) > c.budget {
			stop(fmt.Sprintf("the script was stopped: this turn has used all %d tool calls it may make", c.budget))
			return cognition.ToolResult{Name: id, Err: "tool budget used up", IsError: true}
		}
		n := seq.Add(1)
		res := c.callTool(ctx, fmt.Sprintf("%s.%d", call.ID, n), id, args)
		if len(res.Blocks) > 0 {
			mu.Lock()
			blocks = append(blocks, res.Blocks...)
			mu.Unlock()
		}
		return res
	}
	envelope := func(res cognition.ToolResult) map[string]any {
		if res.Err != "" || res.IsError {
			msg := res.Err
			if msg == "" {
				msg = strings.TrimSpace(string(res.Output))
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				msg = "the script was stopped"
			}
			return map[string]any{"ok": false, "error": msg}
		}
		return map[string]any{"ok": true, "output": string(res.Output)}
	}

	_ = vm.Set("__ids", c.ids)
	_ = vm.Set("__call", func(id string, argsJSON string) map[string]any {
		res := callOne(id, []byte(argsJSON))
		if why := c.declined(res); why != "" {
			stop(why)
		}
		return envelope(res)
	})
	_ = vm.Set("__parallel", func(items []map[string]any) []map[string]any {
		results := make([]map[string]any, len(items))
		calls := make([]cognition.ToolCall, len(items))
		concurrent := true
		order, ordered := c.policy.(cognition.ConcurrencyPolicy)
		for i, it := range items {
			id, _ := it["tool"].(string)
			args, _ := json.Marshal(it["args"])
			if it["args"] == nil {
				args = []byte("{}")
			}
			calls[i] = cognition.ToolCall{Name: id, Input: args}
			if !ordered || !order.Concurrent(calls[i]) {
				concurrent = false
			}
		}
		raw := make([]cognition.ToolResult, len(items))
		if !concurrent {
			for i, cl := range calls {
				raw[i] = callOne(cl.Name, cl.Input)
				if c.declined(raw[i]) != "" {
					break // the owner said no: nothing after it runs
				}
			}
		} else {
			var wg sync.WaitGroup
			for i, cl := range calls {
				wg.Add(1)
				go func(i int, cl cognition.ToolCall) {
					defer wg.Done()
					raw[i] = callOne(cl.Name, cl.Input)
				}(i, cl)
			}
			wg.Wait()
		}
		for i, res := range raw {
			if why := c.declined(res); why != "" {
				stop(why)
			}
			results[i] = envelope(res)
		}
		return results
	})
	_ = vm.Set("__help", func(id string) string {
		if c.registry == nil {
			return "no tools"
		}
		d, err := c.registry.Latest(id)
		if err != nil || !modelVisibleTool(id) {
			return "no tool named " + id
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

	v, err := vm.RunString("(async () => {\n" + in.Code + "\n})()")
	if s, ok := stopped.Load().(errScriptStopped); ok {
		return c.finish(call, out, blocks, "", s.why, true)
	}
	if err != nil {
		return c.finish(call, out, blocks, "", scriptError(err), true)
	}
	p, ok := v.Export().(*goja.Promise)
	if !ok {
		return c.finish(call, out, blocks, "", "the script did not run as an async function", true)
	}
	switch p.State() {
	case goja.PromiseStateRejected:
		return c.finish(call, out, blocks, "", jsErrorText(vm, p.Result()), true)
	case goja.PromiseStatePending:
		return c.finish(call, out, blocks, "", "the script ended while still waiting on something that never finished "+
			"(there are no timers or events here; await tool calls only)", true)
	}
	return c.finish(call, out, blocks, jsValueText(vm, p.Result()), "", false)
}

// codeModePrelude builds the `tools` tree and the helpers on top of the Go
// bindings. A tool id that is also a namespace ("a" and "a.b") keeps both.
const codeModePrelude = `
"use strict";
const tools = {};
for (const id of __ids) {
  const parts = id.split(".");
  let node = tools;
  for (let i = 0; i < parts.length - 1; i++) {
    if (node[parts[i]] === undefined) node[parts[i]] = {};
    node = node[parts[i]];
  }
  const leaf = parts[parts.length - 1];
  const fn = (args) => {
    const r = __call(id, JSON.stringify(args === undefined ? {} : args));
    if (!r.ok) throw new Error(id + ": " + r.error);
    return __value(id, r.output);
  };
  if (node[leaf] !== undefined) Object.assign(fn, node[leaf]);
  node[leaf] = fn;
}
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
const help = (id) => __help(String(id));
const print = (...xs) => __print(xs.map((x) => typeof x === "string" ? x : JSON.stringify(x, null, 2)).join(" "));
const console = { log: print, info: print, warn: print, error: print };
const parallel = (items) => __parallel(items).map((r, i) => {
  if (!r.ok) return { error: r.error };
  try { return __value(String(items[i] && items[i].tool), r.output); } catch (e) { return { error: e.message }; }
});
// Every tool is also reachable by its plain name (read, goals.list …) unless
// that would hide something JavaScript already has.
for (const k of Object.keys(tools)) {
  if (globalThis[k] === undefined) globalThis[k] = tools[k];
}
`

// callTool runs one call from a script through the same gate as a direct
// call: policy, the owner's approval when it asks, then the bound executor.
func (c *codeModeTools) callTool(ctx context.Context, id, name string, args []byte) cognition.ToolResult {
	call := cognition.ToolCall{ID: id, Name: strings.TrimSpace(name), Input: args}
	denied := func(msg string) cognition.ToolResult {
		res := cognition.ToolResult{ID: call.ID, Name: call.Name, Err: msg, IsError: true}
		c.emit(formatToolResultToken(res))
		return res
	}
	if call.Name == codeRunTool {
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Err: "run cannot call itself", IsError: true}
	}
	c.emit(formatToolCallToken(call))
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
