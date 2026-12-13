package httpapi

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	providerHTTPRe = regexp.MustCompile(`(?s)(?:openai-compat|anthropic) HTTP (\d{3}): (.*)`)
	// Account links can carry the key's id, and say nothing the sentence does not.
	providerLinkRe = regexp.MustCompile(`(?i)[^.!?]*https?://\S+`)
	localDialRe    = regexp.MustCompile(`dial tcp (?:127\.0\.0\.1|\[::1\]|localhost)[:\d]*`)
	// How providers say that the conversation is longer than the model takes:
	// OpenAI and OpenRouter, Anthropic, Gemini, llama.cpp, Ollama, vLLM.
	contextFullRe = regexp.MustCompile(`(?i)context_length_exceeded|maximum context length|prompt is too long|` +
		`exceeds? (?:the )?(?:available )?context (?:size|length|window)|exceed_context_size|` +
		`input token count .{0,40}exceeds|too many (?:input )?tokens|context window (?:is )?exceeded`)
)

// providerErrorText says what went wrong with a model's provider and what the
// owner can do about it. "" when err is something else.
func providerErrorText(msg string) string {
	m := providerHTTPRe.FindStringSubmatch(msg)
	if m == nil {
		low := strings.ToLower(msg)
		switch {
		case localDialRe.MatchString(msg):
			return "The local model is not running. Start it in Settings → Models → Local models, or pick another model."
		case strings.Contains(low, "no such host") || strings.Contains(low, "dial tcp") || strings.Contains(low, "tls handshake timeout"):
			return "The model's provider could not be reached. Check the internet connection, then send continue."
		}
		return ""
	}
	said := providerSaid(m[2])
	because := ""
	if said != "" {
		because = " It says: " + said
	}
	low := strings.ToLower(said)
	status := m[1]
	switch {
	case status[0] == '4' && status != "429" && contextFullRe.MatchString(m[2]):
		return "The conversation is longer than this model can take in. Start a new chat, pick a model with a larger context window, " +
			"or set this model's context window in Settings → Reasoning and context so Remedy shortens the chat to fit." + because
	case status == "401":
		return "The model's provider did not accept the API key. Check the key in Settings → Models." + because
	case status == "402", strings.Contains(low, "credit"), strings.Contains(low, "key limit"),
		strings.Contains(low, "billing"), strings.Contains(low, "quota"):
		return "The account at the model's provider has nothing left to spend. Add credit or raise the key's limit there, or pick another model." + because
	case status == "403":
		return "The model's provider refused this key or model. Check both in Settings → Models." + because
	case status == "404":
		return "The model's provider does not have this model. Pick another one in Settings → Models." + because
	case status == "429":
		return "The model's provider is limiting how often it may be asked. Wait a little, then send continue." + because
	case status[0] == '5':
		return "The model's provider had a problem of its own (" + status + "). Send continue to try again." + because
	}
	return "The model's provider refused the request (" + status + ")." + because
}

// providerSaid is the provider's own sentence out of its error body.
func providerSaid(body string) string {
	var doc struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	text := ""
	if json.Unmarshal([]byte(strings.TrimSpace(body)), &doc) == nil {
		text = doc.Message
		var inner struct {
			Message string `json:"message"`
		}
		var plain string
		switch {
		case json.Unmarshal(doc.Error, &inner) == nil && inner.Message != "":
			text = inner.Message
		case json.Unmarshal(doc.Error, &plain) == nil && plain != "":
			text = plain
		}
	} else if !strings.ContainsAny(body, "<{") {
		text = body // a plain sentence, not a page
	}
	text = strings.Join(strings.Fields(providerLinkRe.ReplaceAllString(text, "")), " ")
	if text = reactionSnippet(text, 220); text != "" && !strings.ContainsAny(text[len(text)-1:], ".!?") && !strings.HasSuffix(text, "…") {
		text += "."
	}
	return text
}
