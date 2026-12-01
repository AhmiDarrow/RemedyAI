package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/tools"
)

// The project's working changes, for the Changes view: what git sees as
// changed in the chat's project folder, and the diff of one file. git runs
// through the runtime's own authorized process path (shell.exec), like every
// other process the runtime starts.

type gitChange struct {
	Path   string `json:"path"`
	Status string `json:"status"` // two-letter porcelain code, e.g. " M", "A ", "??"
	Label  string `json:"label"`  // modified, added, deleted, renamed, new file
}

// runGit runs git -C root with args and returns stdout, or the reason it failed.
func (s *Server) runGit(ctx context.Context, root string, args ...string) (string, error) {
	reg := s.toolRegistry()
	if reg == nil {
		return "", errors.New("this runtime has no process tools")
	}
	desc, err := reg.Latest("shell.exec")
	if err != nil {
		return "", err
	}
	argv := append([]string{"git", "-C", root}, args...)
	raw, _ := json.Marshal(map[string]any{"argv": argv, "cwd": root, "timeout_ms": 30_000})
	res, err := reg.Execute(ctx, tools.Request{
		ToolID: desc.ID, Version: desc.Version, Input: raw, CapabilityToken: RuntimeCapabilityToken(desc),
	})
	if err != nil {
		return "", err
	}
	var out struct {
		ExitCode int    `json:"exit_code"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
	}
	if err := json.Unmarshal(res.Output, &out); err != nil {
		return "", err
	}
	if out.ExitCode != 0 {
		msg := strings.TrimSpace(out.Stderr)
		if msg == "" {
			msg = "git exited " + itoa64(int64(out.ExitCode))
		}
		return out.Stdout, errors.New(msg)
	}
	return out.Stdout, nil
}

func gitLabel(code string) string {
	switch {
	case code == "??":
		return "new file"
	case strings.Contains(code, "R"):
		return "renamed"
	case strings.Contains(code, "D"):
		return "deleted"
	case strings.Contains(code, "A"):
		return "added"
	case strings.Contains(code, "U"):
		return "conflict"
	default:
		return "modified"
	}
}

// parseGitStatus reads `git status --porcelain=v1 -b -z`.
func parseGitStatus(out string) (branch string, changes []gitChange) {
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if len(p) < 3 {
			continue
		}
		if strings.HasPrefix(p, "## ") {
			branch = strings.TrimPrefix(p, "## ")
			continue
		}
		code, path := p[:2], p[3:]
		if strings.Contains(code, "R") || strings.Contains(code, "C") {
			i++ // -z puts the original name of a rename in the next field
		}
		changes = append(changes, gitChange{Path: path, Status: code, Label: gitLabel(code)})
	}
	return branch, changes
}

// GET /api/git/status?session_id=
func (s *Server) handleGitStatus(w http.ResponseWriter, r *http.Request) {
	root, source := s.resolveFilesBase(r.URL.Query().Get("session_id"))
	if strings.HasSuffix(source, "_missing") || root == "" {
		writeJSON(w, http.StatusOK, map[string]any{"repo": false, "root": root, "detail": "The project folder is missing."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	top, err := s.runGit(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"repo": false, "root": root, "detail": "This folder is not a git repository."})
		return
	}
	out, err := s.runGit(ctx, root, "status", "--porcelain=v1", "-b", "-z", "--untracked-files=all")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"repo": true, "root": root, "error": err.Error()})
		return
	}
	branch, changes := parseGitStatus(out)
	if changes == nil {
		changes = []gitChange{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repo": true, "root": filepath.Clean(strings.TrimSpace(top)), "branch": branch, "changes": changes,
	})
}

// GET /api/git/diff?session_id=&path= : the file's change against HEAD (a new
// file shows whole, as added).
func (s *Server) handleGitDiff(w http.ResponseWriter, r *http.Request) {
	root, _ := s.resolveFilesBase(r.URL.Query().Get("session_id"))
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" || filepath.IsAbs(rel) || strings.Contains(filepath.ToSlash(rel), "../") || strings.HasPrefix(rel, "..") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "path must be a file inside the project"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	top, err := s.runGit(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "This folder is not a git repository."})
		return
	}
	top = filepath.Clean(strings.TrimSpace(top))
	// Only a file git lists as changed is diffed: that is all the Changes view
	// asks for, and it keeps every other path (a drive-rooted or drive-relative
	// Windows path, a file outside the repository) out of reach.
	if !pathUnder(filepath.Join(top, rel), top) || filepath.VolumeName(rel) != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "path must be a file inside the project"})
		return
	}
	status, err := s.runGit(ctx, top, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"path": rel, "diff": "", "error": err.Error()})
		return
	}
	_, changes := parseGitStatus(status)
	listed := false
	for _, c := range changes {
		if filepath.ToSlash(c.Path) == filepath.ToSlash(rel) {
			listed = true
			break
		}
	}
	if !listed {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "that file has no changes git knows about"})
		return
	}
	diff, err := s.runGit(ctx, top, "diff", "HEAD", "--no-color", "--", rel)
	if err != nil && diff == "" {
		// No HEAD yet (a fresh repository): compare against the index instead.
		diff, err = s.runGit(ctx, top, "diff", "--no-color", "--", rel)
	}
	if strings.TrimSpace(diff) == "" {
		// Untracked: git diff --no-index exits 1 when the files differ, which
		// is the expected case here, so its output is the answer.
		nullDev := "/dev/null"
		if filepath.Separator == '\\' {
			nullDev = "NUL"
		}
		diff, _ = s.runGit(ctx, top, "diff", "--no-color", "--no-index", "--", nullDev, rel)
		err = nil
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"path": rel, "diff": diff, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": rel, "diff": diff})
}
