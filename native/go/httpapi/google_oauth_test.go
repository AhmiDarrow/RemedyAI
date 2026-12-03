package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const googleTestToken = "tok-google-test-not-a-secret"

func newGoogleTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	useTestGoogleSecureStorage(t)
	home := t.TempDir()
	t.Setenv("REMEDY_HOME", home)
	t.Setenv("REMEDY_GOOGLE_OAUTH_CLIENT_ID", "")
	t.Setenv("REMEDY_GOOGLE_OAUTH_CLIENT_SECRET", "")
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "")
	t.Setenv("REMEDY_GOOGLE_OAUTH_DEFAULT_CLIENT_ID", "")
	t.Setenv("REMEDY_GOOGLE_OAUTH_DEFAULT_CLIENT_SECRET", "")
	InvalidateConfigCache()
	s, err := New(Config{
		HomeDir: home,
		Token:   googleTestToken,
		DBPath:  filepath.Join(home, "memory.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, home
}

func doGoogleJSON(t *testing.T, s *Server, method, path string, body any) (int, map[string]any, string) {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Authorization", "Bearer "+googleTestToken)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	var payload map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &payload)
	return rr.Code, payload, rr.Body.String()
}

func TestGoogleStatusNotConfigured(t *testing.T) {
	s, _ := newGoogleTestServer(t)
	code, body, text := doGoogleJSON(t, s, http.MethodGet, "/api/assistant/google", nil)
	if code != http.StatusOK {
		t.Fatalf("status=%d %s", code, text)
	}
	if body["connected"] != false || body["provider"] != "google" {
		t.Fatalf("body=%v", body)
	}
	if body["sign_in_ready"] != false || body["setup_hint"] != "not_configured" {
		t.Fatalf("setup=%v", body)
	}
}

func TestGoogleSaveAppAndOAuthGates(t *testing.T) {
	s, _ := newGoogleTestServer(t)
	code, body, text := doGoogleJSON(t, s, http.MethodPut, "/api/assistant/google/app", map[string]any{
		"client_id":     "cid-from-api",
		"client_secret": "sec",
	})
	if code != http.StatusOK {
		t.Fatalf("save app %d %s", code, text)
	}
	app, _ := body["app"].(map[string]any)
	if app["client_id_set"] != true || app["client_secret_set"] != true {
		t.Fatalf("app=%v", app)
	}

	code, body, text = doGoogleJSON(t, s, http.MethodPost, "/api/assistant/google/oauth/start", map[string]any{
		"permissions": []string{googleMailSend},
	})
	if code != http.StatusForbidden {
		t.Fatalf("oauth without consent want 403 got %d %s", code, text)
	}

	code, _, text = doGoogleJSON(t, s, http.MethodPut, "/api/settings", map[string]any{
		"assistant": map[string]any{
			"privacy_ai_accepted":     true,
			"account_access_accepted": true,
		},
	})
	if code != http.StatusOK {
		t.Fatalf("settings %d %s", code, text)
	}

	code, _, text = doGoogleJSON(t, s, http.MethodPost, "/api/assistant/google/oauth/start", map[string]any{})
	if code != http.StatusForbidden {
		t.Fatalf("oauth without explicit permissions want 403 got %d %s", code, text)
	}
	code, body, text = doGoogleJSON(t, s, http.MethodPost, "/api/assistant/google/oauth/start", map[string]any{
		"permissions": []string{googleMailSend},
	})
	if code != http.StatusOK {
		t.Fatalf("oauth start %d %s", code, text)
	}
	if body["auth_url"] == nil || body["state"] == nil || body["status"] != "pending" {
		t.Fatalf("start body=%v", body)
	}
	authURL, _ := body["auth_url"].(string)
	if !strings.Contains(authURL, "accounts.google.com") || !strings.Contains(authURL, "code_challenge") {
		t.Fatalf("auth_url=%s", authURL)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("scope") != "openid email "+googlePermissionScopes[googleMailSend] || q.Has("include_granted_scopes") {
		t.Fatalf("unexpected OAuth permissions: %v", q.Get("scope"))
	}

	req := httptest.NewRequest(http.MethodGet, "/api/assistant/google/callback?code=x&state=bogus", nil)
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("callback status=%d", rr.Code)
	}
	ct := rr.Header().Get("Content-Type")
	if !strings.Contains(ct, "text/html") {
		t.Fatalf("content-type=%q", ct)
	}
}

func TestGoogleOAuthStartFailClosedWithoutClient(t *testing.T) {
	s, _ := newGoogleTestServer(t)
	_, _, text := doGoogleJSON(t, s, http.MethodPut, "/api/settings", map[string]any{
		"assistant": map[string]any{
			"privacy_ai_accepted":     true,
			"account_access_accepted": true,
		},
	})
	_ = text
	code, body, text := doGoogleJSON(t, s, http.MethodPost, "/api/assistant/google/oauth/start", map[string]any{})
	if code != http.StatusBadRequest {
		t.Fatalf("want 400 got %d %s", code, text)
	}
	detail, _ := body["detail"].(string)
	if !strings.Contains(detail, "REMEDY_GOOGLE_OAUTH_CLIENT_ID") {
		t.Fatalf("detail=%q", detail)
	}
}

func TestGoogleCallbackPublicNoBearer(t *testing.T) {
	s, _ := newGoogleTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/assistant/google/callback?error=access_denied", nil)
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status=%d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "Google sign-in failed") {
		t.Fatalf("body=%s", rr.Body.String())
	}
}

func TestGoogleOAuthUnavailableStorageDoesNotStart(t *testing.T) {
	s, _ := newGoogleTestServer(t)
	t.Setenv("REMEDY_GOOGLE_OAUTH_CLIENT_ID", "fixture-client")
	status, _, text := doGoogleJSON(t, s, http.MethodPut, "/api/settings", map[string]any{
		"assistant": map[string]any{"privacy_ai_accepted": true, "account_access_accepted": true},
	})
	if status != http.StatusOK {
		t.Fatalf("consent setup: %d %s", status, text)
	}
	googleCredentialStorage.(*googleKeyringProtector).get = func(string, string) (string, error) {
		return "", errors.New("locked fixture keyring")
	}
	status, body, text := doGoogleJSON(t, s, http.MethodPost, "/api/assistant/google/oauth/start", map[string]any{
		"permissions": []string{googleMailRead},
	})
	if status != http.StatusForbidden || body["auth_url"] != nil || !strings.Contains(text, errGoogleSecureStorageUnavailable.Error()) {
		t.Fatalf("unexpected sign-in response: %d %s", status, text)
	}
}

func TestGoogleOAuthCallbackRejectsWiderGrantAndDropsOldRefreshToken(t *testing.T) {
	s, home := newGoogleTestServer(t)
	t.Setenv("REMEDY_GOOGLE_OAUTH_CLIENT_ID", "local-fixture-client")
	code, _, body := doGoogleJSON(t, s, http.MethodPut, "/api/settings", map[string]any{
		"assistant": map[string]any{"privacy_ai_accepted": true, "account_access_accepted": true},
	})
	if code != http.StatusOK {
		t.Fatalf("consent setup: %d %s", code, body)
	}
	oldScope, _ := googleRequestedScopes([]string{googleMailRead})
	if err := saveGoogleTokens(home, googleTokens{RefreshToken: "previous-fixture", Scope: oldScope, RequestedScope: oldScope}); err != nil {
		t.Fatal(err)
	}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/userinfo" {
			_, _ = w.Write([]byte(`{"email":"fixture@example.test"}`))
			return
		}
		if r.FormValue("code_verifier") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		scope := googlePermissionScopes[googleMailSend]
		if r.FormValue("code") == "too-wide" {
			scope += " https://www.googleapis.com/auth/gmail.modify"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "next-fixture", "scope": scope})
	}))
	defer fake.Close()
	oldToken, oldUser := googleTokenEndpoint, googleUserInfoEndpoint
	googleTokenEndpoint, googleUserInfoEndpoint = fake.URL+"/token", fake.URL+"/userinfo"
	defer func() { googleTokenEndpoint, googleUserInfoEndpoint = oldToken, oldUser }()
	callback := func(authCode string) int {
		status, start, text := doGoogleJSON(t, s, http.MethodPost, "/api/assistant/google/oauth/start", map[string]any{
			"permissions": []string{googleMailSend},
		})
		state, _ := start["state"].(string)
		if status != http.StatusOK || state == "" {
			t.Fatalf("sign-in start: %d %s", status, text)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
			"/api/assistant/google/callback?"+url.Values{"code": {authCode}, "state": {state}}.Encode(), nil))
		return rec.Code
	}
	if got := callback("too-wide"); got != http.StatusBadRequest {
		t.Fatalf("wider grant returned %d", got)
	}
	if tokens := loadGoogleTokens(home); !tokens.permits(googleMailRead) || tokens.permits(googleMailSend) {
		t.Fatal("wider grant replaced the previous connection")
	}
	if got := callback("selected-only"); got != http.StatusOK {
		t.Fatalf("selected grant returned %d", got)
	}
	tokens := loadGoogleTokens(home)
	if !tokens.connected() || !tokens.permits(googleMailSend) || tokens.permits(googleMailRead) ||
		tokens.permits(googleCalendarEvents) || tokens.RefreshToken != "" {
		t.Fatal("successful reauthorization must replace both the prior grant and its refresh credential")
	}
}

