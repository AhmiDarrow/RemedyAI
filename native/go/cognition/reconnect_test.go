package cognition

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestATurnGoesOnWhenItsProviderIsAway(t *testing.T) {
	defer func(w []time.Duration) { reconnectWaits = w }(reconnectWaits)
	reconnectWaits = []time.Duration{time.Millisecond}
	call := &ToolCall{ID: "c1", Name: "read", Input: []byte(`{}`)}
	script := []struct {
		err error
		evs []ModelEvent
	}{
		{evs: []ModelEvent{{ToolCall: call, Done: true}}},
		{err: errors.New("anthropic HTTP 529: overloaded")},
		{err: errors.New("openai-compat HTTP 503: busy")},
		{evs: []ModelEvent{{Text: "The first half"}}}, // cut off
		{evs: nil}, // cut off before a word
		{evs: []ModelEvent{{Text: " and the second."}, {Done: true}}},
	}
	var seen []Turn
	waits := 0
	run := func(reconnects int) Outcome {
		seen, waits = nil, 0
		e := Engine{
			Model: modelFunc(func(_ context.Context, turn Turn) (<-chan ModelEvent, error) {
				step := script[min(len(seen), len(script)-1)]
				seen = append(seen, turn)
				if step.err != nil {
					return nil, step.err
				}
				return events(step.evs...), nil
			}),
			Tools:        toolFunc(func(context.Context, ToolCall) ToolResult { return ToolResult{Output: []byte("ok")} }),
			Policy:       policyFunc(func(context.Context, ToolCall) Decision { return Allow }),
			Config:       Config{Reconnects: reconnects},
			Reconnecting: func(time.Duration, error) { waits++ },
		}
		return e.Run(context.Background(), "goal")
	}
	out := run(6)
	if out.Err != nil || out.Text != "The first half and the second." || waits != 4 {
		t.Fatalf("text %q err %v waits %d", out.Text, out.Err, waits)
	}
	last := transcriptText(seen[len(seen)-1].Messages)
	if strings.Count(last, "The first half") != 1 || strings.Count(last, "The connection dropped") != 1 {
		t.Fatalf("the model was shown:\n%s", last)
	}
	if out := run(0); out.Err == nil || waits != 0 {
		t.Fatalf("with no reconnects: %v, %d waits", out.Err, waits)
	}
	if out := run(3); !errors.Is(out.Err, ErrIncompleteModelStream) {
		t.Fatalf("after three in a row it ends: %v", out.Err)
	}
}

func TestOnlyWhatPassesByItselfIsWaitedOut(t *testing.T) {
	for msg, want := range map[string]bool{
		"anthropic HTTP 529: overloaded":                         true,
		"openai-compat HTTP 429: slow down":                      true,
		"openai-compat HTTP 429: insufficient_quota":             false,
		"openai-compat HTTP 401: bad key":                        false,
		"anthropic HTTP 400: bad schema":                         false,
		"anthropic: stream closed before the first event":        true,
		"Post \"http://127.0.0.1:8787/v1\": stream closed early": false,
	} {
		if got := providerAway(errors.New(msg)); got != want {
			t.Errorf("%s: %v", msg, got)
		}
	}
	if !providerAway(fmt.Errorf("anthropic: %w", &timeoutErr{})) || providerAway(context.Canceled) {
		t.Error("a network timeout passes, the owner's stop does not")
	}
}

type timeoutErr struct{}

func (*timeoutErr) Error() string   { return "i/o timeout" }
func (*timeoutErr) Timeout() bool   { return true }
func (*timeoutErr) Temporary() bool { return true }
