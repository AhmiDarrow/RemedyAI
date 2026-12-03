package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

func TestRemedyStartsSeesAndContinuesStudioSessions(t *testing.T) {
	runner := &stubRunner{tokens: []string{"@@text:Built it and the tests pass.\n", "@@text:STATUS: done — all green"}}
	s := newHeadTestServer(t, runner)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.startPartnerDispatcher(ctx)
	head, err := s.partnerEnsureHeadSession()
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()

	// She starts a build session for a job; the owner sees it in Studio.
	out, err := toolSessionsStart(s, partnerToolInput{
		SessionID: head, CallerOrigin: "desktop",
		Title: "Fix the parser", Task: "Fix the failing parser test", ProjectPath: proj, Mode: "build",
	})
	if err != nil {
		t.Fatal(err)
	}
	started := out.(map[string]any)["session"].(map[string]any)
	sid, _ := started["session_id"].(string)
	sess, ok, err := s.sessions.Get(sid)
	if err != nil || !ok {
		t.Fatalf("started session must exist: %v", err)
	}
	if sess.OriginChannel != nil && *sess.OriginChannel != "" {
		t.Fatalf("a session she starts for Studio must not be a Grove-only one (origin %q)", *sess.OriginChannel)
	}
	if sess.Title != "Fix the parser" || sess.ProjectPath == nil || *sess.ProjectPath != proj {
		t.Fatalf("title/project: %+v", sess)
	}
	waitFor(t, "the session to report", func() bool {
		s.partner.mu.Lock()
		defer s.partner.mu.Unlock()
		c := s.partner.st.Children[sid]
		return c != nil && c.State == partnerStateDone
	})

	// The owner has a session of their own in Studio.
	mine, err := s.sessions.Create(createSessionRequest{Title: "My refactor"})
	if err != nil {
		t.Fatal(err)
	}

	listed, err := toolSessionsList(s, partnerToolInput{})
	if err != nil {
		t.Fatal(err)
	}
	where := map[string]string{}
	for _, row := range listed.(map[string]any)["sessions"].([]map[string]any) {
		where[row["session_id"].(string)], _ = row["where"].(string)
	}
	if !strings.HasPrefix(where[sid], "studio") || where[mine.ID] != "studio" || !strings.HasPrefix(where[head], "grove") {
		t.Fatalf("she must see her session, the owner's and her own conversation: %v", where)
	}

	// total counts every session, not only the page (a count needs one call).
	one, err := toolSessionsList(s, partnerToolInput{Last: 1})
	if err != nil {
		t.Fatal(err)
	}
	if m := one.(map[string]any); m["shown"] != 1 || m["total"].(int) < 3 {
		t.Fatalf("total must count all sessions: shown=%v total=%v", m["shown"], m["total"])
	}

	read, err := toolSessionsRead(s, partnerToolInput{Target: sid})
	if err != nil {
		t.Fatal(err)
	}
	if msgs := read.(map[string]any)["messages"].([]map[string]any); len(msgs) == 0 {
		t.Fatal("reading a session returns its messages")
	}

	// She carries on the owner's own session, which then reports to her.
	if _, err := toolSessionsContinue(s, partnerToolInput{SessionID: head, CallerOrigin: "desktop", Target: mine.ID, Text: "keep going"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's session to report", func() bool {
		s.partner.mu.Lock()
		defer s.partner.mu.Unlock()
		c := s.partner.st.Children[mine.ID]
		return c != nil && c.State == partnerStateDone
	})

	// Refusals: her own conversation, an unknown id, and a helper trying it.
	if _, err := toolSessionsContinue(s, partnerToolInput{SessionID: head, Target: head, Text: "x"}); err == nil {
		t.Fatal("continuing her own conversation must be refused")
	}
	if _, err := toolSessionsRead(s, partnerToolInput{Target: "nope"}); err == nil {
		t.Fatal("an unknown session id must be an error")
	}
	if _, err := toolSessionsContinue(s, partnerToolInput{CallerOrigin: "partner:child:" + head, Target: mine.ID, Text: "x"}); err == nil {
		t.Fatal("a helper must not direct other sessions")
	}
	if _, err := toolSessionsStop(s, partnerToolInput{CallerOrigin: "partner:child:" + head, Target: mine.ID}); err == nil {
		t.Fatal("a helper must not stop other sessions")
	}
	if _, err := toolSessionsStart(s, partnerToolInput{CallerOrigin: "partner:child:" + head, Task: "x"}); err == nil {
		t.Fatal("a helper must not start sessions")
	}
}

