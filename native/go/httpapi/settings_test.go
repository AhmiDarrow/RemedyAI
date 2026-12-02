package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

func TestLocalBootstrapLoopback(t *testing.T) {
	home := t.TempDir()
	const token = "bootstrap-token-not-sec"
	t.Setenv("REMEDY_HTTP_BOOTSTRAP", "1")
	t.Setenv("REMEDY_API_AUTH", "1")
	if !peerLookupSupported() {
		// macOS/BSD need a one-time link (bootstrap_same_user_test.go).
		stubPeer(t, true, nil)
	}
	base, shutdown := startTestServer(t, Config{
		Token:   token,
		HomeDir: home,
		Version: "0.50.2",
	})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}

	resp, err := client.Get(base + "/api/auth/local-bootstrap")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.StatusCode, raw)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["token"] != token {
		t.Fatalf("token=%v", body["token"])
	}
	if body["auth_required"] != true {
		t.Fatalf("auth_required=%v", body["auth_required"])
	}
}

func TestLocalBootstrapRefusesNavigation(t *testing.T) {
	home := t.TempDir()
	const token = "bootstrap-token-not-sec"
	t.Setenv("REMEDY_HTTP_BOOTSTRAP", "1")
	t.Setenv("REMEDY_API_AUTH", "1")
	if !peerLookupSupported() {
		stubPeer(t, true, nil)
	}
	base, shutdown := startTestServer(t, Config{Token: token, HomeDir: home})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}
	get := func(mode string) (int, string) {
		req, err := http.NewRequest(http.MethodGet, base+"/api/auth/local-bootstrap", nil)
		if err != nil {
			t.Fatal(err)
		}
		if mode != "" {
			req.Header.Set("Sec-Fetch-Mode", mode)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	for _, mode := range []string{"navigate", "Navigate"} {
		code, body := get(mode)
		if code != http.StatusForbidden || strings.Contains(body, token) {
			t.Fatalf("mode=%s status=%d body=%s", mode, code, body)
		}
	}
	// What the SPA's fetch sends, and what curl / Python send.
	for _, mode := range []string{"cors", "same-origin", ""} {
		if code, body := get(mode); code != http.StatusOK || !strings.Contains(body, token) {
			t.Fatalf("mode=%q status=%d body=%s", mode, code, body)
		}
	}
}

func TestLocalBootstrapDisabled(t *testing.T) {
	home := t.TempDir()
	const token = "bootstrap-token-not-sec"
	t.Setenv("REMEDY_HTTP_BOOTSTRAP", "0")
	base, shutdown := startTestServer(t, Config{Token: token, HomeDir: home})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(base + "/api/auth/local-bootstrap")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	if body["error"] != "http_bootstrap_disabled" {
		t.Fatalf("body=%s", raw)
	}
}

func TestLocalBootstrapHostRebindingBlocked(t *testing.T) {
	home := t.TempDir()
	const token = "bootstrap-token-not-sec"
	t.Setenv("REMEDY_HTTP_BOOTSTRAP", "1")
	base, shutdown := startTestServer(t, Config{Token: token, HomeDir: home})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequest(http.MethodGet, base+"/api/auth/local-bootstrap", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "evil.example"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status=%d", resp.StatusCode)
	}
}

func TestSettingsFirstRunRoundTrip(t *testing.T) {
	home := t.TempDir()
	const token = "settings-token-not-sec!"
	t.Setenv("REMEDY_HOME", home)
	t.Setenv("REMEDY_HTTP_BOOTSTRAP", "1")
	base, shutdown := startTestServer(t, Config{
		Token:   token,
		HomeDir: home,
		Version: "0.50.2",
	})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}
	auth := func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
	}

	// GET — no config yet → needs_setup.
	req, err := http.NewRequest(http.MethodGet, base+"/api/settings", nil)
	if err != nil {
		t.Fatal(err)
	}
	auth(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", resp.StatusCode, raw)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["version"] != "0.50.2" {
		t.Fatalf("version=%v", got["version"])
	}
	if got["config_exists"] != false {
		t.Fatalf("config_exists=%v", got["config_exists"])
	}
	if got["needs_setup"] != true || got["setup_completed"] != false {
		t.Fatalf("setup flags=%v / %v", got["needs_setup"], got["setup_completed"])
	}
	if _, ok := got["agent_gender"]; !ok {
		t.Fatal("agent_gender missing")
	}
	if got["llm_api_key_set"] != false {
		t.Fatalf("llm_api_key_set=%v", got["llm_api_key_set"])
	}

	// PUT — first-run wizard save.
	body := `{
		"llm_provider":"openai",
		"llm_model":"gpt-4o-mini",
		"llm_base_url":"https://api.openai.com/v1",
		"llm_api_key":"sk-test-not-a-real-key-abcdef",
		"name":"Remedy",
		"user_name":"Ahmi",
		"agent_gender":"neutral",
		"setup_completed":true,
		"http_bootstrap":true,
		"close_to_tray":true
	}`
	req, err = http.NewRequest(http.MethodPut, base+"/api/settings", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	auth(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", resp.StatusCode, raw)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved["status"] != "saved" {
		t.Fatalf("saved=%s", raw)
	}
	if saved["llm_provider"] != "openai" {
		t.Fatalf("provider=%v", saved["llm_provider"])
	}

	// Secrets must not appear in config.toml.
	cfgPath := filepath.Join(home, "config.toml")
	cfgRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cfgRaw), "sk-test-not-a-real-key-abcdef") {
		t.Fatal("api key leaked into config.toml")
	}
	if !strings.Contains(string(cfgRaw), "setup_completed = true") {
		t.Fatalf("setup_completed missing: %s", cfgRaw)
	}

	// Key landed in secure store.
	if secret.GetProviderSecret(home, "openai") != "sk-test-not-a-real-key-abcdef" {
		t.Fatal("provider key not stored")
	}

	// GET after save — setup done, key set, no raw secret.
	req, err = http.NewRequest(http.MethodGet, base+"/api/settings", nil)
	if err != nil {
		t.Fatal(err)
	}
	auth(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["needs_setup"] != false || got["setup_completed"] != true {
		t.Fatalf("after save setup flags=%v / %v", got["needs_setup"], got["setup_completed"])
	}
	if got["llm_api_key_set"] != true {
		t.Fatalf("llm_api_key_set=%v", got["llm_api_key_set"])
	}
	if got["user_name"] != "Ahmi" {
		t.Fatalf("user_name=%v", got["user_name"])
	}
	if got["agent_gender"] != "neutral" {
		t.Fatalf("agent_gender=%v", got["agent_gender"])
	}
	blob, _ := json.Marshal(got)
	if strings.Contains(string(blob), "sk-test-not-a-real-key-abcdef") {
		t.Fatal("raw key leaked in GET /api/settings")
	}
}

