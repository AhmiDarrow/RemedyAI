package httpapi

import (
	"strings"
	"testing"
)

func TestLooksLikePathTitle(t *testing.T) {
	paths := []string{
		`C:\Users\me\Pictures\shot.png`,
		`D:/projects/remedy/notes.md`,
		`\\fileserver\share\report.pdf`,
		"/Users/me/Desktop/thing.png",
		"/home/me/downloads/scan.pdf",
		`some\folder\invoice.pdf`,
		`deep\path\photo.JPEG`,
		"Screenshot 2026-08-19 143022.png",
	}
	for _, text := range paths {
		if !looksLikePathTitle(text) {
			t.Fatalf("expected path title: %q", text)
		}
	}
	ordinary := []string{
		"",
		"   ",
		"help me plan the week",
		"what is 2 + 2",
		"Screenshot the login page for me",
		"notes.md",
		"screenshot_final.webp",
		"C: is nearly full",
		"read /etc/hosts and tell me what you see",
	}
	for _, text := range ordinary {
		if looksLikePathTitle(text) {
			t.Fatalf("expected ordinary message: %q", text)
		}
	}
}

func TestTitleFromAttachmentName(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{`C:\Users\me\Pictures\holiday_photo.png`, "holiday photo"},
		{"/home/me/quarterly-report.pdf", "quarterly report.pdf"},
		{"my_notes.md", "my notes.md"},
		{"invoice-2026.jpeg", "invoice 2026"},
		{"multi__under___scores.png", "multi under scores"},
		{"  spaced   out.webp  ", "spaced out"},
		{"sunset.HEIC", "sunset"},
	}
	for _, tc := range cases {
		if got := titleFromAttachmentName(tc.name, 52); got != tc.want {
			t.Fatalf("titleFromAttachmentName(%q)=%q want %q", tc.name, got, tc.want)
		}
	}
}

func TestTitleFromPrompt(t *testing.T) {
	if got := titleFromPrompt("plan my week around the dentist", 52, nil); got != "plan my week around the dentist" {
		t.Fatalf("got %q", got)
	}
	if got := titleFromPrompt("plan   my\n\nweek", 52, nil); got != "plan my week" {
		t.Fatalf("got %q", got)
	}
	if got := titleFromPrompt("", 52, nil); got != "New Session" {
		t.Fatalf("got %q", got)
	}
	if got := titleFromPrompt(`C:\Users\me\Pictures\holiday_photo.png`, 52, nil); got != "holiday photo" {
		t.Fatalf("got %q", got)
	}
	if got := titleFromPrompt("look at this 📎 shot.png (1.2 MB)", 52, nil); got != "look at this" {
		t.Fatalf("got %q", got)
	}
	if got := titleFromPrompt("(see attached)", 52, nil); got != "Attachments" {
		t.Fatalf("got %q", got)
	}
	if got := titleFromPrompt("(See Attached)", 52, []map[string]any{{"name": "scan.png"}}); got != "scan" {
		t.Fatalf("got %q", got)
	}
}

func TestAChatIsNamedOnceByWhatItIsAbout(t *testing.T) {
	const task = "update the guitar catalog with the new strings"
	for _, c := range []struct {
		name, cur, text string
		asked           []string
		want            string
	}{
		{"a new chat takes its first message", "New chat", "hey", nil, "hey"},
		{"a greeting makes way for the task", "hey", task, []string{"hey"}, task},
		{"the task stays when she is told to go on", task, "ship it once done", []string{task}, ""},
		{"and when another one comes up", task, "now plan the dentist visit on friday", []string{task}, ""},
		{"a name from an old version is repaired", "eta?", "ok", []string{task, "eta?"}, task},
		{"the owner's own name stays", "Stuff", task, []string{"hey"}, ""},
		{"a note about a reaction names nothing", "hey", "[The owner reacted with a heart to the guitar catalog]", []string{"hey"}, ""},
	} {
		got, ok := maybeAutoTitle(ChatSession{Title: c.cur}, c.text, nil, func() []string { return c.asked })
		if ok != (c.want != "") || (ok && got != c.want) {
			t.Errorf("%s: %q %v, want %q", c.name, got, ok, c.want)
		}
	}
	if got := titleFromPrompt(strings.Repeat("é", 60), 52, nil); got != strings.Repeat("é", 51)+"…" {
		t.Errorf("cut inside a letter: %q", got)
	}
}
