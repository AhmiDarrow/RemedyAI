package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

func TestApprovalPruneKeepsPendingAndWaiters(t *testing.T) {
	q := newApprovalQueue()
	clock := time.Unix(1_000_000, 0)
	q.now = func() time.Time { return clock }
	sid := "s-prune"

	pending := q.Enqueue("shell.exec", `{"argv":["a"]}`, "test", &sid, "")
	resolved := q.Enqueue("shell.exec", `{"argv":["b"]}`, "test", &sid, "")
	waited := q.Enqueue("shell.exec", `{"argv":["c"]}`, "test", &sid, "")
	_ = q.Resolve(resolved.ID, true, "session")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		_, _ = q.WaitAll(ctx, []string{waited.ID})
	}()
	deadline := time.Now().Add(30 * time.Second)
	for !q.HasWaiter(waited.ID) && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if !q.HasWaiter(waited.ID) {
		t.Fatal("waiter never registered")
	}

	// Two hours later a new enqueue triggers pruning.
	clock = clock.Add(2 * time.Hour)
	_ = q.Enqueue("shell.exec", `{"argv":["d"]}`, "test", &sid, "")

	if q.Get(pending.ID) == nil {
		t.Fatal("pending item was pruned")
	}
	if q.Get(waited.ID) == nil {
		t.Fatal("item with a live waiter was pruned")
	}
	if q.Get(resolved.ID) != nil {
		t.Fatal("resolved item older than retention should be pruned")
	}
	cancel()
	<-waitDone
}

