package httpapi

import "testing"

func TestAGuessIsShownOnlyWhereItBelongs(t *testing.T) {
	oat := map[string]any{"fact": "Owner likes oat milk in coffee", "category": "general", "inferred": true}
	for message, off := range map[string]bool{
		"cut the release and publish the Rust crates": true,
		"proceed":                         true,
		"what would you like to do next?": true,
		"order me a coffee":               false,
		"find a place with good oat milk": false,
	} {
		if got := guessOffTopic(oat, message); got != off {
			t.Errorf("%q: off topic %v, want %v", message, got, off)
		}
	}
	for _, told := range []map[string]any{
		{"fact": "Owner likes oat milk in coffee", "category": "general", "inferred": false},
		{"fact": "Owner likes oat milk in coffee", "category": "general", "inferred": true, "pinned": true},
	} {
		if guessOffTopic(told, "cut the release") {
			t.Errorf("what the owner told or pinned always shows: %v", told)
		}
	}
}
