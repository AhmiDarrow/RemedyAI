package tools

import (
	"encoding/json"
	"testing"
)

// A time or size limit over its maximum is lowered to it; a value that picks
// something (a key code) is never changed.
func TestLimitsOverTheirMaximumAreLowered(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{
		"timeout_ms":{"type":"integer","maximum":600000},
		"max_results":{"type":"integer","maximum":10},
		"vk":{"type":"integer","maximum":65535},
		"command":{"type":"string"}}}`)
	in := map[string]any{"timeout_ms": json.Number("620000"), "max_results": "50", "vk": json.Number("70000"), "command": "620000"}
	fixed, changed := coerceToSchema(in, schema)
	got := fixed.(map[string]any)
	if !changed || got["timeout_ms"] != json.Number("600000") || got["max_results"] != json.Number("10") {
		t.Fatalf("limits = %v (changed %v)", got, changed)
	}
	if got["vk"] != json.Number("70000") || got["command"] != "620000" {
		t.Fatalf("a value that is not a limit changed: %v", got)
	}
	if _, changed := coerceToSchema(map[string]any{"timeout_ms": json.Number("5")}, schema); changed {
		t.Fatal("a limit within its maximum changed")
	}
}