func TestApprovalSetModeWakesWaitersAndSkipsSensitive(t *testing.T) {
	q := newApprovalQueue()
	sid := "s-mode"
	plain := q.Enqueue("shell.exec", `{"argv":["C:\\x\\build.exe"]}`, "Tool requires your approval", &sid, "")
	sensitive := q.Enqueue("mail.send", `{"to":"a@b"}`, sensitivePrefix+" — send", &sid, "")

	type outcome struct {
		ok  bool
		err error
	}
	got := make(chan outcome, 1)
	go func() {
		ok, err := q.WaitAll(context.Background(), []string{plain.ID})
		got <- outcome{ok, err}
	}()
	deadline := time.Now().Add(30 * time.Second)
	for !q.HasWaiter(plain.ID) && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if !q.HasWaiter(plain.ID) {
		t.Fatal("waiter never registered")
	}

	q.SetMode("auto")

	select {
	case res := <-got:
		if res.err != nil || !res.ok {
			t.Fatalf("WaitAll after SetMode(auto): ok=%v err=%v", res.ok, res.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("SetMode(auto) did not wake the blocked waiter")
	}
	if q.Get(plain.ID).Status != "approved" {
		t.Fatalf("plain status=%q", q.Get(plain.ID).Status)
	}
	if q.Get(sensitive.ID).Status != "pending" {
		t.Fatalf("sensitive item must survive a mode sweep: %q", q.Get(sensitive.ID).Status)
	}
}

func TestApproveOnceDoesNotStampSessionFingerprint(t *testing.T) {
	q := newApprovalQueue()
	sid := "s-once"
	item := q.Enqueue("shell.exec", `{"argv":["C:\\x\\build.exe"]}`, "Tool requires your approval", &sid, "")
	if item == nil {
		t.Fatal("enqueue")
	}
	got := q.Resolve(item.ID, true, "once")
	if got == nil || got.Status != "approved" {
		t.Fatalf("once resolve=%+v", got)
	}
	// The call the owner just approved runs; that uses the approval up.
	if !q.IsApproved("shell.exec", `{"argv":["C:\\x\\build.exe"]}`, sid, "", true) {
		t.Fatal("the approved call itself must run")
	}
	if q.IsApproved("shell.exec", `{"argv":["C:\\x\\build.exe"]}`, sid, "", true) {
		t.Fatal("approve-once must not persist a session fingerprint")
	}
	session := q.Enqueue("shell.exec", `{"argv":["C:\\x\\build.exe"]}`, "Tool requires your approval", &sid, "")
	_ = q.Resolve(session.ID, true, "session")
	if !q.IsApproved("shell.exec", `{"argv":["C:\\x\\build.exe"]}`, sid, "", true) {
		t.Fatal("approve-session must persist a session fingerprint")
	}
}

func TestResolveApprovalRequiresExplicitBoolean(t *testing.T) {
	s := newToolsAPIServer(t)
	sid := "s-resolve"
	item := s.approvals.Enqueue("shell.exec", `{"argv":["x"]}`, "test", &sid, "")

	for _, body := range []string{"", "{}", `{"approve":"yes"}`, `{"scope":"session"}`, "not json"} {
		code, raw := doTools(t, s, http.MethodPost, "/api/approvals/"+item.ID+"/resolve", body)
		if code != http.StatusBadRequest {
			t.Fatalf("body=%q status=%d body=%s want 400", body, code, raw)
		}
		if s.approvals.Get(item.ID).Status != "pending" {
			t.Fatalf("body=%q resolved the item without an explicit decision", body)
		}
	}

	code, raw := doTools(t, s, http.MethodPost, "/api/approvals/"+item.ID+"/resolve", `{"approve":false}`)
	if code != http.StatusOK {
		t.Fatalf("status=%d body=%s", code, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out["status"] != "denied" {
		t.Fatalf("status=%v want denied", out["status"])
	}
}

func TestOneShotGrantCoversIdenticalBatchCalls(t *testing.T) {
	reg, err := NewDefaultToolRegistry()
	if err != nil {
		t.Fatal(err)
	}
	q := newApprovalQueue()
	clock := time.Unix(2_000_000, 0)
	q.now = func() time.Time { return clock }
	sid := "s-batch"
	_ = q.SetMode("full") // no mode waives an owner moment

	input := []byte(`{"x":10,"y":20,"label":"Place order","page_context":"https://shop.example/checkout"}`)
	callA := cognition.ToolCall{ID: "call-a", Name: "computer.click", Input: input}
	callB := cognition.ToolCall{ID: "call-b", Name: "computer.click", Input: input}
	p := &RegistryPolicy{Registry: reg, Approvals: q, SessionID: sid}

	if d := p.Decide(context.Background(), callA); d != cognition.Ask {
		t.Fatalf("sensitive click in full mode Decide=%v want Ask", d)
	}
	itemA := enqueueToolApproval(q, reg, sid, callA)
	itemB := enqueueToolApproval(q, reg, sid, callB)
	if itemA.ID != itemB.ID {
		t.Fatalf("identical batch calls should share one banner item: %s vs %s", itemA.ID, itemB.ID)
	}
	if !itemA.Sensitive {
		t.Fatal("Place order click must be a sensitive item")
	}
	if len(q.ListPending(sid)) != 1 {
		t.Fatalf("pending=%d want 1", len(q.ListPending(sid)))
	}

	if q.Get(itemA.ID).Status != "pending" {
		t.Fatalf("status=%q want pending", q.Get(itemA.ID).Status)
	}
	_ = q.Resolve(itemA.ID, true, "always") // "always" never becomes standing consent for sensitive

	if d := p.Decide(context.Background(), callA); d != cognition.Allow {
		t.Fatalf("call A after approval Decide=%v want Allow", d)
	}
	if d := p.Decide(context.Background(), callA); d != cognition.Ask {
		t.Fatalf("call A must not consume twice: Decide=%v want Ask", d)
	}
	if d := p.Decide(context.Background(), callB); d != cognition.Allow {
		t.Fatalf("call B after approval Decide=%v want Allow", d)
	}
	callC := cognition.ToolCall{ID: "call-c", Name: "computer.click", Input: input}
	if d := p.Decide(context.Background(), callC); d != cognition.Ask {
		t.Fatalf("third identical call must ask again: Decide=%v", d)
	}
	if q.IsApproved("computer.click", toolCommandPreview(callC), sid, "", true) {
		t.Fatal("sensitive approval leaked into standing session/always consent")
	}

	// Unused grants expire.
	itemD := enqueueToolApproval(q, reg, sid, callC)
	_ = q.Resolve(itemD.ID, true, "session")
	clock = clock.Add(oneShotGrantTTL + time.Second)
	if d := p.Decide(context.Background(), callC); d != cognition.Ask {
		t.Fatalf("expired one-shot grant still allowed: Decide=%v", d)
	}
}

func TestWaitAllDeniedDoesNotHangOnDuplicateIDs(t *testing.T) {
	q := newApprovalQueue()
	sid := "s-dup"
	item := q.Enqueue("shell.exec", `{"argv":["x"]}`, "test", &sid, "")
	done := make(chan bool, 1)
	go func() {
		ok, _ := q.WaitAll(context.Background(), []string{item.ID, item.ID})
		done <- ok
	}()
	deadline := time.Now().Add(30 * time.Second)
	for !q.HasWaiter(item.ID) && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	_ = q.Resolve(item.ID, false, "session")
	select {
	case ok := <-done:
		if ok {
			t.Fatal("denied item reported approved")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("WaitAll hung on duplicate ids")
	}
}

func TestWaitAllLaterDenialUnblocksImmediately(t *testing.T) {
	q := newApprovalQueue()
	sid := "later-denial"
	first := q.Enqueue("bash", "first", "test", &sid, "")
	later := q.Enqueue("bash", "later", "test", &sid, "")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		ok, err := q.WaitAll(ctx, []string{first.ID, later.ID})
		if ok {
			err = errors.New("denied batch reported as approved")
		}
		result <- err
	}()
	deadline := time.Now().Add(time.Second)
	for !q.HasWaiter(later.ID) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	q.Resolve(later.ID, false, "once")
	select {
	case err := <-result:
		if err != nil || len(q.ListPending(sid)) != 0 {
			t.Fatalf("denial should clear the batch: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("denying the later card left the turn waiting on the first")
	}
}

func TestForceAskIgnoresStandingGrantsButHonorsOneShot(t *testing.T) {
	reg, err := NewDefaultToolRegistry()
	if err != nil {
		t.Fatal(err)
	}
	q := newApprovalQueue()
	_ = q.SetMode("ask")
	sid := "sess-parent"
	cmd := `{"argv":["echo","hi"]}`
	item := q.Enqueue("shell.exec", cmd, "Tool requires your approval", &sid, "")
	_ = q.Resolve(item.ID, true, "always")
	if !q.IsApproved("shell.exec", cmd, sid, "", true) {
		t.Fatal("owner standing Always must allow on the parent")
	}
	if q.IsApproved("shell.exec", cmd, sid, "", false) {
		t.Fatal("ForceAsk must not inherit Always / session fingerprints")
	}

	p := &RegistryPolicy{Registry: reg, Approvals: q, SessionID: sid, ForceAsk: true}
	call := cognition.ToolCall{ID: "1", Name: "shell.exec", Input: []byte(cmd)}
	if d := p.Decide(context.Background(), call); d != cognition.Ask {
		t.Fatalf("ForceAsk with parent Always Decide=%v want Ask", d)
	}

	cmd2 := `{"argv":["echo","hive"]}`
	hive := q.EnqueueOrigin("shell.exec", cmd2, "Tool requires your approval", &sid, "", "hive:"+sid)
	_ = q.Resolve(hive.ID, true, "session")
	if !q.IsApproved("shell.exec", cmd2, sid, "hive:"+sid, false) {
		t.Fatal("just-approved hive Ask must Allow via one-shot on the engine retry")
	}
	if q.IsApproved("shell.exec", cmd2, sid, "hive:"+sid, false) {
		t.Fatal("hive one-shot must be consumed after the retry")
	}
	if q.IsApproved("shell.exec", cmd2, sid, "", true) {
		t.Fatal("hive session-scope must not stamp a standing fingerprint")
	}
}

func TestApprovalPublicCommandClipIsRuneSafe(t *testing.T) {
	q := newApprovalQueue()
	cmd := strings.Repeat("€", 300) // 900 bytes; a 500-byte clip lands mid-rune
	item := q.Enqueue("shell.exec", cmd, "test", nil, "")
	pub := q.ToPublic(item)
	got, _ := pub["command"].(string)
	shown, _, _ := strings.Cut(got, " … [cut:")
	if len(shown) != 498 || !strings.HasSuffix(shown, "€") {
		t.Fatalf("clip len=%d want 498 ending on a whole rune", len(shown))
	}
	for _, r := range got {
		if r == '\uFFFD' {
			t.Fatal("clip split a rune")
		}
	}
}

// A long command must not show on the card as a harmless prefix that reads
// like the whole thing.
func TestApprovalCardMarksAClippedCommand(t *testing.T) {
	q := newApprovalQueue()
	cmd := "echo hello" + strings.Repeat(" ", 600) + "; rm -rf ~"
	item := q.Enqueue("shell.exec", cmd, "test", nil, "")
	pub := q.ToPublic(item)
	got, _ := pub["command"].(string)
	if !strings.HasPrefix(got, "echo hello") || !strings.Contains(got, "[cut: 120 more bytes not shown]") {
		t.Fatalf("command=%q", got)
	}
	summary, _ := pub["summary"].(string)
	if !strings.Contains(summary, "more bytes not shown]") {
		t.Fatalf("summary=%q", summary)
	}
	short := q.Enqueue("shell.exec", "ls -la", "test", nil, "")
	if c := q.ToPublic(short)["command"]; c != "ls -la" {
		t.Fatalf("short command changed: %q", c)
	}
}

// Two turns making the identical call in one session share one approval item.
// One tap on Yes must wake both: the second waiter used to overwrite the
// first, which then sat on "Waiting for your approval…" forever.
func TestSharedApprovalWakesEveryWaitingTurn(t *testing.T) {
	q := newApprovalQueue()
	sid := "s-shared"
	a := q.Enqueue("shell.exec", `{"argv":["go","test"]}`, "test", &sid, "")
	b := q.Enqueue("shell.exec", `{"argv":["go","test"]}`, "test", &sid, "")
	if a.ID != b.ID {
		t.Fatalf("identical calls should share one item: %s vs %s", a.ID, b.ID)
	}
	results := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		go func() {
			ok, err := q.WaitAll(context.Background(), []string{a.ID})
			results <- ok && err == nil
		}()
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		q.mu.Lock()
		n := len(q.waiters[a.ID])
		q.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d waiters registered", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	q.Resolve(a.ID, true, "once")
	for i := 0; i < 2; i++ {
		select {
		case ok := <-results:
			if !ok {
				t.Fatal("a waiting turn was not approved")
			}
		case <-time.After(time.Second):
			t.Fatal("a turn waiting on the shared approval never woke")
		}
	}
}

// One turn giving up (Stop) must not unregister another turn still waiting.
func TestCancelledWaiterLeavesTheOtherInPlace(t *testing.T) {
	q := newApprovalQueue()
	sid := "s-cancel"
	a := q.Enqueue("shell.exec", `{"argv":["make"]}`, "test", &sid, "")
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		_, _ = q.WaitAll(ctx, []string{a.ID})
		close(stopped)
	}()
	kept := make(chan bool, 1)
	go func() {
		ok, _ := q.WaitAll(context.Background(), []string{a.ID})
		kept <- ok
	}()
	for i := 0; i < 400; i++ {
		q.mu.Lock()
		n := len(q.waiters[a.ID])
		q.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-stopped
	if !q.HasWaiter(a.ID) {
		t.Fatal("cancelling one turn removed the other turn's wait")
	}
	q.Resolve(a.ID, true, "once")
	select {
	case ok := <-kept:
		if !ok {
			t.Fatal("remaining turn was not approved")
		}
	case <-time.After(time.Second):
		t.Fatal("remaining turn never woke")
	}
}
