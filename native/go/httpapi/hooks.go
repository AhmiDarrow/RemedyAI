package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/tools"
)

// Hooks: the owner's own commands around Remedy's tool calls, set in
// config.toml:
//
//	[[hooks]]
//	event = "after_tool"          # or "before_tool"
//	match = "workspace.write*"    # tool id pattern; "*" or empty = every tool
//	run = "gofmt -w \"$REMEDY_TOOL_PATH\""
//	timeout_s = 60                # optional, default 60
//
// A hook runs through the same command tool as Remedy's own commands (bash:
// the host shell, Git Bash on Windows when installed), in the project folder, with the call in its environment: REMEDY_HOOK_EVENT,
// REMEDY_TOOL, REMEDY_TOOL_PATH (the call's "path", when it has one),
// REMEDY_PROJECT, REMEDY_SESSION, and REMEDY_TOOL_INPUT_FILE /
// REMEDY_TOOL_OUTPUT_FILE (after_tool): private temp files holding the call's
// JSON input and its result, since a large file write would not fit in an
// environment variable. A before_tool hook that exits 2 stops the call, and what it
// printed is the reason Remedy reads. An after_tool hook's output is added to
// the result Remedy reads; exit 2 marks the call failed. Any other exit code
// is reported to Remedy and does not stop anything.

type ownerHook struct {
	Event   string
	Match   string
	Run     string
	Timeout time.Duration
}

func loadHooks(cfg ConfigMap) []ownerHook {
	var rows []map[string]any
	switch v := cfg["hooks"].(type) {
	case []map[string]any:
		rows = v
	case []any:
		for _, r := range v {
			if m, ok := r.(map[string]any); ok {
				rows = append(rows, m)
			}
		}
	}
	out := make([]ownerHook, 0, len(rows))
	for _, r := range rows {
		h := ownerHook{
			Event: strings.ToLower(strings.TrimSpace(anyString(r["event"]))),
			Match: strings.TrimSpace(anyString(r["match"])),
			Run:   strings.TrimSpace(anyString(r["run"])),
		}
		secs := anyInt(r["timeout_s"], 60)
		if secs <= 0 {
			secs = 60
		}
		h.Timeout = time.Duration(secs) * time.Second
		if h.Run == "" || (h.Event != "before_tool" && h.Event != "after_tool") {
			continue
		}
		out = append(out, h)
	}
	return out
}

func (h ownerHook) matches(tool string) bool {
	if h.Match == "" || h.Match == "*" {
		return true
	}
	ok, err := path.Match(h.Match, tool)
	return err == nil && ok
}

// hookedTools runs the owner's hooks around every call it forwards.
type hookedTools struct {
	inner    cognition.ToolExecutor
	registry *tools.Registry
	hooks    []ownerHook
	home     string
	project  string
	session  string
}

func (t *hookedTools) Execute(ctx context.Context, call cognition.ToolCall) cognition.ToolResult {
	hooks := t.hooks
	var notes []string
	for _, h := range hooks {
		if h.Event != "before_tool" || !h.matches(call.Name) {
			continue
		}
		code, text := t.run(ctx, h, call, nil)
		switch {
		case code == 2:
			reason := strings.TrimSpace(text)
			if reason == "" {
				reason = "a before_tool hook said no"
			}
			return cognition.ToolResult{ID: call.ID, Name: call.Name, Err: "Stopped by the owner's hook: " + reason}
		case code != 0:
			notes = append(notes, "before_tool hook exited "+itoa64(int64(code))+": "+strings.TrimSpace(text))
		}
	}
	res := t.inner.Execute(ctx, call)
	for _, h := range hooks {
		if h.Event != "after_tool" || !h.matches(call.Name) {
			continue
		}
		code, text := t.run(ctx, h, call, res.Output)
		if text = strings.TrimSpace(text); text != "" {
			notes = append(notes, "after_tool hook: "+text)
		}
		if code == 2 {
			res.IsError = true
		} else if code != 0 {
			notes = append(notes, "after_tool hook exited "+itoa64(int64(code)))
		}
	}
	if len(notes) > 0 {
		res.Output = append(res.Output, []byte("\n\n[owner hooks]\n"+strings.Join(notes, "\n"))...)
	}
	return res
}

// run starts one hook through shell.exec and returns its exit code and output.
// A hook that cannot start reports -1 with the reason.
func (t *hookedTools) run(ctx context.Context, h ownerHook, call cognition.ToolCall, output []byte) (int, string) {
	// The command line goes to the host shell as written: quoting and $VARS
	// behave as in Remedy's own commands on every OS.
	desc, err := t.registry.Latest("bash")
	if err != nil {
		return -1, "hooks need the command tool: " + err.Error()
	}
	env := map[string]string{
		"REMEDY_HOOK_EVENT": h.Event,
		"REMEDY_TOOL":       call.Name,
		"REMEDY_PROJECT":    t.project,
		"REMEDY_SESSION":    t.session,
	}
	tmpDir := filepath.Join(ResolveHomeDir(t.home), "tmp", "hooks")
	_ = os.MkdirAll(tmpDir, 0o700)
	writeTemp := func(key string, data []byte) {
		f, err := os.CreateTemp(tmpDir, "hook-*.json")
		if err != nil {
			return
		}
		_, werr := f.Write(data)
		_ = f.Close()
		if werr != nil {
			_ = os.Remove(f.Name())
			return
		}
		env[key] = f.Name()
	}
	writeTemp("REMEDY_TOOL_INPUT_FILE", call.Input)
	if output != nil {
		writeTemp("REMEDY_TOOL_OUTPUT_FILE", output)
	}
	defer func() {
		for _, k := range []string{"REMEDY_TOOL_INPUT_FILE", "REMEDY_TOOL_OUTPUT_FILE"} {
			if p := env[k]; p != "" {
				_ = os.Remove(p)
			}
		}
	}()
	var in map[string]any
	if json.Unmarshal(call.Input, &in) == nil {
		if p := strings.TrimSpace(anyString(in["path"])); p != "" {
			env["REMEDY_TOOL_PATH"] = p
		}
	}
	body := map[string]any{"command": h.Run, "env": env, "timeout_ms": int(h.Timeout / time.Millisecond)}
	if t.project != "" {
		body["cwd"] = t.project
	}
	raw, _ := json.Marshal(body)
	hctx, cancel := context.WithTimeout(ctx, h.Timeout+5*time.Second)
	defer cancel()
	res, err := t.registry.Execute(hctx, tools.Request{
		ToolID: desc.ID, Version: desc.Version, Input: raw, CapabilityToken: RuntimeCapabilityToken(desc),
	})
	if err != nil {
		return -1, "hook did not run: " + err.Error()
	}
	var out struct {
		ExitCode int    `json:"exit_code"`
		TimedOut bool   `json:"timed_out"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
	}
	_ = json.Unmarshal(res.Output, &out)
	text := strings.TrimSpace(out.Stdout + "\n" + out.Stderr)
	if out.TimedOut {
		return -1, "hook timed out after " + h.Timeout.String() + ": " + text
	}
	return out.ExitCode, text
}
