package httpapi

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/providers"
)

// ResolveListenModel picks an OpenAI-compatible live model when settings+secret
// (including xAI OAuth) are ready, or an opted-in local RMB host.
func ResolveListenModel(home string) cognition.Model {
	return ResolveChatModel(home, "", "", "")
}

// ResolveChatModel resolves the chat muscle for a turn.
//
// Order:
//  1. Explicit provider/model/baseURL (session bind) when credentials are ready
//  2. Global config provider when the bind is missing credentials (or unset)
//  3. Optional RMB host when enabled and listening
//  4. Explicit setup error; synthetic replies are reserved for fixtures
func ResolveChatModel(home, provider, model, baseURL string) cognition.Model {
	return resolveChatModel(home, provider, model, baseURL, "")
}

// resolveChatModel is ResolveChatModel with an optional provider to skip
// (used after a credentialed provider returns 401/402/403 at chat time).
func resolveChatModel(home, provider, model, baseURL, excludeProvider string) cognition.Model {
	home = ResolveHomeDir(home)
	cfg := LoadConfig(home)
	exclude := strings.ToLower(strings.TrimSpace(excludeProvider))

	explicitProv := strings.TrimSpace(provider)
	explicitModel := strings.TrimSpace(model)
	explicitURL := strings.TrimSpace(baseURL)
	// Sessions bind provider/model, not a URL. Reuse the configured endpoint
	// for that provider before probing a catalog default (especially custom).
	if explicitURL == "" && explicitProv != "" && strings.EqualFold(explicitProv, cfgString(cfg, "llm_provider", "")) {
		explicitURL = cfgString(cfg, "llm_base_url", "")
	}

	if !providerExcluded(explicitProv, exclude) {
		if m := tryLiveModel(home, cfg, explicitProv, explicitModel, explicitURL); m != nil {
			return m
		}
	}

	// Session bind to a provider without credentials must not take down chat —
	// fall through to the owner's configured active provider (e.g. xAI OAuth).
	cfgProv := cfgString(cfg, "llm_provider", envOr("REMEDY_LLM_PROVIDER", "openai"))
	cfgModel := cfgString(cfg, "llm_model", envOr("REMEDY_LLM_MODEL", ""))
	cfgURL := cfgString(cfg, "llm_base_url", envOr("REMEDY_LLM_BASE_URL", ""))
	sameAsExplicit := strings.EqualFold(strings.TrimSpace(cfgProv), explicitProv) &&
		(explicitModel == "" || strings.EqualFold(explicitModel, strings.TrimSpace(cfgModel))) &&
		(explicitURL == "" || strings.EqualFold(explicitURL, strings.TrimSpace(cfgURL)))
	if !sameAsExplicit && !providerExcluded(cfgProv, exclude) {
		if m := tryLiveModel(home, cfg, cfgProv, cfgModel, cfgURL); m != nil {
			return m
		}
	}

	if !providerExcluded("rmb", exclude) && anyBoolDef(loadRmbJSON(home)["enabled"], false) {
		if m := rmbChatModel(home, cfg); m != nil {
			return m
		}
	}

	// Connected, but no model chosen and the provider names no default:
	// Remedy does not pick one, so say what the owner needs to do.
	if prov := strings.ToLower(strings.TrimSpace(cfgProv)); prov != "" && strings.TrimSpace(cfgModel) == "" {
		if key := resolveProviderAPIKey(cfg, prov, home); providerCredentialsReady(cfg, prov, key) {
			label := prov
			if meta, ok := providerCatalog[prov]; ok && meta.Label != "" {
				label = meta.Label
			}
			return unavailableModel{reason: "Choose a model for " + label + " in Settings: the provider does not " +
				"name a default, and Remedy does not pick one for you."}
		}
	}
	return unavailableModel{}
}

var errModelUnavailable = errors.New("No chat model is available. Open Settings to connect a model provider or start a local model, then try again.")

type unavailableModel struct {
	// reason, when set, says what the owner can do (choose a model).
	reason string
}

func (unavailableModel) ContextWindow() int { return 0 }

func (m unavailableModel) Stream(context.Context, cognition.Turn) (<-chan cognition.ModelEvent, error) {
	if m.reason != "" {
		return nil, errors.New(m.reason)
	}
	return nil, errModelUnavailable
}

func providerExcluded(provider, excludeLower string) bool {
	if excludeLower == "" {
		return false
	}
	return strings.ToLower(strings.TrimSpace(provider)) == excludeLower
}

