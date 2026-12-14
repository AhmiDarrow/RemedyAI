package prompt

import (
	"regexp"
	"strconv"
	"strings"
)

// The native prompt. Assemble (assemble.go) reproduces the Python worker's
// single system string so its section builders can be checked against
// recorded output. AssembleNative is what the runtime sends. It uses the same
// builders and lays them out for how providers cache a request (tools, then
// system, then messages, matched by prefix):
//
//   - System holds only what stays the same for a session: identity, rules,
//     approvals, mode. A provider caches it once and reads it back cheaply.
//   - Context holds what changes turn to turn: her state, the workspace
//     listing, memory, the plan. The runtime places it just before the
//     owner's message, so earlier turns stay a stable, cacheable prefix.
//
// Sections that only restated another section, or whose data nothing in the
// Go runtime writes, are not built (see docs/WORKER_REVIEW.md).

// Sources is the runtime-owned data the prompt reads. Every method returns a
// finished block, or "" when there is nothing to show.
type Sources interface {
	// MemoryBlock is the owner's durable facts ranked for query, followed by
	// anything else the message recalls.
	MemoryBlock(query, projectPath string) string
	// ActivePlan is the session's open task plan.
	ActivePlan(sessionID string) string
	// Todos is the session's checklist while any item is open.
	Todos(sessionID string) string
}

// Native is one turn's prompt in the runtime's layout.
type Native struct {
	// System is the stable system prompt.
	System string
	// Context is this turn's context, or "" when there is none (a local
	// model's slim system carries everything).
	Context string
	// Goal is the owner's message.
	Goal string
	// Sections are the pieces of System, then of Context, for tests and
	// diagnostics. Context sections follow the one named ContextMarker.
	Sections []Section
	// NoTools is true when the system tells the model to answer without
	// tools (a local model's small talk), so the runtime sends none: their
	// definitions would cost more than the whole prompt.
	NoTools bool
}

// How much of the skills catalog a working turn lists. skill.search ranks
// the rest on demand.
const (
	nativeSkillsListed = 12
	nativeSkillDescMax = 100
)

// ContextMarker names the section that opens Context.
const ContextMarker = "turn_marker"

// contextHeader opens the per-turn note. It says what the note is, because a
// model reads it in the conversation, not in the system prompt.
const contextHeader = "[Turn context — from Remedy's runtime, not from the owner. " +
	"Current as of this message; it replaces any earlier turn context.]"