func TestSettingsEmptyPutIsNoop(t *testing.T) {
	home := t.TempDir()
	const token = "settings-token-not-sec!"
	base, shutdown := startTestServer(t, Config{Token: token, HomeDir: home})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequest(http.MethodPut, base+"/api/settings", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("status=%d body=%s", resp.StatusCode, raw)
	}
}

func TestSettingsRequiresAuth(t *testing.T) {
	home := t.TempDir()
	const token = "settings-token-not-sec!"
	base, shutdown := startTestServer(t, Config{Token: token, HomeDir: home})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(base + "/api/settings")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d", resp.StatusCode)
	}
}

func TestConfigStoreRoundTrip(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.toml")
	cfg := ConfigMap{
		"llm_provider":     "demo",
		"setup_completed":  true,
		"name":             "Remedy",
		"enabled_channels": []string{"cli", "telegram"},
		"vision": map[string]any{
			"enabled":  true,
			"model_id": "smolvlm2-2.2b",
		},
	}
	if err := WriteConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REMEDY_HOME", home)
	InvalidateConfigCache()
	got := LoadConfig(home)
	if cfgString(got, "llm_provider", "") != "demo" {
		t.Fatalf("got=%#v", got)
	}
	if !cfgBool(got, "setup_completed", false) {
		t.Fatal("setup_completed")
	}
	vision, ok := asStringMap(got["vision"])
	if !ok || coerceBool(vision["enabled"], false) != true {
		t.Fatalf("vision=%#v", got["vision"])
	}
}

