package cognition

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

type modelFunc func(context.Context, Turn) (<-chan ModelEvent, error)

func (f modelFunc) Stream(ctx context.Context, turn Turn) (<-chan ModelEvent, error) {
	return f(ctx, turn)
}

// ContextWindow reports "unknown" so the engine assumes DefaultContextWindow.
func (modelFunc) ContextWindow() int { return 0 }

// windowedModel is a modelFunc that reports a small context window, so budget
// and compaction behaviour can be driven in a test.
type windowedModel struct {
	stream func(context.Context, Turn) (<-chan ModelEvent, error)
	window int
}

func (m windowedModel) Stream(ctx context.Context, turn Turn) (<-chan ModelEvent, error) {
	return m.stream(ctx, turn)
}

func (m windowedModel) ContextWindow() int { return m.window }

type toolFunc func(context.Context, ToolCall) ToolResult

func (f toolFunc) Execute(ctx context.Context, call ToolCall) ToolResult { return f(ctx, call) }

type policyFunc func(context.Context, ToolCall) Decision

func (f policyFunc) Decide(ctx context.Context, call ToolCall) Decision { return f(ctx, call) }

func events(values ...ModelEvent) <-chan ModelEvent {
	ch := make(chan ModelEvent, len(values))
	for _, value := range values {
		ch <- value
	}
	close(ch)
	return ch
}

// transcriptText flattens a transcript for substring assertions.
func transcriptText(msgs []Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(string(m.Role))
		b.WriteString(": ")
		for _, block := range m.Blocks {
			switch block.Type {
			case BlockText, BlockThinking:
				b.WriteString(block.Text)
			case BlockToolUse:
				b.WriteString(block.Name)
				b.WriteString(string(block.Input))
			case BlockToolResult:
				b.WriteString(blockText(block.Content))
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func TestEngineStreamsBatchesAndCompletes(t *testing.T) {
	var modelCalls atomic.Int32
	var active atomic.Int32
	var peak atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			if modelCalls.Add(1) == 1 {
				return events(ModelEvent{Text: "thinking ", ToolCall: &ToolCall{ID: "1", Name: "read"}}, ModelEvent{ToolCall: &ToolCall{ID: "2", Name: "search"}}), nil
			}
			return events(ModelEvent{Text: "done", Done: true}), nil
		}),
		Tools: toolFunc(func(_ context.Context, call ToolCall) ToolResult {
			current := active.Add(1)
			defer active.Add(-1)
			for {
				old := peak.Load()
				if current <= old || peak.CompareAndSwap(old, current) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			return ToolResult{ID: call.ID, Name: call.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }), Config: Config{MaxParallelTools: 2}, Now: func() time.Time { return time.Unix(1, 0) },
	}
	out := engine.Run(context.Background(), "goal")
	if out.Err != nil || out.Text != "thinking done" || len(out.Results) != 2 {
		t.Fatalf("outcome = %#v", out)
	}
	if peak.Load() != 2 {
		t.Fatalf("peak parallelism = %d", peak.Load())
	}
	// user goal, assistant(text+2 tool_use), user(2 tool_result), assistant(done)
	if len(out.Messages) != 4 {
		t.Fatalf("transcript = %s", transcriptText(out.Messages))
	}
	if len(out.Messages[1].ToolUses()) != 2 || !out.Messages[2].HasToolResults() {
		t.Fatalf("round shape wrong: %s", transcriptText(out.Messages))
	}
}

func TestEngineAfterToolBatchRunsOncePerBatch(t *testing.T) {
	var batches atomic.Int32
	var seen int
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			if batches.Add(1) == 1 {
				return events(
					ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "read", Input: []byte(`{"path":"a.py"}`)}},
					ModelEvent{ToolCall: &ToolCall{ID: "2", Name: "grep", Input: []byte(`{"pattern":"x"}`)}},
				), nil
			}
			return events(ModelEvent{Text: "done", Done: true}), nil
		}),
		Tools: toolFunc(func(_ context.Context, call ToolCall) ToolResult {
			return ToolResult{ID: call.ID, Name: call.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		AfterToolBatch: func(_ context.Context, calls []ToolCall, results []ToolResult) {
			seen++
			if len(calls) != 2 || len(results) != 2 {
				t.Errorf("batch size calls=%d results=%d", len(calls), len(results))
			}
			if calls[0].Name != "read" || results[0].Name != "read" {
				t.Errorf("first tool = %s / %s", calls[0].Name, results[0].Name)
			}
		},
	}
	out := engine.Run(context.Background(), "goal")
	if out.Err != nil {
		t.Fatalf("err = %v", out.Err)
	}
	if seen != 1 {
		t.Fatalf("AfterToolBatch calls = %d, want 1", seen)
	}
}

func TestEngineAfterToolBatchPanicIsRecovered(t *testing.T) {
	var n atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			if n.Add(1) == 1 {
				return events(ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "read"}}), nil
			}
			return events(ModelEvent{Text: "ok", Done: true}), nil
		}),
		Tools: toolFunc(func(_ context.Context, call ToolCall) ToolResult {
			return ToolResult{ID: call.ID, Name: call.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		AfterToolBatch: func(context.Context, []ToolCall, []ToolResult) {
			panic("hook boom")
		},
	}
	out := engine.Run(context.Background(), "goal")
	if out.Err != nil {
		t.Fatalf("panic in hook must not fail the turn: %v", out.Err)
	}
	if !strings.Contains(out.Text, "ok") {
		t.Fatalf("text = %q", out.Text)
	}
}

func TestEngineRetriesModelAndPausesForOwner(t *testing.T) {
	var attempts atomic.Int32
	engine := Engine{Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
		if attempts.Add(1) == 1 {
			return nil, errors.New("temporary")
		}
		return events(ModelEvent{ToolCall: &ToolCall{ID: "pay", Name: "payment.submit"}}), nil
	}), Tools: toolFunc(func(context.Context, ToolCall) ToolResult {
		t.Fatal("tool executed before approval")
		return ToolResult{}
	}), Policy: policyFunc(func(context.Context, ToolCall) Decision { return Ask }), Config: Config{ModelRetries: 1}}
	out := engine.Run(context.Background(), "buy")
	if !errors.Is(out.Err, ErrOwnerConfirmationNeeded) || len(out.Pending) != 1 || attempts.Load() != 2 {
		t.Fatalf("outcome = %#v attempts=%d", out, attempts.Load())
	}
}

func TestEngineApprovalGateResumesAndExecutes(t *testing.T) {
	var decides atomic.Int32
	var executed atomic.Int32
	var modelCalls atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			if modelCalls.Add(1) == 1 {
				return events(ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "shell.exec", Input: []byte(`{"argv":["echo"]}`)}}), nil
			}
			return events(ModelEvent{Text: "done", Done: true}), nil
		}),
		Tools: toolFunc(func(_ context.Context, call ToolCall) ToolResult {
			executed.Add(1)
			return ToolResult{ID: call.ID, Name: call.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision {
			if decides.Add(1) == 1 {
				return Ask
			}
			return Allow
		}),
		ApprovalGate: func(context.Context, []ToolCall) error { return nil },
	}
	out := engine.Run(context.Background(), "run")
	if out.Err != nil || executed.Load() != 1 || out.Text != "done" {
		t.Fatalf("outcome=%#v executed=%d", out, executed.Load())
	}
}

func TestEngineApprovalGateDenyDoesNotExecute(t *testing.T) {
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			return events(ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "shell.exec"}}), nil
		}),
		Tools: toolFunc(func(context.Context, ToolCall) ToolResult {
			t.Fatal("tool must not run after deny")
			return ToolResult{}
		}),
		Policy:       policyFunc(func(context.Context, ToolCall) Decision { return Ask }),
		ApprovalGate: func(context.Context, []ToolCall) error { return ErrOwnerDenied },
	}
	out := engine.Run(context.Background(), "run")
	if !errors.Is(out.Err, ErrOwnerDenied) || len(out.Pending) != 1 {
		t.Fatalf("outcome=%#v", out)
	}
}

