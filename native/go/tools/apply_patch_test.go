package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runPatch(t *testing.T, root, patch string) (Result, error) {
	t.Helper()
	in, _ := json.Marshal(map[string]any{"input": patch, "workspace_root": root, "access_scope": "project"})
	return executeApplyPatch(context.Background(), Request{Input: in})
}

func TestApplyPatchUpdatesAddsMovesAndDeletes(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "one\r\ntwo\r\nthree\r\n")
	write("old.txt", "keep\n")
	write("gone.txt", "bye\n")

	patch := strings.Join([]string{
		"*** Begin Patch",
		"*** Update File: a.txt",
		"@@",
		" one",
		"-two",
		"+TWO",
		" three",
		"*** Add File: sub/new.txt",
		"+hello",
		"+world",
		"*** Update File: old.txt",
		"*** Move to: moved.txt",
		"@@",
		"-keep",
		"+kept",
		"*** Delete File: gone.txt",
		"*** End Patch",
	}, "\n")
	if _, err := runPatch(t, root, patch); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return string(b)
	}
	if got := read("a.txt"); got != "one\r\nTWO\r\nthree\r\n" {
		t.Fatalf("CRLF file not kept CRLF: %q", got)
	}
	if got := read("sub/new.txt"); got != "hello\nworld\n" {
		t.Fatalf("added file: %q", got)
	}
	if got := read("moved.txt"); got != "kept\n" {
		t.Fatalf("moved file: %q", got)
	}
	for _, name := range []string{"old.txt", "gone.txt"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("%s should be gone", name)
		}
	}
}

func TestApplyPatchWritesNothingWhenAHunkMisses(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	patch := "*** Begin Patch\n*** Add File: b.txt\n+new\n*** Update File: a.txt\n@@\n-not there\n+y\n*** End Patch"
	if _, err := runPatch(t, root, patch); err == nil {
		t.Fatal("a missing hunk must fail the patch")
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); !os.IsNotExist(err) {
		t.Fatal("no file may be written when any hunk fails")
	}
}

func TestSeekLinesForgivesTrailingSpace(t *testing.T) {
	lines := []string{"a", "b  ", "c"}
	if at := seekLines(lines, []string{"b", "c"}, 0, false); at != 1 {
		t.Fatalf("got %d", at)
	}
	if at := seekLines(lines, []string{"c"}, 0, true); at != 2 {
		t.Fatalf("EOF anchor: got %d", at)
	}
}

func TestApplyPatchRefusesTheSameFileTwice(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("x\ny\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	same := "*** Begin Patch\n*** Update File: b.txt\n@@\n-x\n+X\n*** Update File: b.txt\n@@\n-y\n+Y\n*** End Patch"
	if _, err := runPatch(t, root, same); err == nil {
		t.Fatal("a patch naming one file twice must be refused")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(got) != "x\ny\n" {
		t.Fatalf("a refused patch changes nothing: %q", got)
	}
}

func TestApplyPatchAppendsAPureAddition(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "c.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPatch(t, root, "*** Begin Patch\n*** Update File: c.txt\n@@\n+three\n*** End Patch"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "c.txt")); string(got) != "one\ntwo\nthree\n" {
		t.Fatalf("an addition with no context goes at the end: %q", got)
	}
}
