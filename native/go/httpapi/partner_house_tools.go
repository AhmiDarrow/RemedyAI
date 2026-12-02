package httpapi

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/tools"
)

// Remedy's tools for the rest of her house: the local model host and the
// owner's project folders. Every button the owner has for these, she has too.

func partnerHouseToolDefs() []partnerToolDef {
	return []partnerToolDef{
		{
			id:   "local_model.status",
			risk: tools.RiskReadOnly,
			desc: "The local model host (RMB, llama.cpp on this PC): whether it is running and ready, which model file it uses, " +
				"and the model files on the PC that it could use instead (Remedy's models folder and the owner's Downloads).",
			schema: `{"type":"object","properties":{` + partnerBoundProps + `},"additionalProperties":false}`,
			run:    toolLocalModelStatus,
		},
		{
			id:   "local_model.start",
			risk: tools.RiskMutation,
			desc: "Start the local model host with its chosen model. Returns once it is ready or after a few seconds while a big " +
				"model is still loading; local_model.status shows when it is ready.",
			schema: `{"type":"object","properties":{` + partnerBoundProps + `},"additionalProperties":false}`,
			run:    toolLocalModelStart,
		},
		{
			id:     "local_model.stop",
			risk:   tools.RiskMutation,
			desc:   "Stop the local model host and free the memory and graphics card it holds.",
			schema: `{"type":"object","properties":{` + partnerBoundProps + `},"additionalProperties":false}`,
			run:    toolLocalModelStop,
		},
		{
			id:   "local_model.use",
			risk: tools.RiskMutation,
			desc: "Switch the local model host to another model file. target is a full path to a .gguf, or a file name from " +
				"local_model.status. A running host restarts with it.",
			schema: `{"type":"object","required":["target"],"properties":{"target":{"type":"string","minLength":1},` + partnerBoundProps + `},"additionalProperties":false}`,
			run:    toolLocalModelUse,
		},
		{
			id:   "agents.list",
			risk: tools.RiskReadOnly,
			desc: "The owner's own agents (specialists set up as markdown files, theirs and the project's): name, what " +
				"each is for, and its model. Give one a job with sessions.start or children.spawn and agent=<name>.",
			schema:  `{"type":"object","properties":{"project_path":{"type":"string"},` + partnerBoundProps + `},"additionalProperties":false}`,
			run:     toolAgentsList,
			returns: `"agents":` + objectRows,
		},
		{
			id:   "projects.list",
			risk: tools.RiskReadOnly,
			desc: "The owner's project folders as the sidebar shows them, in their order: how many chats each holds, and whether " +
				"the folder is missing on disk (moved or deleted).",
			schema:  `{"type":"object","properties":{` + partnerBoundProps + `},"additionalProperties":false}`,
			run:     toolProjectsList,
			returns: `"projects":` + objectRows,
		},
		{
			id:   "projects.file",
			risk: tools.RiskMutation,
			desc: "File a session under a project folder, or under no project when project_path is empty. target is the session " +
				"id from sessions.list. The folder must already exist; a new folder is the owner's to make.",
			schema: `{"type":"object","required":["target"],"properties":{"target":{"type":"string","minLength":1},` +
				`"project_path":{"type":"string","description":"Absolute folder path, or empty for no project."},` + partnerBoundProps + `},"additionalProperties":false}`,
			run: toolProjectsFile,
		},
	}
}

func toolLocalModelStatus(s *Server, _ partnerToolInput) (any, error) {
	st := s.rmbStatusPayload()
	return map[string]any{
		"running":         st["running"],
		"ready":           st["ready"],
		"loading":         st["loading"],
		"model":           st["model_id"],
		"model_path":      st["model_path"],
		"model_missing":   st["model_missing"],
		"runtime_present": st["runtime_present"],
		"hint":            st["not_ready_hint"],
		"available":       st["discovered_ggufs"],
	}, nil
}

func toolLocalModelStart(s *Server, _ partnerToolInput) (any, error) {
	if s.rmb == nil {
		return nil, errors.New("this build of the runtime runs no local model host")
	}
	// A large model takes minutes; answer after a short wait with "loading".
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	home := ResolveHomeDir(s.homeDir)
	state := mergeRmbState(loadRmbJSON(home))
	state["enabled"], state["user_stopped"] = true, false
	_ = saveRmbJSON(home, state)
	out, err := s.rmb.Start(ctx, home)
	if err != nil {
		return nil, err
	}
	if !anyBoolDef(out["ok"], false) {
		return nil, errors.New(firstNonEmpty(anyString(out["error"]), "the local model did not start"))
	}
	return out, nil
}