func TestEngineDeniedToolStillGetsAResultBlock(t *testing.T) {
	// Every tool_use must be answered: a denied call is an is_error result, not
	// a missing one (an unanswered tool call is a provider 400).
	var rounds atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			if rounds.Add(1) == 1 {
				return events(
					ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "workspace.read", Input: []byte(`{"path":"a"}`)}},
					ModelEvent{ToolCall: &ToolCall{ID: "2", Name: "payment.submit", Input: []byte(`{}`)}},
				), nil
			}
			return events(ModelEvent{Text: "ok", Done: true}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("body")}
		}),
		Policy: policyFunc(func(_ context.Context, c ToolCall) Decision {
			if c.Name == "payment.submit" {
				return Deny
			}
			return Allow
		}),
	}
	out := engine.Run(context.Background(), "go")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	results := out.Messages[2].Blocks
	if len(results) != 2 || results[0].ToolUseID != "1" || results[1].ToolUseID != "2" {
		t.Fatalf("results not paired in call order: %#v", results)
	}
	if results[0].IsError || !results[1].IsError {
		t.Fatalf("deny must be an is_error result: %#v", results)
	}
}

func TestEngineStopsRepeatedNoProgressAndToolCeilings(t *testing.T) {
	repeating := modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
		return events(ModelEvent{ToolCall: &ToolCall{Name: "same", Input: []byte("x")}}), nil
	})
	base := Engine{Model: repeating, Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult { return ToolResult{Name: c.Name} }), Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }), Config: Config{MaxIterations: 10, MaxRepeatedBatch: 1, MaxToolCalls: 10, RepeatNudgeBudget: -1, SoftEpochSteps: -1}}
	if out := base.Run(context.Background(), "goal"); !errors.Is(out.Err, ErrNoProgress) {
		t.Fatalf("repeat = %v", out.Err)
	}
	base.Config.MaxRepeatedBatch = 10
	base.Config.MaxToolCalls = 1
	base.Config.RepeatNudgeBudget = -1
	if out := base.Run(context.Background(), "goal"); !errors.Is(out.Err, ErrToolCallLimit) {
		t.Fatalf("ceiling = %v", out.Err)
	}
}

func TestEngineRepeatGateNudgesOnceThenStops(t *testing.T) {
	// The same batch with the same result runs four times; the next three
	// requests are refused with a nudge, and one more ends the turn. A refused
	// batch never runs.
	var rounds atomic.Int32
	var executed atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			rounds.Add(1)
			return events(ModelEvent{ToolCall: &ToolCall{
				ID: "c", Name: "workspace.read", Input: []byte(`{"path":"a","offset":1}`),
			}}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			executed.Add(1)
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("body")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 20, SoftEpochSteps: -1},
	}
	out := engine.Run(context.Background(), "read it")
	if !errors.Is(out.Err, ErrNoProgress) {
		t.Fatalf("want ErrNoProgress, got %v after %d rounds", out.Err, rounds.Load())
	}
	if rounds.Load() != 8 {
		t.Fatalf("want four identical runs, three nudges, then a stop: rounds=%d", rounds.Load())
	}
	if executed.Load() != 4 {
		t.Fatalf("a nudged batch must not run: executed=%d", executed.Load())
	}
	if !strings.Contains(transcriptText(out.Messages), "[Nudge]") {
		t.Fatalf("nudge missing from the transcript: %s", transcriptText(out.Messages))
	}
}

func TestRepeatGateLetsChangingResultsAndWatchingThrough(t *testing.T) {
	run := func(name string, result func(n int32) string) Outcome {
		var rounds, executed atomic.Int32
		engine := Engine{
			Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
				if rounds.Add(1) > 12 {
					return events(ModelEvent{Text: "done", Done: true}), nil
				}
				return events(ModelEvent{ToolCall: &ToolCall{ID: "c", Name: name, Input: []byte(`{"id":"j1"}`)}}), nil
			}),
			Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
				return ToolResult{ID: c.ID, Name: c.Name, Output: []byte(result(executed.Add(1)))}
			}),
			Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
			Config: Config{MaxIterations: 40, SoftEpochSteps: -1},
		}
		out := engine.Run(context.Background(), "wait for it")
		if executed.Load() != 12 {
			t.Fatalf("%s: every call should run, ran %d", name, executed.Load())
		}
		return out
	}
	// The same call whose result keeps changing is progress.
	if out := run("bash", func(n int32) string { return fmt.Sprintf("line %d", n) }); out.Err != nil {
		t.Fatalf("changing results: %v", out.Err)
	}
	// Watching a job that has nothing new yet is the tool's purpose.
	if out := run("jobs", func(int32) string { return "running" }); out.Err != nil {
		t.Fatalf("watching: %v", out.Err)
	}
}

func TestNoveltyKeyIsOrderAndKeyStable(t *testing.T) {
	a := []ToolCall{
		{Name: "workspace.read", Input: []byte(`{"path":"a","offset":1}`)},
		{Name: "workspace.grep", Input: []byte(`{"q":"x"}`)},
	}
	b := []ToolCall{
		{Name: "workspace.grep", Input: []byte(`{"q":"x"}`)},
		{Name: "workspace.read", Input: []byte(`{"offset":1,"path":"a"}`)},
	}
	if noveltyKey(a) != noveltyKey(b) {
		t.Fatalf("novelty key must ignore call order and JSON key order:\n%q\n%q", noveltyKey(a), noveltyKey(b))
	}
	c := []ToolCall{{Name: "workspace.read", Input: []byte(`{"path":"b"}`)}}
	if noveltyKey(a) == noveltyKey(c) {
		t.Fatal("different arguments must be novel")
	}
}

func TestEngineSoftEpochContinuesPastOldToolCap(t *testing.T) {
	// Old default MaxToolCalls=128 would stop mid-build. Soft epochs + high
	// absolute ceiling must keep going well past that — but only on productive
	// mutate/verify tools (explore thrash must not extend forever).
	var rounds atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			if n > 140 {
				return events(ModelEvent{Text: "finished", Done: true}), nil
			}
			return events(ModelEvent{ToolCall: &ToolCall{
				ID: fmt.Sprintf("%d", n), Name: "workspace.edit",
				Input: []byte(fmt.Sprintf(`{"path":"f%d"}`, n)),
			}}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{
			MaxIterations:     10_000,
			MaxToolCalls:      100_000,
			SoftEpochSteps:    50,
			MaxRepeatedBatch:  100,
			RepeatNudgeBudget: -1,
		},
	}
	var epochs atomic.Int32
	engine.EpochHook = func(epoch, total, tools int, _ []string, _ *Turn) {
		epochs.Add(1)
	}
	out := engine.Run(context.Background(), "build forever")
	if out.Err != nil {
		t.Fatalf("must not hit tool limit: %v after %d rounds", out.Err, rounds.Load())
	}
	if rounds.Load() <= 128 {
		t.Fatalf("expected >128 model rounds, got %d", rounds.Load())
	}
	if epochs.Load() < 2 {
		t.Fatalf("expected soft epochs, got %d", epochs.Load())
	}
	if !strings.Contains(out.Text, "finished") {
		t.Fatalf("text=%q", out.Text)
	}
}