func TestGoogleDisconnect(t *testing.T) {
	s, home := newGoogleTestServer(t)
	revoked := make(chan string, 1)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		revoked <- r.FormValue("token")
		w.WriteHeader(http.StatusOK)
	}))
	defer fake.Close()
	oldRevoke := googleRevokeEndpoint
	googleRevokeEndpoint = fake.URL
	defer func() { googleRevokeEndpoint = oldRevoke }()
	scopes, _ := googleRequestedScopes([]string{googleMailRead})
	if err := saveGoogleTokens(home, googleTokens{
		AccessToken:    "ya29.not-real",
		RefreshToken:   "1//not-real",
		ExpiresAt:      9999999999,
		Email:          "user@example.com",
		Scope:          scopes,
		RequestedScope: scopes,
	}); err != nil {
		t.Fatal(err)
	}
	code, body, text := doGoogleJSON(t, s, http.MethodDelete, "/api/assistant/google", nil)
	if code != http.StatusOK {
		t.Fatalf("disconnect %d %s", code, text)
	}
	google, _ := body["google"].(map[string]any)
	if google["connected"] != false {
		t.Fatalf("google=%v", google)
	}
	select {
	case token := <-revoked:
		if token != "1//not-real" {
			t.Fatal("disconnect should revoke the refresh credential when present")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("disconnect did not reach the test revocation endpoint")
	}
}
