package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/tools"
)

// runtimeLocalAuthorizer accepts any non-empty capability token for
// process-local turn execution.
//
// This is a wiring check, not a credential check, and it is deliberately not
// one. The token is stamped by the executor and never comes from model input,
// so it cannot be forged by a prompt; and the only other way to present one is
// to write RMDY frames into the worker pipe, which is created current-user-only
// with a random name — an attacker who can do that already runs as the owner
// and does not need Remedy's tools. What this gate catches is a caller that
// forgot to ask for a token at all, which is a bug, not an attack. The real
// boundaries for a protected tool are the policy decision, the owner approval,
// the write jail, and the Zig capability token that guards a spawn (that one
// IS signed and binds argv and environment — see native/zig/src/spawn_auth.zig).
func runtimeLocalAuthorizer(_ context.Context, _ tools.Descriptor, _ tools.Request) error {
	return nil
}

// RuntimeCapabilityToken marks a request as coming from the turn executor.
// See runtimeLocalAuthorizer for why this is a fixed value and what actually
// guards a protected tool.
func RuntimeCapabilityToken(desc tools.Descriptor) []byte {
	protected := desc.Risk != tools.RiskReadOnly || len(desc.Capabilities) != 0 || len(desc.Permissions) != 0
	if !protected {
		return nil
	}
	return []byte("runtime-local")
}

// Per-tool execution bounds. The shell tools own their timeout (timeout_ms,
// up to 10 minutes) so they get none here.
const (
	promptToolDeadline  = 30 * time.Second
	webToolDeadline     = 90 * time.Second
	defaultToolDeadline = 120 * time.Second
)

// deadlineForTool is the default Execute bound for a tool id. Descriptors
// registered with their own Deadline keep it; this rule fills the rest.
func deadlineForTool(id string) time.Duration {
	id = strings.TrimSpace(id)
	switch {
	case id == "shell.exec", id == "bash", id == "delegate":
		// These own their timeout (timeout_ms) and kill their process tree
		// when it expires. A delegated mission runs for tens of minutes; a
		// runtime deadline here would abandon it mid-build.
		return 0
	case id == "jobs":
		// action=wait bounds itself; the deadline must be past its longest wait,
		// or "still running" comes back as a failed call.
		return tools.JobWaitMax + 30*time.Second
	case strings.HasPrefix(id, "prompt."):
		return promptToolDeadline
	case strings.HasPrefix(id, "web."):
		return webToolDeadline
	default:
		return defaultToolDeadline
	}
}

// RegistryToolExecutor adapts the Tool ABI registry to cognition.ToolExecutor.
type RegistryToolExecutor struct {
	Registry *tools.Registry
	// TokenFor supplies capability tokens for protected tools. Nil is valid when
	// every registered tool is unrestricted read-only.
	TokenFor func(tools.Descriptor) []byte
}

// Execute runs one tool call under its descriptor deadline. A parent
// cancellation yields Err "cancelled"; a per-tool deadline yields
// "tool timed out after Ns". An executor that ignores its context is not
// waited on past the deadline — the call is reported and the executor's late
// result is discarded.
// toolCancelGrace bounds how long a cancelled tool may take to finish its own
// cleanup before the executor gives up waiting on it.
const toolCancelGrace = 10 * time.Second

func (e *RegistryToolExecutor) Execute(ctx context.Context, call cognition.ToolCall) cognition.ToolResult {
	if e == nil || e.Registry == nil {
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Err: "tool registry is not configured"}
	}
	desc, err := e.Registry.Latest(call.Name)
	if err != nil {
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Err: err.Error()}
	}
	input := json.RawMessage(call.Input)
	if len(input) == 0 {
		input = json.RawMessage(`{}`)
	}
	req := tools.Request{
		ToolID:  desc.ID,
		Version: desc.Version,
		Input:   append(json.RawMessage(nil), input...),
	}
	if e.TokenFor != nil {
		req.CapabilityToken = e.TokenFor(desc)
	}
	deadline := desc.Deadline
	if deadline == 0 {
		deadline = deadlineForTool(desc.ID)
	}
	toolCtx := ctx
	if deadline > 0 {
		var cancel context.CancelFunc
		toolCtx, cancel = context.WithTimeout(ctx, deadline)
		defer cancel()
	}
	type outcome struct {
		result tools.Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		// A panicking tool must fail its own call, not take the runtime
		// (and every other turn) down with it.
		defer func() {
			if r := recover(); r != nil {
				done <- outcome{err: fmt.Errorf("tool %s crashed: %v", desc.ID, r)}
			}
		}()
		result, err := e.Registry.Execute(toolCtx, req)
		done <- outcome{result: result, err: err}
	}()
	var out outcome
	select {
	case out = <-done:
	case <-toolCtx.Done():
		// The tool owns its own cancellation cleanup (kill the process tree,
		// close handles). Give it a bounded grace period so that finishes
		// before the turn moves on — abandoning the goroutine would leave a
		// child process running and the cleanup calling into the host after
		// the caller is gone.
		select {
		case out = <-done:
		case <-time.After(toolCancelGrace):
			out.err = toolCtx.Err()
		}
	}
	if out.err != nil {
		return cognition.ToolResult{ID: call.ID, Name: call.Name, Err: describeToolFailure(ctx, toolCtx, deadline, out.err)}
	}
	return cognition.ToolResult{
		ID:      call.ID,
		Name:    call.Name,
		Output:  append([]byte(nil), out.result.Output...),
		Blocks:  toolImageBlocks(out.result.Images),
		IsError: commandResultFailed(call.Name, out.result.Output),
	}
}

