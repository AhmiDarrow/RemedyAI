package httpapi

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Custom slash commands: a markdown file is a command. Its name is the file
// name (a subfolder adds a "folder:" prefix), its body is the prompt, and
// $ARGUMENTS / $1..$9 take what the owner typed after it. Remedy reads the
// folders other agent tools use too, so a Claude Code or OpenCode command
// library works as it is. Later folders win: the project's over the owner's.

type customCommand struct {
	Name        string // "/review" or "/git:commit"
	Description string
	Body        string
	Path        string
	Scope       string // "you" or "project"
}

func customCommandDirs(remedyHome, project string) []struct{ dir, scope string } {
	out := []struct{ dir, scope string }{}
	if remedyHome != "" {
		out = append(out, struct{ dir, scope string }{filepath.Join(remedyHome, "commands"), "you"})
	}
	if project != "" {
		for _, rel := range []string{
			filepath.Join(".claude", "commands"),
			filepath.Join(".opencode", "command"),
			filepath.Join(".opencode", "commands"),
			filepath.Join(".remedy", "commands"),
		} {
			out = append(out, struct{ dir, scope string }{filepath.Join(project, rel), "project"})
		}
	}
	return out
}

// loadCustomCommands lists every command for this owner and project, by name.
func loadCustomCommands(remedyHome, project string) []customCommand {
	byName := map[string]customCommand{}
	for _, d := range customCommandDirs(remedyHome, project) {
		_ = filepath.WalkDir(d.dir, func(p string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.EqualFold(filepath.Ext(p), ".md") {
				return nil
			}
			rel, err := filepath.Rel(d.dir, p)
			if err != nil {
				return nil
			}
			name := "/" + strings.ReplaceAll(strings.TrimSuffix(filepath.ToSlash(rel), filepath.Ext(rel)), "/", ":")
			raw, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			desc, body := commandFrontMatter(string(raw))
			if strings.TrimSpace(body) == "" {
				return nil
			}
			if desc == "" {
				desc = firstLineOf(body)
			}
			byName[strings.ToLower(name)] = customCommand{Name: name, Description: desc, Body: body, Path: p, Scope: d.scope}
			return nil
		})
	}
	out := make([]customCommand, 0, len(byName))
	for _, c := range byName {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// commandFrontMatter splits an optional "---" block; description: is kept.
func commandFrontMatter(text string) (desc, body string) {
	t := strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), string(rune(0xFEFF)))
	if !strings.HasPrefix(t, "---\n") {
		return "", t
	}
	end := strings.Index(t[4:], "\n---")
	if end < 0 {
		return "", t
	}
	for _, line := range strings.Split(t[4:4+end], "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "description") {
			desc = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return desc, strings.TrimPrefix(t[4+end+4:], "\n")
}

func firstLineOf(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if l := strings.TrimSpace(strings.TrimLeft(line, "# ")); l != "" {
			return truncateRunes(l, 100)
		}
	}
	return ""
}

// commandPlaceholder matches $ARGUMENTS and $1..$9 in a command's own text.
var commandPlaceholder = regexp.MustCompile(`\$(ARGUMENTS|[1-9])`)

// expandCustomCommand fills $ARGUMENTS and $1..$9 from what followed the name,
// in one pass over the command's text: what the owner typed is never scanned
// again, so "$5" in their words stays "$5".
func expandCustomCommand(body, args string) string {
	args = strings.TrimSpace(args)
	fields := strings.Fields(args)
	out := commandPlaceholder.ReplaceAllStringFunc(body, func(m string) string {
		if m == "$ARGUMENTS" {
			return args
		}
		i, _ := strconv.Atoi(m[1:])
		if i <= len(fields) {
			return fields[i-1]
		}
		return ""
	})
	// A command that never says where its input goes still gets it.
	if args != "" && !commandPlaceholder.MatchString(body) {
		out = strings.TrimRight(out, "\n") + "\n\n" + args
	}
	return out
}

// customCommandFor finds the command the text names, if any.
func (s *Server) customCommandFor(sessionID, raw string) (customCommand, string, bool) {
	name, args, _ := strings.Cut(strings.TrimSpace(raw), " ")
	for _, c := range loadCustomCommands(s.remedyHomeDir(), s.sessionProjectPath(sessionID)) {
		if strings.EqualFold(c.Name, name) {
			return c, args, true
		}
	}
	return customCommand{}, "", false
}

// customCommandsHelp is the /help section for the owner's commands, naming any
// file a built-in command hides so it can be renamed.
func (s *Server) customCommandsHelp(sessionID string) string {
	builtin := map[string]bool{}
	for _, c := range allSlashCommands() {
		if n, _ := c["name"].(string); n != "" {
			builtin[strings.ToLower(n)] = true
		}
	}
	var lines []string
	for _, c := range loadCustomCommands(s.remedyHomeDir(), s.sessionProjectPath(sessionID)) {
		if builtin[strings.ToLower(c.Name)] {
			lines = append(lines, "  "+c.Name+" — hidden by the built-in of the same name; rename "+c.Path)
			continue
		}
		lines = append(lines, "  "+c.Name+" — "+c.Description+" ("+c.Scope+")")
	}
	where := "Add your own: a .md file in " + filepath.Join(s.remedyHomeDir(), "commands") +
		" (every project) or the project's .remedy/commands (.claude/commands and .opencode/command are read too). " +
		"The file name is the command; $ARGUMENTS takes what you type after it.\n\n"
	if len(lines) == 0 {
		return "**Your commands**\n  None yet. " + where
	}
	return "**Your commands**\n" + strings.Join(lines, "\n") + "\n" + where
}

// customCommandList is the /api/commands form, with where each comes from.
func (s *Server) customCommandList(sessionID string) []map[string]any {
	builtin := map[string]bool{}
	for _, c := range allSlashCommands() {
		if n, _ := c["name"].(string); n != "" {
			builtin[strings.ToLower(n)] = true
		}
	}
	out := []map[string]any{}
	for _, c := range loadCustomCommands(s.remedyHomeDir(), s.sessionProjectPath(sessionID)) {
		if builtin[strings.ToLower(c.Name)] {
			continue // a built-in keeps its name; /help names the file so it can be renamed
		}
		out = append(out, map[string]any{
			"name": c.Name, "description": c.Description, "aliases": []string{}, "arguments": nil,
			"custom": true, "scope": c.Scope, "path": c.Path,
		})
	}
	return out
}
