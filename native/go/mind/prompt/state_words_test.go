package prompt

import "testing"

func TestHerStateIsToldInWords(t *testing.T) {
	calm := map[string]float64{"curiosity": 0.29, "social": 0.3, "competence": 0.52, "rest": 0.38}
	if got := stateWords(calm, "rested", "I am Remedy, Ahmi's partner on this machine. Lately I feel rested.", nil); got != "I am Remedy, Ahmi's partner on this machine. Lately I feel rested." {
		t.Errorf("calm: %q", got)
	}
	worn := map[string]float64{"curiosity": 0.8, "social": 0.3, "competence": 0.2, "rest": 0.9}
	want := "Right now: low. You are curious: follow up on what interests you. " +
		"Recent work went badly: check twice before you call something done. You are worn: keep it simple. " +
		"What you know: Ahmi said: my dog is called Rex."
	if got := stateWords(worn, "low", "", []string{"Ahmi said: my dog is called Rex"}); got != want {
		t.Errorf("worn: %q", got)
	}
	for v, want := range map[float64]string{0.2: "strained", 0.55: "good", 0.56: "good", 0.9: "close"} {
		if got := bondWord(v); got != want {
			t.Errorf("%v: %s", v, got)
		}
	}
}