// A process can run correctly while its command fails. Preserve that
// distinction in the model transcript, SSE trail and completion evidence.
func commandResultFailed(name string, output []byte) bool {
	if cognition.ClassifyTool(name) != cognition.ToolVerify {
		return false
	}
	var result struct {
		ExitCode *int `json:"exit_code"`
		TimedOut bool `json:"timed_out"`
	}
	if json.Unmarshal(output, &result) != nil {
		return false
	}
	return result.TimedOut || (result.ExitCode != nil && *result.ExitCode != 0)
}

// toolImageBlocks lifts a tool's binary images (screenshot, read of an image
// file) into transcript image blocks. The bytes never pass through the JSON
// output, so the model pays for the picture once.
func toolImageBlocks(images []tools.ImageResult) []cognition.Block {
	if len(images) == 0 {
		return nil
	}
	blocks := make([]cognition.Block, 0, len(images))
	for _, img := range images {
		if len(img.Data) == 0 {
			continue
		}
		mediaType := strings.TrimSpace(img.MediaType)
		if mediaType == "" {
			mediaType = "image/png"
		}
		blocks = append(blocks, cognition.ImageBlock(mediaType, append([]byte(nil), img.Data...)))
	}
	return blocks
}

func describeToolFailure(parent, toolCtx context.Context, deadline time.Duration, err error) string {
	switch {
	case parent.Err() != nil && errors.Is(parent.Err(), context.Canceled):
		return "cancelled"
	case deadline > 0 && errors.Is(toolCtx.Err(), context.DeadlineExceeded):
		return fmt.Sprintf("tool timed out after %ds", int64(deadline/time.Second))
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return err.Error()
	}
}

// RegistryPolicy allows registered read-only tools, asks for mutation/checkpoint,
// and denies unknown names. No silent allow for unregistered tools.
//
// Approval mode (ask/auto/full) matches the Python partner trust loop:
// coding mutations run under Auto/Full; Ask enqueues for the owner banner;
// RiskCheckpoint (money/credentials/send) always asks — no mode waives it.
// A mutation whose call shape is a payment / credential step
// (isSensitiveComputerAction) is treated exactly like RiskCheckpoint.
type RegistryPolicy struct {
	Registry  *tools.Registry
	Approvals *approvalQueue
	SessionID string
	// ForceAsk makes every RiskMutation decision Ask regardless of approval
	// mode. Set for untrusted origins (messenger, phone, hive) — see OriginIsOwner.
	ForceAsk bool
	// Conservative is the owner's trust profile of that name: Auto and Full
	// do not wave a change through on their own. A standing yes still counts.
	Conservative bool
	// HiveRestricted denies computer input, mail, calendar and hive-control
	// tools. A daughter may read and search; it may not click, type, or send.
	HiveRestricted bool
	// LiveContext is the host-observed URL and labels for this session. The
	// model-supplied page_context field is ignored — a checkout click without
	// this probe is an owner moment.
	LiveContext func(sessionID string) string
	// Guards are the owner's settings that add an Ask where the mode alone
	// would allow (guards.go). The zero value adds none.
	Guards toolGuards
	// Origin is the turn's origin, for what a turn from outside may read.
	Origin string
	// Root and Scope are the folder and access scope the turn's shell is
	// jailed to, as boundTools has them.
	Root  string
	Scope string
	// ModelSurface is set for a model's turn: only a tool the model was shown
	// (modelVisibleTool) may run. A provider passes an unadvertised name
	// through unchanged, so without this a model could call shell.exec, the
	// internal prompt.* steps or setup.session by their Tool ABI ids.
	ModelSurface bool
	// ProtectOutbound requires a one-time approval for data-carrying tools.
	ProtectOutbound bool
}

// askUnlessApproved is an Ask the owner's earlier yes for this exact call
// satisfies. A turn from outside never rides on a standing approval.
func (p *RegistryPolicy) askUnlessApproved(call cognition.ToolCall) cognition.Decision {
	if p.Approvals != nil && p.Approvals.IsApproved(call.Name, toolCommandPreview(call), p.SessionID, p.Origin, !p.ForceAsk) {
		return cognition.Allow
	}
	return cognition.Ask
}

// approvalMode is the owner's approval mode, "ask" when unknown.
func (p *RegistryPolicy) approvalMode() string {
	if p.Approvals != nil {
		return p.Approvals.Mode()
	}
	return "ask"
}

