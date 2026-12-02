package httpapi

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/gateway"
	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

// startMessengerGateway builds/refreshes the messenger hub from on-disk settings.
func (s *Server) startMessengerGateway() {
	if s == nil {
		return
	}
	if s.messengerGW == nil {
		s.messengerGW = gateway.New(gateway.Config{
			HomeDir:           ResolveHomeDir(s.homeDir),
			HeartbeatInterval: 60 * time.Second,
			RateLimitPerMin:   60,
		})
		s.messengerGW.RegisterHandler(s.handleMessengerEvent)
	}
	s.reloadMessengerChannels()
	if !s.messengerGW.Running() {
		ctx := context.Background()
		if err := s.messengerGW.Start(ctx); err != nil {
			log.Printf("messenger gateway start: %v", err)
		}
	}
}

func (s *Server) stopMessengerGateway() {
	if s == nil || s.messengerGW == nil {
		return
	}
	_ = s.messengerGW.Stop(context.Background())
}

func (s *Server) refreshMessengerAfterSettings() {
	if s == nil {
		return
	}
	if s.messengerGW == nil {
		s.startMessengerGateway()
		return
	}
	s.reloadMessengerChannels()
}

func (s *Server) reloadMessengerChannels() {
	if s == nil || s.messengerGW == nil {
		return
	}
	// Before reading credentials, move any legacy plaintext ones out of
	// config.toml into the secret store (secret_migrate.go). Runs once.
	s.migrateSecretsOnce()
	home := ResolveHomeDir(s.homeDir)
	cfg := map[string]any(LoadConfig(s.homeDir))
	wasRunning := s.messengerGW.Running()

	gateway.ClearMessengers(s.messengerGW, func(ch gateway.Channel) error {
		return ch.Stop(context.Background())
	})
	registered := gateway.RegisterFromConfig(s.messengerGW, cfg, home, func(channel, field string) string {
		return resolveMessengerSecret(cfg, home, channel, field)
	})
	if len(registered) > 0 {
		log.Printf("messenger channels active: %s", strings.Join(registered, ", "))
	}
	if wasRunning {
		for _, kind := range s.messengerGW.Channels() {
			if !gateway.IsMessenger(kind) {
				continue
			}
			ch := s.messengerGW.GetChannel(kind)
			if ch != nil && !ch.Running() {
				if err := ch.Start(context.Background()); err != nil {
					log.Printf("messenger start %s after reload: %v", kind, err)
				}
			}
		}
	}
}

func resolveMessengerSecret(cfg map[string]any, home, channel, field string) string {
	ch := strings.ToLower(strings.TrimSpace(channel))
	fk := strings.ToLower(strings.TrimSpace(field))
	storeKey := "ch:" + ch + ":" + fk
	if v := strings.TrimSpace(secret.GetProviderSecret(home, storeKey)); v != "" {
		return v
	}
	if sec, ok := cfg[ch].(map[string]any); ok {
		if v := strings.TrimSpace(fmt.Sprint(sec[fk])); v != "" && v != "<nil>" {
			return v
		}
	}
	envKey := "REMEDY_" + strings.ToUpper(ch) + "__" + strings.ToUpper(fk)
	return strings.TrimSpace(lookupEnv(envKey))
}

