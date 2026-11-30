package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

func TestVaultGoogleLocalCallbackRequiresStateAndUsesOnlySelectedReadScope(t *testing.T) {
	_, home := newGMCFake(t, "", 0, "", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			gmcJSON(w, map[string]any{"access_token": "vault-test-access", "refresh_token": "vault-test-refresh",
				"scope": googlePermissionScopes[googleCalendarRead], "expires_in": 3600})
		case "/cal/calendars/primary/events":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer vault-test-access" {
				t.Error("protected calendar read did not use selected permission")
			}
			gmcJSON(w, map[string]any{"items": []map[string]any{{"id": "fixture", "summary": "Vault calendar event"}}})
		default:
			http.NotFound(w, r)
		}
	})
	oldUser := googleUserInfoEndpoint
	googleUserInfoEndpoint = googleTokenEndpoint
	t.Cleanup(func() { googleUserInfoEndpoint = oldUser })
	link := &vaultGoogle{home: home}
	t.Cleanup(link.close)
	invoke := func(handler http.HandlerFunc, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(http.MethodPost, "https://127.0.0.1/", strings.NewReader(body)))
		return w
	}
	if got := invoke(link.start, `{"consent":true,"permissions":["mail_send"]}`); got.Code != 400 {
		t.Fatalf("write permission accepted: %d", got.Code)
	}
	got := invoke(link.start, `{"consent":true,"permissions":["calendar_read"]}`)
	if got.Code != 200 {
		t.Fatalf("start HTTP %d: %s", got.Code, got.Body.String())
	}
	var authorization map[string]string
	if err := json.Unmarshal(got.Body.Bytes(), &authorization); err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(authorization["auth_url"])
	if err != nil {
		t.Fatal(err)
	}
	scopes := address.Query().Get("scope")
	if !strings.Contains(scopes, googlePermissionScopes[googleCalendarRead]) ||
		strings.Contains(scopes, googlePermissionScopes[googleMailRead]) ||
		address.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected OAuth URL: %s", address)
	}
	state := authorization["state"]
	finishBody, _ := json.Marshal(map[string]string{"state": state})
	if pending := invoke(link.finish, string(finishBody)); pending.Code != 200 || !strings.Contains(pending.Body.String(), "pending") {
		t.Fatal("missing pending state")
	}
	callback := func(state string) int {
		resp, err := http.Get(authorization["redirect_uri"] + "?" + url.Values{"state": {state}, "code": {"synthetic-code"}}.Encode())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	if callback("unrelated") != 404 || callback(state) != 200 || callback(state) != 409 {
		t.Fatal("unexpected callback or replay handling")
	}
	if finished := invoke(link.finish, string(finishBody)); finished.Code != 200 || !strings.Contains(finished.Body.String(), "connected") {
		t.Fatalf("finish: %d %s", finished.Code, finished.Body.String())
	}
	if replay := invoke(link.finish, string(finishBody)); replay.Code != 410 {
		t.Fatal("OAuth completion replay accepted")
	}
	sealed, err := os.ReadFile(googleTokensPath(home))
	if err != nil || strings.Contains(string(sealed), "vault-test-refresh") {
		t.Fatalf("connected credential not sealed: %v", err)
	}
	vault := vaultTools{home: home}
	cal := cognition.ToolCall{Name: "vault_calendar_list", Input: json.RawMessage(`{}`)}
	mail := cognition.ToolCall{Name: "vault_gmail_list"}
	if vault.Decide(context.Background(), cal) != cognition.Allow || vault.Decide(context.Background(), mail) != cognition.Deny {
		t.Fatal("protected tools did not honor granted permission")
	}
	result := vault.Execute(context.Background(), cal)
	if result.Err != "" || !strings.Contains(string(result.Output), "Vault calendar event") {
		t.Fatalf("protected calendar read: %s %s", result.Err, result.Output)
	}
}
