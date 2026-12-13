package gateway

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func utf16Units(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

// A reply without spaces in a script of three-byte characters used to be cut
// at byte 4096, inside a character, which the messenger refused.
func TestSplitNeverCutsInsideACharacter(t *testing.T) {
	cases := map[string]string{
		"japanese": strings.Repeat("日本語のテキスト", 1200),
		"emoji":    strings.Repeat("🙂", 8000),
		"mixed":    strings.Repeat("слово 🙂 ", 2000),
	}
	for name, text := range cases {
		for _, ch := range []ChannelKind{ChannelTelegram, ChannelDiscord, ChannelTeams} {
			parts := SplitMessage(text, ch)
			if len(parts) < 2 {
				t.Fatalf("%s/%s: not split (%d parts)", name, ch, len(parts))
			}
			limit := MaxReplyChars(ch)
			for i, p := range parts {
				if !utf8.ValidString(p) {
					t.Fatalf("%s/%s: part %d is not valid UTF-8", name, ch, i)
				}
				size := utf16Units(p)
				if replyFitsBytes(ch) {
					size = len(p)
				}
				if size > limit {
					t.Fatalf("%s/%s: part %d is %d over the limit %d", name, ch, i, size, limit)
				}
			}
			if got := strings.Join(strings.Fields(strings.Join(parts, " ")), ""); got != strings.Join(strings.Fields(text), "") {
				t.Fatalf("%s/%s: text lost in the split", name, ch)
			}
		}
	}
}

// The limit is the messenger's count of characters, not bytes: a Russian
// reply of 3000 letters fits in one Telegram message.
func TestSplitCountsCharactersNotBytes(t *testing.T) {
	text := strings.Repeat("я", 3000)
	if parts := SplitMessage(text, ChannelTelegram); len(parts) != 1 {
		t.Fatalf("3000 letters became %d Telegram messages", len(parts))
	}
	if got := fitText(strings.Repeat("🙂", 3000), 4096); utf16Units(got) > 4096 || !utf8.ValidString(got) {
		t.Fatalf("emoji cut to %d units", utf16Units(got))
	}
}

func TestTitlesAndLogLinesStayValidUTF8(t *testing.T) {
	long := strings.Repeat("Привет мир ", 20)
	for _, title := range []string{
		HeuristicSessionTitle(ChannelTelegram, "", long, ""),
		HeuristicSessionTitle(ChannelTelegram, long, "", ""),
		HeuristicSessionTitle(ChannelTelegram, "", "", long),
	} {
		if !utf8.ValidString(title) {
			t.Fatalf("title %q is not valid UTF-8", title)
		}
	}
	if s := SafeErr(strings.Repeat("ошибка ", 60)); !utf8.ValidString(s) || len(s) > 200 {
		t.Fatalf("log line %q", s)
	}
	if s := trimRunes(strings.Repeat("日", 100), 10); s != "日日日" {
		t.Fatalf("trimRunes = %q", s)
	}
}