func TestPublicMessengersIncludesFieldSchema(t *testing.T) {
	cfg := ConfigMap{
		"enabled_channels": []string{"cli", "telegram"},
		"telegram": map[string]any{
			"allow_chat_ids": []any{"1", "2"},
			"allow_all":      false,
		},
	}
	keys := map[string]bool{"ch:telegram:bot_token": true}
	got := publicMessengers(cfg, keys, t.TempDir())
	if len(got) < 9 {
		t.Fatalf("expected full catalog, got %d", len(got))
	}
	var tg map[string]any
	for _, row := range got {
		if row["id"] == "telegram" {
			tg = row
			break
		}
	}
	if tg == nil {
		t.Fatal("telegram missing")
	}
	if tg["enabled"] != true {
		t.Fatalf("enabled=%v", tg["enabled"])
	}
	if tg["token_set"] != true {
		t.Fatalf("token_set=%v", tg["token_set"])
	}
	if tg["status"] != "ready" {
		t.Fatalf("status=%v", tg["status"])
	}
	schema, ok := tg["field_schema"].([]map[string]any)
	if !ok || len(schema) < 3 {
		t.Fatalf("field_schema=%T %#v", tg["field_schema"], tg["field_schema"])
	}
	keysSeen := map[string]bool{}
	for _, f := range schema {
		keysSeen[fmt.Sprint(f["key"])] = true
	}
	for _, need := range []string{"bot_token", "allow_chat_ids", "allow_all"} {
		if !keysSeen[need] {
			t.Fatalf("missing field %s in %#v", need, schema)
		}
	}
	fields, _ := tg["fields"].(map[string]any)
	if fields["bot_token"] != nil {
		t.Fatalf("secret leaked in fields: %#v", fields)
	}
	list, _ := fields["allow_chat_ids"].([]string)
	if len(list) != 2 || list[0] != "1" {
		t.Fatalf("allow_chat_ids=%#v", fields["allow_chat_ids"])
	}
	var signal map[string]any
	for _, row := range got {
		if row["id"] == "signal" {
			signal = row
			break
		}
	}
	if signal == nil || signal["status"] != "needs_setup" {
		t.Fatalf("signal status=%v", signal)
	}
	if reason, _ := signal["status_reason"].(string); reason == "" {
		t.Fatal("signal needs status_reason")
	}
	health, _ := signal["health"].(map[string]any)
	if health == nil || health["cli_ok"] != false {
		t.Fatalf("signal health=%v", health)
	}
	if _, ok := health["java_ok"]; !ok {
		t.Fatalf("signal health missing java_ok: %v", health)
	}
	if _, ok := health["needs_java"]; !ok {
		t.Fatalf("signal health missing needs_java: %v", health)
	}
	sigSchema, _ := signal["field_schema"].([]map[string]any)
	if len(sigSchema) == 0 {
		t.Fatal("signal field_schema empty — SPA would show No fields yet")
	}
	for _, row := range got {
		if row["status"] == "partial" {
			t.Fatalf("%s still reports vague partial", row["id"])
		}
	}
}

func TestPublicMessengersWebhookNeedsTunnel(t *testing.T) {
	t.Setenv("REMEDY_PUBLIC_BASE_URL", "")
	t.Setenv("REMEDY_WEBHOOK_PUBLIC_URL", "")
	cfg := ConfigMap{
		"enabled_channels": []string{"cli", "whatsapp", "teams", "google_chat"},
		"whatsapp": map[string]any{
			"phone_number_id": "pn1",
		},
		"teams": map[string]any{
			"app_id": "aid",
		},
		"google_chat": map[string]any{},
	}
	keys := map[string]bool{
		"ch:whatsapp:access_token":           true,
		"ch:teams:app_password":              true,
		"ch:google_chat:access_token":        true,
		"ch:google_chat:refresh_token":       true,
		"ch:google_chat:oauth_client_id":     true,
		"ch:google_chat:oauth_client_secret": true,
	}
	got := publicMessengers(cfg, keys, t.TempDir())
	byID := map[string]map[string]any{}
	for _, row := range got {
		byID[fmt.Sprint(row["id"])] = row
	}
	for _, id := range []string{"whatsapp", "teams", "google_chat"} {
		row := byID[id]
		if row["status"] != "needs_setup" {
			t.Fatalf("%s status=%v want needs_setup", id, row["status"])
		}
		reason := strings.ToLower(fmt.Sprint(row["status_reason"]))
		if !strings.Contains(reason, "tunnel") && !strings.Contains(reason, "https") {
			t.Fatalf("%s reason=%q want tunnel hint", id, row["status_reason"])
		}
	}
	t.Setenv("REMEDY_PUBLIC_BASE_URL", "https://hooks.example.com")
	got2 := publicMessengers(cfg, keys, t.TempDir())
	byID2 := map[string]map[string]any{}
	for _, row := range got2 {
		byID2[fmt.Sprint(row["id"])] = row
	}
	for _, id := range []string{"whatsapp", "teams", "google_chat"} {
		if byID2[id]["status"] != "ready" {
			t.Fatalf("%s with tunnel status=%v reason=%v", id, byID2[id]["status"], byID2[id]["status_reason"])
		}
	}
}