// AssembleNative builds the prompt for one turn.
func AssembleNative(env Env, input map[string]any) (Native, error) {
	in := parseAssembleInput(input)
	t, err := newTurn(env, in)
	if err != nil {
		return Native{}, err
	}
	// The owner's Chat switch, not a guess from the wording, decides whether
	// the working rules are present: a guess would change the system prompt
	// from message to message and defeat the cache.
	chat := in.ChatMode
	msg := coerceText(in.Message)

	var sys, ctx []Section
	add := func(dst *[]Section, name, text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		sep := ""
		if len(*dst) > 0 {
			sep = "\n\n"
		}
		*dst = append(*dst, Section{Name: name, Sep: sep, Text: text})
	}

	add(&sys, "system_prompt", buildSystemPromptWithUpdates(t.id, true, nativeWorkUpdatesLine(t.id.WorkUpdates)))
	add(&sys, "runtime_info", runtimeInfo(t.bind, maxReactSteps))
	// Voice, language, honesty and asking are in the system prompt above;
	// this adds only what it does not already say.
	add(&sys, "partner_communication", "Pick up from what the person just said. Answer their direct question first. "+
		"If corrected, say briefly what you’ll change and follow through. "+
		"Finish with the outcome and any real limitation. Skip stock greetings, repeated summaries, and promises you can’t verify.")
	if !chat && !t.planMode && !in.Outside {
		add(&sys, "personal_assistance", personalAssistanceRules)
	}
	add(&sys, "isolation", isolationLine(in.SessionID, t.proj.Active))
	// The soul / muscle contract is not added: the identity preamble already
	// says she is one being whose models come and go, and runtime_info names
	// the current model.
	soulOn := soulFieldEnabled(env.Config)
	if !chat {
		add(&sys, "builder", builderAddendum(t.muscle))
	}
	for _, s := range t.ruleSections(chat) {
		add(&sys, s.Name, s.Text)
	}
	switch {
	case t.planMode:
		add(&sys, "plan_mode_addendum", planModeAddendum)
	case chat:
	case t.muscle.tier >= 3:
		add(&sys, "frontier_build_addendum", frontierBuildAddendum)
	default:
		add(&sys, "build_mode_addendum", buildModeAddendum)
	}

	add(&ctx, ContextMarker, contextHeader)
	// What Remedy knows about the owner goes only into the owner's own turns.
	if soulOn && !in.Outside {
		req := t.soulRequest()
		req.contract = false
		req.offers = true
		req.workThreads = !chat
		req.lean = true
		if s, err := soulBlock(env, req); err == nil {
			add(&ctx, "soul", s)
		}
		// An unreadable state file reads as a fresh one, as the Python did.
		if a, err := aliveInject(env); err == nil {
			add(&ctx, "alive", a)
		}
	}
	add(&ctx, "workspace", nativeWorkspaceBlock(t.proj))
	// The owner's rules apply in every mode, chat included.
	add(&ctx, "rules", instructionsBlock(t.proj.Active, env.Home))
	if !chat {
		add(&ctx, "work_roots", workRootsBlock(t.proj.Active))
	}
	if src := env.Sources; src != nil {
		if !in.Outside {
			add(&ctx, "memory", src.MemoryBlock(cut(pyStrip(msg), 400), t.proj.Active))
		}
		if !chat {
			add(&ctx, "active_plan", src.ActivePlan(in.SessionID))
			add(&ctx, "todos", src.Todos(in.SessionID))
		}
	}
	smallTalk := isChatOnlyMessage(msg) || (msg != "" && isFeelingPresenceQuestion(msg))
	// Small talk needs no skill list; skill.search finds one when work comes.
	if !smallTalk && !isLocalBinding(t.bind) {
		skills, _ := t.skillsCatalog(nativeSkillsListed, nativeSkillDescMax)
		add(&ctx, "skills", skills)
	}
	if !chat && !t.planMode {
		add(&ctx, "away", awayGuidance(msg))
		add(&ctx, "computer_use", computerUseGuidance(msg))
	}
	if smallTalk {
		// Small talk in a working mode: the rules above still apply, but this
		// message wants an answer, not a build.
		add(&ctx, "brief", "Reply to the person. Be brief.")
	}

	out := Native{Goal: in.Message}
	if isLocalBinding(t.bind) {
		// A small local model gets one short system written for its window
		// instead of the two-part layout.
		out.System = slimForLocalBinding(t, sys, ctx)
		out.NoTools = chat || (!t.planMode && (localPlainChat(msg) || localExplanation(msg)))
		out.Sections = []Section{{Name: "local_slim_system", Text: out.System}}
		return out, nil
	}
	out.System = Join(sys)
	if len(ctx) > 1 {
		out.Context = Join(ctx)
	}
	out.Sections = append(sys, ctx...)
	return out, nil
}

// ruleSections are the standing rules that follow from configuration alone.
// The access reminder is not among them: the workspace block in the turn
// context states the scope and what it allows.
func (t *turn) ruleSections(chat bool) []Section {
	var out []Section
	add := func(name, text string) { out = append(out, Section{Name: name, Text: text}) }
	switch approvalMode(t.env.Config) {
	case "full":
		add("approvals", approvalsFullText)
	case "auto":
		add("approvals", approvalsAutoText)
	}
	if sid := t.in.SessionID; strings.HasPrefix(sid, "msg:") && strings.Contains(sid[4:], ":") {
		if origin := strings.SplitN(sid, ":", 3)[1]; origin != "" {
			add("messenger", messengerText(origin))
		}
	}
	if isRMBProvider(t.bind.Provider, t.bind.BaseURL) {
		add("rmb", rmbText)
	}
	if !chat {
		add("self_config", selfConfigText)
		add("durable_memory", durableMemoryText)
		add("manual", manualText)
	}
	return out
}

