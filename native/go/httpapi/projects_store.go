package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/AhmiDarrow/RemedyAI/native/go/connect"
	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

// The owner's project layout: which project folders exist in the sidebar
// (including ones with no chat yet), which are collapsed, and the manual order
// of projects and of chats inside each. Held here so the desktop, the web UI
// and the phone show one layout; each client only caches it.
type projectEntry struct {
	// Path is the folder; empty means the "No project" group.
	Path      string `json:"path"`
	Collapsed bool   `json:"collapsed"`
}

type projectLayout struct {
	Projects     []projectEntry      `json:"projects"`
	ProjectOrder []string            `json:"project_order"`
	SessionOrder map[string][]string `json:"session_order"`
}

var projectsMu sync.Mutex

func projectsPath(home string) string {
	return filepath.Join(ResolveHomeDir(home), "projects.json")
}

func loadProjectLayout(home string) (projectLayout, bool) {
	raw, err := os.ReadFile(projectsPath(home))
	if err != nil {
		return projectLayout{SessionOrder: map[string][]string{}}, false
	}
	var out projectLayout
	if json.Unmarshal(raw, &out) != nil {
		return projectLayout{SessionOrder: map[string][]string{}}, false
	}
	if out.SessionOrder == nil {
		out.SessionOrder = map[string][]string{}
	}
	return out, true
}

func saveProjectLayout(home string, l projectLayout) error {
	raw, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return secret.WriteFileAtomic(projectsPath(home), append(raw, '\n'), 0o600)
}

// GET /api/projects: the layout, plus "stored" (false until a client saved one,
// so a client can hand over what it kept before) and which folders are gone.
func (s *Server) handleGetProjects(w http.ResponseWriter, _ *http.Request) {
	projectsMu.Lock()
	l, stored := loadProjectLayout(s.homeDir)
	projectsMu.Unlock()
	missing := []string{}
	for _, p := range l.Projects {
		if p.Path == "" {
			continue
		}
		if _, err := existingDir(p.Path); err != nil {
			missing = append(missing, p.Path)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"projects":      l.Projects,
		"project_order": l.ProjectOrder,
		"session_order": l.SessionOrder,
		"stored":        stored,
		"missing":       missing,
	})
}

// PUT /api/projects replaces the layout. Paths are resolved like a session's
// project (absolute, ~ expanded, protected folders refused) but never created:
// adding a project names a folder, it does not make one. From the phone, a
// folder the PC does not already know is refused, as for sessions.
func (s *Server) handlePutProjects(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var in projectLayout
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "JSON body required"})
		return
	}
	fromPhone := strings.TrimSpace(r.Header.Get(connect.ConnectHopHeader)) != ""
	projectsMu.Lock()
	defer projectsMu.Unlock()
	old, _ := loadProjectLayout(s.homeDir)
	out := projectLayout{ProjectOrder: in.ProjectOrder, SessionOrder: in.SessionOrder}
	if out.SessionOrder == nil {
		out.SessionOrder = map[string][]string{}
	}
	if out.ProjectOrder == nil {
		out.ProjectOrder = []string{}
	}
	seen := map[string]bool{}
	for _, p := range in.Projects {
		path := strings.TrimSpace(p.Path)
		if path != "" && !isUnsetProjectPath(path) {
			abs, err := resolveAbsPath(path)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
				return
			}
			if isProtectedSecretPath(abs, s.remedyHomeDir()) || hasBlockedSearchPart(abs) {
				writeJSON(w, http.StatusBadRequest, map[string]string{
					"detail": "Project path is not allowed: " + abs + ". Pick a user folder, not an OS or program directory.",
				})
				return
			}
			if fromPhone && !layoutHasPath(old, abs) {
				if known, err := s.sessions.HasProjectPath(abs); err != nil || !known {
					writeJSON(w, http.StatusForbidden, map[string]string{"detail": phoneProjectFolderDetail})
					return
				}
			}
			path = abs
		} else {
			path = ""
		}
		key := filepath.Clean(path)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out.Projects = append(out.Projects, projectEntry{Path: path, Collapsed: p.Collapsed})
	}
	if out.Projects == nil {
		out.Projects = []projectEntry{}
	}
	if err := saveProjectLayout(s.homeDir, out); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	// Every other window re-reads the layout.
	s.publishSessionEvent(SessionEvent{Type: "projects_updated"})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "projects": out.Projects})
}

func layoutHasPath(l projectLayout, path string) bool {
	for _, p := range l.Projects {
		if p.Path != "" && sameProjectPath(p.Path, path) {
			return true
		}
	}
	return false
}