func houseRulesMutation(call cognition.ToolCall) bool {
	name := strings.TrimSpace(call.Name)
	if name == "settings.patch" {
		return true
	}
	if name != "house_rules" && name != "setup.session" {
		return false
	}
	var body struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(call.Input, &body) != nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(body.Action)) {
	case "", "status", "get", "summarize", "offer_prompt":
		return false
	default:
		return true
	}
}

// settingsOwnerMoment reports a settings change only the owner may approve,
// one card per call, in every approval mode: where the model's traffic and
// key go, how much Remedy may do unasked, which folder she works in, and what
// this PC shares. The call's own "confirm" flag is the model's word, not the
// owner's, so it never stands in for that card.
func settingsOwnerMoment(call cognition.ToolCall) bool {
	name := strings.TrimSpace(call.Name)
	if name != "settings.patch" && name != "house_rules" && name != "setup.session" {
		return false
	}
	if len(call.Input) == 0 {
		return false
	}
	var body struct {
		Action  string         `json:"action"`
		Patch   map[string]any `json:"patch"`
		Answers map[string]any `json:"answers"`
	}
	if json.Unmarshal(call.Input, &body) != nil {
		return true
	}
	if name != "settings.patch" {
		switch strings.ToLower(strings.TrimSpace(body.Action)) {
		case "confirm", "rollback":
			return true // applies a stored change the card cannot show key by key
		case "propose":
		default:
			return false // status, and steps that only record answers
		}
	}
	for _, m := range []map[string]any{body.Patch, body.Answers} {
		for k := range m {
			if ownerOnlySettingsKey(k) {
				return true
			}
		}
	}
	return false
}

func ownerOnlySettingsKey(k string) bool {
	switch strings.TrimSpace(k) {
	case "llm_base_url", "llm_provider", "custom_llm_name", "project_path", "house_rules_permission":
		return true
	}
	return sensitiveSettingsKey(k) || looksLikeSecretSettingsKey(k) || guardSettingsKey(k)
}

func partnerVigilMutates(input []byte) bool {
	var body struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(input, &body) != nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(body.Action)) {
	case "", "status":
		return false
	default:
		return true
	}
}

func (p *RegistryPolicy) livePageContext() string {
	if p == nil || p.LiveContext == nil {
		return ""
	}
	return strings.TrimSpace(p.LiveContext(p.SessionID))
}

func (p *RegistryPolicy) Decide(_ context.Context, call cognition.ToolCall) cognition.Decision {
	if p == nil || p.Registry == nil {
		return cognition.Deny
	}
	// run only executes a script; every call the script makes is decided
	// here on its own, exactly as if the model had made it directly.
	if call.Name == codeRunTool {
		return cognition.Allow
	}
	if p.ModelSurface && !modelVisibleTool(call.Name) {
		return cognition.Deny
	}
	if p.HiveRestricted && hiveDeniedTool(call.Name) {
		return cognition.Deny
	}
	// A connector acts as the owner on an outside service. A turn that came
	// from outside (a messenger contact, another bot) does not get to use one,
	// not even with a question to the owner.
	if p.ForceAsk && mcpServerOf(call.Name) != "" {
		return cognition.Deny
	}
	// Peers and other untrusted origins can never change house rules,
	// even if the owner would otherwise be prompted to approve.
	if p.ForceAsk && houseRulesMutation(call) {
		return cognition.Deny
	}
	desc, err := p.Registry.Latest(call.Name)
	if err != nil {
		return cognition.Deny
	}
	if p.ProtectOutbound {
		live := p.livePageContext()
		destination := transferDestination(call, live)
		name := toolNameDotted(call.Name)
		// Full is prior consent for ordinary shell work by the owner.
		// Credential and payment commands still use a one-time checkpoint.
		fullShell := (name == "bash" || name == "shell.exec") &&
			!p.ForceAsk && !p.Conservative && OriginIsOwner(p.Origin) &&
			p.approvalMode() == "full" && !classifySensitiveComputer(call, live)
		// web_requests: the owner's own turns may search, or search and read
		// pages, without the card. Turns from outside always ask.
		webFree := !p.ForceAsk && !p.Conservative && OriginIsOwner(p.Origin) && p.Guards.webWithoutCard(call.Name)
		if destination != "" && !fullShell && !webFree {
			if len(call.Input) > toolCommandPreviewLimit {
				return cognition.Deny
			}
			preview := transferApprovalPreview(call, destination)
			if p.Approvals != nil && p.Approvals.IsOneShotApproved(call.Name, preview, p.SessionID, p.Origin, call.ID) {
				return cognition.Allow
			}
			return cognition.Ask
		}
	}
	switch desc.Risk {
	case tools.RiskReadOnly:
		// Nights are a grant, not a lookup. A messenger or other untrusted
		// turn can ask what the grant is; turning it on or off waits for the
		// owner. The owner's own chat is the yes — no second card.
		if call.Name == "partner.vigil" && p.ForceAsk && partnerVigilMutates(call.Input) {
			return cognition.Ask
		}
		// Someone outside asking for the owner's own data waits for the owner.
		if p.ForceAsk && p.Guards.outsideReadAsks(p.Origin, call.Name) {
			return p.askUnlessApproved(call)
		}
		// A fetch with room to carry data out waits too, unless the owner chose
		// Full for this session's work.
		if p.Guards.webFetchAsks(call) && (p.ForceAsk || p.approvalMode() != "full") {
			return p.askUnlessApproved(call)
		}
		return cognition.Allow
	case tools.RiskCheckpoint:
		return p.decideOwnerMoment(call)
	case tools.RiskMutation:
		// The checklist is the session's own scratch state: it touches nothing
		// outside the conversation, so it never needs the owner's yes.
		if callIsReadOnlyAction(call) || call.Name == "todo" {
			return cognition.Allow
		}
		if classifySensitiveComputer(call, p.livePageContext()) || settingsOwnerMoment(call) {
			return p.decideOwnerMoment(call)
		}
		mode := p.approvalMode()
		// A connector's tool waits for the owner in Auto unless the owner
		// marked that connector "auto". Full is the owner's word for everything.
		if server := mcpServerOf(call.Name); server != "" && mode != "full" && !p.Guards.MCPAuto[server] {
			return p.askUnlessApproved(call)
		}
		// Auto waves coding work through, but not a shell command the write
		// jail cannot read (guards.go). Full is the owner's word for everything.
		// A delegate is never "routine" in Auto: it hands a whole mission to
		// another agent whose shell and web fetches Remedy's guards never see,
		// so the owner approves the mission (once, or for the session).
		if !p.ForceAsk && !p.Conservative && (mode == "full" || (mode == "auto" && !p.shellAsks(call) && call.Name != "delegate")) {
			return cognition.Allow
		}
		if p.Approvals != nil && p.Approvals.IsApproved(call.Name, toolCommandPreview(call), p.SessionID, p.Origin, !p.ForceAsk) {
			return cognition.Allow
		}
		return cognition.Ask
	default:
		return cognition.Deny
	}
}