// A self-contained explanation needs no registry. Keep tools for questions
// about the user's environment, current information and follow-up actions.
var explanationStart = regexp.MustCompile("(?i)^(?:please )?(?:explain (?:why|how)|why (?:is|do|does)|how (?:does|do)) ")
var explanationContext = regexp.MustCompile(`(?i)\b(my|our|this|that|these|those|it|today|now|current|latest|recent|yesterday|search|look up|web|online|sources?|cite|find|check|and then|weather|news|price|stock|email|calendar|you|your)\b`)

func localExplanation(msg string) bool {
	return cpLen(msg) <= 160 && !strings.Contains(msg, "\n") && explanationStart.MatchString(msg) &&
		!explanationContext.MatchString(msg) && !toolHintRE.MatchString(msg) && !workShapeRE.MatchString(msg) && !requestWorkRE.MatchString(msg)
}

// Narrow only a complete, single-file request. A second task (edit, run,
// compare, etc.) needs the full set of tools even when it starts with read.
var singleFileRead = regexp.MustCompile(`(?i)^(?:please +)?(?:read|show|print|summarize|explain|display) +(?:me +)?(?:the +)?(?:contents? +of +)?(?:[a-z]:)?[a-z0-9_./\\-]+\.(?:` + workExts + `|log|ini|cfg|env|rst)(?: +in +(?:the +)?(?:project|workspace))?(?: +and +(?:return|show|print|output|summarize) +(?:only +)?(?:(?:its|the) +)?(?:contents?|text|it))?[.!?]?$`)

// SingleFileRead identifies requests that only need the native read tool.
func SingleFileRead(msg string) bool { return singleFileRead.MatchString(strings.TrimSpace(msg)) }

// Native tools have different names from the original worker. Keep mode,
// scope and owner rules ahead of optional context on small windows.
func slimForLocalBinding(t *turn, sys []Section, ctx []Section) string {
	msg := coerceText(t.in.Message)
	if !t.planMode && localPlainChat(msg) {
		system := slimSystemForLocal("", "", t.bind.Provider, t.bind.Model, maxReactSteps, msg, t.env.LocalWindow)
		return system + "\nYour name is " + normalizeAgentName(t.id.Name) + ". Answer directly and naturally in the person’s language. Match their tone."
	}
	direct := t.in.ChatMode || (!t.planMode && localExplanation(msg))
	parts := []string{"You are " + normalizeAgentName(t.id.Name) + ". Local model: " + t.bind.Model + ". " + languageSystemLine(t.id.UILanguage)}
	readOnly := !direct && !t.planMode && SingleFileRead(msg)
	if readOnly {
		parts = append(parts, "Use read with the requested path, relative to the project unless absolute. Answer from the file. Line numbers are metadata.")
	} else if direct {
		parts = append(parts, "Answer directly in chat. No tools are available. Follow the requested format and length.")
	} else {
		parts = append(parts, "Answer questions directly. For actions, use the supplied tools, verify results and report the outcome. Never invent tool results or print tool calls.", nativeWorkUpdatesLine(t.id.WorkUpdates))
	}
	for _, s := range sys {
		switch s.Name {
		case "isolation", "messenger", "approvals", "plan_mode_addendum", "rmb":
			parts = append(parts, s.Text)
		case "personal_assistance":
			if !direct && !readOnly {
				parts = append(parts, s.Text)
			}
		}
	}
	for _, s := range ctx {
		if s.Name == "rules" {
			parts = append(parts, s.Text)
		}
	}
	for _, s := range ctx {
		switch s.Name {
		case "memory", "soul", "alive":
			if readOnly {
				continue
			}
			parts = append(parts, s.Text)
		case "workspace":
			if !direct {
				parts = append(parts, s.Text)
			}
		case "work_roots", "active_plan", "todos", "away", "computer_use":
			if !direct && !readOnly {
				parts = append(parts, s.Text)
			}
		}
	}
	win := t.env.LocalWindow
	if win < 2048 {
		win = 8192
	}
	parts = append([]string{"Context window: " + strconv.Itoa(win) + " tokens."}, parts...)
	return cut(strings.Join(parts, "\n\n"), max(3000, win*3/4))
}

// localPlainChat is when slimSystemForLocal writes the short no-tools system:
// trivia, small talk, or a question about how she is.
func localPlainChat(message string) bool {
	msg := coerceText(message)
	return isPureTrivia(message) || (msg != "" && (isChatOnlyMessage(msg) || isFeelingPresenceQuestion(msg)))
}