func TestEngineDefaultCeilingsAreBuildScale(t *testing.T) {
	cfg := Config{}.normalized()
	if cfg.MaxIterations < 100_000 {
		t.Fatalf("MaxIterations=%d want build-scale absolute ceiling", cfg.MaxIterations)
	}
	if cfg.MaxToolCalls < 1_000_000 {
		t.Fatalf("MaxToolCalls=%d want build-scale absolute ceiling", cfg.MaxToolCalls)
	}
	if cfg.SoftEpochSteps < 16 || cfg.SoftEpochSteps > 128 {
		t.Fatalf("SoftEpochSteps=%d want lean default around 64", cfg.SoftEpochSteps)
	}
	if cfg.MaxParallelTools < 16 {
		t.Fatalf("MaxParallelTools=%d", cfg.MaxParallelTools)
	}
	if cfg.KeepLastResults < 8 {
		t.Fatalf("KeepLastResults=%d", cfg.KeepLastResults)
	}
	if cfg.MaxResultChars != 0 {
		t.Fatalf("MaxResultChars=%d want 0 (auto from the model window)", cfg.MaxResultChars)
	}
	if got := defaultMaxResultChars(DefaultContextWindow); got != FrontierMaxResultChars {
		t.Fatalf("frontier result cap=%d want %d", got, FrontierMaxResultChars)
	}
	if got := defaultMaxResultChars(SmallContextWindow); got != LocalMaxResultChars {
		t.Fatalf("local result cap=%d want %d", got, LocalMaxResultChars)
	}
	if cfg.MaxRepeatedBatch != 3 || cfg.RepeatNudgeBudget != 3 {
		t.Fatalf("repeat gate = %d batches / %d nudges", cfg.MaxRepeatedBatch, cfg.RepeatNudgeBudget)
	}
}

func TestTranscriptBudgetFromContextWindow(t *testing.T) {
	if got := transcriptBudget(0); got != int(float64(DefaultContextWindow)*promptBudgetFraction)-16_000 {
		t.Fatalf("cloud budget=%d", got)
	}
	// A small window keeps a quarter of itself for the reply, not the fixed
	// 16,000 that is larger than the whole window.
	if got := transcriptBudget(8192); got != 7208-2048 {
		t.Fatalf("small local window budget=%d", got)
	}
}

func TestEngineProgressExtendsStepCeiling(t *testing.T) {
	// Low absolute ceiling would stop mid-build without progress extension.
	var rounds atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			if n > 80 {
				return events(ModelEvent{Text: "done", Done: true}), nil
			}
			return events(ModelEvent{ToolCall: &ToolCall{
				ID: fmt.Sprintf("%d", n), Name: "workspace.edit",
				Input: []byte(fmt.Sprintf(`{"path":"f%d"}`, n)),
			}}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{
			MaxIterations:     40, // would die without extension
			MaxToolCalls:      40,
			SoftEpochSteps:    20,
			MaxRepeatedBatch:  200,
			RepeatNudgeBudget: -1,
		},
	}
	out := engine.Run(context.Background(), "long build")
	if out.Err != nil {
		t.Fatalf("progress must extend ceilings: %v after %d rounds", out.Err, rounds.Load())
	}
	if rounds.Load() <= 40 {
		t.Fatalf("expected >40 rounds via extension, got %d", rounds.Load())
	}
}

func TestEngineExploreOnlyStreakNeverEndsTurn(t *testing.T) {
	// Rewritten from TestEngineExploreThrashNudgesThenStops: reading many
	// different files is how a review is done, not thrash. Only a repeated
	// identical batch is a loop (design 2.6).
	var rounds atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			if n > 30 {
				return events(ModelEvent{Text: "here is the review", Done: true}), nil
			}
			return events(ModelEvent{ToolCall: &ToolCall{
				ID: fmt.Sprintf("%d", n), Name: "workspace.read",
				Input: []byte(fmt.Sprintf(`{"path":"f%d"}`, n)),
			}}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("empty")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 60, MaxToolCalls: 60, SoftEpochSteps: -1},
	}
	out := engine.Run(context.Background(), "review the Tailscale connect stack")
	if out.Err != nil {
		t.Fatalf("explore-only must not end the turn: %v after %d rounds", out.Err, rounds.Load())
	}
	if !strings.Contains(out.Text, "here is the review") {
		t.Fatalf("text=%q", out.Text)
	}
}

func TestEngineExploreDoesNotExtendToolCeiling(t *testing.T) {
	var rounds atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			return events(ModelEvent{ToolCall: &ToolCall{
				ID: fmt.Sprintf("%d", n), Name: "workspace.search",
				Input: []byte(fmt.Sprintf(`{"q":"tailscale%d"}`, n)),
			}}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("[]")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{
			MaxIterations:     20,
			MaxToolCalls:      5,
			SoftEpochSteps:    4,
			MaxRepeatedBatch:  100,
			RepeatNudgeBudget: -1,
		},
	}
	out := engine.Run(context.Background(), "build a feature")
	if !errors.Is(out.Err, ErrToolCallLimit) {
		t.Fatalf("explore-only must hit tool ceiling, got %v after %d", out.Err, rounds.Load())
	}
}

func TestClassifyToolKinds(t *testing.T) {
	if ClassifyTool("workspace.read") != ToolExplore {
		t.Fatal("read")
	}
	if ClassifyTool("read") != ToolExplore {
		t.Fatal("advertised read")
	}
	if ClassifyTool("workspace.edit") != ToolMutate {
		t.Fatal("edit")
	}
	if ClassifyTool("edit") != ToolMutate {
		t.Fatal("advertised edit")
	}
	if ClassifyTool("write") != ToolMutate {
		t.Fatal("advertised write")
	}
	if ClassifyTool("mission_verify") != ToolVerify {
		t.Fatal("verify")
	}
	if ClassifyTool("bash") != ToolVerify {
		t.Fatal("bash")
	}
}

func TestEngineLengthContinueDoesNotStop(t *testing.T) {
	var rounds atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			if n == 1 {
				return events(ModelEvent{Text: "partial…", Done: true, Truncated: true}), nil
			}
			return events(ModelEvent{Text: "finished", Done: true}), nil
		}),
		Tools:  toolFunc(func(context.Context, ToolCall) ToolResult { return ToolResult{} }),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 10, SoftEpochSteps: -1, MaxLengthContinues: 4},
	}
	out := engine.Run(context.Background(), "goal")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	if rounds.Load() < 2 {
		t.Fatalf("expected length continue, rounds=%d", rounds.Load())
	}
	if !strings.Contains(out.Text, "finished") {
		t.Fatalf("text=%q", out.Text)
	}
}

func TestEngineSoftEpochKeepsTheTranscript(t *testing.T) {
	// Rewritten from TestEngineSoftEpochLeavesNoOrphanToolResults: a soft epoch
	// no longer clears observations — it only refreshes the brief. Round 1's
	// tool result is still there after the epoch.
	var rounds atomic.Int32
	var epochTranscript []Message
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			if n > 4 {
				return events(ModelEvent{Text: "done", Done: true}), nil
			}
			return events(ModelEvent{ToolCall: &ToolCall{
				ID: fmt.Sprintf("%d", n), Name: "workspace.read",
				Input: []byte(fmt.Sprintf(`{"path":"a%d"}`, n)),
			}}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("body-" + c.ID)}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{
			MaxIterations: 20, SoftEpochSteps: 2, MaxRepeatedBatch: 50, RepeatNudgeBudget: -1,
		},
	}
	engine.EpochHook = func(epoch, total, tools int, ledger []string, turn *Turn) {
		if epoch == 1 {
			epochTranscript = turn.Messages
		}
		if len(ledger) == 0 {
			t.Errorf("epoch %d ledger empty", epoch)
		}
		turn.System = fmt.Sprintf("brief-%d", epoch)
	}
	out := engine.Run(context.Background(), "build")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	if !strings.Contains(transcriptText(epochTranscript), "body-1") {
		t.Fatalf("epoch trimmed the transcript: %s", transcriptText(epochTranscript))
	}
	if !strings.Contains(transcriptText(out.Messages), "body-1") {
		t.Fatalf("round 1 result lost: %s", transcriptText(out.Messages))
	}
}

