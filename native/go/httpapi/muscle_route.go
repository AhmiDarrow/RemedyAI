package httpapi

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/providers"
)

// Muscle routing (keep in sync with remedy.runtime.rmb.coresidence).
// Auto routes clearly easy user chats to the 4B mind even when the
// selected provider is a cloud model (mind_handles_easy_chats, default on).
// Hard or complex chats stay on the selected provider. Forced knobs always win.
const (
	muscleFrontierMin = 0.85
)

var muscleLocalProviders = map[string]struct{}{
	"rmb": {}, "ollama": {}, "llamacpp": {}, "lmstudio": {}, "vllm": {},
}

var muscleHardHints = []string{
	"implement", "refactor", "debug", "stack trace", "traceback",
	"write a patch", "multi-file", "architecture", "prove", "formally",
	"optimize the algorithm",
}

var muscleCodeHints = []string{
	"```", "def ", "class ", "fn ", "func ", "#!/", "error:", "failed tests",
}

// Conservative: these take a user chat out of the "easy enough for the 4B" band.
var muscleComplexHints = []string{
	"explain", "compare", "design", "architect", "tradeoff", "trade-off",
	"recommend", "analyze", "analyse", "review this", "step by step",
	"how should", "how would", "how can i", "why does", "why is", "why are",
	"write a", "write me", "draft a", "difference between", "pros and cons",
	"best way", "help me build", "help me write", "walk me through",
	"outline a", "propose a",
}

var muscleEasyInnerKinds = map[string]struct{}{
	"continuity_core": {}, "nano_classify": {}, "brief_update": {},
	"dream": {}, "digest": {}, "media_digest": {},
}

const muscleEasyChatMaxChars = 280

func isLocalChatProvider(prov, baseURL string) bool {
	p := strings.ToLower(strings.TrimSpace(prov))
	if _, ok := muscleLocalProviders[p]; ok {
		return true
	}
	if p == "custom" || p == "" {
		return isLocalURL(baseURL)
	}
	return isLocalURL(baseURL)
}

func estimateDifficulty(prompt, taskKind string) float64 {
	text := strings.TrimSpace(prompt)
	kind := strings.ToLower(strings.TrimSpace(taskKind))
	switch kind {
	case "continuity_core", "nano_classify", "brief_update", "dream", "digest", "media_digest":
		return 0.15
	case "vision_decode":
		return 0.35
	}
	n := len(text)
	score := 0.2
	if n > 4000 {
		score += 0.25
	} else if n > 1200 {
		score += 0.15
	} else if n < 240 {
		score -= 0.05
	}
	low := strings.ToLower(text)
	hits := 0
	for _, h := range muscleHardHints {
		if strings.Contains(low, h) {
			hits++
		}
	}
	if hits > 0 {
		extra := hits - 1
		if extra > 3 {
			extra = 3
		}
		score += 0.25 + 0.08*float64(extra)
	}
	for _, h := range muscleCodeHints {
		if strings.Contains(low, h) {
			score += 0.15
			break
		}
	}
	switch kind {
	case "agent", "coding", "tool_loop", "react":
		score += 0.2
	}
	if score < 0 {
		return 0
	}
	if score > 1 {
		return 1
	}
	return score
}

func isEasyUserChat(prompt, taskKind string, hasAttachments bool) bool {
	kind := strings.ToLower(strings.TrimSpace(taskKind))
	if _, ok := muscleEasyInnerKinds[kind]; ok {
		return true
	}
	switch kind {
	case "agent", "coding", "tool_loop", "react", "vision_decode":
		return false
	}
	if hasAttachments {
		return false
	}
	text := strings.TrimSpace(prompt)
	if text == "" || len(text) > muscleEasyChatMaxChars {
		return false
	}
	low := strings.ToLower(text)
	for _, h := range muscleHardHints {
		if strings.Contains(low, h) {
			return false
		}
	}
	for _, h := range muscleCodeHints {
		if strings.Contains(low, h) {
			return false
		}
	}
	for _, h := range muscleComplexHints {
		if strings.Contains(low, h) {
			return false
		}
	}
	if strings.Count(text, "?") > 1 {
		return false
	}
	if strings.Contains(text, "\n-") || strings.Contains(text, "\n*") || strings.Contains(text, "\n1.") {
		return false
	}
	return estimateDifficulty(prompt, taskKind) < 0.25
}

