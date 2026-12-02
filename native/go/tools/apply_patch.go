package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"
)

// apply_patch is the edit tool for models trained on patches (GPT, o-series,
// Codex). Claude-family and other models keep edit's exact-string replace:
// each model gets the format it was trained against. Both write through the
// same jail, keep a file's BOM and line endings, and write atomically.
//
// The format:
//
//	*** Begin Patch
//	*** Add File: path
//	+line
//	*** Delete File: path
//	*** Update File: path
//	*** Move to: new/path          (optional)
//	@@ optional line to find first
//	 context
//	-removed
//	+added
//	*** End of File                (optional: the hunk ends the file)
//	*** End Patch
//
// Every file is checked before any is written, so a hunk that does not apply
// leaves the whole patch unapplied.

const (
	patchBegin  = "*** Begin Patch"
	patchEnd    = "*** End Patch"
	patchAdd    = "*** Add File: "
	patchDelete = "*** Delete File: "
	patchUpdate = "*** Update File: "
	patchMove   = "*** Move to: "
	patchEOF    = "*** End of File"
)

type patchHunk struct {
	anchor   string
	old, new []string
	atEOF    bool
}

type patchOp struct {
	kind   string // add, delete, update
	path   string
	moveTo string
	add    []string
	hunks  []patchHunk
}

// parsePatch reads the whole patch. It is strict about the envelope and the
// file headers, and forgiving where models commonly slip: a missing space on
// an empty context line, a missing "*** End Patch" at the very end.
func parsePatch(text string) ([]patchOp, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	if start >= len(lines) || strings.TrimSpace(lines[start]) != patchBegin {
		return nil, fmt.Errorf("the patch must start with %q", patchBegin)
	}
	lines = lines[start+1:]
	if n := len(lines); n > 0 && strings.TrimSpace(lines[n-1]) == patchEnd {
		lines = lines[:n-1]
	}
	var ops []patchOp
	var cur *patchOp
	var hunk *patchHunk
	flushHunk := func() {
		if cur != nil && hunk != nil && (len(hunk.old) > 0 || len(hunk.new) > 0 || hunk.anchor != "") {
			cur.hunks = append(cur.hunks, *hunk)
		}
		hunk = nil
	}
	flushOp := func() error {
		flushHunk()
		if cur == nil {
			return nil
		}
		if cur.kind == "update" && len(cur.hunks) == 0 && cur.moveTo == "" {
			return fmt.Errorf("%q: an Update File section needs at least one hunk", cur.path)
		}
		ops = append(ops, *cur)
		cur = nil
		return nil
	}
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, patchAdd), strings.HasPrefix(line, patchDelete), strings.HasPrefix(line, patchUpdate):
			if err := flushOp(); err != nil {
				return nil, err
			}
			op := patchOp{}
			switch {
			case strings.HasPrefix(line, patchAdd):
				op.kind, op.path = "add", strings.TrimSpace(line[len(patchAdd):])
			case strings.HasPrefix(line, patchDelete):
				op.kind, op.path = "delete", strings.TrimSpace(line[len(patchDelete):])
			default:
				op.kind, op.path = "update", strings.TrimSpace(line[len(patchUpdate):])
			}
			if op.path == "" {
				return nil, fmt.Errorf("line %d: a file header needs a path", i+2)
			}
			cur = &op
		case cur == nil:
			if strings.TrimSpace(line) == "" {
				continue
			}
			return nil, fmt.Errorf("line %d: expected a file header (*** Add/Delete/Update File:), got %q", i+2, line)
		case cur.kind == "add":
			if !strings.HasPrefix(line, "+") {
				return nil, fmt.Errorf("line %d: every line of an added file starts with +", i+2)
			}
			cur.add = append(cur.add, line[1:])
		case cur.kind == "delete":
			if strings.TrimSpace(line) != "" {
				return nil, fmt.Errorf("line %d: a Delete File section has no body", i+2)
			}
		case strings.HasPrefix(line, patchMove):
			if hunk != nil || len(cur.hunks) > 0 {
				return nil, fmt.Errorf("line %d: *** Move to: goes right after the Update File header", i+2)
			}
			cur.moveTo = strings.TrimSpace(line[len(patchMove):])
		case strings.HasPrefix(line, "@@"):
			flushHunk()
			hunk = &patchHunk{anchor: strings.TrimSpace(strings.TrimPrefix(line, "@@"))}
		case strings.TrimSpace(line) == patchEOF:
			if hunk == nil {
				return nil, fmt.Errorf("line %d: *** End of File outside a hunk", i+2)
			}
			hunk.atEOF = true
		default:
			if hunk == nil {
				hunk = &patchHunk{}
			}
			switch {
			case line == "":
				hunk.old = append(hunk.old, "")
				hunk.new = append(hunk.new, "")
			case line[0] == ' ':
				hunk.old = append(hunk.old, line[1:])
				hunk.new = append(hunk.new, line[1:])
			case line[0] == '-':
				hunk.old = append(hunk.old, line[1:])
			case line[0] == '+':
				hunk.new = append(hunk.new, line[1:])
			default:
				return nil, fmt.Errorf("line %d: a hunk line starts with space, - or +, got %q", i+2, line)
			}
		}
	}
	if err := flushOp(); err != nil {
		return nil, err
	}
	if len(ops) == 0 {
		return nil, fmt.Errorf("the patch changes no files")
	}
	return ops, nil
}

