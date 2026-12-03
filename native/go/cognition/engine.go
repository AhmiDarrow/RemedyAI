// Package cognition implements Remedy's deterministic ReAct orchestration state machine.
package cognition

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AhmiDarrow/RemedyAI/native/go/tokens"
)

var (
	ErrIterationLimit          = errors.New("safety stop: step ceiling")
	ErrToolCallLimit           = errors.New("safety stop: tool ceiling")
	ErrBudgetExhausted         = errors.New("step budget exhausted")
	ErrNoProgress              = errors.New("stuck repeating without progress")
	ErrOwnerConfirmationNeeded = errors.New("owner confirmation required")
	ErrOwnerDenied             = errors.New("owner denied confirmation")
	ErrIncompleteModelStream   = errors.New("model stream closed before completion")
)

type State string

const (
	StateObserve  State = "observe"
	StateModel    State = "model"
	StatePolicy   State = "policy"
	StateAct      State = "act"
	StateUpdate   State = "update"
	StateEpoch    State = "epoch"
	StateComplete State = "complete"
	StatePaused   State = "paused"
	StateFailed   State = "failed"
)

type ToolCall struct {
	// Name is the Tool ABI id (e.g. "shell.exec") once the runner has resolved it.
	ID, Name string
	// Advertised is the provider-facing function name the model actually
	// emitted (e.g. "shell_exec"), recorded for the turn log and for adapters
	// that echo it. Policy, approvals and the executor only ever see Name; the
	// OpenAI adapter maps ABI ids back to wire names through its own tool map.
	Advertised string
	Input      []byte
}

type ToolResult struct {
	ID, Name string
	Output   []byte
	Err      string
	// Blocks carries non-text results (screenshots) back into the transcript.
	Blocks []Block
	// IsError marks a result the model must read as a failure even when the
	// executor returned a body instead of Err.
	IsError bool
}

// Usage is the provider-reported token count for one model round.
// PromptTokens is input paid at the full rate; input the provider served from
// its prompt cache is counted apart, for every provider that reports it.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// CacheReadTokens is prompt input served from the provider's cache.
	CacheReadTokens int `json:"cache_read_tokens,omitempty"`
	// CacheWriteTokens is prompt input written into the cache this round.
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
}

type ModelEvent struct {
	Text string
	// Thinking is a reasoning delta (reasoning_content / summarized thinking).
	Thinking string
	// Status is an out-of-band notice about the round (a refusal category, a
	// context-window stop). It is never part of the assistant's answer.
	Status   string
	ToolCall *ToolCall
	Usage    *Usage
	Done     bool
	// Truncated means finish_reason=length / max_tokens — continue, do not stop.
	Truncated bool
	// Native is the round's assistant content in the provider's own form, sent
	// once per round by an adapter that must replay it exactly (signed
	// thinking blocks). The engine stores it on the assistant message and
	// never looks inside; only the adapter that produced it reads it back.
	Native any
}

// Model is one provider binding. ContextWindow reports the prompt window in
// tokens (0 when the adapter cannot know it; the engine then assumes
// DefaultContextWindow).
type Model interface {
	Stream(context.Context, Turn) (<-chan ModelEvent, error)
	ContextWindow() int
}

type ToolExecutor interface {
	Execute(context.Context, ToolCall) ToolResult
}

type Decision uint8

const (
	Allow Decision = iota
	Ask
	Deny
)

type Policy interface {
	Decide(context.Context, ToolCall) Decision
}

// ApprovalGate is invoked when policy returns Ask for one or more tools.
// Return nil after the owner has approved (policy must then Allow on re-decide).
// Return ErrOwnerDenied to stop cleanly; any other error fails the turn.
// When nil, the engine pauses with ErrOwnerConfirmationNeeded (legacy).
type ApprovalGate func(ctx context.Context, pending []ToolCall) error

// EpochHook runs at soft-epoch boundaries. Soft epochs never stop the turn and
// never trim the transcript — they exist so the Session Brief can be refreshed
// and a checkpoint status emitted. ledger holds the outcome lines of the epoch
// that just closed. Only a non-empty turn.System is applied when it returns.
type EpochHook func(epoch, totalSteps, toolCalls int, ledger []string, turn *Turn)

// ContinueGate decides whether a text-only model completion should re-arm
// tools (unfinished build/mission/agency promise). lastResults is the most
// recent tool batch; verifySeen reports whether a verify command has passed
// since the last mutation. Return continue=true and an optional nudge string.
type ContinueGate func(ctx context.Context, turn Turn, toolCount int, lastResults []ToolResult, verifySeen bool) (shouldContinue bool, nudge string)

// AfterToolBatch runs after each executed tool batch (policy-denied calls
// included, so the ledger sees the full batch). The engine calls it
// synchronously with recover, so a panic cannot fail the turn. The hook
// itself must return quickly or launch its own work — production fires
// prompt.after_tool_batch in the background.
type AfterToolBatch func(ctx context.Context, calls []ToolCall, results []ToolResult)

