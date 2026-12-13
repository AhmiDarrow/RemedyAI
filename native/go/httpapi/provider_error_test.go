package httpapi

import (
	"errors"
	"strings"
	"testing"
)

func TestProviderErrorsSayWhatToDo(t *testing.T) {
	cases := []struct{ err, want, not string }{
		{`openai-compat HTTP 401: {"error":{"message":"User not found.","code":401}}`,
			"did not accept the API key. Check the key in Settings → Models. It says: User not found.", "{"},
		{`openai-compat HTTP 403: {"error":{"message":"Key limit exceeded (total limit). Manage it using https://openrouter.ai/workspaces/default/keys/0123ab $0.00 of $0.00 used","code":403}}`,
			"nothing left to spend", "https://"},
		{`anthropic HTTP 400: {"type":"error","error":{"type":"invalid_request_error","message":"tools.0.custom: bad schema"},"request_id":"req_1"}`,
			"refused the request (400). It says: tools.0.custom: bad schema.", "req_1"},
		{`anthropic HTTP 529: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, "a problem of its own (529)", "{"},
		{`openai-compat HTTP 502: <html><body>Bad gateway</body></html>`, "a problem of its own (502)", "<"},
		{`openai-compat HTTP 429: {"error":"slow down"}`, "Wait a little, then send continue. It says: slow down.", "{"},
		{`Post "http://127.0.0.1:8787/v1/chat/completions": dial tcp 127.0.0.1:8787: connectex: refused`, "local model is not running", "8787"},
		{`Post "https://api.anthropic.com/v1/messages": dial tcp: lookup api.anthropic.com: no such host`, "Check the internet connection", "https"},
		{`openai-compat HTTP 400: {"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 131072 tokens.","code":"context_length_exceeded"}}`,
			"longer than this model can take in", "refused the request"},
		{`anthropic HTTP 400: {"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`,
			"Settings → Reasoning and context", "refused the request"},
		{`openai-compat HTTP 400: {"error":{"code":400,"message":"the request exceeds the available context size, try increasing it","type":"exceed_context_size_error"}}`,
			"Start a new chat", "{"},
		{`openai-compat HTTP 429: {"error":{"message":"Too many tokens per minute"}}`, "Wait a little", "longer than"},
	}
	for _, c := range cases {
		got := redactStreamError(errors.New(c.err))
		if !strings.Contains(got, c.want) || strings.Contains(got, c.not) {
			t.Errorf("%s\n  -> %s", c.err, got)
		}
	}
	if got := redactStreamError(errors.New("something else")); got != "something else" {
		t.Errorf("another error became %q", got)
	}
}

// Naming the model is not an answer: a provider that refuses the very first
// request must still be able to hand over to the owner's usual one.
func TestNamingTheModelIsNotAReply(t *testing.T) {
	for tok, want := range map[string]bool{
		"@@status:Answering with x.\n": false, "@@model:{}\n": false, "@@usage:{}\n": false,
		"@@text:hi": true, "@@thinking:hm": true, "@@tool_call:{}": true,
	} {
		if got := isReplyToken(tok); got != want {
			t.Errorf("%q counts as a reply: %v", tok, got)
		}
	}
}
