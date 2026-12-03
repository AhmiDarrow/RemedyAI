package httpapi

import "testing"

func TestTheSameNoteIsKeptOnce(t *testing.T) {
	s := newHeadTestServer(t, &stubRunner{})
	save := func(title, text string, weight float64) {
		t.Helper()
		if err := s.sessions.insertMemoryNote(title, text, "", weight, map[string]any{"source": "agent"}); err != nil {
			t.Fatal(err)
		}
	}
	save("Preference", "Tea, not coffee", 0.5)
	save("preference", "tea, not coffee ", 0.8)
	save("Preference", "Coffee on Sundays", 0.5)
	var n int
	var weight float64
	if err := s.sessions.db.QueryRow(`SELECT count(*), max(importance) FROM memory_entries WHERE entry_type = 'note'`).Scan(&n, &weight); err != nil {
		t.Fatal(err)
	}
	if n != 2 || weight != 0.8 {
		t.Fatalf("%d notes, importance %v", n, weight)
	}
}

func TestRepliesCutOffByTheRuntimeEndingAreClosed(t *testing.T) {
	s := newHeadTestServer(t, &stubRunner{})
	sess, err := s.sessions.Create(createSessionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Half a reply", ""} {
		if _, err := s.sessions.insertMessage(sess.ID, "req-"+text, "assistant", text, nil, nil, nil, nil, nil, nil, true); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.sessions.settleDrafts(); err != nil || n != 2 {
		t.Fatalf("settled %d, %v", n, err)
	}
	msgs, _ := s.sessions.ListMessages(sess.ID, 10, 0)
	if len(msgs) != 2 || msgs[0].Content != "Half a reply\n\n"+cutOffNote || msgs[1].Content != cutOffNote {
		t.Fatalf("messages %+v", msgs)
	}
	if n, _ := s.sessions.settleDrafts(); n != 0 {
		t.Fatal("settled twice")
	}
}