func TestEngineEpochHookSystemIsAppliedToLaterRounds(t *testing.T) {
	var systems []string
	var rounds atomic.Int32
	engine := Engine{
		Model: modelFunc(func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
			systems = append(systems, turn.System)
			n := rounds.Add(1)
			if n > 3 {
				return events(ModelEvent{Text: "done", Done: true}), nil
			}
			return events(ModelEvent{ToolCall: &ToolCall{ID: fmt.Sprintf("%d", n), Name: "workspace.edit", Input: []byte(fmt.Sprintf(`{"path":"f%d"}`, n))}}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 10, SoftEpochSteps: 2, MaxRepeatedBatch: 50, RepeatNudgeBudget: -1},
		EpochHook: func(epoch, _, _ int, _ []string, turn *Turn) {
			turn.System = "brief"
		},
	}
	out := engine.RunTurn(context.Background(), Turn{System: "base", Messages: []Message{UserText("build")}})
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	if systems[0] != "base" || systems[len(systems)-1] != "brief" {
		t.Fatalf("systems=%q", systems)
	}
}

func TestCapResultsHeadTail(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 10_000)
	out := capResults([]ToolResult{{Name: "r", Output: big}}, 1_000)
	if len(out[0].Output) > 1_200 {
		t.Fatalf("len=%d", len(out[0].Output))
	}
	if !bytes.Contains(out[0].Output, []byte("truncated")) {
		t.Fatalf("missing truncate marker: %s", out[0].Output[:80])
	}
}

func TestEngineContinueGateRearmsThenStops(t *testing.T) {
	var rounds atomic.Int32
	var rearmAsks atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			if n == 1 {
				return events(ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "workspace.read", Input: []byte(`{}`)}}), nil
			}
			return events(ModelEvent{Text: "summary", Done: true}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 20, SoftEpochSteps: -1, MaxRearms: 2},
		ContinueGate: func(_ context.Context, _ Turn, toolCount int, _ []ToolResult, _ bool) (bool, string) {
			rearmAsks.Add(1)
			if rearmAsks.Load() <= 2 {
				return true, "keep going"
			}
			return false, ""
		},
	}
	out := engine.Run(context.Background(), "build it")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	if rearmAsks.Load() < 2 {
		t.Fatalf("expected re-arm asks, got %d", rearmAsks.Load())
	}
	if rounds.Load() < 3 {
		t.Fatalf("rounds=%d", rounds.Load())
	}
	if !strings.Contains(transcriptText(out.Messages), "[Re-arm] keep going") {
		t.Fatalf("re-arm missing from the transcript: %s", transcriptText(out.Messages))
	}
}

func TestEngineContinueGateSeesEvidence(t *testing.T) {
	// A mutation with no green verify after it must reach the gate as
	// verifySeen=false; a passing verify flips it back.
	var rounds atomic.Int32
	var seen []bool
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			switch rounds.Add(1) {
			case 1:
				return events(ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "workspace.edit", Input: []byte(`{"path":"a"}`)}}), nil
			case 2:
				return events(ModelEvent{Text: "wrote it", Done: true}), nil
			case 3:
				return events(ModelEvent{ToolCall: &ToolCall{ID: "2", Name: "shell.exec", Input: []byte(`{"argv":["go","test"]}`)}}), nil
			default:
				return events(ModelEvent{Text: "green", Done: true}), nil
			}
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte(`{"exit_code":0}`)}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 10, SoftEpochSteps: -1, MaxRearms: 4},
		ContinueGate: func(_ context.Context, _ Turn, _ int, last []ToolResult, verifySeen bool) (bool, string) {
			seen = append(seen, verifySeen)
			return len(seen) == 1, "run the tests"
		},
	}
	out := engine.Run(context.Background(), "fix it")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	if len(seen) != 2 || seen[0] || !seen[1] {
		t.Fatalf("verifySeen sequence = %v (want [false true])", seen)
	}
}

func TestEngineRearmResetsAfterTools(t *testing.T) {
	// MaxRearms is 2, but a real tool batch between "done" claims must clear
	// the counter. The gate stays red for four asks and only then lets go.
	var rounds atomic.Int32
	var asks atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			if n%2 == 1 {
				return events(ModelEvent{Text: "done", Done: true}), nil
			}
			return events(ModelEvent{ToolCall: &ToolCall{
				ID:    fmt.Sprintf("c%d", n),
				Name:  "workspace.read",
				Input: []byte(fmt.Sprintf(`{"path":"f%d"}`, n)),
			}}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 40, SoftEpochSteps: -1, MaxRearms: 2},
		ContinueGate: func(context.Context, Turn, int, []ToolResult, bool) (bool, string) {
			if asks.Add(1) <= 4 {
				return true, "still red"
			}
			return false, ""
		},
	}
	out := engine.Run(context.Background(), "finish the check")
	if out.Err != nil {
		t.Fatalf("err=%v (stop must be the gate returning false, not MaxRearms)", out.Err)
	}
	if asks.Load() < 4 {
		t.Fatalf("gate asks=%d, want at least 4 after tools reset the re-arm budget", asks.Load())
	}
	if notes := strings.Count(transcriptText(out.Messages), "[Re-arm] still red"); notes < 4 {
		t.Fatalf("re-arm notes=%d, want at least 4:\n%s", notes, transcriptText(out.Messages))
	}
}

func TestEngineRejectsStreamClosedWithoutDone(t *testing.T) {
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			return events(ModelEvent{Text: "partial"}), nil
		}),
		Tools:  toolFunc(func(context.Context, ToolCall) ToolResult { return ToolResult{} }),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
	}
	out := engine.Run(context.Background(), "goal")
	if !errors.Is(out.Err, ErrIncompleteModelStream) || out.Text != "partial" {
		t.Fatalf("outcome = %#v", out)
	}
}

func TestEngineStillAcceptsToolCallStreamWithoutDone(t *testing.T) {
	var calls atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			if calls.Add(1) == 1 {
				return events(ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "read"}}), nil
			}
			return events(ModelEvent{Text: "complete", Done: true}), nil
		}),
		Tools:  toolFunc(func(context.Context, ToolCall) ToolResult { return ToolResult{ID: "1"} }),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
	}
	out := engine.Run(context.Background(), "goal")
	if out.Err != nil || out.Text != "complete" || len(out.Results) != 1 {
		t.Fatalf("outcome = %#v", out)
	}
}