// Config controls ReAct pacing. Soft epochs refresh the brief and continue;
// absolute ceilings exist only as pathological-loop safety nets — not task
// budgets. Same operating model as a Build agent: run until the request is
// finished.
type Config struct {
	// MaxIterations absolute safety ceiling on model rounds (default 1_000_000).
	MaxIterations int
	// MaxToolCalls absolute safety ceiling on tool invocations (default 10_000_000).
	MaxToolCalls int
	// SoftEpochSteps refresh the brief every N model rounds (default 64).
	// Zero-value Config uses the default; set -1 to disable soft epochs.
	SoftEpochSteps int
	// KeepLastResults how many outcome lines the epoch ledger keeps (default 32).
	KeepLastResults int
	// MaxResultChars caps each tool output retained for the model.
	// Zero (the default) means auto: 30_000 on a frontier context window,
	// 8_000 on a small local window (≤ 32_768 tokens). An explicit value,
	// REMEDY_REACT_MAX_RESULT_CHARS, or the max_result_chars knob wins.
	MaxResultChars int
	// MaxLengthContinues caps finish_reason=length auto-continues (default 64).
	MaxLengthContinues int
	// MaxRearms caps unfinished-work / agency re-arms after text-only stops (default 8).
	MaxRearms        int
	MaxParallelTools int
	// MaxRepeatedBatch is how many times in a row the same batch may come
	// back with the same results before the next identical request is
	// refused with a nudge (default 3: four identical runs, the fifth refused).
	MaxRepeatedBatch int
	// RepeatNudgeBudget allows that many nudges before ErrNoProgress (default 3).
	RepeatNudgeBudget int
	// SilentNudgeAfter is how many tool rounds in a row may pass with no text for the
	// person before a note asks her to say what she is doing (at most silentNudgeMax a
	// turn). 0 turns it off. Set from the work_updates setting.
	SilentNudgeAfter  int
	SilentNudgeMinGap time.Duration
	ModelRetries      int
	RetryBackoff      time.Duration
	// Reconnects is how many times in a row a turn under way waits and goes on
	// when its provider is busy or the connection drops, also in the middle of
	// a reply. 0 ends the turn at once.
	Reconnects int
	// ContextTrimAt and ContextCompactAt are the shares of the model's window
	// (0–1) at which the transcript's old tool output is trimmed and at which
	// its middle is replaced by a working-set summary. Zero means the default
	// (promptBudgetFraction for both).
	ContextTrimAt, ContextCompactAt float64
}

