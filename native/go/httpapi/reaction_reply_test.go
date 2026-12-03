package httpapi

import (
	"strings"
	"testing"
	"time"
)

func TestWhichReactionsGetWhichAnswer(t *testing.T) {
	cases := []struct {
		emoji, reply string
		want         reactionAnswer
	}{
		{ReactionThumbsUp, "All done.\n\nWant me to push it?", answerGo},
		{ReactionThumbsUp, "The lints are left.\n\nSay **continue** and I'll fix them.", answerGo},
		{ReactionThumbsUp, "Is it slow? No, it is fine now.\n\nAll tests pass.", answerReact},
		{ReactionHeart, "Want me to push it?", answerReact},
		{ReactionThumbsDown, "All done.", answerReply},
		{ReactionBrokenHeart, "All done.", answerReply},
		{"", "All done.", answerNone},
	}
	for _, c := range cases {
		if got := answerFor(c.emoji, c.reply); got != c.want {
			t.Errorf("%s to %q: answer %d, want %d", c.emoji, c.reply, got, c.want)
		}
	}
}

func reactionChat(t *testing.T, reply string) (*Server, *stubRunner, string, string, string) {
	t.Helper()
	runner := &stubRunner{tokens: []string{"@@text:On it."}}
	s := newHeadTestServer(t, runner)
	s.reactionReplies.delay = 30 * time.Millisecond
	sess, err := s.sessions.Create(createSessionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := s.sessions.AddMessage(sess.ID, "user", "fix the tests", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	hers, err := s.sessions.AddMessage(sess.ID, "assistant", reply, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, runner, sess.ID, mine.ID, hers.ID
}

// react does what the route does once the reaction is stored and nothing runs.
func react(t *testing.T, s *Server, sid, mid, emoji, reply, mode string) {
	t.Helper()
	if _, err := s.sessions.SetReaction(mid, "user", emoji); err != nil {
		t.Fatal(err)
	}
	s.answerReaction(sid, mid, emoji, reply, mode)
}

func (s *stubRunner) seen() []TurnRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]TurnRequest(nil), s.calls...)
}

func TestAYesToAnOfferStartsTheWork(t *testing.T) {
	reply := "Fixed.\n\nWant me to push it?"
	s, runner, sid, _, hers := reactionChat(t, reply)
	react(t, s, sid, hers, ReactionThumbsUp, reply, "build")
	waitFor(t, "the turn", func() bool { return len(runner.seen()) == 1 && !s.claims.IsClaimed(sid) })
	req := runner.seen()[0]
	if req.ChatMode || req.PlanMode || !strings.Contains(req.Prompt, "That is a yes") || len(req.History) < 2 {
		t.Fatalf("turn = %+v", req)
	}
	msgs, _ := s.sessions.ListMessages(sid, 10, 0)
	if len(msgs) != 4 || msgs[2].Content != ReactionThumbsUp || msgs[3].Role != "assistant" {
		t.Fatalf("thread = %+v", msgs)
	}
}

func TestAMissGetsAShortReplyWithoutTools(t *testing.T) {
	s, runner, sid, _, hers := reactionChat(t, "All done.")
	react(t, s, sid, hers, ReactionBrokenHeart, "All done.", "build")
	waitFor(t, "the reply", func() bool { return len(runner.seen()) == 1 })
	if req := runner.seen()[0]; !req.ChatMode || !strings.Contains(req.Prompt, "let them down") {
		t.Fatalf("turn = %+v", req)
	}
}

func TestALikeIsAnsweredWithAReactionAndNoModelCall(t *testing.T) {
	s, runner, sid, mine, hers := reactionChat(t, "All done.")
	react(t, s, sid, hers, ReactionHeart, "All done.", "build")
	waitFor(t, "her heart", func() bool {
		m, _, _, _ := s.sessions.GetMessage(mine)
		return m.Reactions != nil && m.Reactions.Agent == ReactionHeart
	})
	if n := len(runner.seen()); n != 0 {
		t.Fatalf("%d model turns for a like", n)
	}
}

func TestAReactionTakenBackOrOnAnOldReplyStartsNothing(t *testing.T) {
	reply := "Want me to push it?"
	s, runner, sid, _, hers := reactionChat(t, reply)
	react(t, s, sid, hers, ReactionThumbsUp, reply, "build")
	if _, err := s.sessions.SetReaction(hers, "user", ""); err != nil {
		t.Fatal(err)
	}
	s.answerReaction(sid, hers, "", reply, "build")
	if _, err := s.sessions.AddMessage(sid, "assistant", "Something newer.", nil, nil); err != nil {
		t.Fatal(err)
	}
	react(t, s, sid, hers, ReactionThumbsDown, reply, "build")
	time.Sleep(200 * time.Millisecond)
	if n := len(runner.seen()); n != 0 {
		t.Fatalf("%d turns started", n)
	}
}
