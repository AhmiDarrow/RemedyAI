package httpapi

import "testing"

func TestOnlyTheOwnersOwnWordsAreTheirs(t *testing.T) {
	for _, c := range []struct {
		req  TurnRequest
		want bool
	}{
		{TurnRequest{Prompt: "hello"}, true},
		{TurnRequest{Prompt: "hello", Origin: "desktop"}, true},
		{TurnRequest{Prompt: "a brief", Origin: "partner:child:1"}, false},
		{TurnRequest{Prompt: "[The owner reacted 👍 …]", Origin: "desktop"}, false},
		{TurnRequest{Prompt: "hello", Origin: "telegram:42"}, false},
	} {
		if got := ownerWrote(c.req); got != c.want {
			t.Errorf("%+v: %v", c.req, got)
		}
	}
}