func TestEngineFillsMissingToolCallIDs(t *testing.T) {
	var seen []Turn
	engine := Engine{
		Model: modelFunc(func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
			seen = append(seen, turn)
			if len(seen) == 1 {
				return events(
					ModelEvent{ToolCall: &ToolCall{Name: "workspace.read", Input: []byte(`{"path":"a"}`)}},
					ModelEvent{ToolCall: &ToolCall{Name: "workspace.read", Input: []byte(`{"path":"b"}`)}},
				), nil
			}
			return events(ModelEvent{Text: "ok", Done: true}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("x")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
	}
	out := engine.Run(context.Background(), "read both")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	uses := out.Messages[1].ToolUses()
	results := out.Messages[2].Blocks
	if len(uses) != 2 || len(results) != 2 {
		t.Fatalf("shape: %s", transcriptText(out.Messages))
	}
	if uses[0].ID == "" || uses[0].ID == uses[1].ID {
		t.Fatalf("ids must be unique and non-empty: %q %q", uses[0].ID, uses[1].ID)
	}
	if results[0].ToolUseID != uses[0].ID || results[1].ToolUseID != uses[1].ID {
		t.Fatalf("results not paired to their calls: %#v", results)
	}
}

func TestTranscriptStillHoldsRoundOneAtRoundForty(t *testing.T) {
	// The defect this rebuild fixes: at round 40 the model used to see only the
	// previous tool batch. It must now see round 1's tool result.
	var rounds atomic.Int32
	var lastTurn Turn
	engine := Engine{
		Model: modelFunc(func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
			lastTurn = turn
			n := rounds.Add(1)
			if n > 40 {
				return events(ModelEvent{Text: "done", Done: true}), nil
			}
			return events(ModelEvent{
				Text: fmt.Sprintf("step %d ", n),
				ToolCall: &ToolCall{
					ID: fmt.Sprintf("c%d", n), Name: "workspace.read",
					Input: []byte(fmt.Sprintf(`{"path":"f%d"}`, n)),
				},
			}), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("contents-of-" + c.ID)}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 100, MaxToolCalls: 100, SoftEpochSteps: -1, MaxRepeatedBatch: 100, RepeatNudgeBudget: -1},
	}
	out := engine.Run(context.Background(), "read the whole tree")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	round40 := transcriptText(lastTurn.Messages)
	for _, want := range []string{"read the whole tree", "contents-of-c1", "step 1 ", "contents-of-c39"} {
		if !strings.Contains(round40, want) {
			t.Fatalf("round 40 lost %q from the transcript", want)
		}
	}
	// 1 goal + 40 rounds × (assistant + tool results) + the final assistant.
	if len(lastTurn.Messages) != 1+2*40 {
		t.Fatalf("transcript length=%d", len(lastTurn.Messages))
	}
}

func TestEngineNudgeRoundKeepsObservations(t *testing.T) {
	// Rewritten from TestEngineNudgesKeepObservations: nudges are appended
	// messages now, and the tool results of earlier rounds stay in place.
	var rounds atomic.Int32
	var seen []Turn
	engine := Engine{
		Model: modelFunc(func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
			seen = append(seen, turn)
			switch rounds.Add(1) {
			case 1, 2, 3:
				return events(ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "workspace.read", Input: []byte(`{"path":"a"}`)}}), nil
			case 4:
				return events(ModelEvent{Text: "cut", Done: true, Truncated: true}), nil
			case 5:
				return events(ModelEvent{Text: "summary", Done: true}), nil
			default:
				return events(ModelEvent{Text: "final", Done: true}), nil
			}
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("body")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 20, SoftEpochSteps: -1, MaxRepeatedBatch: 1, RepeatNudgeBudget: 1, MaxRearms: 1},
		ContinueGate: func(_ context.Context, _ Turn, _ int, last []ToolResult, _ bool) (bool, string) {
			if len(last) != 1 || last[0].Name != "workspace.read" {
				t.Fatalf("gate must see the last results, got %#v", last)
			}
			return true, "one more"
		},
	}
	out := engine.Run(context.Background(), "goal")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	// Round 4 follows the repeat nudge, 5 the length-continue, 6 the re-arm.
	for _, round := range []int{3, 4, 5} {
		if round >= len(seen) {
			t.Fatalf("only %d rounds seen", len(seen))
		}
		text := transcriptText(seen[round].Messages)
		if !strings.Contains(text, "body") {
			t.Fatalf("round %d lost its observations: %s", round+1, text)
		}
	}
	if !strings.Contains(transcriptText(seen[3].Messages), "[Nudge]") ||
		!strings.Contains(transcriptText(seen[4].Messages), "[Continue]") ||
		!strings.Contains(transcriptText(seen[5].Messages), "[Re-arm] one more") {
		t.Fatalf("nudges missing: %s", transcriptText(seen[5].Messages))
	}
}

func TestClassifyComputerUseIsMutate(t *testing.T) {
	for _, name := range []string{
		"computer.click", "computer.type", "computer.key", "computer.key_hold", "computer.scroll",
		"computer.drag", "computer.focus", "computer.window", "computer.navigate", "computer.uia.action",
		"clipboard.write",
	} {
		if ClassifyTool(name) != ToolMutate {
			t.Fatalf("%s must be ToolMutate", name)
		}
	}
	if ClassifyTool("computer.screenshot") != ToolExplore {
		t.Fatal("screenshot stays explore")
	}
}

func TestEngineComputerUseRunsAsLongAsItProgresses(t *testing.T) {
	var rounds atomic.Int32
	engine := Engine{
		Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
			n := rounds.Add(1)
			if n > 12 {
				return events(ModelEvent{Text: "done", Done: true}), nil
			}
			return events(
				ModelEvent{ToolCall: &ToolCall{ID: fmt.Sprintf("s%d", n), Name: "computer.screenshot", Input: []byte(`{}`)}},
				ModelEvent{ToolCall: &ToolCall{ID: fmt.Sprintf("c%d", n), Name: "computer.click", Input: []byte(fmt.Sprintf(`{"x":%d}`, n))}},
			), nil
		}),
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("ok")}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 40, SoftEpochSteps: -1},
	}
	out := engine.Run(context.Background(), "open the settings window")
	if out.Err != nil {
		t.Fatalf("computer-use turn killed: %v", out.Err)
	}
}

func TestEngineCompactsOverBudgetAndKeepsTheGoal(t *testing.T) {
	var rounds atomic.Int32
	var turns []Turn
	body := strings.Repeat("failing test output. ", 400) // ~8k chars per result
	model := windowedModel{window: 8192, stream: func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
		turns = append(turns, turn)
		n := rounds.Add(1)
		if n > 12 {
			return events(ModelEvent{Text: "done", Done: true}), nil
		}
		return events(
			ModelEvent{Text: fmt.Sprintf("Running the suite for step %d. More prose here.", n)},
			ModelEvent{ToolCall: &ToolCall{
				ID: fmt.Sprintf("c%d", n), Name: "shell.exec",
				Input: []byte(fmt.Sprintf(`{"argv":["go","test","./pkg%d"]}`, n)),
			}},
		), nil
	}}
	engine := Engine{
		Model: model,
		Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
			return ToolResult{ID: c.ID, Name: c.Name, Output: []byte(`{"exit_code":1,"stdout":"` + body + `"}`)}
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 40, MaxToolCalls: 100, SoftEpochSteps: -1, MaxRepeatedBatch: 100, RepeatNudgeBudget: -1},
	}
	out := engine.Run(context.Background(), "make the suite green")
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	last := turns[len(turns)-1]
	// Twelve uncompacted rounds would be 25 messages and ~24k tokens; the kept
	// tail is deliberately verbatim, so the bound is "stops growing", not "fits".
	if len(last.Messages) > compactKeepCount(8192)+3 {
		t.Fatalf("compaction did not bound the transcript: %d messages, ~%d tokens",
			len(last.Messages), estimateTokens(last.Messages))
	}
	if got := estimateTokens(last.Messages); got > 12_000 {
		t.Fatalf("transcript still ~%d tokens after compaction", got)
	}
	text := transcriptText(last.Messages)
	if !strings.Contains(text, "make the suite green") {
		t.Fatalf("compaction dropped the goal: %s", text[:400])
	}
	if !strings.Contains(text, compactedHeader) {
		t.Fatalf("no working-set message in the transcript: %s", text[:400])
	}
	if !strings.Contains(text, "go test ./pkg1") {
		t.Fatalf("working set lost the commands that ran: %s", text)
	}
	if last.Messages[0].Role != RoleUser || !strings.Contains(last.Messages[0].Text(), "make the suite green") {
		t.Fatalf("first message must stay the goal: %#v", last.Messages[0])
	}
}

