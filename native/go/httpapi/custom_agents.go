package httpapi

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Custom agents: a markdown file describes a specialist Remedy can hand a job
// to (a reviewer, a test writer). Front matter name:, description:, model:;
// the body is how that agent works. Remedy reads her own folders and the ones
// Claude Code and OpenCode use, so an existing agent library works as it is.
// Later folders win: the project's over the owner's.

type customAgent struct {
	Name        string
	Description string
	Model       string // as written in the file
	Body        string
	Path        string
	Scope       string // "you" or "project"
}

func customAgentDirs(remedyHome, project string) []struct{ dir, scope string } {
	out := []struct{ dir, scope string }{}
	if remedyHome != "" {
		out = append(out, struct{ dir, scope string }{filepath.Join(remedyHome, "agents"), "you"})
	}
	if project != "" {
		for _, rel := range []string{
			filepath.Join(".claude", "agents"),
			filepath.Join(".opencode", "agent"),
			filepath.Join(".opencode", "agents"),
			filepath.Join(".remedy", "agents"),
		} {
			out = append(out, struct{ dir, scope string }{filepath.Join(project, rel), "project"})
		}
	}
	return out
}

func loadCustomAgents(remedyHome, project string) []customAgent {
	byName := map[string]customAgent{}
	for _, d := range customAgentDirs(remedyHome, project) {
		ents, err := os.ReadDir(d.dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
				continue
			}
			p := filepath.Join(d.dir, e.Name())
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			meta, body := agentFrontMatter(string(raw))
			if strings.TrimSpace(body) == "" {
				continue
			}
			name := strings.TrimSpace(meta["name"])
			if name == "" {
				name = strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
			}
			desc := meta["description"]
			if desc == "" {
				desc = firstLineOf(body)
			}
			byName[strings.ToLower(name)] = customAgent{
				Name: name, Description: desc, Model: strings.TrimSpace(meta["model"]),
				Body: strings.TrimSpace(body), Path: p, Scope: d.scope,
			}
		}
	}
	out := make([]customAgent, 0, len(byName))
	for _, a := range byName {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// agentFrontMatter reads simple "key: value" lines from a leading "---" block.
func agentFrontMatter(text string) (map[string]string, string) {
	meta := map[string]string{}
	t := strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), string(rune(0xFEFF)))
	if !strings.HasPrefix(t, "---\n") {
		return meta, t
	}
	end := strings.Index(t[4:], "\n---")
	if end < 0 {
		return meta, t
	}
	for _, line := range strings.Split(t[4:4+end], "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			meta[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return meta, strings.TrimPrefix(t[4+end+4:], "\n")
}

// agentModel splits "provider/model". Claude Code's bare aliases (sonnet,
// opus, inherit) name no provider here, so they come back unapplied with a
// reason instead of silently doing nothing.
func agentModel(raw string) (provider, model, note string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "inherit") {
		return "", "", ""
	}
	if p, m, ok := strings.Cut(raw, "/"); ok && strings.TrimSpace(p) != "" && strings.TrimSpace(m) != "" {
		return strings.TrimSpace(p), strings.TrimSpace(m), ""
	}
	return "", "", "the agent's model \"" + raw + "\" names no provider, so it runs on the usual model (write it as provider/model to choose)"
}

// findAgent picks the agent by name for this project, or explains what exists.
func (s *Server) findAgent(name, project string) (customAgent, error) {
	agents := loadCustomAgents(s.remedyHomeDir(), project)
	for _, a := range agents {
		if strings.EqualFold(a.Name, strings.TrimSpace(name)) {
			return a, nil
		}
	}
	names := make([]string, 0, len(agents))
	for _, a := range agents {
		names = append(names, a.Name)
	}
	if len(names) == 0 {
		return customAgent{}, errors.New("there is no agent called " + name + "; none are set up (add .md files to " +
			filepath.Join(s.remedyHomeDir(), "agents") + " or the project's .remedy/agents)")
	}
	return customAgent{}, errors.New("there is no agent called " + name + "; the agents are: " + strings.Join(names, ", "))
}

// agentTask is the job as the agent's session receives it.
func agentTask(a customAgent, task string) string {
	return "You are working as the owner's \"" + a.Name + "\" agent. How that agent works:\n\n" + a.Body +
		"\n\n## The job\n\n" + strings.TrimSpace(task)
}

// applyAgentToSpec turns a job into the named agent's job: its instructions
// lead the task, and its provider/model, when it names one, is the session's.
// The returned note tells Remedy anything that was not applied.
func (s *Server) applyAgentToSpec(spec *childSpec, name, project string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", nil
	}
	a, err := s.findAgent(name, project)
	if err != nil {
		return "", err
	}
	spec.Task = agentTask(a, spec.Task)
	if strings.TrimSpace(spec.Label) == "" {
		spec.Label = a.Name
	}
	provider, model, note := agentModel(a.Model)
	spec.Provider, spec.Model = provider, model
	out := " Working as the " + a.Name + " agent."
	if note != "" {
		out += " Note: " + note + "."
	}
	return out, nil
}

func toolAgentsList(s *Server, in partnerToolInput) (any, error) {
	project := strings.TrimSpace(in.ProjectPath)
	if project == "" {
		project = s.sessionProjectPath(in.SessionID)
	}
	rows := []map[string]any{}
	for _, a := range loadCustomAgents(s.remedyHomeDir(), project) {
		rows = append(rows, map[string]any{"name": a.Name, "description": a.Description, "model": a.Model, "scope": a.Scope})
	}
	return map[string]any{"agents": rows}, nil
}

// agentsHelp is the /agents answer for the owner.
func (s *Server) agentsHelp(sessionID string) string {
	agents := loadCustomAgents(s.remedyHomeDir(), s.sessionProjectPath(sessionID))
	where := "Add one: a .md file in " + filepath.Join(s.remedyHomeDir(), "agents") +
		" (every project) or the project's .remedy/agents (.claude/agents and .opencode/agent are read too). " +
		"Front matter name:, description:, model: provider/model; the text is how the agent works. " +
		"Ask Remedy to give a job to an agent by name."
	if len(agents) == 0 {
		return "**Your agents**\n  None yet. " + where
	}
	lines := make([]string, 0, len(agents))
	for _, a := range agents {
		line := "  " + a.Name + " — " + a.Description + " (" + a.Scope + ")"
		if a.Model != "" {
			line += " · model " + a.Model
		}
		lines = append(lines, line)
	}
	return "**Your agents**\n" + strings.Join(lines, "\n") + "\n" + where
}