func envInt(name string, def, lo, hi int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

// ResultLimitFor is how much of one tool result this config keeps for a
// model with this context window: the configured cap, else the default.
func (c Config) ResultLimitFor(window int) int {
	if n := c.normalized(); n.MaxResultChars > 0 {
		return n.MaxResultChars
	}
	return defaultMaxResultChars(window)
}

// ParallelLimit is how many read-only tool calls this config lets run at
// once, after defaults: the same bound code-mode scripts use.
func (c Config) ParallelLimit() int { return c.normalized().MaxParallelTools }

func (c Config) normalized() Config {
	// Absolute safety ceilings — pathological loops only, not a task budget.
	// Defaults are build-scale: months of real coding happen across soft epochs
	// with progress-extends-budget (see RunTurn); these numbers are a last resort.
	if c.MaxIterations <= 0 {
		c.MaxIterations = envInt("REMEDY_REACT_MAX_TOTAL_STEPS", 1_000_000, 64, 10_000_000)
	}
	if c.MaxToolCalls <= 0 {
		c.MaxToolCalls = envInt("REMEDY_REACT_MAX_TOOL_CALLS", 10_000_000, 64, 100_000_000)
	}
	if c.SoftEpochSteps < 0 {
		c.SoftEpochSteps = 0
	} else if c.SoftEpochSteps == 0 {
		// 0 in zero-value Config means "use default"; explicit disable via -1 above.
		c.SoftEpochSteps = envInt("REMEDY_REACT_EPOCH_STEPS", 64, 16, 2_000)
	}
	if c.KeepLastResults <= 0 {
		c.KeepLastResults = 32
	}
	if c.MaxResultChars < 0 {
		c.MaxResultChars = 0
	} else if c.MaxResultChars == 0 {
		// 0 stays auto and is resolved from the model window in RunTurn.
		// An explicit env override is treated as a configured cap.
		if raw := strings.TrimSpace(os.Getenv("REMEDY_REACT_MAX_RESULT_CHARS")); raw != "" {
			c.MaxResultChars = envInt("REMEDY_REACT_MAX_RESULT_CHARS", FrontierMaxResultChars, 2_000, 256_000)
		}
	}
	if c.MaxLengthContinues <= 0 {
		c.MaxLengthContinues = envInt("REMEDY_REACT_MAX_LENGTH_CONTINUES", 64, 1, 512)
	}
	if c.MaxRearms <= 0 {
		c.MaxRearms = envInt("REMEDY_REACT_MAX_REARMS", 8, 1, 64)
	}
	if c.MaxParallelTools <= 0 {
		c.MaxParallelTools = envInt("REMEDY_MAX_PARALLEL_TOOLS", 32, 4, 64)
	}
	if c.MaxRepeatedBatch <= 0 {
		c.MaxRepeatedBatch = 3
	}
	if c.RepeatNudgeBudget < 0 {
		c.RepeatNudgeBudget = 0
	} else if c.RepeatNudgeBudget == 0 {
		c.RepeatNudgeBudget = 3
	}
	if c.ModelRetries < 0 {
		c.ModelRetries = 0
	}
	return c
}

// ToolKind classifies a tool for progress / evidence gating.
type ToolKind uint8

const (
	ToolExplore ToolKind = iota
	ToolMutate
	ToolVerify
)

func ClassifyTool(name string) ToolKind {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.ReplaceAll(n, "-", "_")
	n = strings.ReplaceAll(n, ".", "_")
	switch n {
	case "workspace_edit", "workspace_write", "workspace_create", "workspace_delete",
		"workspace_rename", "workspace_mkdir", "file_edit", "file_write", "file_delete",
		"apply_patch", "str_replace", "search_replace", "write", "edit",
		// Computer-use input changes the world even though it reads nothing back.
		"computer_click", "computer_type", "computer_key", "computer_key_hold",
		"computer_scroll", "computer_drag", "computer_focus", "computer_window",
		"computer_navigate", "computer_uia_action", "clipboard_write",
		// A delegated report can change the tree. It is not itself a check.
		"delegate":
		return ToolMutate
	case "shell_exec", "bash", "bash_exec", "host_run", "job_run", "process_spawn",
		"mission_verify", "build_drive", "pytest", "cargo_test":
		return ToolVerify
	case "workspace_read", "workspace_list", "workspace_search", "workspace_grep",
		"file_read", "read", "grep", "glob", "list_dir", "search", "web_search",
		"memory_search", "skill_search", "codebase_search":
		return ToolExplore
	default:
		if strings.Contains(n, "write") || strings.Contains(n, "edit") ||
			strings.Contains(n, "delete") || strings.Contains(n, "patch") ||
			strings.Contains(n, "create") {
			return ToolMutate
		}
		if strings.Contains(n, "verify") || strings.Contains(n, "test") ||
			strings.Contains(n, "shell") || strings.Contains(n, "exec") {
			return ToolVerify
		}
		return ToolExplore
	}
}

func batchHasProductive(calls []ToolCall) bool {
	for _, c := range calls {
		switch ClassifyTool(c.Name) {
		case ToolMutate, ToolVerify:
			return true
		}
	}
	return false
}

type TraceEvent struct {
	State     State
	Iteration int
	Detail    string
	At        time.Time
}

type Outcome struct {
	// Text is everything the model said across this turn's rounds.
	Text string
	// Results is the most recent executed tool batch.
	Results []ToolResult
	// Messages is the transcript as the model last saw it, including the final
	// assistant message.
	Messages []Message
	Trace    []TraceEvent
	Pending  []ToolCall
	Err      error
	// Context is what the turn did to stay inside the model's window.
	Context ContextStats
}

// ContextStats are a turn's measured facts about its prompt and its calls.
type ContextStats struct {
	// Window and Budget are the model's prompt window and the share of it the
	// transcript may fill, in tokens. Estimate is the transcript's size at the
	// last model round.
	Window, Budget, Estimate int
	// Compactions counts the rewrites that brought the transcript back under
	// the budget, TokensSaved what they removed.
	Compactions, TokensSaved int
	// ModelCalls counts the model rounds asked for, ModelErrors the ones that
	// failed after their retries, RateLimited those refused for rate.
	ModelCalls, ModelErrors, RateLimited int
	// Steps are the tool calls that ran, in order.
	Steps []ToolStep
}

// ToolStep is one executed tool call and whether it succeeded.
type ToolStep struct {
	Name string
	OK   bool
}

// Guidance is mid-turn input from the live conversation.
type Guidance struct {
	Text     string
	Internal bool
}

type Engine struct {
	Model          Model
	Tools          ToolExecutor
	Policy         Policy
	Config         Config
	ApprovalGate   ApprovalGate
	EpochHook      EpochHook
	ContinueGate   ContinueGate
	AfterToolBatch AfterToolBatch
	// DrainGuidance supplies owner steering at round boundaries. It is
	// appended to the authoritative transcript before compaction and retries.
	DrainGuidance func() []Guidance
	// SteerBeforeFinish reports explicit steering that arrived in the last
	// model round. The live turn can then consume it at the next boundary.
	SteerBeforeFinish func(canContinue bool) bool
	// Reconnecting is told before each wait for a provider that is away.
	Reconnecting func(wait time.Duration, err error)
	Now          func() time.Time
}

// Run drives a turn from a plain goal string (one user message).
func (e *Engine) Run(ctx context.Context, goal string) Outcome {
	return e.RunTurn(ctx, Turn{Messages: []Message{UserText(goal)}})
}

const (
	// DefaultContextWindow is the assumed prompt window when an adapter cannot
	// report one (every current frontier cloud model is at least this large).
	DefaultContextWindow = 200_000
	// SmallContextWindow is the largest window treated as a local / small model
	// when auto-sizing per-result caps.
	SmallContextWindow = 32_768
	// FrontierMaxResultChars is the auto tool-result cap on a frontier window
	// (about 25,000 tokens, what current coding agents allow one result).
	FrontierMaxResultChars = 100_000
	// LocalMaxResultChars is the auto tool-result cap on a small local window.
	LocalMaxResultChars = 8_000
	// reservedOutputTokens is the most held back from the window for the
	// reply; a small window holds back a quarter of itself (replyReserve).
	reservedOutputTokens = 16_000
	// promptBudgetFraction of the window may be spent on the transcript.
	// Compaction starts near 80–90% of the model's real window after the
	// reserved reply budget is taken out.
	promptBudgetFraction = 0.88
)

// transcriptBudget is the token ceiling the transcript may reach before the
// engine compacts it.
func transcriptBudget(window int) int {
	return transcriptBudgetAt(window, promptBudgetFraction)
}

// transcriptBudgetAt is the ceiling at a given share of the window.
func transcriptBudgetAt(window int, share float64) int {
	if window <= 0 {
		window = DefaultContextWindow
	}
	if share <= 0 || share > 1 {
		share = promptBudgetFraction
	}
	budget := int(float64(window)*share) - replyReserve(window)
	if floor := window / 4; budget < floor {
		budget = floor
	}
	if budget < 512 {
		budget = 512
	}
	return budget
}

// replyReserve is the room kept for the reply. The fixed figure is larger than
// a local model's whole window, which left such a model a quarter of its
// window to work in.
func replyReserve(window int) int {
	return min(reservedOutputTokens, window/4)
}

// batchResultChars is the most text one batch of results may add: a quarter of
// the transcript budget, so a round of many large results cannot fill the
// window by itself. Never less than the small-window cap for one result.
func batchResultChars(budget int) int {
	return max(budget, LocalMaxResultChars/4) // budget tokens / 4, at about 4 chars a token
}

// defaultMaxResultChars chooses the tool-result cap from the model's window.
// A small local n_ctx keeps a tight cap so one dump cannot fill the prompt;
// frontier windows get a generous one. An explicit Config/env/knob value
// bypasses this.
func defaultMaxResultChars(window int) int {
	if window > 0 && window <= SmallContextWindow {
		return LocalMaxResultChars
	}
	return FrontierMaxResultChars
}

// RunTurn drives ReAct over an append-only transcript. seed.Messages is the
// conversation so far (history + the current user message with attachments);
// every model round and every tool batch is appended, never replaced.
func (e *Engine) RunTurn(ctx context.Context, seed Turn) Outcome {
	config := e.Config.normalized()
	now := e.Now
	if now == nil {
		now = time.Now
	}
	out := Outcome{}
	trace := func(state State, iteration int, detail string) {
		out.Trace = append(out.Trace, TraceEvent{State: state, Iteration: iteration, Detail: detail, At: now().UTC()})
	}
	transcript := cloneMessages(seed.Messages)
	if len(transcript) == 0 {
		transcript = []Message{UserText("continue")}
	}
	system := seed.System
	window := e.contextWindow()
	if config.MaxResultChars <= 0 {
		config.MaxResultChars = defaultMaxResultChars(window)
	}
	budget := transcriptBudgetAt(window, config.ContextCompactAt)
	trimAt := budget
	if config.ContextTrimAt > 0 {
		trimAt = min(budget, transcriptBudgetAt(window, config.ContextTrimAt))
	}
	out.Context.Window, out.Context.Budget = window, budget
	if window <= 0 {
		out.Context.Window = DefaultContextWindow
	}

	var lastBatch, lastResults string
	var failNotes failNoteState
	repeated := 0
	repeatNudges := 0
	lengthContinues := 0
	reconnects := 0
	rearmCount := 0
	silentRounds, silentNudges := 0, 0
	lastSpoke := now()
	toolCount := 0
	productiveThisEpoch := 0
	epoch := 0
	verifySeen := true
	var outcomeLedger []string

	for iteration := 1; iteration <= config.MaxIterations; iteration++ {
		if e.DrainGuidance != nil {
			for _, guidance := range e.DrainGuidance() {
				if strings.TrimSpace(guidance.Text) == "" {
					continue
				}
				if guidance.Internal {
					transcript = append(transcript, contextNote(guidance.Text))
				} else {
					transcript = append(transcript, UserText(steerPreamble+guidance.Text))
				}
			}
		}
		trace(StateObserve, iteration, "assemble transcript")
		systemTokens := tokens.Count(system)
		est := estimateTokens(transcript) + systemTokens
		if est > trimAt {
			before := len(transcript)
			rewritten := false
			elided := elideMiddleObservations(transcript)
			// Either rewrite changes earlier turns, and a signed thinking block
			// is valid only after the exact turns that produced it.
			if elidedEst := estimateTokens(elided) + systemTokens; elidedEst <= budget && elidedEst < est {
				transcript, rewritten = elided, true
				trace(StateUpdate, iteration, fmt.Sprintf(
					"elided middle observations %d messages (~%d→~%d tokens, budget %d)",
					before, est, elidedEst, budget))
			} else if est > budget {
				transcript, rewritten = compactTranscriptKeep(transcript, verifySeen, compactKeepCount(window)), true
				trace(StateUpdate, iteration, fmt.Sprintf(
					"compacted transcript %d→%d messages (~%d tokens over %d)", before, len(transcript), est, budget))
			}
			if rewritten {
				transcript = stripNative(transcript)
				after := estimateTokens(transcript) + systemTokens
				out.Context.Compactions++
				if after < est {
					out.Context.TokensSaved += est - after
				}
				est = after
			}
		}
		out.Context.Estimate = est
		turn := Turn{System: system, Messages: cloneMessages(transcript), Iteration: iteration}
		out.Messages = turn.Messages

		trace(StateModel, iteration, "stream model")
		events, err := e.streamWithRetry(ctx, turn, config)
		out.Context.ModelCalls++
		// The first request fails at once: the caller may have another provider.
		if err != nil && iteration > 1 && reconnects < config.Reconnects && providerAway(err) && e.waitToReconnect(ctx, reconnects, err) {
			reconnects++
			out.Context.ModelErrors++
			trace(StateUpdate, iteration, "reconnect: "+err.Error())
			continue
		}
		if err != nil {
			out.Context.ModelErrors++
			if low := strings.ToLower(err.Error()); strings.Contains(low, "429") || strings.Contains(low, "rate limit") {
				out.Context.RateLimited++
			}
			out.Err = err
			trace(StateFailed, iteration, err.Error())
			return out
		}
		var text, thinking strings.Builder
		var calls []ToolCall
		var native any
		completed := false
		truncated := false
	streamEvents:
		for {
			var event ModelEvent
			select {
			case <-ctx.Done():
				out.Err = ctx.Err()
				trace(StateFailed, iteration, out.Err.Error())
				return out
			case next, open := <-events:
				if !open {
					break streamEvents
				}
				event = next
			}
			text.WriteString(event.Text)
			thinking.WriteString(event.Thinking)
			completed = completed || event.Done
			truncated = truncated || event.Truncated
			if event.ToolCall != nil {
				calls = append(calls, *event.ToolCall)
			}
			if event.Native != nil {
				native = event.Native
			}
		}
		if err := ctx.Err(); err != nil {
			out.Err = err
			trace(StateFailed, iteration, err.Error())
			return out
		}
		if completed || len(calls) > 0 {
			reconnects = 0
		}
		roundText := text.String()
		saidSomething := strings.TrimSpace(roundText) != ""
		if saidSomething {
			lastSpoke = now()
		}
		out.Text += roundText
		// Every tool_use block must carry an id its result can be paired to;
		// providers that omit one get a stable synthetic id here.
		for i := range calls {
			if strings.TrimSpace(calls[i].ID) == "" {
				calls[i].ID = fmt.Sprintf("call_%d_%d", iteration, i+1)
			}
		}

		if len(calls) == 0 {
			if !completed {
				if reconnects < config.Reconnects && e.waitToReconnect(ctx, reconnects, ErrIncompleteModelStream) {
					reconnects++
					if saidSomething {
						transcript = appendAssistant(transcript, "", roundText, nil)
						transcript = append(transcript, contextNote(
							"[Continue] The connection dropped while you were writing. What you wrote so far was shown. "+
								"Go on exactly where it stopped, or with the tool call you were about to make. Repeat nothing."))
					}
					trace(StateUpdate, iteration, "reconnect mid-reply")
					continue
				}
				out.Err = ErrIncompleteModelStream
				if ctx.Err() != nil {
					out.Err = ctx.Err()
				}
				trace(StateFailed, iteration, out.Err.Error())
				return out
			}
			transcript = appendAssistant(transcript, thinking.String(), roundText, nil)
			if truncated && lengthContinues < config.MaxLengthContinues {
				lengthContinues++
				transcript = append(transcript, contextNote(
					"[Continue] Your output hit the length limit — pick up exactly where you left off. "+
						"Do not restart, do not renumber, do not repeat what you already wrote."))
				trace(StateUpdate, iteration, "length auto-continue")
				continue
			}
			// Unfinished-work / agency re-arm — production sets ContinueGate.
			// Nil gate preserves plain text-only completion (tests / fixtures).
			if e.ContinueGate != nil && rearmCount < config.MaxRearms {
				gateTurn := Turn{System: system, Messages: cloneMessages(transcript), Iteration: iteration}
				should, nudge := e.ContinueGate(ctx, gateTurn, toolCount, append([]ToolResult(nil), out.Results...), verifySeen)
				if should {
					rearmCount++
					if strings.TrimSpace(nudge) == "" {
						nudge = "Work is unfinished — say in a line what you do next, then call the tools for it."
					}
					transcript = append(transcript, contextNote("[Re-arm] "+strings.TrimSpace(nudge)))
					trace(StateUpdate, iteration, fmt.Sprintf("unfinished re-arm %d", rearmCount))
					continue
				}
			}
			if e.SteerBeforeFinish != nil && e.SteerBeforeFinish(iteration < config.MaxIterations) {
				continue
			}
			out.Messages = cloneMessages(transcript)
			trace(StateComplete, iteration, "model completed without tools")
			return out
		}

		lengthContinues = 0
		toolCount += len(calls)
		productive := batchHasProductive(calls)
		if productive {
			productiveThisEpoch += len(calls)
		}
		if toolCount > config.MaxToolCalls {
			// Soft-epoch builds extend on productive progress only — explore thrash
			// must not raise the ceiling (coherent endless builds, not endless scouting).
			if config.SoftEpochSteps > 0 && productiveThisEpoch > 0 {
				config.MaxToolCalls = toolCount + config.SoftEpochSteps*config.MaxParallelTools
				trace(StateEpoch, iteration, fmt.Sprintf("extended tool ceiling to %d (productive progress)", config.MaxToolCalls))
			} else {
				transcript = appendAssistant(transcript, thinking.String(), roundText, calls)
				out.Messages = cloneMessages(transcript)
				out.Err = ErrToolCallLimit
				trace(StateFailed, iteration, out.Err.Error())
				return out
			}
		}

		// Novelty gate. A repeat is the same batch (sorted ABI name + canonical
		// input) that came back with the same results, counted after it ran
		// (below). Asking again past the limit is refused with a nudge, and
		// only after several nudges does the turn end.
		batchKey := noveltyKey(calls)
		if batchKey != lastBatch {
			lastBatch, lastResults, repeated, repeatNudges = batchKey, "", 0, 0
		}
		if repeated >= config.MaxRepeatedBatch {
			if repeatNudges < config.RepeatNudgeBudget {
				repeatNudges++
				// The refused batch never runs, so its tool_use blocks stay out
				// of the transcript (they would be unanswered tool calls); the
				// nudge names them instead.
				transcript = appendAssistant(transcript, thinking.String(), roundText, nil)
				transcript = append(transcript, contextNote(
					"[Nudge] The same tools with the same arguments ("+batchPreview(calls)+
						") have returned the same results several times in a row, so this batch was not run again. "+
						"Try something different, or say what is blocking you."))
				trace(StateUpdate, iteration, "repeat-batch nudge")
				continue
			}
			transcript = appendAssistant(transcript, thinking.String(), roundText, calls)
			out.Messages = cloneMessages(transcript)
			out.Err = ErrNoProgress
			trace(StateFailed, iteration, out.Err.Error())
			return out
		}

		transcript = appendAssistant(transcript, thinking.String(), roundText, calls)
		if native != nil && len(transcript) > 0 && transcript[len(transcript)-1].Role == RoleAssistant {
			transcript[len(transcript)-1].Native = native
		}

		trace(StatePolicy, iteration, fmt.Sprintf("evaluate %d tools", len(calls)))
		decisions := e.decide(ctx, calls)
		for gateAttempt := 0; ; gateAttempt++ {
			pending := callsWith(calls, decisions, Ask)
			if len(pending) == 0 {
				break
			}
			if e.ApprovalGate == nil || gateAttempt >= 2 {
				out.Pending = pending
				out.Err = ErrOwnerConfirmationNeeded
				out.Messages = cloneMessages(transcript)
				trace(StatePaused, iteration, "owner checkpoint")
				return out
			}
			trace(StatePaused, iteration, "owner checkpoint")
			if err := e.ApprovalGate(ctx, pending); err != nil {
				out.Pending = pending
				out.Err = err
				out.Messages = cloneMessages(transcript)
				if errors.Is(err, ErrOwnerDenied) {
					trace(StatePaused, iteration, "owner denied")
				} else {
					trace(StateFailed, iteration, err.Error())
				}
				return out
			}
			decisions = e.decide(ctx, calls)
		}

		allowed := callsWith(calls, decisions, Allow)
		trace(StateAct, iteration, fmt.Sprintf("execute %d tools", len(allowed)))
		results := e.executeDecided(ctx, calls, decisions, config.MaxParallelTools)
		out.Results = results
		for i, res := range results {
			name := res.Name
			if name == "" && i < len(calls) {
				name = calls[i].Name
			}
			out.Context.Steps = append(out.Context.Steps,
				ToolStep{Name: name, OK: !res.IsError && strings.TrimSpace(res.Err) == ""})
		}
		if e.AfterToolBatch != nil {
			func() {
				defer func() { _ = recover() }()
				e.AfterToolBatch(ctx, calls, results)
			}()
		}
		// The same call with a new result is progress (a log that grew, a page
		// that changed). Watching something is a tool's job, never a loop.
		if resKey := resultsKey(results); watchOnly(calls) {
			repeated = 0
		} else if resKey == lastResults {
			repeated++
		} else {
			lastResults, repeated, repeatNudges = resKey, 0, 0
		}
		perResult := config.MaxResultChars
		if n := len(results); n > 1 {
			perResult = min(perResult, max(batchResultChars(budget)/n, LocalMaxResultChars/2))
		}
		modelResults := capResults(results, perResult)

		// One user message carrying every result in call order — never dropped.
		blocks := make([]Block, 0, len(calls))
		for i, call := range calls {
			blocks = append(blocks, resultBlocks(call, modelResults[i]))
		}
		transcript = append(transcript, Message{Role: RoleUser, Blocks: blocks})
		// Rounds of tools with nothing said to the person: after a few, a short note asks
		// her to say what she is doing. Its own message, after the results, never inside one.
		if saidSomething {
			silentRounds = 0
		} else {
			silentRounds++
		}
		if config.SilentNudgeAfter > 0 && silentRounds >= config.SilentNudgeAfter &&
			silentNudges < silentNudgeMax && now().Sub(lastSpoke) >= config.SilentNudgeMinGap {
			silentNudges++
			silentRounds = 0
			lastSpoke = now()
			transcript = append(transcript, contextNote(silentNudge))
			trace(StateUpdate, iteration, "silent-rounds nudge")
		}
		// A batch that actually ran is new evidence, so text-only "done" claims
		// after it get a fresh re-arm budget. Novelty refusals never get here,
		// and a deny that executed nothing has no allowed calls.
		if len(allowed) > 0 {
			rearmCount = 0
		}
		appendOutcomes(&outcomeLedger, results, config.KeepLastResults)

		// Tools in a batch run concurrently. A check in the same batch as a
		// mutation cannot prove the resulting state; every check in a batch
		// must pass before verification is restored.
		mutated, checked, allGreen := false, false, true
		for i, call := range calls {
			switch ClassifyTool(call.Name) {
			case ToolMutate:
				if results[i].Err == "" && !results[i].IsError {
					mutated = true
				}
			case ToolVerify:
				checked = true
				allGreen = allGreen && resultLooksGreen(results[i])
			}
		}
		if mutated {
			verifySeen = false
		} else if checked {
			verifySeen = allGreen
		}
		trace(StateUpdate, iteration, fmt.Sprintf("append %d tool results", len(results)))
		if note := nextFailureNote(results, &failNotes); note != "" {
			transcript = append(transcript, contextNote(note))
			trace(StateUpdate, iteration, "failure note")
		}

		// Soft epoch: refresh the Session Brief and keep going. It never trims
		// the transcript — the budget check at the top of the loop owns that.
		if config.SoftEpochSteps > 0 && iteration%config.SoftEpochSteps == 0 {
			epoch++
			if productiveThisEpoch > 0 {
				// Productive mutate/verify extends the absolute runway so a real
				// build never dies on a step counter. Explore-only does not.
				runway := config.SoftEpochSteps * 4
				if iteration+runway > config.MaxIterations {
					config.MaxIterations = iteration + runway
					trace(StateEpoch, iteration, fmt.Sprintf("extended step ceiling to %d (productive progress)", config.MaxIterations))
				}
				toolRunway := config.SoftEpochSteps * config.MaxParallelTools
				if toolCount+toolRunway > config.MaxToolCalls {
					config.MaxToolCalls = toolCount + toolRunway
				}
			} else {
				trace(StateEpoch, iteration, "explore-only epoch (no runway extend)")
			}
			productiveThisEpoch = 0
			ledger := append([]string(nil), outcomeLedger...)
			outcomeLedger = outcomeLedger[:0]
			trace(StateEpoch, iteration, fmt.Sprintf("soft epoch %d continue", epoch))
			if e.EpochHook != nil {
				hookTurn := Turn{System: system, Messages: cloneMessages(transcript), Iteration: iteration}
				e.EpochHook(epoch, iteration, toolCount, ledger, &hookTurn)
				if strings.TrimSpace(hookTurn.System) != "" && hookTurn.System != system {
					system = hookTurn.System
					// The system prompt is part of what a thinking block is signed over.
					transcript = stripNative(transcript)
				}
			}
			continue
		}
		if iteration >= config.MaxIterations {
			break
		}
	}
	out.Messages = cloneMessages(transcript)
	out.Err = ErrIterationLimit
	trace(StateFailed, config.MaxIterations, out.Err.Error())
	return out
}

func (e *Engine) contextWindow() int {
	if e.Model == nil {
		return 0
	}
	return e.Model.ContextWindow()
}

// appendAssistant adds one assistant message for a model round: thinking, then
// prose, then the tool_use blocks that will be executed.
// stripNative drops the provider-native copy of every assistant turn, so the
// adapter renders them from the plain blocks (without thinking) from then on.
func stripNative(msgs []Message) []Message {
	for i := range msgs {
		msgs[i].Native = nil
	}
	return msgs
}

func appendAssistant(transcript []Message, thinking, text string, calls []ToolCall) []Message {
	blocks := make([]Block, 0, 2+len(calls))
	if strings.TrimSpace(thinking) != "" {
		blocks = append(blocks, ThinkingBlock(thinking))
	}
	if text != "" {
		blocks = append(blocks, TextBlock(text))
	}
	for _, call := range calls {
		blocks = append(blocks, ToolUseBlock(call))
	}
	if len(blocks) == 0 {
		return transcript
	}
	return append(transcript, Message{Role: RoleAssistant, Blocks: blocks})
}

// batchPreview names the tools of a refused batch for the nudge line.
func batchPreview(calls []ToolCall) string {
	parts := make([]string, 0, len(calls))
	for _, call := range calls {
		parts = append(parts, call.Name+" "+clipRunes(strings.TrimSpace(string(call.Input)), 120))
	}
	return strings.Join(parts, ", ")
}

// runeFloor returns the largest index <= i that starts a rune in b.
func runeFloor(b []byte, i int) int {
	for i > 0 && i < len(b) && !utf8.RuneStart(b[i]) {
		i--
	}
	return i
}

// runeCeil returns the smallest index >= i that starts a rune in b (or len(b)).
func runeCeil(b []byte, i int) int {
	for i < len(b) && !utf8.RuneStart(b[i]) {
		i++
	}
	return i
}

func capResults(results []ToolResult, maxChars int) []ToolResult {
	if maxChars <= 0 || len(results) == 0 {
		return results
	}
	out := make([]ToolResult, len(results))
	for i, r := range results {
		out[i] = r
		out[i].Output = clipBytes(r.Output, maxChars)
		// Clipping JSON as text destroys machine-readable command evidence.
		// Retain completion metadata beside a bounded preview, while the
		// continuation gate receives the original, complete result above.
		if len(r.Output) > maxChars {
			var body map[string]json.RawMessage
			if json.Unmarshal(r.Output, &body) == nil && body != nil {
				if fitted, ok := clipLargestString(body, len(r.Output), maxChars); ok {
					out[i].Output = fitted
					continue
				}
				preview := map[string]any{
					"truncated":      true,
					"output_preview": string(out[i].Output),
				}
				for _, key := range []string{"exit_code", "timed_out", "status", "job_id", "path", "offset", "next_offset", "total_lines", "count"} {
					if value, ok := body[key]; ok && len(value) <= 256 {
						preview[key] = value
					}
				}
				out[i].Output, _ = json.Marshal(preview)
			}
		}
	}
	return out
}

// clipLargestString shortens the one long text field of a JSON result (a file's
// content, a command's stdout) and keeps every other field as it was. The model
// then reads real text and intact metadata, not a JSON document cut in half and
// escaped a second time inside a preview string. It reports false when no single
// string holds most of the result.
func clipLargestString(body map[string]json.RawMessage, total, maxChars int) ([]byte, bool) {
	key := ""
	for k, raw := range body {
		if len(raw) > 0 && raw[0] == '"' && len(raw) > len(body[key]) {
			key = k
		}
	}
	raw := body[key]
	budget := maxChars - (total - len(raw))
	if key == "" || len(raw) < total/2 || budget < 200 {
		return nil, false
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return nil, false
	}
	clipped, err := json.Marshal(string(clipBytes([]byte(text), budget)))
	if err != nil {
		return nil, false
	}
	body[key] = clipped
	body["truncated"] = json.RawMessage("true")
	// The tool's own paging pointed past text this cut took out of the middle.
	if _, paged := body["next_offset"]; paged {
		delete(body, "next_offset")
		body["note"] = json.RawMessage(`"The middle of this text was cut to fit the reply, so next_offset no longer applies. Read again with a smaller limit to see all of it."`)
	}
	fitted, err := json.Marshal(body)
	return fitted, err == nil
}

func clipBytes(b []byte, max int) []byte {
	if max <= 0 || len(b) <= max {
		return b
	}
	head := max * 2 / 3
	tail := max - head - 80
	if tail < 40 {
		tail = 40
		head = max - tail - 80
	}
	if head < 40 {
		return append([]byte(nil), b[:runeFloor(b, max)]...)
	}
	head = runeFloor(b, head)
	tailStart := runeCeil(b, len(b)-tail)
	msg := fmt.Sprintf("\n…[truncated %d chars — re-read the path or ask for an offset if you need more]…\n", len(b)-max)
	clipped := make([]byte, 0, max)
	clipped = append(clipped, b[:head]...)
	clipped = append(clipped, msg...)
	clipped = append(clipped, b[tailStart:]...)
	return clipped
}

func appendOutcomes(ledger *[]string, results []ToolResult, max int) {
	for _, r := range results {
		line := outcomeLine(r)
		if line == "" {
			continue
		}
		*ledger = append(*ledger, line)
	}
	if max > 0 && len(*ledger) > max {
		*ledger = append([]string(nil), (*ledger)[len(*ledger)-max:]...)
	}
}

func outcomeLine(r ToolResult) string {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return ""
	}
	status := "ok"
	body := string(r.Output)
	if r.Err != "" {
		status = "err"
		body = r.Err
	} else if r.IsError {
		status = "err"
	}
	body = strings.ReplaceAll(body, "\n", " ")
	body = strings.TrimSpace(body)
	if len(body) > 160 {
		body = body[:runeFloor([]byte(body), 160)] + "…"
	}
	return fmt.Sprintf("- %s [%s] %s", name, status, body)
}

