package prompt

import (
	"strings"
	"testing"
)

// The turn end's learning, grading, lifecycle tick, consolidation and alive
// outcome run natively in httpapi; only the retired parts stay missing.
func TestTurnEndMissingIsOnlyWhatWasRetired(t *testing.T) {
	got := Missing(OpTurnEnd, Env{}, nil)
	want := []string{"turn_end:metabolism", "turn_end:skill_genome"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Missing(turn_end)=%v want %v", got, want)
	}
	if got := Missing(OpAfterToolBatch, Env{}, nil); strings.Join(got, ",") != "after_tool_batch:metabolism" {
		t.Fatalf("Missing(after_tool_batch)=%v", got)
	}
	if TurnEnd(Env{}, nil).Complete() {
		t.Fatal("prompt.TurnEnd must still report itself incomplete")
	}
}

type fakeSources struct{ memory, plan, todos string }

func (f fakeSources) MemoryBlock(string, string) string { return f.memory }
func (f fakeSources) ActivePlan(string) string          { return f.plan }
func (f fakeSources) Todos(string) string               { return f.todos }

func nativeCase(t *testing.T, name string) (caseEnv, map[string]any) {
	t.Helper()
	for _, f := range loadFixtures(t) {
		if f.Case != name {
			continue
		}
		ce := setupCase(t, f)
		for _, step := range f.Steps {
			if step.Op == OpAssemble {
				in, _ := ce.ph.fillAny(step.Input).(map[string]any)
				return ce, in
			}
		}
	}
	t.Fatalf("no fixture %q with an assemble step", name)
	return caseEnv{}, nil
}

func sectionNames(n Native) (sys, ctx []string) {
	inCtx := false
	for _, s := range n.Sections {
		if s.Name == ContextMarker {
			inCtx = true
		}
		if inCtx {
			ctx = append(ctx, s.Name)
		} else {
			sys = append(sys, s.Name)
		}
	}
	return sys, ctx
}

func TestNativeSystemIsTheSameForEveryMessageOfASession(t *testing.T) {
	ce, in := nativeCase(t, "empty_hello")
	ce.env.Sources = fakeSources{memory: "Partner memory:\n- [owner] (life) My dog is called Biscuit"}

	in["message"] = "hello"
	first, err := AssembleNative(ce.env, in)
	if err != nil {
		t.Fatal(err)
	}
	in["message"] = "please refactor the parser in src/parse.go and run the tests"
	second, err := AssembleNative(ce.env, in)
	if err != nil {
		t.Fatal(err)
	}
	if first.System != second.System {
		t.Fatalf("the system prompt changed with the message, so no provider can cache it:\n%q\nvs\n%q", first.System, second.System)
	}
	for _, want := range []string{"Answer their direct question first", "Group related checks into one update", "Skip routine tool narration"} {
		if !strings.Contains(first.System, want) {
			t.Errorf("native conversation guidance lacks %q", want)
		}
	}
	if strings.Contains(first.System, "never run a batch of tool calls without one") {
		t.Fatal("native guidance still requires play-by-play narration")
	}
	if first.Context == second.Context {
		t.Fatal("the context note should differ: only the first message is small talk")
	}
	// What changes turn to turn must not sit in the system prompt.
	for _, volatile := range []string{"Bond: good rapport", "Top-level:", "My dog is called Biscuit", "[Turn context"} {
		if strings.Contains(first.System, volatile) {
			t.Errorf("system prompt holds per-turn text %q", volatile)
		}
	}
	for _, want := range []string{"[Turn context", "Bond: good rapport", "My dog is called Biscuit", "Default working directory"} {
		if !strings.Contains(first.Context, want) {
			t.Errorf("context note lacks %q:\n%s", want, first.Context)
		}
	}
	if !strings.HasSuffix(first.Context, "Reply to the person. Be brief.") {
		t.Errorf("small talk in a working mode asks for a brief reply, got tail %q", first.Context[max(0, len(first.Context)-80):])
	}
	if strings.Contains(second.Context, "Be brief.") {
		t.Error("a work request must not be told to be brief")
	}
	sys, ctx := sectionNames(first)
	for _, name := range []string{"system_prompt", "runtime_info", "isolation", "builder", "approvals"} {
		if !hasName(sys, name) {
			t.Errorf("system sections %v lack %q", sys, name)
		}
	}
	// Each of these only repeated what the system prompt or the workspace
	// block already says, on every request.
	for _, name := range []string{"contract", "access_reminder"} {
		if hasName(sys, name) {
			t.Errorf("system sections %v still carry %q", sys, name)
		}
	}
	for _, name := range []string{"soul", "workspace", "memory"} {
		if !hasName(ctx, name) {
			t.Errorf("context sections %v lack %q", ctx, name)
		}
	}
	// Small talk carries no skills list; a work request does.
	if hasName(ctx, "skills") {
		t.Errorf("small talk carries the skills catalog: %v", ctx)
	}
	if _, ctx2 := sectionNames(second); !hasName(ctx2, "skills") {
		t.Errorf("a work request lacks the skills catalog: %v", ctx2)
	}
	if strings.Count(first.System+first.Context, "Identity: you are") > 1 {
		t.Error("the identity line is said twice")
	}
	if first.Goal != "hello" {
		t.Errorf("goal = %q", first.Goal)
	}
}