// Concurrent reports a call that may run alongside its neighbours in a batch:
// it only reads, or it is a delegate, which works in its own session. The
// engine runs everything else one at a time, in the order the model wrote it.
func (p *RegistryPolicy) Concurrent(call cognition.ToolCall) bool {
	if p == nil || p.Registry == nil {
		return false
	}
	if call.Name == "delegate" {
		return true
	}
	desc, err := p.Registry.Latest(call.Name)
	if err != nil {
		return false
	}
	return desc.Risk == tools.RiskReadOnly || callIsReadOnlyAction(call)
}

// callIsReadOnlyAction reports a call that only reads, on a tool whose
// descriptor risk is the highest thing it can do. `jobs` is registered
// RiskMutation because kill terminates a process tree, which means the registry
// demands a capability token for every jobs call. Only kill changes a process.
func callIsReadOnlyAction(call cognition.ToolCall) bool {
	if strings.TrimSpace(call.Name) != "jobs" {
		return false
	}
	var body struct {
		Action string `json:"action"`
	}
	if len(call.Input) == 0 || json.Unmarshal(call.Input, &body) != nil {
		return false
	}
	action := strings.TrimSpace(body.Action)
	return action == "list" || action == "tail" || action == "read" || action == "wait"
}

// decideOwnerMoment is the non-waivable path (pay / credentials / irreversible
// send): only a one-shot grant for this exact call lets it through.
func (p *RegistryPolicy) decideOwnerMoment(call cognition.ToolCall) cognition.Decision {
	if p.Approvals != nil && p.Approvals.IsOneShotApproved(call.Name, toolCommandPreview(call), p.SessionID, p.Origin, call.ID) {
		return cognition.Allow
	}
	return cognition.Ask
}

// toolCommandPreviewLimit bounds the audited command text. It is the approval
// fingerprint and the text the sensitivity predicates see, so it is generous;
// the banner clips it further for display.
const toolCommandPreviewLimit = 8192

// toolCommandPreview is the command text an approval is keyed on. Truncation
// never splits a UTF-8 sequence.
func toolCommandPreview(call cognition.ToolCall) string {
	if len(call.Input) == 0 {
		return call.Name
	}
	// The model's own wording is not the action: the owner decides on the command,
	// and the same command under other words is the same approval.
	text := strings.TrimSpace(string(cognition.WithoutNote(call.Name, call.Input)))
	if len(text) <= toolCommandPreviewLimit {
		return text
	}
	// The part that was cut still counts: without its hash, approving one long
	// call would approve every call that starts the same way.
	sum := sha256.Sum256([]byte(text))
	return clipUTF8(text, toolCommandPreviewLimit) + fmt.Sprintf(" … [%d bytes in all, sha256 %x]", len(text), sum)
}

// serverOwnedInputFields are set by the runtime from the session, never by
// the model or an API caller: they choose the jail root, the shell's write
// roots and the home directory used by session tools.
var serverOwnedInputFields = []string{"home_dir", "workspace_root", "project_path", "access_scope", "write_roots", "owner_confirmed", "page_context", "caller_origin"}