func TestCompactTranscriptKeepsGoalAndLastEight(t *testing.T) {
	keep := compactKeepTailLocal
	msgs := []Message{UserText("the goal")}
	for i := 1; i <= 12; i++ {
		msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
			TextBlock(fmt.Sprintf("Round %d decision. Details follow.", i)),
			{Type: BlockToolUse, ID: fmt.Sprintf("c%d", i), Name: "workspace.edit", Input: json.RawMessage(fmt.Sprintf(`{"path":"f%d.go"}`, i))},
		}})
		msgs = append(msgs, Message{Role: RoleUser, Blocks: []Block{
			{Type: BlockToolResult, ToolUseID: fmt.Sprintf("c%d", i), Content: []Block{TextBlock(fmt.Sprintf("wrote f%d.go", i))}},
		}})
	}
	out := compactTranscriptKeep(msgs, true, keep)
	if len(out) >= len(msgs) {
		t.Fatalf("nothing compacted: %d → %d", len(msgs), len(out))
	}
	if out[0].Text() != "the goal" {
		t.Fatalf("goal dropped: %#v", out[0])
	}
	if !strings.Contains(out[1].Text(), compactedHeader) {
		t.Fatalf("second message must be the working set: %q", out[1].Text())
	}
	if !strings.Contains(out[1].Text(), "f1.go") || !strings.Contains(out[1].Text(), "Round 1 decision.") {
		t.Fatalf("working set missing files/decisions: %q", out[1].Text())
	}
	tail := out[len(out)-8:]
	want := msgs[len(msgs)-8:]
	for i := range tail {
		if transcriptText(tail[i:i+1]) != transcriptText(want[i:i+1]) {
			t.Fatalf("tail message %d was rewritten", i)
		}
	}
	// The tail never begins with tool results whose call was dropped.
	first := out[2]
	if first.Role == RoleUser && first.HasToolResults() {
		t.Fatal("compaction orphaned a tool result")
	}
}

func TestCompactTranscriptKeepsBindingConstraints(t *testing.T) {
	// The license rule is the assistant's second sentence, and the encoding
	// rule is older than the 16-request window. The current goal is different
	// prose, so neither rule is saved by the goal slot.
	msgs := []Message{UserText("start the job")}
	msgs = append(msgs, UserText("Do not change the UTF-8 encoding."))
	for i := 1; i <= maxWorkingSetRequests; i++ {
		msgs = append(msgs, UserText(fmt.Sprintf("parser note %d", i)))
	}
	msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
		TextBlock("Edited the parser to match the spec. Never rewrite the license header."),
	}})
	for i := 1; i <= 3; i++ {
		msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
			TextBlock(fmt.Sprintf("Round %d.", i)),
			{Type: BlockToolUse, ID: fmt.Sprintf("c%d", i), Name: "workspace.edit", Input: json.RawMessage(fmt.Sprintf(`{"path":"f%d.go"}`, i))},
		}})
		msgs = append(msgs, Message{Role: RoleUser, Blocks: []Block{
			{Type: BlockToolResult, ToolUseID: fmt.Sprintf("c%d", i), Content: []Block{TextBlock(fmt.Sprintf("wrote f%d.go", i))}},
		}})
	}
	msgs = append(msgs,
		Message{Role: RoleAssistant, Blocks: []Block{TextBlock("Tail is intact.")}},
		UserText("finish the parser"),
	)

	out := compactTranscriptKeep(msgs, true, compactKeepTailLocal)
	if len(out) >= len(msgs) {
		t.Fatalf("nothing compacted: %d → %d", len(msgs), len(out))
	}
	if out[0].Text() != "start the job" {
		t.Fatalf("opener dropped: %#v", out[0])
	}
	if !strings.Contains(out[1].Text(), compactedHeader) {
		t.Fatalf("second message must be the working set: %q", out[1].Text())
	}
	ws := out[1].Text()
	for _, want := range []string{
		"Never rewrite the license header.",
		"Do not change the UTF-8 encoding.",
		"Do not restart the task. Re-read a file only to recover a fact that is not written in this working set.",
		"Constraints still in force:",
	} {
		if !strings.Contains(ws, want) {
			t.Fatalf("working set missing %q:\n%s", want, ws)
		}
	}
	if strings.Contains(ws, "Do not restart or re-read") {
		t.Fatalf("old re-read wording still present:\n%s", ws)
	}
	if c, d := strings.Index(ws, "Constraints still in force:"), strings.Index(ws, "Decisions so far:"); c < 0 || d < 0 || c > d {
		t.Fatalf("constraints must render before decisions:\n%s", ws)
	}
	if goal := lastUserProseIndex(out); goal < 0 || out[goal].Text() != "finish the parser" {
		t.Fatalf("current goal not kept verbatim")
	}
	tail := out[len(out)-compactKeepTailLocal:]
	wantTail := msgs[len(msgs)-compactKeepTailLocal:]
	for i := range tail {
		if transcriptText(tail[i:i+1]) != transcriptText(wantTail[i:i+1]) {
			t.Fatalf("tail message %d was rewritten", i)
		}
	}
	// The tail never begins with tool results whose call was dropped.
	first := out[2]
	if first.Role == RoleUser && first.HasToolResults() {
		t.Fatal("compaction orphaned a tool result")
	}
}

func TestCompactTranscriptKeepsCurrentGoalAfterHistory(t *testing.T) {
	msgs := []Message{UserText("remember the milk")}
	for i := 0; i < 10; i++ {
		msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{TextBlock(fmt.Sprintf("old %d", i))}})
		msgs = append(msgs, UserText(fmt.Sprintf("history %d", i)))
	}
	msgs = append(msgs, UserText("do X now"))
	for i := 1; i <= 10; i++ {
		msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
			TextBlock(fmt.Sprintf("Round %d.", i)),
			{Type: BlockToolUse, ID: fmt.Sprintf("n%d", i), Name: "edit", Input: json.RawMessage(`{"path":"a.go"}`)},
		}})
		msgs = append(msgs, Message{Role: RoleUser, Blocks: []Block{
			{Type: BlockToolResult, ToolUseID: fmt.Sprintf("n%d", i), Content: []Block{TextBlock("ok")}},
		}})
	}
	out := compactTranscript(msgs, true)
	joined := transcriptText(out)
	if !strings.Contains(joined, "remember the milk") {
		t.Fatalf("session opener dropped: %s", joined)
	}
	if !strings.Contains(joined, "do X now") {
		t.Fatalf("current goal dropped: %s", joined)
	}
}

func TestWorkingSetRecordsCommandsFailuresAndTodo(t *testing.T) {
	msgs := []Message{
		{Role: RoleAssistant, Blocks: []Block{
			TextBlock("I will run the tests. Then fix them."),
			{Type: BlockToolUse, ID: "c1", Name: "shell.exec", Input: json.RawMessage(`{"argv":["go","test","./..."]}`)},
			{Type: BlockToolUse, ID: "c2", Name: "todo", Input: json.RawMessage(`{"items":[{"id":"1","text":"fix engine","status":"in_progress"}]}`)},
			{Type: BlockToolUse, ID: "c3", Name: "workspace.read", Input: json.RawMessage(`{"path":"engine.go"}`)},
		}},
		{Role: RoleUser, Blocks: []Block{
			{Type: BlockToolResult, ToolUseID: "c1", IsError: true, Content: []Block{TextBlock(`{"exit_code":1,"stdout":"FAIL engine_test.go:42"}`)}},
			{Type: BlockToolResult, ToolUseID: "c2", Content: []Block{TextBlock("ok")}},
			{Type: BlockToolResult, ToolUseID: "c3", Content: []Block{TextBlock("package cognition")}},
		}},
	}
	ws := buildWorkingSet(msgs)
	rendered := ws.render(len(msgs), true)
	for _, want := range []string{
		"go test ./...", "exit 1", "FAIL engine_test.go:42",
		"fix engine", "engine.go", "I will run the tests.",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("working set missing %q:\n%s", want, rendered)
		}
	}
	if len(ws.read) != 1 || ws.read[0].hash == "" {
		t.Fatalf("read files need a content hash: %#v", ws.read)
	}
	// Deterministic: same input, same bytes.
	if buildWorkingSet(msgs).render(len(msgs), true) != rendered {
		t.Fatal("working set is not deterministic")
	}
}

