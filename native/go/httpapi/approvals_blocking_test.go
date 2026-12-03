package httpapi

import (
	"context"
	"sync"
	"testing"
	"time"
)

// The "asked" event fires before the turn waits, when the row still says
// blocking=false and the desktop hides it. The flip to blocking (and back on
// cancel) must be announced too, or the card never shows (2026-12-02: a
// delegate approval sat unseen for three hours).
func TestWaitAllAnnouncesBlockingFlips(t *testing.T) {
	q := newApprovalQueue()
	var mu sync.Mutex
	var got []string
	q.SetBlockingHook(func(sid string) {
		mu.Lock()
		got = append(got, sid)
		mu.Unlock()
	})
	sid := "s1"
	item := q.Enqueue("delegate", "{}", "Tool requires your approval", &sid, "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_, _ = q.WaitAll(ctx, []string{item.ID})
		close(done)
	}()
	deadline := time.Now().Add(30 * time.Second)
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(got) }
	for count() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("blocking flip never announced")
		}
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	if len(got) != 1 || got[0] != "s1" {
		t.Fatalf("blocking flip not announced: %v", got)
	}
	mu.Unlock()
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("unblocking on cancel not announced: %v", got)
	}
}