// toolBinding is what the runtime, not the model, decides about a tool call:
// which folder it is jailed to, how far outside it the shell may reach, and
// which session's job list and checklist it writes.
type toolBinding struct {
	Root        string
	Scope       string
	HomeDir     string
	SessionID   string
	PageContext string
	// Origin is the turn's origin; partner tools use it to refuse a child
	// starting children of its own.
	Origin string
}

// fileToolIDs and sessionToolIDs are the frontier surface's Go-native tools.
// They take their binding from the runtime the same way workspace.* and
// shell.exec always have.
var (
	fileToolIDs    = map[string]struct{}{"read": {}, "edit": {}, "apply_patch": {}, "write": {}, "glob": {}, "grep": {}}
	sessionToolIDs = map[string]struct{}{"jobs": {}, "todo": {}}
)

// bindToolInput strips server-owned fields from a call's input and re-injects
// the session binding: file tools and workspace.* get the root, bash /
// shell.exec get cwd and write_roots for the access scope, delegate gets the
// root it must start its sub-agent inside plus those write roots, memory.* /
// skill.* get project_path, and the session tools get home_dir and session_id.
// Shared by the engine path and POST /api/tools/invoke so neither surface can
// be steered to another jail by supplying workspace_root or home_dir.
func bindToolInput(call cognition.ToolCall, b toolBinding) cognition.ToolCall {
	name := strings.TrimSpace(call.Name)
	// For Remedy's own tools project_path is what the model asks for (the
	// folder to file a chat under, or a job's folder), not a jail binding:
	// those tools check the folder themselves and ask before acting.
	var askedProject *string
	if isPartnerTool(name) {
		var in struct {
			ProjectPath *string `json:"project_path"`
		}
		if json.Unmarshal(call.Input, &in) == nil {
			askedProject = in.ProjectPath
		}
	}
	call.Input = stripServerOwnedFields(call.Input)
	if askedProject != nil {
		call.Input = injectSingleField(call.Input, "project_path", *askedProject)
	}
	root := strings.TrimSpace(b.Root)

	isShell := name == "bash" || name == "shell.exec" || name == "shell_exec"
	_, isSessionTool := sessionToolIDs[name]
	dotted := toolNameDotted(name)
	isRail := dotted == "computer.navigate" || dotted == "computer.snapshot"
	// shell.exec has no session in its schema; bash needs one for background
	// jobs, and the session tools are named for it. Rail tools take the same
	// session so a model-supplied session_id cannot drive another chat's browser.
	if isSessionTool || name == "bash" {
		call.Input = injectSessionBinding(call.Input, b.HomeDir, b.SessionID)
	}
	if isRail {
		call.Input = injectSessionBinding(call.Input, "", b.SessionID)
	}
	if isPartnerTool(name) {
		call.Input = injectSessionBinding(call.Input, "", b.SessionID)
		call.Input = injectSingleField(call.Input, "caller_origin", strings.TrimSpace(b.Origin))
	}
	// memory.save decides parent-memory rights and authority from the session:
	// the runtime names it, never the model.
	if toolNameDotted(name) == "memory.save" {
		call.Input = injectSessionBinding(call.Input, "", b.SessionID)
	}
	if isHouseRulesTool(name) {
		home := strings.TrimSpace(b.HomeDir)
		call.Input = injectSessionBinding(call.Input, home, b.SessionID)
		call.Input = injectSingleField(call.Input, "caller_origin", strings.TrimSpace(b.Origin))
		if home != "" {
			call.Input = injectBoolField(call.Input, tools.GoBoundField, true)
		}
	}
	switch dotted {
	case "computer.uia.action", "computer.click", "computer.type", "computer.key":
		live := strings.TrimSpace(b.PageContext)
		if live != "" {
			call.Input = injectSingleField(call.Input, "page_context", live)
		}
	}
	if root == "" {
		return call
	}
	_, isFileTool := fileToolIDs[name]
	switch {
	case isFileTool:
		call.Input = injectSingleField(call.Input, "workspace_root", root)
		if scope := strings.TrimSpace(b.Scope); scope != "" {
			call.Input = injectSingleField(call.Input, "access_scope", scope)
		}
	case name == "delegate":
		// The sub-agent is started in the bound project folder (or a folder
		// inside it) and spawns under the session's write jail, exactly like
		// bash. The model never chooses either.
		call.Input = injectSingleField(call.Input, "workspace_root", root)
		call.Input = injectShellWriteRoots(call.Input, root, b.Scope)
	case strings.HasPrefix(name, "workspace.") || strings.HasPrefix(name, "workspace_"):
		call.Input = injectWorkspaceRoot(call.Input, root)
	case isShell:
		if !tools.RequestsSandbox(call.Input) {
			call.Input = injectShellCwd(call.Input, root, b.Scope)
			call.Input = injectShellWriteRoots(call.Input, root, b.Scope)
		}
	case strings.HasPrefix(name, "memory.") || strings.HasPrefix(name, "memory_") ||
		strings.HasPrefix(name, "skill.") || strings.HasPrefix(name, "skill_"):
		call.Input = injectProjectPathField(call.Input, root)
	}
	return call
}