// seekLines finds want in lines at or after from: exactly, then ignoring
// trailing spaces, then ignoring surrounding spaces. -1 when absent.
func seekLines(lines, want []string, from int, atEOF bool) int {
	if len(want) == 0 {
		if atEOF {
			return len(lines)
		}
		return from
	}
	norms := []func(string) string{
		func(s string) string { return s },
		func(s string) string { return strings.TrimRight(s, " \t") },
		strings.TrimSpace,
	}
	for _, norm := range norms {
		first, last := from, len(lines)-len(want)
		if atEOF {
			first = last
		}
		for i := first; i >= 0 && i <= last; i++ {
			ok := true
			for j := range want {
				if norm(lines[i+j]) != norm(want[j]) {
					ok = false
					break
				}
			}
			if ok {
				return i
			}
		}
	}
	return -1
}

// applyHunks returns the new lines, or an error naming the hunk that did not fit.
func applyHunks(path string, lines []string, hunks []patchHunk) ([]string, error) {
	out := append([]string(nil), lines...)
	cursor := 0
	for n, h := range hunks {
		if h.anchor != "" {
			at := seekLines(out, []string{h.anchor}, cursor, false)
			if at < 0 {
				return nil, fmt.Errorf("%q hunk %d: the @@ line %q was not found", path, n+1, h.anchor)
			}
			cursor = at + 1
		}
		var at int
		switch {
		case len(h.old) == 0 && h.anchor == "":
			at = len(out)
		case len(h.old) == 0:
			at = cursor
		default:
			at = seekLines(out, h.old, cursor, h.atEOF)
		}
		if at < 0 {
			return nil, fmt.Errorf("%q hunk %d: its context and - lines were not found in the file. Read the file again and copy them exactly", path, n+1)
		}
		next := append([]string(nil), out[:at]...)
		next = append(next, h.new...)
		next = append(next, out[at+len(h.old):]...)
		out = next
		cursor = at + len(h.new)
	}
	return out, nil
}

type patchWrite struct {
	loc    located
	shown  string
	data   []byte
	remove bool
	action string
	// before is the file's content before the patch, or nil when it did not
	// exist; a failed patch puts it back.
	before []byte
}

// pathKey compares paths the way the file system does: Windows ignores case.
func pathKey(loc located) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(loc.shown)
	}
	return loc.shown
}

