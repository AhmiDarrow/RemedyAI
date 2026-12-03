package learn

import (
	"regexp"
	"strings"
)

// Python's \s is Unicode-aware; this is the same set for Go's RE2.
const ws = `\s\x0b\x1c-\x1f\x85\p{Z}`

var (
	reWinPath   = regexp.MustCompile(`[A-Za-z]:\\[^` + ws + `]+`)
	reUnixPath  = regexp.MustCompile(`/[^` + ws + `]+`)
	reVault     = regexp.MustCompile(`\{\{[` + ws + `]*vault:[^}]+\}\}`)
	reAuth      = regexp.MustCompile(`(?i)(?:authorization[` + ws + `]*[:=][` + ws + `]*)?bearer[` + ws + `]+[^` + ws + `]+`)
	reSecretish = regexp.MustCompile(`(?i)['"]?(api[_-]?key|secret|token|password|passwd|bearer|authorization)['"]?[` + ws + `]*[:=][` + ws + `]*['"]?[^` + ws + `]+`)
	reRedacted  = regexp.MustCompile(`(?i)(?:api[_-]?key|secret|token|password|passwd|bearer|authorization)=\[redacted\]`)
	reSpaces    = regexp.MustCompile(`[` + ws + `]+`)

	// partner_memory._SECRET_RE (py 183-199) without its lookbehind branches.
	reSecret = regexp.MustCompile(`(?i)(?:` +
		`api[_-]?key[` + ws + `]*(?:[:=]|\bis\b)[` + ws + `]*[^` + ws + `]+|secret[_-]?key[` + ws + `]*(?:[:=]|\bis\b)[` + ws + `]*[^` + ws + `]+|` +
		`secret[_-]?access[_-]?key[` + ws + `]*[:=][` + ws + `]*[^` + ws + `]+` +
		`|password[` + ws + `]*(?:[:=]|\bis\b)[` + ws + `]*[^` + ws + `]+|passwd[` + ws + `]*(?:[:=]|\bis\b)[` + ws + `]*[^` + ws + `]+|bearer[` + ws + `]+[a-z0-9\-._~+/]+=*` +
		`|gh[pousr]_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}` +
		`|hf_[a-z0-9]{20,}` +
		`|AIza[a-z0-9_-]{30,}` +
		`|AKIA[a-z0-9]{16}|ASIA[a-z0-9]{16}` +
		`|sk_live_[a-z0-9]{20,}|rk_live_[a-z0-9]{20,}` +
		`|SG\.[a-z0-9_-]{20,}` +
		`|-----begin (?:rsa |ec |dsa |openssh )?private key-----` +
		`|authorization:[` + ws + `]*bearer)`)
	// The branches Python guards with (?<![a-z0-9]); RE2 has no lookbehind.
	reSecretBounded = regexp.MustCompile(`(?i)^(?:sk-[a-z0-9_-]{10,}|xai-[a-z0-9_-]{10,}|glpat-[a-z0-9_-]{10,}|xox[abposr]-[a-z0-9-]{10,}|xapp-[a-z0-9-]{10,})`)
	reLongToken     = regexp.MustCompile(`[A-Za-z0-9_\-+/=]{40,}`)
	reWord          = regexp.MustCompile(`(?i)[a-z]{4,}`)
)

func isAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// looksLikeSecret is partner_memory.looks_like_secret (py 216-226).
func looksLikeSecret(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if reSecret.MatchString(text) {
		return true
	}
	for i := 0; i < len(text); i++ {
		if i > 0 && isAlnum(text[i-1]) {
			continue
		}
		if reSecretBounded.MatchString(text[i:]) {
			return true
		}
	}
	for _, tok := range reLongToken.FindAllString(text, -1) {
		if !reWord.MatchString(tok) {
			return true
		}
	}
	return false
}