// injectSessionBinding sets home_dir and session_id from the runtime. Both are
// overwritten, never merged: a background job or a checklist must land in the
// session that actually asked for it.
func injectSessionBinding(raw []byte, home, sessionID string) []byte {
	args := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return raw
		}
	}
	if home = strings.TrimSpace(home); home != "" {
		args["home_dir"] = home
	} else {
		delete(args, "home_dir")
	}
	if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
		args["session_id"] = sessionID
	} else {
		delete(args, "session_id")
	}
	b, err := json.Marshal(args)
	if err != nil {
		return raw
	}
	return b
}

func injectSingleField(raw []byte, field, value string) []byte {
	args := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return raw
		}
	}
	args[field] = value
	b, err := json.Marshal(args)
	if err != nil {
		return raw
	}
	return b
}

func isHouseRulesTool(name string) bool {
	n := strings.TrimSpace(name)
	return n == "house_rules" || n == "setup.session" || n == "settings.patch" || n == "settings.get"
}

func injectBoolField(raw []byte, field string, value bool) []byte {
	args := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return raw
		}
	}
	args[field] = value
	b, err := json.Marshal(args)
	if err != nil {
		return raw
	}
	return b
}

func stripServerOwnedFields(raw []byte) []byte {
	if len(raw) == 0 {
		return raw
	}
	args := map[string]any{}
	if err := json.Unmarshal(raw, &args); err != nil {
		return raw
	}
	changed := false
	for _, field := range serverOwnedInputFields {
		if _, ok := args[field]; ok {
			delete(args, field)
			changed = true
		}
	}
	if !changed {
		return raw
	}
	b, err := json.Marshal(args)
	if err != nil {
		return raw
	}
	return b
}

// Payment / credential predicates, ported from src/remedy/core/approvals.py
// so the Go path asks for the same owner moments as the Python path.
var (
	// Purchase finalization, money movement, payment credentials, and the rail
	// click labels that finalize send/delete/pay, plus vault handle use.
	sensitiveComputerRe = regexp.MustCompile(`(?is)\b(` +
		`place\s+(?:your\s+)?order|pay\s+now|buy\s+now|order\s+now|purchase\s+now|` +
		`confirm\s+(?:&\s*)?(?:order|purchase|payment|pay|subscription)|` +
		`complete\s+(?:order|purchase|payment|checkout)|` +
		`submit\s+(?:order|payment)|` +
		`start\s+(?:your\s+)?subscription|` +
		`send\s+money|transfer\s+funds|wire\s+transfer|donate\s+now|` +
		`card\s*number|cvv|cvc|security\s+code|` +
		`send|delete|pay|submit` +
		`)\b` +
		`|vault=|\{\{\s*vault:`)
	// Page-context signals that the live page is a checkout / payment surface.
	paymentSurfaceRe = regexp.MustCompile(`(?is)(` +
		`/(checkout|cart|payment|billing|pay|order|purchase|donate)\b` +
		`|checkout\.|\bcheckout\b|\bpayment\b|\bbilling\b` +
		`|place\s+order|pay\s+now|order\s+summary|order\s+total|` +
		`card\s*number|cardholder|cvv|cvc|expiry|billing\s+address` +
		`)`)
	// Checkout buttons whose copy is too short for sensitiveComputerRe but
	// still finalize a purchase on a payment surface.
	submitLabelRe = regexp.MustCompile(`(?is)\b(` +
		`submit|pay(?:ment)?|confirm|continue|complete|checkout|` +
		`place|buy|order|donate` +
		`)\b`)
	// CAPTCHA / press-and-hold walls: the owner completes those, not Remedy.
	challengeWallRe = regexp.MustCompile(`(?is)(` +
		`captcha|hcaptcha|recaptcha|turnstile|` +
		`cloudflare.{0,40}(challenge|captcha|turnstile|just.?a.?moment)|` +
		`(challenge|captcha|turnstile|just.?a.?moment).{0,40}cloudflare|` +
		`i.?m not a robot|press.?and.?hold|press.?&.?hold|` +
		`human.?check|verify you are human` +
		`)`)
	vaultHandleRe   = regexp.MustCompile(`\{\{\s*vault:`)
	cardCandidateRe = regexp.MustCompile(`(?:^|[^\d])((?:\d[ -]?){13,19})(?:[^\d]|$)`)
	passwordFieldRe = regexp.MustCompile(`(?is)\b(` +
		`password|passwd|passphrase|passcode|pin\b|otp|one[ -]?time|` +
		`2fa|mfa|totp|cvv|cvc|security\s+code|ssn|social\s+security` +
		`)\b`)

	// shell.exec argv shapes that move money or touch credentials.
	shellMoneyRe = regexp.MustCompile(`(?is)(` +
		`\b(pay\s*now|place\s+order|send\s+money|transfer\s+funds|wire\s+transfer|checkout|card\s*number|cvv|cvc)\b` +
		`|\bstripe\b.{0,80}\b(charges?|payment_intents?|payouts?|transfers?|refunds?)\b` +
		`|\bpaypal\b.{0,80}\b(pay|payment|payout|transfer)\b` +
		`|--amount[= ]` +
		`|\b(venmo|zelle|cashapp)\b` +
		`)`)
	shellCredentialRe = regexp.MustCompile(`(?is)(` +
		`\b(password|passwd|pwd|passphrase)\b\s*[=:]\s*\S` +
		`|--(password|passwd|token|api[-_]?key|secret)[= ]\S` +
		`|\b(api[_-]?key|secret[_-]?key|access[_-]?token|client[_-]?secret)\b\s*[=:]\s*\S{8,}` +
		`|\bnet\s+user\s+\S+\s+\S+` +
		`|\bcmdkey\s+/(add|generic)` +
		`|\bvaultcmd\b` +
		`|\bsecurity\s+find-(generic|internet)-password` +
		`|\bnetsh\s+wlan\s+show\s+profile.{0,80}key=clear` +
		`|\bgpg\b.{0,80}--export-secret` +
		`|\bssh-keygen\b` +
		`|\bopenssl\s+(genrsa|genpkey|ec\s+-genkey|pkcs12)\b` +
		`|\baws\s+configure\b|\bgcloud\s+auth\b|\baz\s+login\b` +
		`|\bkeytool\b.{0,80}-(store|key)pass` +
		`|\bchpasswd\b|\bpasswd\b` +
		`|[\\/]\.remedy[\\/]auth\b|[\\/]\.ssh[\\/]|[\\/]\.aws[\\/]credentials\b|[\\/]\.netrc\b` +
		`|\bid_(rsa|ed25519|ecdsa)\b` +
		`)`)
)