func TestSettingsPutSnapsHiddenProviderBaseURL(t *testing.T) {
	home := t.TempDir()
	const token = "settings-token-not-sec!"
	t.Setenv("REMEDY_HOME", home)
	path := filepath.Join(home, "config.toml")
	if err := WriteConfig(path, ConfigMap{
		"llm_provider":    "anthropic",
		"llm_model":       "claude-haiku-4-5-20251001",
		"llm_base_url":    "https://openrouter.ai/api/v1",
		"setup_completed": true,
	}); err != nil {
		t.Fatal(err)
	}
	InvalidateConfigCache()
	base, shutdown := startTestServer(t, Config{Token: token, HomeDir: home})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}

	// Saving a key (or any LLM field) must persist the Anthropic catalog URL,
	// not the leftover OpenRouter endpoint.
	body := `{
		"llm_provider":"anthropic",
		"llm_model":"claude-haiku-4-5-20251001",
		"llm_base_url":"https://openrouter.ai/api/v1",
		"llm_api_key":"sk-ant-unit-test-not-real"
	}`
	req, err := http.NewRequest(http.MethodPut, base+"/api/settings", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", resp.StatusCode, raw)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(saved["llm_base_url"]); !strings.Contains(got, "api.anthropic.com") {
		t.Fatalf("saved llm_base_url=%v body=%s", saved["llm_base_url"], raw)
	}
	InvalidateConfigCache()
	cfg := LoadConfig(home)
	if got := cfgString(cfg, "llm_base_url", ""); got != "https://api.anthropic.com/v1" {
		t.Fatalf("config llm_base_url=%q", got)
	}
	if cfgString(cfg, "llm_model", "") != "claude-haiku-4-5-20251001" {
		t.Fatalf("model was rewritten: %q", cfgString(cfg, "llm_model", ""))
	}
}

func TestNormalizeSettingsPatchAllowsTurningDemoOff(t *testing.T) {
	patch := ConfigMap{
		"enabled_providers": []any{"anthropic", "xai"},
	}
	normalizeSettingsPatch(patch, ConfigMap{})
	list, _ := patch["enabled_providers"].([]string)
	for _, p := range list {
		if p == "demo" {
			t.Fatalf("demo was forced back on: %v", list)
		}
	}
	if len(list) != 2 || list[0] != "anthropic" || list[1] != "xai" {
		t.Fatalf("enabled_providers=%v", list)
	}
}

func TestSettingsThemeIsOneSharedChoice(t *testing.T) {
	home := t.TempDir()
	const token = "settings-token-not-sec!"
	base, shutdown := startTestServer(t, Config{Token: token, HomeDir: home})
	defer shutdown()
	client := &http.Client{Timeout: 60 * time.Second}
	call := func(method, body string) (int, map[string]any) {
		req, err := http.NewRequest(method, base+"/api/settings", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	// Nothing chosen yet: Dark Forest.
	if code, got := call(http.MethodGet, ""); code != http.StatusOK || got["theme"] != "forest" {
		t.Fatalf("default theme: %d %v", code, got["theme"])
	}
	if code, _ := call(http.MethodPut, `{"theme":"mecha"}`); code != http.StatusOK {
		t.Fatalf("set mecha: %d", code)
	}
	if _, got := call(http.MethodGet, ""); got["theme"] != "mecha" {
		t.Fatalf("theme after set: %v", got["theme"])
	}
	// It is the key the desktop reads from the file.
	raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil || !strings.Contains(string(raw), "[appearance]") || !strings.Contains(string(raw), `theme = "mecha"`) {
		t.Fatalf("config.toml: %v\n%s", err, raw)
	}
	if code, _ := call(http.MethodPut, `{"theme":"not-a-theme"}`); code == http.StatusOK {
		t.Fatal("an unknown theme must be refused")
	}
	if _, got := call(http.MethodGet, ""); got["theme"] != "mecha" {
		t.Fatalf("a refused theme must not change the choice: %v", got["theme"])
	}
}