func TestEstimateTokensChargesForImages(t *testing.T) {
	// Counted by the tokenizer: 80 short words are about a token each.
	text := []Message{UserText(strings.Repeat("word ", 80))}
	if got := estimateTokens(text); got < 70 || got > 100 {
		t.Fatalf("text tokens=%d", got)
	}
	withImage := []Message{{Role: RoleUser, Blocks: []Block{ImageBlock("image/png", bytes.Repeat([]byte{0}, 64))}}}
	if got := estimateTokens(withImage); got < imageTokenCost {
		t.Fatalf("image tokens=%d", got)
	}
}

func TestByteSafeSlicing(t *testing.T) {
	b := []byte(strings.Repeat("日本語", 400)) // 3 bytes per rune
	clipped := clipBytes(b, 301)
	if !utf8.Valid(clipped) {
		t.Fatalf("clipBytes split a rune: %q", clipped)
	}
	line := outcomeLine(ToolResult{Name: "t", Output: []byte(strings.Repeat("ü", 200))})
	if !utf8.ValidString(line) {
		t.Fatalf("outcomeLine split a rune: %q", line)
	}
	if got := clipRunes(strings.Repeat("é", 50), 7); !utf8.ValidString(got) || len([]rune(got)) != 8 {
		t.Fatalf("clipRunes=%q", got)
	}
}

func TestClassifyToolMatchesTheABI(t *testing.T) {
	cases := []struct {
		name string
		kind ToolKind
	}{
		{"computer.click", ToolMutate},
		{"workspace.write", ToolMutate},
		{"workspace_write", ToolMutate},
		{"delegate", ToolMutate},
		{"shell.exec", ToolVerify},
		{"host.run", ToolVerify},
		{"pytest", ToolVerify},
		{"workspace.read", ToolExplore},
		{"web.search", ToolExplore},
		{"read", ToolExplore},
	}
	for _, tc := range cases {
		if got := ClassifyTool(tc.name); got != tc.kind {
			t.Fatalf("%s -> %d, want %d", tc.name, got, tc.kind)
		}
	}
}

func TestElideStubsMiddleResultsAndKeepsTheTail(t *testing.T) {
	fat := strings.Repeat("FAILURE DETAIL the assertion wanted 1 got 0\n", 80)
	msgs := []Message{UserText("make the suite green")}
	msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
		{Type: BlockToolUse, ID: "fat", Name: "shell.exec", Input: json.RawMessage(`{"argv":["go","test"]}`)},
	}})
	msgs = append(msgs, Message{Role: RoleUser, Blocks: []Block{
		{Type: BlockToolResult, ToolUseID: "fat", IsError: true, Content: []Block{TextBlock(fat)}},
	}})
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("t%d", i)
		msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
			{Type: BlockToolUse, ID: id, Name: "workspace.read", Input: json.RawMessage(`{"path":"keep.go"}`)},
		}})
		msgs = append(msgs, Message{Role: RoleUser, Blocks: []Block{
			{Type: BlockToolResult, ToolUseID: id, Content: []Block{TextBlock("package keep")}},
		}})
	}
	out := elideMiddleObservations(msgs)
	text := transcriptText(out)
	if strings.Contains(text, "FAILURE DETAIL") {
		t.Fatal("middle tool body was kept")
	}
	if !strings.Contains(text, "chars elided") || !strings.Contains(text, "exit") {
		t.Fatalf("missing stub: %s", text)
	}
	if !strings.Contains(text, "package keep") {
		t.Fatal("tail result was stubbed")
	}
	// Compaction still reads the original bodies, not the stubs.
	compacted := transcriptText(compactTranscript(msgs, false))
	if !strings.Contains(compacted, "FAILURE DETAIL") {
		t.Fatal("compaction lost the original failure")
	}
	if !strings.Contains(compacted, "Next step:") {
		t.Fatal("a stale check must name the next step")
	}
	if strings.Contains(transcriptText(compactTranscript(msgs, true)), "Next step:") {
		t.Fatal("a green check must not add a next-step line")
	}
}

func TestEngineElidesWhenThatFits(t *testing.T) {
	fat := strings.Repeat("FAILURE DETAIL the assertion wanted 1 got 0\n", 800)
	msgs := []Message{UserText("make the suite green")}
	msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
		{Type: BlockToolUse, ID: "fat", Name: "shell.exec", Input: json.RawMessage(`{"argv":["go","test"]}`)},
	}})
	msgs = append(msgs, Message{Role: RoleUser, Blocks: []Block{
		{Type: BlockToolResult, ToolUseID: "fat", Content: []Block{TextBlock(fat)}},
	}})
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("t%d", i)
		msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
			{Type: BlockToolUse, ID: id, Name: "read", Input: json.RawMessage(`{"path":"keep.go"}`)},
		}})
		msgs = append(msgs, Message{Role: RoleUser, Blocks: []Block{
			{Type: BlockToolResult, ToolUseID: id, Content: []Block{TextBlock("package keep")}},
		}})
	}
	var seen string
	engine := Engine{
		Model: windowedModel{window: 8192, stream: func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
			seen = transcriptText(turn.Messages)
			return events(ModelEvent{Text: "still working", Done: true}), nil
		}},
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		Config: Config{MaxIterations: 2, SoftEpochSteps: -1, MaxRepeatedBatch: 10},
	}
	out := engine.RunTurn(context.Background(), Turn{Messages: msgs})
	if out.Err != nil {
		t.Fatalf("err=%v", out.Err)
	}
	if strings.Contains(seen, "FAILURE DETAIL") {
		t.Fatal("model was shown the fat body")
	}
	if strings.Contains(seen, compactedHeader) {
		t.Fatal("elision fit, so the working-set drop should not run")
	}
	if !strings.Contains(seen, "chars elided") {
		t.Fatalf("model did not see the stub: %s", seen[:400])
	}
}

// orderedPolicy allows everything and marks "read" as the only concurrent tool.
type orderedPolicy struct{}

func (orderedPolicy) Decide(context.Context, ToolCall) Decision { return Allow }
func (orderedPolicy) Concurrent(call ToolCall) bool             { return call.Name == "read" }