func TestPartnerRunModeFollowsTheRequest(t *testing.T) {
	for in, want := range map[string]string{"": "", "build": "", "Plan": "plan", "chat": "chat", "talk": "chat", "nonsense": ""} {
		if got := partnerRunMode(in); got != want {
			t.Errorf("partnerRunMode(%q) = %q, want %q", in, got, want)
		}
	}
}

// projects.file and sessions.start take the folder the model names; the
// runtime binding must not strip it (it once filed chats under no project).
func TestPartnerToolsKeepTheAskedProjectPath(t *testing.T) {
	bound := bindToolInput(cognition.ToolCall{Name: "projects.file", Input: []byte(`{"target":"s1","project_path":"C:/Work/X","home_dir":"C:/evil"}`)}, toolBinding{SessionID: "head"})
	var in map[string]any
	if err := json.Unmarshal(bound.Input, &in); err != nil {
		t.Fatal(err)
	}
	if in["project_path"] != "C:/Work/X" || in["home_dir"] != nil || in["session_id"] != "head" {
		t.Fatalf("bound input: %v", in)
	}
	shell := bindToolInput(cognition.ToolCall{Name: "read", Input: []byte(`{"path":"a","project_path":"C:/evil"}`)}, toolBinding{Root: "C:/proj"})
	if strings.Contains(string(shell.Input), "C:/evil") {
		t.Fatalf("other tools still drop it: %s", shell.Input)
	}
}

// A helper started from a chat works on that chat's model, not the home
// default (it ran on whatever local server answered).
func TestStartedSessionInheritsTheChatsModel(t *testing.T) {
	s := newHeadTestServer(t, &stubRunner{tokens: []string{"@@text:done"}})
	p, m := "anthropic", "claude-test"
	parent, err := s.sessions.Create(createSessionRequest{Title: "parent", LLMProvider: &p, Model: &m})
	if err != nil {
		t.Fatal(err)
	}
	out, err := toolSessionsStart(s, partnerToolInput{SessionID: parent.ID, CallerOrigin: "desktop", Title: "job", Task: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	sid, _ := out.(map[string]any)["session"].(map[string]any)["session_id"].(string)
	child, ok, err := s.sessions.Get(sid)
	if err != nil || !ok {
		t.Fatalf("child: %v", err)
	}
	if child.LLMProvider == nil || *child.LLMProvider != p || child.Model == nil || *child.Model != m {
		t.Fatalf("child model: %v / %v", child.LLMProvider, child.Model)
	}
}

func TestRemedyArchivesSessionsAndBringsThemBack(t *testing.T) {
	s := newHeadTestServer(t, NewFixtureTurnRunner())
	var ids []string
	for _, title := range []string{"Done", "Working", "This one"} {
		sess, err := s.sessions.Create(createSessionRequest{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sess.ID)
	}
	epoch, _, _ := s.claims.TryClaim(ids[1])
	s.claims.SetActiveRequest(ids[1], epoch, "r1")
	defer s.claims.Release(ids[1], &epoch)
	run := func(in partnerToolInput) (changed, left int) {
		t.Helper()
		in.SessionID, in.CallerOrigin = ids[2], "desktop"
		out, err := toolSessionsArchive(s, in)
		if err != nil {
			t.Fatal(err)
		}
		m := out.(map[string]any)
		return len(m["changed"].([]map[string]any)), len(m["left"].([]map[string]any))
	}
	archived := func() bool {
		m, err := s.sessions.Meta(ids[0])
		if err != nil {
			t.Fatal(err)
		}
		return m.Archived
	}
	if changed, left := run(partnerToolInput{Targets: append(ids, "nope")}); changed != 1 || left != 3 || !archived() {
		t.Fatalf("changed %d, left %d, archived %v", changed, left, archived())
	}
	if changed, _ := run(partnerToolInput{Targets: ids[:1], Restore: true}); changed != 1 || archived() {
		t.Fatal("not brought back")
	}
	if _, err := toolSessionsArchive(s, partnerToolInput{CallerOrigin: "partner:child:x", Targets: ids[:1]}); err == nil {
		t.Fatal("a helper must not file the owner's sessions")
	}
}
