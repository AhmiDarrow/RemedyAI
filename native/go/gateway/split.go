package gateway

import (
	"strings"
	"unicode/utf8"
)

// MaxReplyChars returns the soft platform reply cap, in the platform's own
// measure (replyFitsBytes says which).
func MaxReplyChars(channel ChannelKind) int {
	switch ChannelKind(normalizeID(string(channel))) {
	case ChannelTelegram, ChannelWhatsApp, ChannelGoogleChat:
		return 4096
	case ChannelDiscord:
		return 2000
	case ChannelSlack:
		return 3000
	case ChannelSignal:
		return 2000
	case ChannelTeams:
		return 28000
	default:
		return 4000
	}
}

// replyFitsBytes: Teams caps a message by its size in bytes. The others count
// characters the way JavaScript does, in UTF-16 code units, so a reply in
// Japanese or Russian may use the whole limit and an emoji counts two.
func replyFitsBytes(channel ChannelKind) bool {
	return ChannelKind(normalizeID(string(channel))) == ChannelTeams
}

// fitUnits is the length in bytes of the longest start of s that has at most
// limit UTF-16 code units. It never ends inside a character.
func fitUnits(s string, limit int) int {
	units := 0
	for i, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if units+w > limit {
			return i
		}
		units += w
	}
	return len(s)
}

// fitBytes is the length of the longest start of s that has at most limit
// bytes and does not end inside a character.
func fitBytes(s string, limit int) int {
	if limit <= 0 {
		return 0
	}
	if len(s) <= limit {
		return len(s)
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return cut
}

// fitText cuts a message to limit UTF-16 code units, between characters.
func fitText(s string, limit int) string { return s[:fitUnits(s, limit)] }

// SplitMessage breaks a long reply to fit platform limits. It cuts at a line
// break or a space where it can and never inside a character, so every part
// is valid UTF-8.
func SplitMessage(text string, channel ChannelKind) []string {
	limit := MaxReplyChars(channel)
	if text == "" {
		return nil
	}
	fit := func(s string) int { return fitUnits(s, limit) }
	if replyFitsBytes(channel) {
		fit = func(s string) int { return fitBytes(s, limit) }
	}
	if fit(text) == len(text) {
		return []string{text}
	}
	parts := make([]string, 0, 2)
	rest := text
	for rest != "" {
		end := fit(rest)
		if end == len(rest) {
			parts = append(parts, rest)
			break
		}
		if end == 0 { // cannot happen with the limits above; never loop forever
			end = len(rest)
		}
		head := rest[:end]
		cut := strings.LastIndex(head, "\n")
		if cut < end/3 {
			cut = strings.LastIndex(head, " ")
		}
		if cut < end/3 {
			cut = end
		}
		if part := strings.TrimRight(rest[:cut], " \t\r\n"); part != "" {
			parts = append(parts, part)
		}
		rest = strings.TrimLeft(rest[cut:], " \t\r\n")
	}
	return parts
}

// ExternalSessionID builds a stable chat_session id for a messenger conversation.
func ExternalSessionID(channel, externalChatID, threadID string) string {
	ch := normalizeID(channel)
	if ch == "" {
		ch = "unknown"
	}
	ext := strings.TrimSpace(externalChatID)
	if ext == "" {
		ext = "default"
	}
	ext = sanitizeID(ext, 180)
	tid := strings.TrimSpace(threadID)
	if tid != "" {
		return "msg:" + ch + ":" + ext + ":" + sanitizeID(tid, 80)
	}
	return "msg:" + ch + ":" + ext
}

func sanitizeID(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '_' || r == '.' || r == '@' || r == '+' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= max {
			break
		}
	}
	return b.String()
}

// HeuristicSessionTitle builds a fast title without calling a model.
func HeuristicSessionTitle(channel ChannelKind, username, chatTitle, firstMessage string) string {
	label := messengerBadge(channel)
	if strings.TrimSpace(chatTitle) != "" {
		t := strings.TrimSpace(chatTitle)
		t = t[:fitBytes(t, 60)]
		return label + " · " + t
	}
	if strings.TrimSpace(username) != "" {
		u := strings.TrimSpace(username)
		if channel == ChannelTelegram && !strings.HasPrefix(u, "@") {
			u = "@" + u
		}
		u = u[:fitBytes(u, 60)]
		return label + " · " + u
	}
	if strings.TrimSpace(firstMessage) != "" {
		snippet := strings.Join(strings.Fields(firstMessage), " ")
		if len(snippet) > 48 {
			snippet = snippet[:fitBytes(snippet, 48)] + "…"
		}
		return label + " · " + snippet
	}
	return label + " chat"
}

func messengerBadge(ch ChannelKind) string {
	switch ChannelKind(normalizeID(string(ch))) {
	case ChannelTelegram:
		return "Telegram"
	case ChannelDiscord:
		return "Discord"
	case ChannelSlack:
		return "Slack"
	case ChannelMattermost:
		return "Mattermost"
	case ChannelWhatsApp:
		return "WhatsApp"
	case ChannelTeams:
		return "Teams"
	case ChannelMatrix:
		return "Matrix"
	case ChannelGoogleChat:
		return "GChat"
	case ChannelSignal:
		return "Signal"
	default:
		s := string(ch)
		if s == "" {
			return "Messenger"
		}
		return strings.ToUpper(s[:1]) + s[1:]
	}
}
