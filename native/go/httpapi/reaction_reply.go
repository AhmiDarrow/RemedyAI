package httpapi

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

// How Remedy answers a reaction when she is idle. While a turn runs, a
// reaction is a note to that turn (deliverReactionSignal); this is the rest:
// a 👍 to something she offered is a yes, a 👎 or 💔 gets a short reply, and
// any other 👍 or ❤️ gets a reaction back, which costs no model call.

// reactionReplyDelay lets a misclick be taken back before anything starts.
const reactionReplyDelay = 2 * time.Second

type reactionAnswer int

const (
	answerNone  reactionAnswer = iota
	answerReact                // she reacts back
	answerGo                   // a yes: do what she offered
	answerReply                // a short reply, no tools
)

// reactionReplies are the answers waiting out their delay, one a session.
type reactionReplies struct {
	mu     sync.Mutex
	delay  time.Duration
	closed bool
	timers map[string]*time.Timer
}

func newReactionReplies() *reactionReplies {
	return &reactionReplies{delay: reactionReplyDelay, timers: map[string]*time.Timer{}}
}

// schedule replaces what was waiting for sid; a nil fn only cancels it.
func (r *reactionReplies) schedule(sid string, fn func()) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.timers[sid]; t != nil {
		t.Stop()
		delete(r.timers, sid)
	}
	if fn != nil && !r.closed {
		r.timers[sid] = time.AfterFunc(r.delay, fn)
	}
}

func (r *reactionReplies) close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for _, t := range r.timers {
		t.Stop()
	}
	r.timers = map[string]*time.Timer{}
}

// offerRe finds "say continue", "say the word", "say yes and I'll …".
var offerRe = regexp.MustCompile(`(?i)\bsay\b[^.?!\n]{0,24}\b(continue|go|yes|word|when)\b`)

// offersSomething reports whether a reply ends by asking or offering.
func offersSomething(reply string) bool {
	reply = strings.TrimSpace(reply)
	last := reply
	if i := strings.LastIndex(reply, "\n\n"); i >= 0 {
		last = reply[i:]
	}
	return strings.ContainsAny(last, "?？") || offerRe.MatchString(last)
}

func answerFor(emoji, reply string) reactionAnswer {
	switch emoji {
	case ReactionThumbsUp:
		if offersSomething(reply) {
			return answerGo
		}
		return answerReact
	case ReactionHeart:
		return answerReact
	case ReactionThumbsDown, ReactionBrokenHeart:
		return answerReply
	}
	return answerNone
}

// reactionPrompt is what the turn is asked. The reply it is about is the last
// message of the history.
func reactionPrompt(emoji string, answer reactionAnswer) string {
	head := "[The owner reacted " + emoji + " to your last reply. They wrote nothing else.]\n"
	if answer == answerGo {
		return head + "That is a yes to what you just asked or offered. Say in a few words that you are on it, then do it. " +
			"If you offered a choice, take the one you recommended and say which. " +
			"It is a yes to that and nothing more: anything that needs their approval still asks."
	}
	feeling := "Something in it was off."
	if emoji == ReactionBrokenHeart {
		feeling = "It let them down."
	}
	return head + feeling + " If you asked or offered something, it means no: say okay in a few words and leave it. " +
		"Otherwise answer in one to three sentences, like a person. If you can see what missed, say so and put it right here. " +
		"If you cannot, ask one short question. No long apology, and start no new work."
}

// answerReaction has Remedy answer the owner's reaction to her newest reply.
func (s *Server) answerReaction(sid, mid, emoji, content, mode string) {
	if s.reactionReplies == nil || s.sessions == nil || s.claims == nil {
		return
	}
	answer := answerFor(emoji, content)
	sess, ok, err := s.sessions.Get(sid)
	if answer == answerNone || err != nil || !ok || s.protectedProfile || !ownerChat(sess) ||
		s.sessions.LatestMessageID(sid, "assistant") != mid {
		s.reactionReplies.schedule(sid, nil)
		return
	}
	s.reactionReplies.schedule(sid, func() { s.runReactionAnswer(sid, mid, emoji, mode, answer) })
}

// ownerChat is a chat the owner has with her here. A messenger chat answers in
// the messenger, and a helper's chat is work she is doing.
func ownerChat(sess ChatSession) bool {
	switch strings.TrimSpace(derefStr(sess.OriginChannel)) {
	case "", "desktop", "webui", "cli", "grove":
		return true
	}
	return false
}

func (s *Server) runReactionAnswer(sid, mid, emoji, mode string, answer reactionAnswer) {
	// Still true after the delay: not taken back, and the chat has not moved on.
	current := func() bool {
		m, of, ok, err := s.sessions.GetMessage(mid)
		return err == nil && ok && of == sid && m.Reactions != nil && m.Reactions.User == emoji &&
			s.sessions.LatestMessageID(sid, "assistant") == mid
	}
	if !current() {
		return
	}
	if answer == answerReact {
		target := s.sessions.LatestMessageID(sid, "user")
		m, _, ok, err := s.sessions.GetMessage(target)
		// Hers is already there: a like does not replace what she said first.
		if err != nil || !ok || (m.Reactions != nil && m.Reactions.Agent != "" && emoji != ReactionHeart) {
			return
		}
		_, _, _ = s.applyAgentReaction(sid, target, "", emoji)
		return
	}
	epoch, ctx, ok := s.claims.TryClaim(sid)
	if !ok {
		return // a turn began meanwhile; its history carries the reaction
	}
	sess, found, err := s.sessions.Get(sid)
	if err != nil || !found || !current() {
		s.claims.Release(sid, &epoch)
		return
	}
	history := s.turnHistory(sid)
	um, err := s.sessions.AddMessage(sid, "user", emoji, nil, nil)
	if err != nil {
		s.claims.Release(sid, &epoch)
		return
	}
	project := ""
	if sess.ProjectPath != nil {
		project = effectiveTurnProjectPath(*sess.ProjectPath)
	}
	requestID := newSessionID()
	sink := newFrameSink(requestID, streamQueueSize)
	go func() {
		for range sink.ch { // windows attach to the turn's log
		}
	}()
	go s.runDetachedStream(sid, epoch, ctx, requestID, TurnRequest{
		SessionID:   sid,
		Prompt:      reactionPrompt(emoji, answer),
		Model:       sess.Model,
		Provider:    sess.LLMProvider,
		ProjectPath: project,
		PlanMode:    answer == answerGo && mode == "plan",
		// No tools unless the owner's chat was set to work when they said yes.
		ChatMode:      answer == answerReply || (mode != "plan" && mode != "build"),
		History:       history,
		UserMessageID: um.ID,
	}, sink)
	s.publishTurnStarted(sid, requestID, um.ID)
}