var submitKeys = map[string]struct{}{"enter": {}, "return": {}, "\n": {}, "space": {}, " ": {}}

// approvalIsSensitive reports whether a call must be queued as a sensitive
// (one-shot, mode-proof) approval. enqueueToolApproval consults it so the
// banner item carries Sensitive and SetMode sweeps leave it pending.
func approvalIsSensitive(call cognition.ToolCall) bool {
	return classifySensitiveComputer(call, "") || settingsOwnerMoment(call)
}

func isSensitiveComputerAction(call cognition.ToolCall) bool {
	return classifySensitiveComputer(call, "")
}

func toolNameDotted(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	return strings.ReplaceAll(n, "_", ".")
}

// hiveDeniedTool is the mother-only surface a forager must never hold:
// computer input, mail, calendar, hive control. Read/search stay allowed.
// Unknown computer.* names fail closed so a new input verb cannot slip through.
func hiveDeniedTool(name string) bool {
	n := toolNameDotted(name)
	if strings.HasPrefix(n, "mail.") || strings.HasPrefix(n, "calendar.") ||
		strings.HasPrefix(n, "hive.") || strings.HasPrefix(n, "mcp.") || isPartnerTool(n) {
		return true
	}
	if n == "clipboard.write" {
		return true
	}
	if strings.HasPrefix(n, "computer.") {
		switch n {
		case "computer.screenshot", "computer.print.window", "computer.windows",
			"computer.foreground", "computer.monitors", "computer.snapshot",
			"computer.uia.focused", "computer.uia.read.text":
			return false
		default:
			return true
		}
	}
	return false
}

// classifySensitiveComputer is the Go port of the Python payment /
// credential checkpoints. live is host-observed URL + labels; the model's
// page_context field is never read. An unlabeled click or submit key with
// no live probe is an owner moment (fail closed).
func classifySensitiveComputer(call cognition.ToolCall, live string) bool {
	name := toolNameDotted(call.Name)
	args := map[string]any{}
	if len(call.Input) > 0 {
		if err := json.Unmarshal(call.Input, &args); err != nil {
			raw := string(call.Input)
			switch name {
			case "shell.exec", "bash":
				return shellMoneyRe.MatchString(notVersionControlCheckout(raw)) || shellCredentialRe.MatchString(raw)
			case "computer.click", "computer.uia.action", "computer.key",
				"computer.type", "computer.key.hold", "computer.drag":
				return sensitiveComputerRe.MatchString(raw) || challengeWallRe.MatchString(raw)
			}
			return false
		}
	}
	switch name {
	case "shell.exec", "bash":
		return shellArgvIsSensitive(args)
	case "computer.click", "computer.uia.action", "computer.key",
		"computer.type", "computer.key.hold", "computer.drag":
	default:
		return false
	}
	label := strings.TrimSpace(asString(args["label"]))
	uiaName := strings.TrimSpace(asString(args["name"]))
	text := asString(args["text"])
	target := strings.TrimSpace(label + " " + uiaName)
	pageContext := strings.TrimSpace(live)
	blob := pageContext + " " + target

	if sensitiveComputerRe.MatchString(target) {
		return true
	}
	if passwordFieldRe.MatchString(target) || passwordFieldRe.MatchString(pageContext) {
		if name == "computer.type" || name == "computer.uia.action" || name == "computer.key" {
			return true
		}
	}
	if vaultHandleRe.MatchString(text) || strings.Contains(text, "vault=") {
		return true
	}
	if (name == "computer.type" || name == "computer.uia.action") && looksLikeRawCard(text) {
		return true
	}
	if challengeWallRe.MatchString(blob) {
		switch name {
		case "computer.click", "computer.key.hold", "computer.drag", "computer.key":
			return true
		}
	}
	payment := paymentSurfaceRe.MatchString(pageContext)
	probeEmpty := pageContext == ""
	switch name {
	case "computer.click":
		if payment {
			return label == "" || submitLabelRe.MatchString(label)
		}
		// Coordinate click with no readable target and no live page: we cannot
		// tell this is not Place order.
		return probeEmpty && label == ""
	case "computer.uia.action":
		if payment {
			return submitLabelRe.MatchString(uiaName) || uiaName == ""
		}
		return probeEmpty && uiaName == ""
	case "computer.key":
		key := strings.ToLower(strings.TrimSpace(asString(args["key"])))
		if i := strings.LastIndex(key, "+"); i >= 0 {
			key = key[i+1:]
		}
		_, submits := submitKeys[key]
		if !submits {
			return false
		}
		return payment || probeEmpty
	case "computer.type":
		return payment
	case "computer.key.hold", "computer.drag":
		return payment || probeEmpty || challengeWallRe.MatchString(blob)
	}
	return false
}