// decide asks policy once per call, in call order.
func (e *Engine) decide(ctx context.Context, calls []ToolCall) []Decision {
	out := make([]Decision, len(calls))
	for i, call := range calls {
		if e.Policy == nil {
			out[i] = Deny
			continue
		}
		out[i] = e.Policy.Decide(ctx, call)
	}
	return out
}

func callsWith(calls []ToolCall, decisions []Decision, want Decision) []ToolCall {
	var out []ToolCall
	for i, call := range calls {
		if decisions[i] == want {
			out = append(out, call)
		}
	}
	return out
}

// ConcurrencyPolicy is an optional Policy extension. Concurrent reports a call
// that only reads, so it may run alongside its neighbours. Without it every
// call in a batch runs in parallel, as before.
type ConcurrencyPolicy interface {
	Concurrent(call ToolCall) bool
}

// executeDecided runs the allowed calls and returns one result per call in
// call order; denied calls get an error result instead. Runs of read-only
// calls go in parallel. A call that changes something runs alone, in the order
// the model wrote it, so an edit never races another edit to the same file and
// a command never starts before the edit it follows.
func (e *Engine) executeDecided(ctx context.Context, calls []ToolCall, decisions []Decision, maxParallel int) []ToolResult {
	results := make([]ToolResult, len(calls))
	if maxParallel < 1 {
		maxParallel = 1
	}
	order, ordered := e.Policy.(ConcurrencyPolicy)
	for start := 0; start < len(calls); {
		end := len(calls)
		if ordered {
			end = start + 1
			if order.Concurrent(calls[start]) {
				for end < len(calls) && order.Concurrent(calls[end]) {
					end++
				}
			}
		}
		e.executeGroup(ctx, calls, decisions, results, start, end, maxParallel)
		start = end
	}
	return results
}