// isProviderUnusableError reports auth/billing failures where a key exists but
// chat cannot proceed (e.g. Poe 402 subscription required). Callers should
// fall back to another provider rather than hard-fail the turn.
func isProviderUnusableError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, prefix := range []string{"openai-compat http ", "anthropic http "} {
		for _, status := range []string{"401", "402", "403"} {
			if strings.Contains(msg, prefix+status) {
				return true
			}
		}
	}
	// Some gateways wrap status differently but still surface subscription/billing.
	if strings.Contains(msg, "requires an active") && strings.Contains(msg, "subscription") {
		return true
	}
	if strings.Contains(msg, "insufficient credits") || strings.Contains(msg, "payment required") {
		return true
	}
	return false
}

// tryLiveModel builds the adapter for one credentialed provider: Anthropic
// gets the native Claude adapter (prompt caching, adaptive thinking, strict
// tools, usage); everything else stays on the OpenAI-compatible client.
func tryLiveModel(home string, cfg ConfigMap, provider, model, baseURL string) cognition.Model {
	rawProvider := strings.TrimSpace(provider)
	if rawProvider == "" {
		return nil
	}
	rawModel := strings.TrimSpace(model)
	rawURL := strings.TrimSpace(baseURL)
	prov, modelID, urlOut := normalizeLLMSettings(rawProvider, rawModel, rawURL)
	var rmbWindow int
	if prov == "rmb" {
		disk := loadRmbJSON(home)
		if len(disk) > 0 {
			state := mergeRmbState(disk)
			managedURL := anyString(state["base_url"])
			if rawURL == "" {
				rawURL = managedURL
			}
			if strings.TrimRight(rawURL, "/") == strings.TrimRight(managedURL, "/") {
				rmbWindow = max(2048, anyInt(state["ctx_size"], rmbDefaultCtx)) /
					max(1, anyInt(state["parallel"], 1))
			}
		}
	}

	meta, ok := mergedProviderCatalog(cfg)[prov]
	if !ok {
		meta = providerCatalog[prov]
	}
	// Hidden-URL providers drop a leftover catalog URL from another provider
	// and otherwise use the catalog endpoint. Typable providers keep a
	// caller- or catalog-supplied URL (including a test/mock endpoint).
	urlOut = effectiveBaseURL(prov, rawURL)
	if providerShowsBaseURL(prov) && rawURL == "" {
		if catalogURL := strings.TrimSpace(meta.BaseURL); catalogURL != "" {
			urlOut = catalogURL
		}
	}
	if rawModel != "" {
		modelID = rawModel
	} else if modelID == "" && len(meta.Models) > 0 {
		// User-defined providers may list their own models in config.
		modelID = meta.Models[0].ID
	}

	key := resolveProviderAPIKey(cfg, prov, home)
	if modelID == "" {
		modelID = pickEndpointModel(cfg, prov, urlOut, key)
	}
	if !providerCredentialsReady(cfg, prov, key) {
		return nil
	}
	if strings.TrimSpace(urlOut) == "" {
		return nil
	}
	// Local providers are "credential-ready" without a key, but must actually
	// be listening — otherwise fall through to the active cloud provider.
	if prov == "ollama" || prov == "rmb" || prov == "llamacpp" || (prov == "custom" && isLocalURL(urlOut)) {
		if !openaiEndpointReachable(urlOut) {
			return nil
		}
	}
	if strings.TrimSpace(modelID) == "" {
		if prov == "ollama" || prov == "rmb" || prov == "llamacpp" || prov == "custom" {
			modelID = "default"
		} else {
			return nil
		}
	}
	window := rmbWindow
	var params providers.LocalParameters
	if window == 0 {
		window, params = customLocalOptions(prov, urlOut, key, modelID)
	}
	// With Sleev on, a cloud provider's requests go through the gateway.
	urlOut, routeHeaders := sleevRoute(cfg, prov, urlOut)
	if prov == "anthropic" {
		if k := strings.TrimSpace(key); k != "" && !isPlaceholderKey(k) {
			return &providers.Anthropic{
				BaseURL: urlOut, APIKey: k, Model: modelID, Headers: routeHeaders,
				Gen: generationOptionsFor(cfg, prov, modelID),
			}
		}
		// No usable key: fall through so the caller can try the owner's
		// configured provider instead of binding a dead adapter.
		return nil
	}
	return &providers.OpenAICompat{
		BaseURL:     urlOut,
		APIKey:      firstNonEmpty(key, "unused"),
		Model:       modelID,
		NCtx:        window,
		LocalParams: params,
		NoAuth:      savedWithoutKey(cfg, prov),
		Family:      providers.FamilyFor(prov),
		Gen:         generationOptionsFor(cfg, prov, modelID),
		Headers:     routeHeaders,
	}
}

func openaiEndpointReachable(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return false
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 {
		return false
	}
	return visionPortOpen(host, n)
}