func TestChangingCallsRunInOrderAndReadsRunTogether(t *testing.T) {
	var mu sync.Mutex
	running, maxReads := 0, 0
	var finished []string
	tools := toolFunc(func(_ context.Context, call ToolCall) ToolResult {
		mu.Lock()
		running++
		if call.Name == "read" && running > maxReads {
			maxReads = running
		}
		if call.Name != "read" && running != 1 {
			t.Errorf("%s %s ran alongside %d other call(s)", call.Name, call.ID, running-1)
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		running--
		finished = append(finished, call.ID)
		mu.Unlock()
		return ToolResult{ID: call.ID, Name: call.Name}
	})
	engine := Engine{Tools: tools, Policy: orderedPolicy{}}
	calls := []ToolCall{
		{ID: "r1", Name: "read"}, {ID: "r2", Name: "read"}, {ID: "r3", Name: "read"},
		{ID: "e1", Name: "edit"}, {ID: "b1", Name: "bash"}, {ID: "r4", Name: "read"},
	}
	decisions := []Decision{Allow, Allow, Allow, Allow, Allow, Allow}
	results := engine.executeDecided(context.Background(), calls, decisions, 8)
	for i, r := range results {
		if r.ID != calls[i].ID {
			t.Fatalf("result %d is %q, want %q", i, r.ID, calls[i].ID)
		}
	}
	if maxReads < 2 {
		t.Fatalf("reads did not run together (max %d at once)", maxReads)
	}
	// The edit, then the command, then the last read: each after everything before it.
	tail := strings.Join(finished[3:], ",")
	if tail != "e1,b1,r4" {
		t.Fatalf("changing calls finished out of order: %v", finished)
	}
}
func TestClippedJSONKeepsItsShapeAndReadableText(t *testing.T) {
	content := strings.Repeat("line of text\n", 2000)
	raw, _ := json.Marshal(map[string]any{"path": "a.txt", "content": content, "total_lines": 2000})
	got := capResults([]ToolResult{{ID: "1", Name: "read", Output: raw}}, 4000)[0].Output
	var body struct {
		Path       string `json:"path"`
		Content    string `json:"content"`
		TotalLines int    `json:"total_lines"`
		Truncated  bool   `json:"truncated"`
	}
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatalf("a clipped result is still JSON: %v", err)
	}
	if body.Path != "a.txt" || body.TotalLines != 2000 || !body.Truncated {
		t.Fatalf("the other fields survive: %+v", body)
	}
	if !strings.HasPrefix(body.Content, "line of text\nline of text\n") || !strings.Contains(body.Content, "truncated") {
		t.Fatalf("content is plain text with a truncation note: %.80q", body.Content)
	}
	if len(got) > 4000+400 {
		t.Fatalf("clipped result is %d bytes, want about 4000", len(got))
	}
	// Many small fields and no dominant text: the old preview shape still applies.
	small := map[string]any{}
	for i := 0; i < 300; i++ {
		small[fmt.Sprintf("k%03d", i)] = "0123456789abcdef"
	}
	raw, _ = json.Marshal(small)
	got = capResults([]ToolResult{{ID: "2", Name: "x", Output: raw}}, 2000)[0].Output
	if !bytes.Contains(got, []byte(`"output_preview"`)) {
		t.Fatalf("no dominant string falls back to the preview: %.80s", got)
	}
}
func TestNativeAssistantTurnIsCarriedIntoTheNextRound(t *testing.T) {
	type marker struct{ id string }
	round := 0
	var seen any
	model := modelFunc(func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
		round++
		out := make(chan ModelEvent, 4)
		if round == 1 {
			out <- ModelEvent{Native: &marker{"r1"}}
			out <- ModelEvent{ToolCall: &ToolCall{ID: "c1", Name: "read", Input: []byte(`{"path":"a"}`)}}
		} else {
			for _, m := range turn.Messages {
				if m.Role == RoleAssistant {
					seen = m.Native
				}
			}
			out <- ModelEvent{Text: "done", Done: true}
		}
		close(out)
		return out, nil
	})
	engine := Engine{Model: model, Tools: EchoTools{}, Policy: AllowAll{}}
	if res := engine.Run(context.Background(), "go"); res.Err != nil {
		t.Fatal(res.Err)
	}
	if m, ok := seen.(*marker); !ok || m.id != "r1" {
		t.Fatalf("round 2 must see round 1's native turn, got %#v", seen)
	}
	msgs := stripNative([]Message{{Role: RoleAssistant, Native: &marker{"x"}}})
	if msgs[0].Native != nil {
		t.Fatal("stripNative clears the native copy")
	}
}

// A panicking tool executor fails its own call; it must not crash the
// process the runtime shares with every other turn.
func TestEngineToolPanicBecomesToolError(t *testing.T) {
	var n atomic.Int32
	var seen ToolResult
	engine := Engine{
		Model: modelFunc(func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
			if n.Add(1) == 1 {
				return events(ModelEvent{ToolCall: &ToolCall{ID: "1", Name: "read"}}), nil
			}
			return events(ModelEvent{Text: "ok", Done: true}), nil
		}),
		Tools: toolFunc(func(context.Context, ToolCall) ToolResult {
			panic("tool boom")
		}),
		Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
		AfterToolBatch: func(_ context.Context, _ []ToolCall, results []ToolResult) {
			if len(results) > 0 {
				seen = results[0]
			}
		},
	}
	out := engine.Run(context.Background(), "goal")
	if out.Err != nil {
		t.Fatalf("tool panic must not fail the turn: %v", out.Err)
	}
	if !seen.IsError || !strings.Contains(seen.Err, "tool boom") {
		t.Fatalf("tool result = %#v", seen)
	}
}

// The context note in front of a request carries memory, the plan and the
// checklist. Compaction keeps it with its request.
func TestCompactTranscriptKeepsTheContextNoteWithItsRequest(t *testing.T) {
	msgs := []Message{contextNote("[Turn context] memory: the owner's dog is Biscuit"), UserText("first request")}
	for i := 0; i < 10; i++ {
		msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{TextBlock(fmt.Sprintf("old %d", i))}})
		msgs = append(msgs, UserText(fmt.Sprintf("history %d", i)))
	}
	msgs = append(msgs, contextNote("[Turn context] plan: step 3 of 5"), UserText("do X now"))
	for i := 1; i <= 12; i++ {
		msgs = append(msgs, Message{Role: RoleAssistant, Blocks: []Block{
			TextBlock(fmt.Sprintf("Round %d.", i)),
			{Type: BlockToolUse, ID: fmt.Sprintf("k%d", i), Name: "edit", Input: json.RawMessage(`{"path":"a.go"}`)},
		}})
		msgs = append(msgs, Message{Role: RoleUser, Blocks: []Block{
			{Type: BlockToolResult, ToolUseID: fmt.Sprintf("k%d", i), Content: []Block{TextBlock("ok")}},
		}})
	}
	out := compactTranscript(msgs, true)
	if len(out) >= len(msgs) {
		t.Fatalf("nothing was compacted: %d of %d", len(out), len(msgs))
	}
	at := func(text string) int {
		for i, m := range out {
			if strings.Contains(m.Text(), text) {
				return i
			}
		}
		return -1
	}
	note, goal := at("plan: step 3 of 5"), at("do X now")
	if note < 0 || goal != note+1 {
		t.Fatalf("the context note must sit right before its request: note %d, request %d\n%s", note, goal, transcriptText(out))
	}
	if !out[note].Internal {
		t.Fatal("the kept note is still engine guidance, not an owner message")
	}
	if first := at("the owner's dog is Biscuit"); first < 0 || first+1 != at("first request") {
		t.Fatalf("the opener's note was dropped or moved:\n%s", transcriptText(out))
	}
}

func TestEngineAsksForAWordAfterSilentRounds(t *testing.T) {
	// Eight rounds of tools with nothing said to the person, then the answer. With
	// SilentNudgeAfter 3 a note goes in after rounds 3 and 6; with 0 none does.
	run := func(after int, minGap time.Duration) []Message {
		var rounds atomic.Int32
		engine := Engine{
			Model: modelFunc(func(context.Context, Turn) (<-chan ModelEvent, error) {
				n := rounds.Add(1)
				if n > 8 {
					return events(ModelEvent{Text: "done", Done: true}), nil
				}
				return events(ModelEvent{ToolCall: &ToolCall{
					ID: fmt.Sprint(n), Name: "workspace.read", Input: []byte(fmt.Sprintf(`{"path":"f%d"}`, n)),
				}}), nil
			}),
			Tools: toolFunc(func(_ context.Context, c ToolCall) ToolResult {
				return ToolResult{ID: c.ID, Name: c.Name, Output: []byte("body " + c.ID)}
			}),
			Policy: policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
			Config: Config{MaxIterations: 20, SoftEpochSteps: -1, SilentNudgeAfter: after, SilentNudgeMinGap: minGap},
			Now: func() time.Time {
				return time.Unix(int64(rounds.Load())*6, 0)
			},
		}
		out := engine.Run(context.Background(), "go")
		if out.Err != nil {
			t.Fatalf("err=%v", out.Err)
		}
		return out.Messages
	}
	count := func(msgs []Message) int {
		n := 0
		for _, m := range msgs {
			if m.Role == RoleUser && strings.Contains(m.Text(), "hasn't heard from you") {
				n++
			}
		}
		return n
	}
	if got := count(run(3, 0)); got != 2 {
		t.Fatalf("notes after 8 silent rounds = %d, want 2", got)
	}
	if got := count(run(0, 0)); got != 0 {
		t.Fatalf("off must add no notes, got %d", got)
	}
	if got := count(run(3, 25*time.Second)); got != 1 {
		t.Fatalf("elapsed-time spacing should allow one note, got %d", got)
	}
}