// executeGroup runs calls[start:end] in parallel, at most maxParallel at once.
func (e *Engine) executeGroup(ctx context.Context, calls []ToolCall, decisions []Decision, results []ToolResult, start, end, maxParallel int) {
	sem := make(chan struct{}, maxParallel)
	var wg sync.WaitGroup
	for i := start; i < end; i++ {
		call := calls[i]
		if decisions[i] != Allow {
			results[i] = ToolResult{ID: call.ID, Name: call.Name, Err: "policy denied", IsError: true}
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			results[i] = ToolResult{ID: call.ID, Name: call.Name, Err: ctx.Err().Error(), IsError: true}
			continue
		}
		wg.Add(1)
		go func(i int, call ToolCall) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := ctx.Err(); err != nil {
				results[i] = ToolResult{ID: call.ID, Name: call.Name, Err: err.Error(), IsError: true}
				return
			}
			if e.Tools == nil {
				results[i] = ToolResult{ID: call.ID, Name: call.Name, Err: "no tool executor", IsError: true}
				return
			}
			defer func() {
				if r := recover(); r != nil {
					results[i] = ToolResult{ID: call.ID, Name: call.Name, Err: fmt.Sprintf("tool crashed: %v", r), IsError: true}
				}
			}()
			results[i] = e.Tools.Execute(ctx, call)
		}(i, call)
	}
	wg.Wait()
}