func mindHandlesEasyChats(cfg ConfigMap) bool {
	k, ok := advancedByKey()["mind_handles_easy_chats"]
	if !ok {
		return true
	}
	v, ok := resolveAdvanced(k, cfg).(bool)
	if !ok {
		return true
	}
	return v
}

func muscleRoutePolicy(cfg ConfigMap) string {
	k, ok := advancedByKey()["muscle_route"]
	if !ok {
		return "auto"
	}
	s, _ := resolveAdvanced(k, cfg).(string)
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "auto", "mind", "rmb", "local", "frontier":
		return s
	default:
		return "auto"
	}
}

// muscleRouteTarget is the pure decision used by applyMuscleRoute and tests.
// target is mind | rmb | local | frontier | "" (keep the already-resolved model).
func muscleRouteTarget(policy, prompt, taskKind, sessionProv, cfgProv string, hasMind, hasRMB, hasLocal, hasFrontier, activeCloud, mindHandlesEasy bool) string {
	policy = strings.ToLower(strings.TrimSpace(policy))
	if policy == "" {
		policy = "auto"
	}
	switch policy {
	case "mind":
		if hasMind {
			return "mind"
		}
		return ""
	case "rmb":
		if hasRMB {
			return "rmb"
		}
		return ""
	case "local":
		if hasLocal {
			return "local"
		}
		if hasRMB {
			return "rmb"
		}
		if hasMind {
			return "mind"
		}
		return ""
	case "frontier":
		if hasFrontier {
			return "frontier"
		}
		if hasRMB {
			return "rmb"
		}
		if hasMind {
			return "mind"
		}
		return ""
	}

	// Auto: clearly easy chats can use the optional local model when a cloud provider
	// is selected, to save tokens. The easy gate is conservative.
	easy := mindHandlesEasy && hasMind && isEasyUserChat(prompt, taskKind, false)
	if easy {
		return "mind"
	}
	if activeCloud {
		return ""
	}
	diff := estimateDifficulty(prompt, taskKind)
	var local string
	if hasRMB {
		local = "rmb"
	} else if hasLocal {
		local = "local"
	}
	if local != "" && (diff < muscleFrontierMin || !hasFrontier) {
		return local
	}
	if hasFrontier && diff >= muscleFrontierMin {
		return "frontier"
	}
	if local != "" {
		return local
	}
	if hasMind {
		return "mind"
	}
	return ""
}

func rmbChatModel(home string, cfg ConfigMap) cognition.Model {
	if strings.EqualFold(cfgString(cfg, "llm_provider", ""), "rmb") {
		return tryLiveModel(home, cfg, "rmb", cfgString(cfg, "llm_model", ""), cfgString(cfg, "llm_base_url", ""))
	}
	return tryLiveModel(home, cfg, "rmb", "", "")
}

func discoveredLocalModel(home string, cfg ConfigMap) cognition.Model {
	if k, ok := advancedByKey()["muscle_discover"]; ok {
		if v, ok := resolveAdvanced(k, cfg).(bool); ok && !v {
			return nil
		}
	}
	if last := lastCoresidenceReuseURL(home); last != "" && openaiEndpointReachable(last) {
		return &providers.OpenAICompat{BaseURL: last, APIKey: "unused", Model: "default"}
	}
	for _, probe := range []struct {
		kind string
		port int
	}{
		{"ollama", 11434},
		{"lmstudio", 1234},
		{"vllm", 8000},
		{"llamacpp", 8080},
		{"openai-compat", 5000},
		{"openai-compat", 8001},
	} {
		if probe.port == visionDefaultPort || probe.port == rmbDefaultPort {
			continue
		}
		if visionPortOpen("127.0.0.1", probe.port) {
			return &providers.OpenAICompat{
				BaseURL: fmt.Sprintf("http://127.0.0.1:%d/v1", probe.port),
				APIKey:  "unused",
				Model:   "default",
			}
		}
	}
	return nil
}

