package httpapi

import (
	"context"
	"os"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/providers"
)

func TestAdvertiseToolSurfaceReachesBothAdapters(t *testing.T) {
	r := NewCognitionTurnRunner(&cognition.ScriptedModel{})
	want := len(r.shapeToolSurface(nil, r.registryToolSurface(false)))
	if want == 0 {
		t.Fatalf("registry advertises no model-visible tools")
	}

	oc := &providers.OpenAICompat{BaseURL: "https://api.example.com/v1", Model: "x"}
	r.advertiseToolSurface(oc, false)
	if len(oc.Tools) != want {
		t.Fatalf("OpenAI surface = %d, want %d", len(oc.Tools), want)
	}
	if oc.ToolNameMap == nil {
		t.Fatalf("OpenAI adapter needs the advertised→ABI map")
	}

	claude := &providers.Anthropic{Model: "claude-opus-5", APIKey: "k"}
	r.advertiseToolSurface(claude, false)
	if got := claude.AdvertisedToolCount(); got != want {
		t.Fatalf("Anthropic surface = %d, want %d", got, want)
	}
}

func TestAdvertiseToolSurfaceKeepsCloudWindowOnCodingPack(t *testing.T) {
	r := directSurfaceRunner(t)
	cloud := &providers.OpenAICompat{BaseURL: "https://api.example.com/v1", Model: "x"}
	r.advertiseToolSurface(cloud, false)
	full := len(cloud.Tools)
	r.advertiseToolSurface(cloud, true)
	if len(cloud.Tools) >= full {
		t.Fatalf("coding pack did not narrow the surface: %d → %d", full, len(cloud.Tools))
	}
	if cloud.LocalFit || cloud.NCtx != 0 {
		t.Fatalf("a cloud model must not be fitted to a local window: %#v", cloud)
	}

	local := &providers.OpenAICompat{BaseURL: "http://127.0.0.1:8741/v1", Model: "x"}
	r.advertiseToolSurface(local, false)
	if !local.LocalFit || local.ContextWindow() != providers.LocalContextWindow {
		t.Fatalf("a loopback model must keep the local fitter: %#v", local)
	}
	if len(local.Tools) != full {
		t.Fatalf("a loopback model keeps the full surface: %d, cloud %d", len(local.Tools), full)
	}
}

func TestAdvertiseToolSurfaceSkipsTheVisionHelper(t *testing.T) {
	r := NewCognitionTurnRunner(&cognition.ScriptedModel{})
	helper := &providers.OpenAICompat{BaseURL: "http://127.0.0.1:8740/v1", Model: "vision-decoder"}
	r.advertiseToolSurface(helper, false)
	if len(helper.Tools) != 0 {
		t.Fatalf("the local VLM must not be shown the tool surface: %d", len(helper.Tools))
	}
}

func TestLocalChatModeOmitsToolsAndKeepsContextFitting(t *testing.T) {
	r := NewCognitionTurnRunner(&cognition.ScriptedModel{})
	local := &providers.OpenAICompat{BaseURL: "http://127.0.0.1:8787/v1", Model: "mind", NCtx: 4096}
	r.advertiseToolSurface(local, false)
	if len(local.Tools) == 0 {
		t.Fatal("the build turn has no tools")
	}
	r.configureToolSurface(local, false, true)
	if len(local.Tools) != 0 || !local.LocalFit || local.ContextWindow() != 4096 {
		t.Fatalf("wrong local Chat mode surface or context: %#v", local)
	}
}

func TestAdvertiseToolSurfaceIgnoresNonAdvertisers(t *testing.T) {
	r := NewCognitionTurnRunner(&cognition.ScriptedModel{})
	// A model that cannot carry tools is not an error — it just gets none.
	r.advertiseToolSurface(&cognition.ScriptedModel{}, false)
	r.advertiseToolSurface(nil, false)
}

// stubModel emits a fixed event sequence.
type stubModel struct{ events []cognition.ModelEvent }

func (stubModel) ContextWindow() int { return 0 }

func (m stubModel) Stream(context.Context, cognition.Turn) (<-chan cognition.ModelEvent, error) {
	ch := make(chan cognition.ModelEvent, len(m.events))
	for _, ev := range m.events {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

func TestNonCompatToolNamesSurviveTheResolvingModel(t *testing.T) {
	// runEngine wraps every model in resolvingModel with the OpenAI adapter's
	// name map — nil for a native adapter. A nil map must leave the Tool ABI
	// id alone: approvals are fingerprinted on it.
	var nilCompat *providers.OpenAICompat
	inner := stubModel{events: []cognition.ModelEvent{
		{ToolCall: &cognition.ToolCall{ID: "toolu_1", Name: "workspace.read", Advertised: "workspace_read"}},
		{Done: true},
	}}
	model := &resolvingModel{inner: inner, resolve: nilCompat.ResolveToolName}

	ch, err := model.Stream(context.Background(), cognition.Turn{})
	if err != nil {
		t.Fatal(err)
	}
	var call *cognition.ToolCall
	for ev := range ch {
		if ev.ToolCall != nil {
			call = ev.ToolCall
		}
	}
	if call == nil || call.Name != "workspace.read" || call.Advertised != "workspace_read" {
		t.Fatalf("tool identity mangled: %+v", call)
	}
}

// directSurfaceRunner is a runner whose owner chose one tool per action
// (tool_surface = "direct"), the surface the coding pack narrows.
func directSurfaceRunner(t *testing.T) *CognitionTurnRunner {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(DefaultConfigPath(home), []byte("tool_surface = \"direct\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewCognitionTurnRunner(&cognition.ScriptedModel{})
	r.HomeDir = home
	return r
}

func TestLocalReadSurfaceIsTurnSpecific(t *testing.T) {
	r := NewCognitionTurnRunner(&cognition.ScriptedModel{})
	oc := &providers.OpenAICompat{BaseURL: "http://127.0.0.1:1234/v1", Model: "large"}
	for _, tc := range []struct {
		msg      string
		readOnly bool
	}{
		{"Read note.txt in the project and return only its contents.", true},
		{"Summarize docs/intro.md", true},
		{"Read main.go and fix the bug", false},
		{"Show example.com", false},
		{"Read main.go and run the tests", false},
	} {
		r.configureTurnTools(oc, TurnRequest{Prompt: tc.msg})
		if !oc.LocalFit || len(oc.Tools) == 0 || (len(oc.Tools) == 1 && oc.ResolveToolName("read") == "read") != tc.readOnly {
			t.Errorf("%q: tools=%d", tc.msg, len(oc.Tools))
		}
	}
}