func lookupEnv(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

// handleMessengerEvent bridges inbound messenger traffic into sessions + turns
// and publishes desktop session-events SSE (Python session_bridge parity).
func (s *Server) handleMessengerEvent(ctx context.Context, ev gateway.Event) error {
	if ev.Kind != gateway.EventMessage {
		return nil
	}
	if !gateway.IsMessenger(ev.Channel) {
		return nil
	}
	msg, _ := ev.Payload["message"].(string)
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return nil
	}
	chatID, _ := ev.Payload["chat_id"].(string)
	if chatID == "" {
		chatID, _ = ev.Payload["channel_id"].(string)
	}
	if chatID == "" {
		chatID = ev.SessionID
	}
	username, _ := ev.Payload["username"].(string)
	senderID, _ := ev.Payload["user_id"].(string)

	sess, err := s.resolveMessengerSession(string(ev.Channel), chatID, username, msg)
	if err != nil || sess.ID == "" {
		return err
	}
	s.partnerNoteMessenger(string(ev.Channel), chatID, username, msg, sess.ID)
	var history []map[string]any
	if s.sessions != nil {
		history = s.turnHistory(sess.ID)
		if _, err := s.sessions.AddMessage(sess.ID, "user", msg, nil, nil); err != nil {
			return err
		}
		title := sess.Title
		count := sess.MessageCount + 1
		role := "user"
		oc := string(ev.Channel)
		s.publishSessionEvent(SessionEvent{
			Type:          "message_added",
			SessionID:     sess.ID,
			OriginChannel: &oc,
			Title:         &title,
			MessageCount:  &count,
			Role:          &role,
		})
	}

	if s.runner == nil {
		return nil
	}
	epoch, claimCtx, claimed := s.claims.TryClaim(sess.ID)
	if !claimed {
		_, _ = s.messengerGW.SendTo(ctx, ev.Channel,
			"I'm still working on your last message — hang tight.", chatID)
		return nil
	}
	defer s.claims.Release(sess.ID, &epoch)
	// A delete waits for turns it can see; this one writes the chat's folder
	// (turn log, script state) until it ends.
	s.claims.BeginTurn(sess.ID)
	defer s.claims.EndTurn(sess.ID)

	runCtx := claimCtx
	if runCtx == nil {
		runCtx = ctx
	}
	s.messengerGW.SendTyping(runCtx, ev.Channel, chatID)
	s.hearthTouch(messengerOrigin(string(ev.Channel), senderID), time.Now())

	projectPath := ""
	if sess.ProjectPath != nil {
		projectPath = effectiveTurnProjectPath(*sess.ProjectPath)
	}
	var reply strings.Builder
	var collectedToolCalls []map[string]any
	var collectedToolResults []map[string]any
	var answeredModel *string
	lastTyping := time.Now()
	turnErr := s.runner.RunTurn(runCtx, TurnRequest{
		SessionID:   sess.ID,
		Prompt:      msg,
		Model:       sess.Model,
		Provider:    sess.LLMProvider,
		ProjectPath: projectPath,
		Origin:      messengerOrigin(string(ev.Channel), senderID),
		History:     history,
	}, func(token string) error {
		if text, ok := modelTextToken(token); ok {
			token = text
		} else if strings.HasPrefix(token, "@@tool_call:") {
			collectedToolCalls = append(collectedToolCalls, parseToolCallToken(token))
			return nil
		} else if strings.HasPrefix(token, "@@tool_result:") {
			collectedToolResults = append(collectedToolResults, parseToolResultToken(token).record())
			return nil
		} else if name := parseAnsweringModelToken(token); name != nil {
			answeredModel = name
			return nil
		} else if strings.HasPrefix(token, "@@") {
			return nil
		}
		reply.WriteString(token)
		if time.Since(lastTyping) > 4*time.Second {
			lastTyping = time.Now()
			s.messengerGW.SendTyping(runCtx, ev.Channel, chatID)
		}
		return nil
	})
	if turnErr == nil {
		s.hearthAck(time.Now())
	}
	text := strings.TrimSpace(reply.String())
	if turnErr != nil && text == "" {
		text = redactStreamError(turnErr)
		log.Printf("messenger turn error: %v", turnErr)
	}
	hasTools := len(collectedToolCalls) > 0 || len(collectedToolResults) > 0
	if text == "" {
		if hasTools {
			text = "*(Used tools — see process.)*"
		} else {
			text = "I finished that step without a reply I can show here. Send continue if you want me to keep going."
		}
	}
	if s.sessions != nil {
		var calls any = []any{}
		var results any = []any{}
		if len(collectedToolCalls) > 0 {
			calls = collectedToolCalls
		}
		if len(collectedToolResults) > 0 {
			results = collectedToolResults
		}
		if _, err := s.sessions.AddMessageFull(sess.ID, "assistant", text, nil, calls, results, firstNonEmptyPtr(answeredModel, sess.Model), nil, nil); err == nil {
			if fresh, ok, _ := s.sessions.Get(sess.ID); ok {
				title := fresh.Title
				count := fresh.MessageCount
				role := "assistant"
				oc := string(ev.Channel)
				s.publishSessionEvent(SessionEvent{
					Type:          "message_added",
					SessionID:     sess.ID,
					OriginChannel: &oc,
					Title:         &title,
					MessageCount:  &count,
					Role:          &role,
				})
			}
		}
	}
	for _, part := range gateway.SplitMessage(text, ev.Channel) {
		_, _ = s.messengerGW.SendTo(runCtx, ev.Channel, part, chatID)
	}
	return nil
}

// messengerOrigin is the untrusted TurnRequest.Origin for an inbound
// messenger event: "<channel>:<sender-id>", or the channel alone when the
// adapter did not carry a sender id.
func messengerOrigin(channel, senderID string) string {
	ch := strings.ToLower(strings.TrimSpace(channel))
	if id := strings.TrimSpace(senderID); id != "" {
		return ch + ":" + id
	}
	return ch
}