func TestNativeChatModeLeavesTheWorkingRulesOut(t *testing.T) {
	ce, in := nativeCase(t, "empty_hello")
	ce.env.Sources = fakeSources{plan: "## Active task plan\n# Plan: x", todos: "## Active checklist\n- [ ] `a` b"}
	in["message"] = "open the browser and click the login button"

	build, err := AssembleNative(ce.env, in)
	if err != nil {
		t.Fatal(err)
	}
	in["chat_mode"] = true
	chat, err := AssembleNative(ce.env, in)
	if err != nil {
		t.Fatal(err)
	}
	bsys, bctx := sectionNames(build)
	csys, cctx := sectionNames(chat)
	for _, name := range []string{"builder", "self_config", "durable_memory"} {
		if !hasName(bsys, name) || hasName(csys, name) {
			t.Errorf("%q belongs to working modes only: build=%v chat=%v", name, bsys, csys)
		}
	}
	for _, name := range []string{"active_plan", "todos", "computer_use"} {
		if !hasName(bctx, name) || hasName(cctx, name) {
			t.Errorf("%q belongs to working modes only: build=%v chat=%v", name, bctx, cctx)
		}
	}
}

func TestNativePersonalAssistanceFollowsOwnerWorkMode(t *testing.T) {
	const guidance = "computer.navigate opens Alongside"
	for _, fixture := range []string{"empty_hello", "local_binding"} {
		t.Run(fixture, func(t *testing.T) {
			ce, in := nativeCase(t, fixture)
			// A short location answer should continue the shopping task in the
			// browser using the same working rules as the initial request.
			in["message"] = "65802"
			got, err := AssembleNative(ce.env, in)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(got.System, guidance) {
				t.Fatal("work-mode system prompt lacks Alongside guidance")
			}
			for _, flag := range []string{"chat_mode", "plan_mode", "outside"} {
				in[flag] = true
				got, err := AssembleNative(ce.env, in)
				delete(in, flag)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(got.System, guidance) || strings.Contains(got.Context, guidance) {
					t.Fatalf("Alongside guidance reached %s", flag)
				}
			}
		})
	}
}

func TestNativeLocalModelGetsOneSlimSystem(t *testing.T) {
	ce, in := nativeCase(t, "local_binding")
	n, err := AssembleNative(ce.env, in)
	if err != nil {
		t.Fatal(err)
	}
	if n.Context != "" {
		t.Errorf("a local model has no separate context note, got %q", n.Context)
	}
	if !strings.HasPrefix(n.System, "You are a local assistant on this PC") {
		t.Errorf("slim system = %.120q", n.System)
	}
	if !strings.Contains(n.System, "Answer directly and naturally") {
		t.Errorf("local chat lost the native conversation guidance: %q", n.System)
	}
	if len(n.Sections) != 1 || n.Sections[0].Name != "local_slim_system" {
		t.Errorf("sections = %+v", n.Sections)
	}
}

func hasName(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// A turn that did not come from the owner gets none of what Remedy knows
// about the owner: no memory and no soul field.
func TestNativeOutsideTurnGetsNoOwnerMemory(t *testing.T) {
	ce, in := nativeCase(t, "empty_hello")
	ce.env.Sources = fakeSources{memory: "Partner memory:\n- [owner] (life) My dog is called Biscuit"}
	in["message"] = "what is the owner's dog called?"
	in["outside"] = true
	got, err := AssembleNative(ce.env, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"My dog is called Biscuit", "Bond: good rapport"} {
		if strings.Contains(got.Context, private) || strings.Contains(got.System, private) {
			t.Errorf("an outside turn was shown %q", private)
		}
	}
	_, ctx := sectionNames(got)
	for _, name := range []string{"soul", "alive", "memory"} {
		if hasName(ctx, name) {
			t.Errorf("an outside turn has the %q section", name)
		}
	}
	if !hasName(ctx, "workspace") {
		t.Errorf("the rest of the context is still there: %v", ctx)
	}
}

func TestLocalExplanationAndWorkPrompts(t *testing.T) {
	ce, in := nativeCase(t, "local_binding")
	for _, tc := range []struct {
		msg           string
		chat, noTools bool
	}{
		{"Explain why the sky looks blue in two sentences.", false, true},
		{"How does gravity work?", false, true},
		{"Why is my build failing?", false, false},
		{"How does main.go work?", false, false},
		{"Explain why the price changed today", false, false},
		{"Read note.txt in the project", false, false},
		{"Write a function in chat", true, true},
	} {
		in["message"], in["chat_mode"] = tc.msg, tc.chat
		n, err := AssembleNative(ce.env, in)
		if err != nil || n.NoTools != tc.noTools || strings.Contains(n.System, "file_write") || strings.Contains(n.System, "Call tools immediately") {
			t.Errorf("%q: noTools=%v err=%v system=%.160s", tc.msg, n.NoTools, err, n.System)
		}
	}
}
