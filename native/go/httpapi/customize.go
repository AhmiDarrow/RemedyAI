package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/AhmiDarrow/RemedyAI/native/go/connect"
	"github.com/AhmiDarrow/RemedyAI/native/go/mind/prompt"
)

// "Make it yours": every way the owner shapes Remedy that lives in files,
// listed in one place for the Settings section, with a way to start a new
// one from a template. Nothing here edits an existing file.

// GET /api/customize?session_id=
func (s *Server) handleCustomize(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("session_id")
	project := s.sessionProjectPath(sid)
	home := s.remedyHomeDir()

	rules := []map[string]any{}
	for _, f := range prompt.RuleFiles(project, home) {
		_, err := os.Stat(f.Path)
		rules = append(rules, map[string]any{"label": f.Label, "path": f.Path, "scope": f.Scope, "exists": err == nil})
	}
	commands := []map[string]any{}
	for _, c := range loadCustomCommands(home, project) {
		commands = append(commands, map[string]any{"name": c.Name, "description": c.Description, "scope": c.Scope, "path": c.Path})
	}
	agents := []map[string]any{}
	for _, a := range loadCustomAgents(home, project) {
		agents = append(agents, map[string]any{"name": a.Name, "description": a.Description, "model": a.Model, "scope": a.Scope, "path": a.Path})
	}
	hooks := []map[string]any{}
	for _, h := range loadHooks(LoadConfig(s.homeDir)) {
		hooks = append(hooks, map[string]any{"event": h.Event, "match": h.Match, "run": h.Run, "timeout_s": int(h.Timeout.Seconds())})
	}
	folders := map[string]string{
		"commands_you": filepath.Join(home, "commands"),
		"agents_you":   filepath.Join(home, "agents"),
		"config":       filepath.Join(ResolveHomeDir(s.homeDir), "config.toml"),
	}
	if project != "" {
		folders["commands_project"] = filepath.Join(project, ".remedy", "commands")
		folders["agents_project"] = filepath.Join(project, ".remedy", "agents")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"project": project, "rules": rules, "commands": commands, "agents": agents, "hooks": hooks, "folders": folders,
	})
}

var customizeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// POST /api/customize/new {kind: command|agent|rule, scope: you|project, name, session_id}
// creates the file from a short template and returns its path. An existing
// file is never overwritten: its path comes back with "exists" so the owner
// opens what is there.
func (s *Server) handleCustomizeNew(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.Header.Get(connect.ConnectHopHeader)) != "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": "New commands, agents and rules are made at the PC."})
		return
	}
	defer r.Body.Close()
	var req struct {
		Kind      string `json:"kind"`
		Scope     string `json:"scope"`
		Name      string `json:"name"`
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "JSON body required"})
		return
	}
	home := s.remedyHomeDir()
	project := s.sessionProjectPath(req.SessionID)
	base := home
	if req.Scope == "project" {
		if _, err := existingDir(project); project != "" && err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "This chat's project folder is missing (moved or deleted), so nothing was created there."})
			return
		}
		if project == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "This chat has no project folder; pick “for every project” or open a chat in a project."})
			return
		}
		base = filepath.Join(project, ".remedy")
	}
	var path, body string
	switch req.Kind {
	case "command", "agent":
		name := strings.TrimSpace(req.Name)
		if !customizeNameRe.MatchString(name) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "Use letters, digits, - and _ for the name (it is what you type after /)."})
			return
		}
		if req.Kind == "command" {
			path = filepath.Join(base, "commands", name+".md")
			body = "---\ndescription: What /" + name + " does\n---\n" +
				"Write the prompt Remedy should get when you type /" + name + ".\n\n" +
				"What you type after the name goes where $ARGUMENTS is: $ARGUMENTS\n"
		} else {
			path = filepath.Join(base, "agents", name+".md")
			body = "---\nname: " + name + "\ndescription: What this agent is for\n# model: provider/model\n---\n" +
				"Describe how this agent works: what it checks, how it reports, what it never does.\n"
		}
	case "rule":
		path = filepath.Join(home, "AGENTS.md")
		if req.Scope == "project" {
			path = filepath.Join(project, "AGENTS.md")
		}
		body = "# Rules for Remedy\n\nWrite how you want Remedy to work here. She follows this file in full, in every chat.\n"
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "kind is command, agent or rule"})
		return
	}
	if _, err := os.Stat(path); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"path": path, "exists": true})
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	_, werr := f.WriteString(body)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": werr.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "exists": false})
}
