package prompt

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The owner's own rules, read in full: their global ones, then the project's.
// Every agent tool keeps its rules in its own file, so Remedy reads all of
// them: a project set up for Claude Code, Codex, Gemini, Cursor or Copilot
// works with Remedy as it is, nothing to rewrite.
var projectRuleFiles = []string{
	"REMEDY.md",
	"AGENTS.md",
	"CLAUDE.md",
	"GEMINI.md",
	filepath.Join(".github", "copilot-instructions.md"),
	".cursorrules",
}

// instructionsBudget keeps the rules from crowding out the conversation.
// A file past it is named with its path so Remedy reads it with file_read.
const instructionsBudget = 48_000

type ruleFile struct {
	label string
	path  string
}

// RuleFile is one place Remedy reads the owner's rules from.
type RuleFile struct {
	Label string
	Path  string
	Scope string // "you" or "project"
}

// RuleFiles lists every rule file Remedy reads, in order, whether or not it
// exists yet: the Settings list and the prompt use this one list.
func RuleFiles(projectDir, remedyHome string) []RuleFile {
	home, _ := os.UserHomeDir()
	var out []RuleFile
	if remedyHome = pyStrip(remedyHome); remedyHome != "" {
		global := filepath.Join(remedyHome, "AGENTS.md")
		out = append(out, RuleFile{"Your rules for every project (" + global + ")", global, "you"})
	}
	if root := pyStrip(projectDir); root != "" {
		root = resolvePath(root, home)
		if fi, err := os.Stat(root); err == nil && fi.IsDir() {
			for _, name := range projectRuleFiles {
				out = append(out, RuleFile{name, filepath.Join(root, name), "project"})
			}
			for _, f := range cursorRuleFiles(root) {
				out = append(out, RuleFile{f.label, f.path, "project"})
			}
		}
	}
	return out
}

// instructionsBlock is the "## Your rules" context block, or "".
func instructionsBlock(projectDir, remedyHome string) string {
	var files []ruleFile
	for _, f := range RuleFiles(projectDir, remedyHome) {
		files = append(files, ruleFile{f.Label, f.Path})
	}
	var parts []string
	used := 0
	for _, f := range files {
		if !isFile(f.path) {
			continue
		}
		text, ok := readReplace(f.path)
		if !ok {
			continue
		}
		text = pyStrip(stripFrontMatter(text))
		if text == "" {
			continue
		}
		if used+len(text) > instructionsBudget {
			parts = append(parts, "### "+f.label+"\n(too long to include, "+strconv.Itoa(len(text))+
				" characters: read it with file_read at "+f.path+" before working here)")
			continue
		}
		used += len(text)
		parts = append(parts, "### "+f.label+"\n"+text)
	}
	if len(parts) == 0 {
		return ""
	}
	return "## Your rules\nThe owner's own instructions. Follow them: they come before your defaults, and the " +
		"project's rules come before the global ones when they disagree.\n\n" + strings.Join(parts, "\n\n")
}

// cursorRuleFiles lists .cursor/rules/*.mdc (and .md), by name.
func cursorRuleFiles(root string) []ruleFile {
	dir := filepath.Join(root, ".cursor", "rules")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		n := strings.ToLower(e.Name())
		if !e.IsDir() && (strings.HasSuffix(n, ".mdc") || strings.HasSuffix(n, ".md")) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	out := make([]ruleFile, 0, len(names))
	for _, n := range names {
		out = append(out, ruleFile{filepath.ToSlash(filepath.Join(".cursor", "rules", n)), filepath.Join(dir, n)})
	}
	return out
}

// stripFrontMatter drops a leading "---" YAML block (Cursor .mdc metadata).
func stripFrontMatter(text string) string {
	// Windows editors save CRLF: normalise first, or the header leaks into the prompt.
	t := strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), string(rune(0xFEFF)))
	if !strings.HasPrefix(t, "---\n") {
		return t
	}
	if end := strings.Index(t[4:], "\n---"); end >= 0 {
		rest := t[4+end+4:]
		return strings.TrimPrefix(rest, "\n")
	}
	return text
}