func frontierChatModel(home string, cfg ConfigMap) cognition.Model {
	seen := map[string]struct{}{}
	for _, prov := range []string{
		cfgString(cfg, "llm_provider", ""),
		cfgString(cfg, "last_llm_provider", ""),
	} {
		prov = strings.TrimSpace(prov)
		if prov == "" {
			continue
		}
		if _, dup := seen[strings.ToLower(prov)]; dup {
			continue
		}
		seen[strings.ToLower(prov)] = struct{}{}
		base := ""
		if strings.EqualFold(prov, cfgString(cfg, "llm_provider", "")) {
			base = cfgString(cfg, "llm_base_url", "")
		}
		if isLocalChatProvider(prov, base) {
			continue
		}
		if m := tryLiveModel(home, cfg, prov, "", base); m != nil {
			return m
		}
	}
	return nil
}

func applyMuscleRoute(home string, req TurnRequest, live cognition.Model) cognition.Model {
	cfg := LoadConfig(home)
	policy := muscleRoutePolicy(cfg)
	sessionProv := ""
	if req.Provider != nil {
		sessionProv = strings.TrimSpace(*req.Provider)
	}
	cfgProv := cfgString(cfg, "llm_provider", "")
	cfgURL := cfgString(cfg, "llm_base_url", "")
	// Auto-discovery must not replace a selected local endpoint with an
	// unrelated service listening on a common local port.
	selected := strings.ToLower(firstNonEmpty(sessionProv, cfgProv))
	if policy == "auto" && (selected == "custom" || strings.HasPrefix(selected, "custom-") || selected == "anthropic") {
		if a, ok := live.(*providers.Anthropic); ok && providers.IsLocalBaseURL(a.BaseURL) && a.Model != "" {
			return live
		}
		if oc, ok := live.(*providers.OpenAICompat); ok && providers.IsLocalBaseURL(oc.BaseURL) && oc.Model != "" && oc.Model != "default" {
			return live
		}
	}
	activeCloud := false
	if sessionProv != "" && !isLocalChatProvider(sessionProv, "") {
		activeCloud = true
	} else if sessionProv == "" && cfgProv != "" && !isLocalChatProvider(cfgProv, cfgURL) {
		activeCloud = true
	}
	kind := ""
	if req.PlanMode {
		kind = "coding"
	}
	rmb := rmbChatModel(home, cfg)
	hasMind := rmb != nil && anyBoolDef(loadRmbJSON(home)["enabled"], false)
	local := discoveredLocalModel(home, cfg)
	frontier := frontierChatModel(home, cfg)
	easyOn := mindHandlesEasyChats(cfg)
	// Attachments make a turn ineligible for the easy-chat divert.
	if len(req.Attachments) > 0 {
		easyOn = false
	}
	target := muscleRouteTarget(policy, req.Prompt, kind, sessionProv, cfgProv, hasMind, rmb != nil, local != nil, frontier != nil, activeCloud, easyOn)
	switch target {
	case "mind":
		if model, ok := rmb.(*providers.OpenAICompat); ok && model != nil {
			helper := *model
			helper.NoTools = true
			return &helper
		}
	case "rmb":
		if rmb != nil {
			return rmb
		}
	case "local":
		if local != nil {
			return local
		}
	case "frontier":
		if frontier != nil {
			return frontier
		}
	}
	return live
}

// answeringModelMeta describes the live model for the UI, the log, and the
// persisted assistant message. Unwraps a GPU schedule wrapper.
func answeringModelMeta(m cognition.Model) (id, label, provider string) {
	if g, ok := m.(*gpuScheduledModel); ok {
		m = g.inner
	}
	switch oc := m.(type) {
	case *providers.OpenAICompat:
		if oc == nil {
			return "", "", ""
		}
		id = strings.TrimSpace(oc.Model)
		base := strings.TrimSpace(oc.BaseURL)
		if strings.EqualFold(id, "qwen35-4b-mind") || (isLocalURL(base) && strings.Contains(base, fmt.Sprintf(":%d", visionDefaultPort)) && !strings.EqualFold(id, "vision-decoder")) {
			return firstNonEmpty(id, "qwen35-4b-mind"), "Qwen3.5-4B mind", "mind"
		}
		if isLocalURL(base) && isManagedRmbURL(base) {
			return firstNonEmpty(id, "rmb"), firstNonEmpty(localModelName(id), "RMB"), "rmb"
		}
		if isLocalURL(base) {
			return firstNonEmpty(id, "local"), firstNonEmpty(localModelName(id), "local model"), "local"
		}
		prov := strings.TrimSpace(oc.Family)
		if prov == "" {
			prov = "cloud"
		}
		return id, firstNonEmpty(id, "cloud model"), prov
	case *providers.Anthropic:
		if oc == nil {
			return "", "", ""
		}
		id = strings.TrimSpace(oc.Model)
		return id, firstNonEmpty(id, "Claude"), "anthropic"
	default:
		return "", "", ""
	}
}