func executeApplyPatch(_ context.Context, request Request) (Result, error) {
	var body struct {
		Input         string `json:"input"`
		WorkspaceRoot string `json:"workspace_root"`
		AccessScope   string `json:"access_scope"`
	}
	if err := json.Unmarshal(request.Input, &body); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	ops, err := parsePatch(body.Input)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	bound, err := openBoundFS(body.WorkspaceRoot, body.AccessScope)
	if err != nil {
		return Result{}, err
	}
	defer bound.Close()

	// Plan every file first; nothing is written until all of them apply.
	var plan []patchWrite
	// Each file may appear once: two sections planned from the same original
	// would overwrite each other's change.
	touched := map[string]string{}
	claim := func(loc located, as string) error {
		key := pathKey(loc)
		if prev, ok := touched[key]; ok {
			return fmt.Errorf("%w: %q appears twice in the patch (%s and %s); put all of a file's changes in one section",
				ErrInvalidInput, loc.shown, prev, as)
		}
		touched[key] = as
		return nil
	}
	for _, op := range ops {
		loc, err := bound.locate(op.path)
		if err != nil {
			return Result{}, err
		}
		if err := claim(loc, op.kind); err != nil {
			return Result{}, err
		}
		switch op.kind {
		case "add":
			if _, err := bound.Stat(loc); err == nil {
				return Result{}, fmt.Errorf("%w: %q already exists; use *** Update File: to change it", ErrInvalidInput, op.path)
			}
			text := strings.Join(op.add, "\n")
			if len(op.add) > 0 {
				text += "\n"
			}
			plan = append(plan, patchWrite{loc: loc, shown: loc.shown, data: []byte(text), action: "added"})
		case "delete":
			info, err := bound.Stat(loc)
			if err != nil {
				return Result{}, statError("apply_patch", op.path, bound.rootAbs, err)
			}
			if info.IsDir() {
				return Result{}, fmt.Errorf("%w: %q is a directory", ErrInvalidInput, op.path)
			}
			before, err := bound.ReadFile(loc)
			if err != nil {
				return Result{}, statError("apply_patch", op.path, bound.rootAbs, err)
			}
			if before == nil {
				before = []byte{} // an empty file still existed
			}
			plan = append(plan, patchWrite{loc: loc, shown: loc.shown, remove: true, action: "deleted", before: before})
		case "update":
			data, err := bound.ReadFile(loc)
			if err != nil {
				return Result{}, statError("apply_patch", op.path, bound.rootAbs, err)
			}
			if data == nil {
				data = []byte{} // an empty file still existed
			}
			if !utf8.Valid(data) {
				return Result{}, fmt.Errorf("%w: %q is not UTF-8 text, so a patch cannot be applied", ErrInvalidInput, op.path)
			}
			bom := bytes.HasPrefix(data, utf8BOM)
			payload := data
			if bom {
				payload = data[len(utf8BOM):]
			}
			crlf := bytes.Contains(payload, []byte("\r\n"))
			text := strings.ReplaceAll(string(payload), "\r\n", "\n")
			trailingNL := strings.HasSuffix(text, "\n")
			lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
			if text == "" {
				lines = nil
			}
			next, err := applyHunks(op.path, lines, op.hunks)
			if err != nil {
				return Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
			}
			outText := strings.Join(next, "\n")
			if trailingNL || (text == "" && len(next) > 0) {
				outText += "\n"
			}
			if crlf {
				outText = toCRLF(outText)
			}
			out := []byte(outText)
			if bom {
				out = append(append([]byte(nil), utf8BOM...), out...)
			}
			target, action := loc, "updated"
			if op.moveTo != "" {
				dest, err := bound.locate(op.moveTo)
				if err != nil {
					return Result{}, err
				}
				if _, err := bound.Stat(dest); err == nil {
					return Result{}, fmt.Errorf("%w: cannot move to %q: it already exists", ErrInvalidInput, op.moveTo)
				}
				if err := claim(dest, "move target"); err != nil {
					return Result{}, err
				}
				target, action = dest, "moved from "+loc.shown
				plan = append(plan, patchWrite{loc: loc, shown: loc.shown, remove: true, action: "moved to " + dest.shown, before: data})
				plan = append(plan, patchWrite{loc: target, shown: target.shown, data: out, action: action})
			} else {
				plan = append(plan, patchWrite{loc: target, shown: target.shown, data: out, action: action, before: data})
			}
		}
	}

	// Writes before removals, so a move never loses the file it moves. If a
	// write or removal fails part way, the ones already done are undone, so a
	// failed patch leaves the files as they were and a retry applies cleanly.
	files := make([]map[string]any, 0, len(plan))
	var done []patchWrite
	undo := func(cause error) (Result, error) {
		var notRestored []string
		for i := len(done) - 1; i >= 0; i-- {
			w := done[i]
			var err error
			switch {
			case w.before != nil:
				err = bound.atomicWrite(w.loc, w.before)
			case !w.remove:
				err = bound.Remove(w.loc)
			}
			if err != nil {
				notRestored = append(notRestored, w.shown)
			}
		}
		if len(notRestored) > 0 {
			return Result{}, fmt.Errorf("%w; these files could not be put back and are left changed: %s",
				cause, strings.Join(notRestored, ", "))
		}
		return Result{}, fmt.Errorf("%w (no file was changed)", cause)
	}
	for _, w := range plan {
		if w.remove {
			continue
		}
		if err := bound.MkdirAll(w.loc, "", 0o755); err != nil {
			return undo(fmt.Errorf("%w: could not create parent of %q: %v", ErrInvalidInput, w.shown, err))
		}
		if err := bound.atomicWrite(w.loc, w.data); err != nil {
			return undo(err)
		}
		done = append(done, w)
		files = append(files, map[string]any{"path": w.shown, "action": w.action, "bytes": len(w.data)})
	}
	for _, w := range plan {
		if !w.remove {
			continue
		}
		if err := bound.Remove(w.loc); err != nil {
			return undo(fmt.Errorf("could not remove %q: %w", w.shown, err))
		}
		done = append(done, w)
		files = append(files, map[string]any{"path": w.shown, "action": w.action})
	}
	out, err := json.Marshal(map[string]any{"files": files})
	return Result{Output: out}, err
}