func toolLocalModelStop(s *Server, _ partnerToolInput) (any, error) {
	if s.rmb == nil {
		return nil, errors.New("this build of the runtime runs no local model host")
	}
	home := ResolveHomeDir(s.homeDir)
	state := mergeRmbState(loadRmbJSON(home))
	state["user_stopped"] = true
	_ = saveRmbJSON(home, state)
	return s.rmb.Stop(context.Background(), home)
}

func toolLocalModelUse(s *Server, in partnerToolInput) (any, error) {
	home := ResolveHomeDir(s.homeDir)
	target := strings.TrimSpace(in.Target)
	// A bare file name is looked up among the files the host can see.
	if !filepath.IsAbs(target) {
		for _, f := range discoverGGUFs(home) {
			if strings.EqualFold(anyString(f["name"]), target) {
				target = anyString(f["path"])
				break
			}
		}
	}
	path, msg := cleanRmbModelPath(target)
	if msg != "" {
		return nil, errors.New(msg)
	}
	if path == "" {
		return nil, errors.New("name a model file")
	}
	state, err := s.applyRmbSettingsPatch(home, map[string]any{"model_path": path, "enabled": true})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"model_path": path}
	if s.rmb != nil && (s.claims == nil || !s.claims.AnyActive()) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if live, err := s.rmb.ApplyLive(ctx, home, state); err == nil {
			for k, v := range live {
				out[k] = v
			}
		}
	}
	return out, nil
}

func toolProjectsList(s *Server, _ partnerToolInput) (any, error) {
	projectsMu.Lock()
	layout, _ := loadProjectLayout(s.homeDir)
	projectsMu.Unlock()
	counts := map[string]int{}
	known := map[string]string{}
	if s.sessions != nil {
		for offset := 0; ; {
			page, err := s.sessions.List(500, offset)
			if err != nil {
				return nil, err
			}
			for _, sess := range page {
				pp := ""
				if sess.ProjectPath != nil {
					pp = *sess.ProjectPath
				}
				k := projectCountKey(pp)
				counts[k]++
				if _, ok := known[k]; !ok {
					known[k] = pp
				}
			}
			if len(page) < 500 {
				break
			}
			offset += len(page)
		}
	}
	rows := []map[string]any{}
	seen := map[string]bool{}
	add := func(pp string) {
		k := projectCountKey(pp)
		if seen[k] {
			return
		}
		seen[k] = true
		row := map[string]any{"path": pp, "chats": counts[k]}
		if pp != "" {
			_, err := existingDir(pp)
			row["missing"] = err != nil
		}
		rows = append(rows, row)
	}
	for _, p := range layout.Projects {
		add(p.Path)
	}
	for _, pp := range known {
		add(pp)
	}
	return map[string]any{"projects": rows}, nil
}

func projectCountKey(pp string) string {
	if strings.TrimSpace(pp) == "" {
		return ""
	}
	k := filepath.Clean(pp)
	if filepath.Separator == '\\' {
		k = strings.ToLower(k)
	}
	return k
}

func toolProjectsFile(s *Server, in partnerToolInput) (any, error) {
	if s.sessions == nil {
		return nil, errors.New("the session store is not available")
	}
	target := strings.TrimSpace(in.Target)
	var pp *string
	if raw := strings.TrimSpace(in.ProjectPath); raw != "" {
		abs, err := existingDir(raw)
		if err != nil {
			return nil, errors.New("no such folder: " + raw + " (making a new project folder is the owner's call)")
		}
		resolved, err := s.resolveSessionProject(&abs)
		if err != nil {
			return nil, err
		}
		pp = resolved
	}
	updated, missing, err := s.sessions.SetProjectPath([]string{target}, pp)
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 || len(updated) == 0 {
		return nil, errors.New("no session " + target)
	}
	if sess, ok, err := s.sessions.Get(target); err == nil && ok {
		title, count := sess.Title, sess.MessageCount
		s.publishSessionEvent(SessionEvent{Type: "session_updated", SessionID: sess.ID, OriginChannel: sess.OriginChannel, Title: &title, MessageCount: &count})
	}
	return map[string]any{"session_id": target, "project_path": pp}, nil
}