func (e *Engine) streamWithRetry(ctx context.Context, turn Turn, config Config) (<-chan ModelEvent, error) {
	var err error
	for attempt := 0; attempt <= config.ModelRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var events <-chan ModelEvent
		events, err = e.Model.Stream(ctx, turn)
		if err == nil {
			return events, nil
		}
		if attempt < config.ModelRetries && !wait(ctx, config.RetryBackoff) {
			return nil, ctx.Err()
		}
	}
	return nil, err
}

// reconnectWaits last about four minutes: a router restart, or a provider's
// busy spell. Tests shorten them.
var reconnectWaits = []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute}

func (e *Engine) waitToReconnect(ctx context.Context, attempt int, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	d := reconnectWaits[min(attempt, len(reconnectWaits)-1)]
	if e.Reconnecting != nil {
		e.Reconnecting(d, err)
	}
	return wait(ctx, d)
}

var httpStatusRE = regexp.MustCompile(`HTTP (\d{3})`)

// providerAway reports a failure that passes by itself: a busy provider or a
// lost connection. An empty account, a refused key and a local model that is
// not running do not.
func providerAway(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	if m := httpStatusRE.FindStringSubmatch(msg); m != nil {
		return (m[1] == "408" || m[1] == "429" || m[1][0] == '5') &&
			!strings.Contains(low, "quota") && !strings.Contains(low, "credit") && !strings.Contains(low, "billing")
	}
	for _, local := range []string{"127.0.0.1", "localhost", "[::1]"} {
		if strings.Contains(low, local) {
			return false
		}
	}
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		strings.Contains(low, "overloaded") || strings.Contains(low, "stream closed")
}

func wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// noveltyKey identifies a tool batch by sorted (ABI name, canonical input), so
// re-ordered or re-keyed arguments do not read as a new attempt.
// resultsKey identifies what a batch returned, in order.
func resultsKey(results []ToolResult) string {
	h := sha256.New()
	for _, r := range results {
		h.Write([]byte(r.Err))
		h.Write([]byte{0})
		h.Write(r.Output)
		h.Write([]byte{1})
	}
	return string(h.Sum(nil))
}

// watchOnly reports a batch made only of tools whose purpose is to look again:
// a background job's status or log, and the screen.
func watchOnly(calls []ToolCall) bool {
	for _, c := range calls {
		switch n := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(c.Name)), "_", "."); n {
		case "jobs", "screenshot", "computer.screenshot", "computer.snapshot", "computer.windows",
			"computer.foreground", "computer.monitors", "computer.print.window",
			"computer.uia.focused", "computer.uia.read.text":
		default:
			return false
		}
	}
	return len(calls) > 0
}

func noveltyKey(calls []ToolCall) string {
	parts := make([]string, len(calls))
	for i, c := range calls {
		parts[i] = c.Name + "\x00" + canonicalInput(WithoutNote(c.Name, c.Input))
	}
	sort.Strings(parts)
	return strings.Join(parts, "\x01")
}

