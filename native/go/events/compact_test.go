package events

import (
	"path/filepath"
	"testing"
	"time"
)

func TestCompactKeepsRecentAndReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.log")
	bus, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * 24 * time.Hour).UTC()
	for i := 0; i < 3; i++ {
		if _, err := bus.Publish(Event{Type: "t", Source: "s", At: old}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := bus.Publish(Event{Type: "t", Source: "s"}); err != nil {
			t.Fatal(err)
		}
	}
	dropped, err := bus.Compact(time.Now().Add(-7 * 24 * time.Hour))
	if err != nil || dropped != 3 {
		t.Fatalf("dropped %d err %v", dropped, err)
	}
	next, err := bus.Publish(Event{Type: "t", Source: "s"})
	if err != nil || next.Sequence != 6 {
		t.Fatalf("sequence must continue after compaction: %+v %v", next, err)
	}
	if got := bus.Replay(5, 10); len(got) != 2 || got[0].Sequence != 5 {
		t.Fatalf("replay from 5: %+v", got)
	}
	_ = bus.Close()
	again, err := Open(path)
	if err != nil {
		t.Fatalf("a compacted log must reopen: %v", err)
	}
	defer again.Close()
	if got := again.Replay(1, 10); len(got) != 3 || got[0].Sequence != 4 {
		t.Fatalf("after reopen: %+v", got)
	}

	if got := again.Replay(^uint64(0), 10); len(got) != 0 {
		t.Fatalf("a huge from must return nothing, not panic: %+v", got)
	}
	if n, err := again.Compact(time.Now().Add(time.Hour)); err != nil || n != 2 {
		t.Fatalf("compacting everything keeps the newest as the anchor: dropped %d err %v", n, err)
	}
}