// sanitizeTitleLine is agent_learn._sanitize_title_line (py 53-69).
func sanitizeTitleLine(message string) string {
	line := strings.SplitN(strings.TrimSpace(message), "\n", 2)[0]
	line = reWinPath.ReplaceAllString(line, "")
	line = reUnixPath.ReplaceAllString(line, "")
	line = reVault.ReplaceAllString(line, "")
	line = reAuth.ReplaceAllString(line, "")
	line = reSecretish.ReplaceAllString(line, "")
	line = strings.Trim(reSpaces.ReplaceAllString(line, " "), " -_.,")
	if looksLikeSecret(line) {
		return ""
	}
	return rcut(line, 60)
}

const omitted = "Owner task (secrets omitted)."

// safeLearnDescription is agent_learn.safe_learn_description (py 72-87).
func safeLearnDescription(message string) string {
	text := reVault.ReplaceAllString(message, "{{vault}}")
	text = reAuth.ReplaceAllString(text, "Bearer [redacted]")
	text = reSecretish.ReplaceAllString(text, "${1}=[redacted]")
	probe := reRedacted.ReplaceAllString(text, "")
	probe = strings.ReplaceAll(probe, "Bearer [redacted]", "")
	probe = strings.ReplaceAll(probe, "{{vault}}", "")
	if looksLikeSecret(probe) {
		return omitted
	}
	return rcut(text, 400)
}

// generalWords say to work, or how, but not on what: "proceed with next phase",
// "ship it once done", "make sure we are properly fixing any issues".
var generalWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`a about across add after again all along also am an and any are as at back be been before best
		better both but by can check checking come could did do does doing done each else even every everything find
		finish finished first fix fixed fixing for from get go going gain good great had handoff has have help here high
		how i if in into is issue issues it its just keep later less let lets like little look looking make making me
		more most much must my need needed needs new next no not now of off ok okay on once one only open operational
		or other our out over part pass phase pick please possible proceed proper properly ready remaining repo report
		rest review right run save see session ship should so some something start still stop stuff sure task tasks
		test tests than thanks that the their them then there these they thing things this those through time to too
		try under until up update us use very wait want was way we well were what when where which while who why will
		with work working would yes yet you your yourself continue`) {
		m[w] = true
	}
	return m
}()

var reTitleWord = regexp.MustCompile(`[\p{L}][\p{L}\p{N}_-]+`)

// GeneralWord reports a word that says to work, or how, but not on what.
func GeneralWord(w string) bool { return generalWords[w] }

// NamesATask reports whether a request says what it is about. A skill learned
// from one that does not would come back for any other "go on", with whatever
// was done that day as its steps.
func NamesATask(title string) bool {
	seen := map[string]bool{}
	for _, w := range reTitleWord.FindAllString(strings.ToLower(title), -1) {
		if !generalWords[w] {
			seen[w] = true
		}
	}
	return len(seen) >= 2
}

var toolVerb = map[string]string{
	"file_write": "write", "file_edit": "edit", "file_edit_batch": "edit", "apply_patch": "edit",
	"bash_exec": "shell", "host_run": "host", "job_run": "verify", "repo_search": "search",
	"file_read": "read", "list_dir": "browse", "computer_click": "click", "computer_type": "type",
}

var reAlnumStrip = regexp.MustCompile(`[^A-Za-z0-9]`)

// skillTitle is agent_learn._skill_title_from_steps (py 90-109).
func skillTitle(message string, steps []nstep) string {
	line := sanitizeTitleLine(message)
	if len(reAlnumStrip.ReplaceAllString(line, "")) >= 4 {
		return line
	}
	var verbs []string
	for _, s := range steps {
		if metaTools[s.tool] || s.tool == "" {
			continue
		}
		if v := toolVerb[s.tool]; v != "" {
			verbs = appendOnce(verbs, v)
		}
		if len(verbs) >= 2 {
			break
		}
	}
	if len(verbs) > 0 {
		return rcut(strings.Join(verbs, "-"), 60)
	}
	return "session-task"
}