func shellArgvIsSensitive(args map[string]any) bool {
	parts := make([]string, 0, 8)
	switch v := args["argv"].(type) {
	case []any:
		for _, item := range v {
			parts = append(parts, asString(item))
		}
	case []string:
		parts = append(parts, v...)
	case string:
		parts = append(parts, v)
	}
	if cmd := asString(args["command"]); cmd != "" {
		parts = append(parts, cmd)
	}
	joined := strings.Join(parts, " ")
	if strings.TrimSpace(joined) == "" {
		return false
	}
	return shellMoneyRe.MatchString(notVersionControlCheckout(joined)) || shellCredentialRe.MatchString(joined)
}

// gitCheckoutRe is "checkout" as version control says it: the git subcommand
// (with any options before it) and the actions/checkout step of a workflow.
var gitCheckoutRe = regexp.MustCompile(`(?i)\bgit(?:\.exe)?(?:\s+-{1,2}\S+(?:\s+[^-\s]\S*)?)*\s+checkout\b|\bactions/checkout\b`)

// notVersionControlCheckout drops those from a command before it is read for
// payment words, so switching a branch is not taken for paying at a shop.
// Every other "checkout" in the command still counts.
func notVersionControlCheckout(cmd string) string {
	return gitCheckoutRe.ReplaceAllString(cmd, " ")
}

// looksLikeRawCard is true when text contains a Luhn-valid 13–19 digit run.
func looksLikeRawCard(text string) bool {
	for _, m := range cardCandidateRe.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 && luhnOK(m[1]) {
			return true
		}
	}
	return false
}

func luhnOK(candidate string) bool {
	digits := make([]int, 0, len(candidate))
	for _, r := range candidate {
		if r >= '0' && r <= '9' {
			digits = append(digits, int(r-'0'))
		}
	}
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	for i := 0; i < len(digits); i++ {
		n := digits[len(digits)-1-i]
		if i%2 == 1 {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
	}
	return sum%10 == 0
}

// NewDefaultToolRegistry builds the turn-time Tool ABI registry.
// Always registers Go builtins and RuntimeZig host tools (execute fails closed
// when remedy_core is unavailable). Every descriptor without its own
// Deadline receives the deadlineForTool default.
func NewDefaultToolRegistry() (*tools.Registry, error) {
	registry := tools.NewRegistry(tools.AuthorizerFunc(runtimeLocalAuthorizer))
	if err := tools.RegisterGoBuiltins(registry); err != nil {
		return nil, err
	}
	if err := tools.RegisterZigHostTools(registry); err != nil {
		return nil, err
	}
	if err := tools.RegisterFileTools(registry); err != nil {
		return nil, err
	}
	if err := tools.RegisterWebTools(registry, tools.WebOptions{
		Version: Version,
		Config:  func() map[string]any { return LoadConfig("") },
	}); err != nil {
		return nil, err
	}
	// Before the shell tools: their description names the shell that will run.
	tools.ShellPreference = func() string { return cfgString(LoadConfig(""), "shell", "") }
	if err := tools.RegisterShellTools(registry); err != nil {
		return nil, err
	}
	if err := tools.RegisterSessionTools(registry); err != nil {
		return nil, err
	}
	if err := tools.RegisterMailCalendarTools(registry); err != nil {
		return nil, err
	}
	if err := tools.RegisterWorkspaceTools(registry); err != nil {
		return nil, err
	}
	registry.SetDefaultDeadlines(func(d tools.Descriptor) time.Duration { return deadlineForTool(d.ID) })
	return registry, nil
}
