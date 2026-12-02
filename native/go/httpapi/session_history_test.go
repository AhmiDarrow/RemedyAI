package httpapi

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestSessionHistoryReachesBeyondRecentMessages(t *testing.T) {
	s, base, token, shutdown := startReactionServer(t, &stubRunner{})
	defer shutdown()
	sid := createSessionID(t, &http.Client{Timeout: 60 * time.Second}, base, token)
	var first string
	for i := 0; i < 120; i++ {
		prompt, err := s.sessions.AddMessage(sid, "user", fmt.Sprintf("Prompt %d", i), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = prompt.ID
		}
		if _, err := s.sessions.AddMessage(sid, "assistant", fmt.Sprintf("Reply %d", i), nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	turns, err := s.sessions.historyTurns(sid)
	if err != nil || len(turns) != 120 || turns[0].ID != first || turns[0].Reply != "Reply 0" {
		t.Fatalf("unexpected history: %d turns, error %v", len(turns), err)
	}
	rows, err := s.sessions.historyWindow(sid, first)
	if err != nil || len(rows) != 68 || rows[0].ID != first {
		t.Fatalf("unexpected history window: %d rows, error %v", len(rows), err)
	}
	other := createSessionID(t, &http.Client{Timeout: 60 * time.Second}, base, token)
	rows, err = s.sessions.historyWindow(other, first)
	if err != nil || len(rows) != 0 {
		t.Fatalf("foreign session returned history: %d rows, error %v", len(rows), err)
	}
}