func (s *Server) resolveMessengerSession(channel, chatID, username, firstMessage string) (ChatSession, error) {
	if s.sessions == nil {
		return ChatSession{}, fmt.Errorf("no session store")
	}
	joinDesktop := s.messengerJoinsDesktop()
	if joinDesktop {
		if attached, ok, err := s.attachMessengerToFocused(channel, chatID, username); err != nil {
			return ChatSession{}, err
		} else if ok {
			return attached, nil
		}
	}
	sid := gateway.ExternalSessionID(channel, chatID, "")
	if existing, ok, err := s.sessions.Get(sid); err != nil {
		return ChatSession{}, err
	} else if ok {
		if strings.TrimSpace(username) != "" && (existing.ExternalUser == nil || strings.TrimSpace(*existing.ExternalUser) == "") {
			if updated, err := s.sessions.SetMessengerOrigin(existing.ID, "", "", trimUser(username)); err == nil {
				return updated, nil
			}
		}
		return existing, nil
	}
	if joinDesktop {
		if byExt, ok, err := s.sessions.FindByOrigin(channel, chatID); err != nil {
			return ChatSession{}, err
		} else if ok {
			return byExt, nil
		}
	}
	title := gateway.HeuristicSessionTitle(gateway.ChannelKind(channel), username, "", firstMessage)
	oc := channel
	ext := chatID
	user := trimUser(username)
	sess, err := s.sessions.CreateMessenger(sid, title, oc, ext, user)
	if err != nil {
		return ChatSession{}, err
	}
	s.publishSessionEvent(SessionEvent{
		Type:          "session_created",
		SessionID:     sess.ID,
		OriginChannel: &oc,
		Title:         &title,
	})
	return sess, nil
}

func trimUser(username string) *string {
	u := strings.TrimSpace(username)
	if u == "" {
		return nil
	}
	if len(u) > 120 {
		u = u[:120]
	}
	return &u
}

func (s *Server) messengerJoinsDesktop() bool {
	return coerceBool(resolveAdvanced(advancedByKey()["messenger_join_desktop"], LoadConfig(s.homeDir)), false)
}

// attachMessengerToFocused is called only when the owner opted into joining.
func (s *Server) attachMessengerToFocused(channel, chatID, username string) (ChatSession, bool, error) {
	focused := strings.TrimSpace(s.FocusedSessionID())
	if focused == "" || strings.HasPrefix(focused, "msg:") {
		return ChatSession{}, false, nil
	}
	sess, ok, err := s.sessions.Get(focused)
	if err != nil || !ok {
		return ChatSession{}, false, err
	}
	oc := ""
	if sess.OriginChannel != nil {
		oc = strings.ToLower(strings.TrimSpace(*sess.OriginChannel))
	}
	ext := ""
	if sess.ExternalChatID != nil {
		ext = strings.TrimSpace(*sess.ExternalChatID)
	}
	ch := strings.ToLower(strings.TrimSpace(channel))
	wantExt := strings.TrimSpace(chatID)
	if oc != "" && oc != ch {
		return ChatSession{}, false, nil
	}
	if ext != "" && ext != wantExt {
		return ChatSession{}, false, nil
	}
	setCh, setExt := "", ""
	if oc == "" {
		setCh = ch
	}
	if ext == "" {
		setExt = wantExt
	}
	var setUser *string
	if sess.ExternalUser == nil || strings.TrimSpace(*sess.ExternalUser) == "" {
		setUser = trimUser(username)
	}
	if setCh == "" && setExt == "" && setUser == nil {
		return sess, true, nil
	}
	updated, err := s.sessions.SetMessengerOrigin(focused, setCh, setExt, setUser)
	if err != nil {
		return sess, true, nil
	}
	return updated, true, nil
}

// mirrorDesktopReply pushes an assistant reply to the session origin messenger.
func (s *Server) mirrorDesktopReply(sess ChatSession, text string) {
	if s == nil || s.messengerGW == nil || sess.OriginChannel == nil || sess.ExternalChatID == nil {
		return
	}
	ch := strings.TrimSpace(*sess.OriginChannel)
	target := strings.TrimSpace(*sess.ExternalChatID)
	if ch == "" || target == "" {
		return
	}
	// Existing links to private desktop chats stop mirroring when joining is off.
	if sess.ID != gateway.ExternalSessionID(ch, target, "") && !s.messengerJoinsDesktop() {
		return
	}
	gateway.MirrorOutbound(context.Background(), s.messengerGW, ch, target, text)
}