func isMindChatModel(m cognition.Model) bool {
	_, label, provider := answeringModelMeta(m)
	return provider == "mind" || strings.Contains(strings.ToLower(label), "4b mind")
}

func emitAnsweringModel(emit func(string), live cognition.Model, divertedFromCloud bool) {
	id, label, provider := answeringModelMeta(live)
	if label == "" && id == "" {
		return
	}
	shown := firstNonEmpty(label, id)
	log.Printf("chat answered by %s (provider=%s model=%s)", shown, provider, id)
	if emit == nil {
		return
	}
	status := "Answering with " + shown + "."
	if divertedFromCloud && provider == "mind" {
		status = "Answering with the local " + shown + " to save tokens."
	}
	emit("@@status:" + status + "\n")
	payload, err := json.Marshal(map[string]any{
		"model":    firstNonEmpty(id, shown),
		"label":    shown,
		"provider": provider,
	})
	if err == nil {
		emit("@@model:" + string(payload) + "\n")
		emit("@@usage:" + string(payload) + "\n")
	}
}

func selectedProviderIsCloud(req TurnRequest, home string) bool {
	cfg := LoadConfig(home)
	sessionProv := ""
	if req.Provider != nil {
		sessionProv = strings.TrimSpace(*req.Provider)
	}
	cfgProv := cfgString(cfg, "llm_provider", "")
	cfgURL := cfgString(cfg, "llm_base_url", "")
	if sessionProv != "" {
		return !isLocalChatProvider(sessionProv, "")
	}
	return cfgProv != "" && !isLocalChatProvider(cfgProv, cfgURL)
}

func parseAnsweringModelToken(token string) *string {
	if !strings.HasPrefix(token, "@@model:") {
		return nil
	}
	raw := strings.TrimSpace(token[len("@@model:"):])
	var meta struct {
		Model string `json:"model"`
		Label string `json:"label"`
	}
	if json.Unmarshal([]byte(raw), &meta) != nil {
		return nil
	}
	name := strings.TrimSpace(firstNonEmpty(meta.Label, meta.Model))
	if name == "" {
		return nil
	}
	return &name
}

// isManagedRmbURL says whether base is Remedy's own local runtime: on the
// default port, or on the port its settings name (owners move it off 8787).
func isManagedRmbURL(base string) bool {
	if strings.Contains(base, fmt.Sprintf(":%d", rmbDefaultPort)) {
		return true
	}
	disk := loadRmbJSON(ResolveHomeDir(""))
	if len(disk) == 0 {
		return false
	}
	port := anyInt(mergeRmbState(disk)["port"], rmbDefaultPort)
	return strings.Contains(base, fmt.Sprintf(":%d/", port)) || strings.HasSuffix(strings.TrimRight(base, "/"), fmt.Sprintf(":%d", port))
}

// localModelName is a local model's id as people say it: a llama.cpp server
// names its model by the file path, so ".../Gemma-Q8_0.gguf" shows as
// "Gemma-Q8_0". "default" means no name was given.
func localModelName(id string) string {
	id = strings.TrimSpace(id)
	if strings.EqualFold(id, "default") {
		return ""
	}
	if i := strings.LastIndexFunc(id, func(r rune) bool { return r == '/' || r == '\\' }); i >= 0 {
		id = id[i+1:]
	}
	return strings.TrimSuffix(strings.TrimSuffix(id, ".gguf"), ".GGUF")
}
