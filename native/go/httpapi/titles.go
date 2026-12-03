package httpapi

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/AhmiDarrow/RemedyAI/native/go/mind/learn"
)

var (
	drivePathRe     = regexp.MustCompile(`(?i)^[A-Za-z]:[\\/]`)
	pathExtRe       = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|bmp|heic|pdf|docx?)$`)
	screenshotExtRe = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp)$`)
	imgExtRe        = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|bmp|heic)$`)
	screenshotPref  = regexp.MustCompile(`(?i)^Screenshot\b`)
	screenshotTail  = regexp.MustCompile(`\s+\d{4}.*$`)
)

func looksLikePathTitle(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	if drivePathRe.MatchString(t) {
		return true
	}
	if strings.HasPrefix(t, `\\`) || strings.HasPrefix(t, "/Users/") || strings.HasPrefix(t, "/home/") {
		return true
	}
	if strings.Contains(t, `\`) && pathExtRe.MatchString(t) {
		return true
	}
	return screenshotPref.MatchString(t) && screenshotExtRe.MatchString(t)
}

// cutTitle shortens to n letters, never inside one.
func cutTitle(t string, n int) string {
	if r := []rune(t); len(r) > n {
		return strings.TrimRightFunc(string(r[:n-1]), unicode.IsSpace) + "…"
	}
	return t
}

func titleFromAttachmentName(name string, maxLen int) string {
	if maxLen <= 0 {
		maxLen = 52
	}
	raw := strings.TrimSpace(strings.ReplaceAll(name, "/", `\`))
	if raw == "" {
		return "Attachment"
	}
	base := raw
	if i := strings.LastIndex(raw, `\`); i >= 0 {
		base = raw[i+1:]
	}
	pretty := imgExtRe.ReplaceAllString(base, "")
	pretty = strings.ReplaceAll(pretty, "_", " ")
	pretty = strings.ReplaceAll(pretty, "-", " ")
	pretty = strings.Join(strings.Fields(pretty), " ")
	if pretty == "" {
		pretty = "Image"
	}
	if screenshotPref.MatchString(pretty) {
		pretty = strings.TrimSpace(screenshotTail.ReplaceAllString(pretty, ""))
		if pretty == "" {
			pretty = "Screenshot"
		}
	}
	pretty = cutTitle(pretty, maxLen)
	return pretty
}

func titleFromPrompt(text string, maxLen int, attDicts []map[string]any) string {
	if maxLen <= 0 {
		maxLen = 52
	}
	t := strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if t == "" {
		return "New Session"
	}
	if strings.Contains(t, "📎") {
		if head, _, ok := strings.Cut(t, "📎"); ok {
			if h := strings.TrimSpace(head); h != "" {
				t = h
			}
		}
	}
	if strings.HasPrefix(t, "(") && strings.Contains(strings.ToLower(t), "see attached") {
		name := "Attachments"
		if len(attDicts) > 0 {
			if n, ok := attDicts[0]["name"].(string); ok && strings.TrimSpace(n) != "" {
				name = n
			}
		}
		t = titleFromAttachmentName(name, maxLen)
	} else if looksLikePathTitle(t) {
		t = titleFromAttachmentName(t, maxLen)
	}
	t = cutTitle(t, maxLen)
	if t == "" {
		return "New Session"
	}
	return t
}

func isPlaceholderTitle(cur string) bool {
	t := strings.TrimSpace(cur)
	if t == "" {
		return true
	}
	switch strings.ToLower(t) {
	case "new session", "new chat", "untitled", "attachments", "attachment", "image", "screenshot":
		return true
	}
	return looksLikePathTitle(t)
}

// maybeAutoTitle names a chat after the first message that says what it is
// about. Until there is one it carries its first message; after that the name
// stays. A name that is not from a message (the owner's, a helper's) is never
// changed. asked returns the owner's earlier messages, oldest first.
func maybeAutoTitle(sess ChatSession, userText string, attDicts []map[string]any, asked func() []string) (string, bool) {
	cur := strings.TrimSpace(sess.Title)
	if isPlaceholderTitle(cur) {
		seed := userText
		if strings.TrimSpace(seed) == "" {
			if len(attDicts) == 0 {
				return "", false
			}
			seed = "Attachments"
			if n, ok := attDicts[0]["name"].(string); ok && strings.TrimSpace(n) != "" {
				seed = n
			}
		}
		title := titleFromPrompt(seed, 52, attDicts)
		named := strings.TrimSpace(userText) != "" && !looksLikePathTitle(title)
		return title, named || looksLikePathTitle(cur) || cur == ""
	}
	if learn.NamesATask(cur) {
		return "", false
	}
	earlier, ours := asked(), false
	start := strings.TrimSuffix(cur, "…")
	for _, m := range earlier {
		ours = ours || strings.HasPrefix(strings.Join(strings.Fields(m), " "), start)
	}
	if !ours {
		return "", false
	}
	for _, m := range append(earlier, userText) {
		title := titleFromPrompt(m, 52, nil)
		if learn.NamesATask(title) && !looksLikePathTitle(title) && !strings.HasPrefix(title, reactionNotePrefix) {
			return title, title != cur
		}
	}
	return "", false
}

// ownerMessages is what the owner wrote in a chat, oldest first.
func (s *sessionStore) ownerMessages(sessionID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT content FROM chat_messages
		WHERE session_id = ? AND role = 'user' AND reverted = 0 ORDER BY created_at, rowid LIMIT 500`, sessionID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if rows.Scan(&m) == nil {
			out = append(out, m)
		}
	}
	return out
}