// WithoutNote is a bash call's input without its description: words for the
// person watching, which must not change what the call is compared as.
func WithoutNote(name string, raw []byte) []byte {
	if name != "bash" {
		return raw
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	if _, has := fields["description"]; !has {
		return raw
	}
	delete(fields, "description")
	out, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return out
}

// canonicalInput re-encodes a JSON tool input with sorted object keys; input
// that is not JSON is compared verbatim.
func canonicalInput(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return string(raw)
	}
	canonical, err := json.Marshal(decoded)
	if err != nil {
		return string(raw)
	}
	return string(canonical)
}

// steerPreamble heads a message the person sent while a turn was running. Without
// the second sentence a question ("eta?") ended the work: she answered and stopped.
const steerPreamble = "[The person wrote this while you work]\n" +
	"If they asked a question, answer it briefly before your next tool call. " +
	"Apply corrections right away and keep going with the work they still want. " +
	"Say what changed in plain language when it matters. Stop if they ask you to stop.\n\n"

// silentNudge is the note after several tool rounds with nothing said to the person.
const silentNudge = "[Remedy] The person hasn't heard from you in a while: say in a few words " +
	"what you learned or what you’re waiting on, then continue. Skip repeated status."

// silentNudgeMax caps those notes in one turn: more of them reads as noise.
const silentNudgeMax = 3
