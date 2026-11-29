package livevault

import (
	"context"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVaultSeparateUnlockOverPinnedTLS(t *testing.T) {
	const password = "disposable vault passphrase fixture"
	v, err := NewVerifier([]byte(password))
	if err != nil {
		t.Fatal(err)
	}
	gate, err := NewGate(v, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, "protected fixture session")
	}))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	gate.now = func() time.Time { return now }
	host := httptest.NewTLSServer(gate)
	defer host.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: host.Certificate().Raw})
	client, err := NewClient(host.URL, cert)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	check := func(token string, status int) {
		t.Helper()
		resp, err := client.Get(ctx, "/api/sessions", token)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || (status == 200) != strings.Contains(string(body), "protected fixture session") {
			t.Fatalf("unexpected protected response %d: %q %v", resp.StatusCode, body, err)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("missing no-store directive: %q", got)
		}
	}

	check("", http.StatusUnauthorized)
	if _, err := client.Unlock(ctx, []byte("different Windows account password")); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("vault accepted a different password: %v", err)
	}
	if _, err := client.Unlock(ctx, []byte(password)); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("vault did not rate-limit unlock attempts: %v", err)
	}
	now = now.Add(attemptInterval)
	token, err := client.Unlock(ctx, []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	check(token, http.StatusOK)
	if err := client.Lock(ctx, token); err != nil {
		t.Fatal(err)
	}
	check(token, http.StatusUnauthorized)
	now = now.Add(attemptInterval)
	token, err = client.Unlock(ctx, []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(leaseDuration)
	check(token, http.StatusUnauthorized)

	plain := httptest.NewRecorder()
	gate.ServeHTTP(plain, httptest.NewRequest("POST", "http://127.0.0.1/v1/unlock", nil))
	if plain.Code != http.StatusForbidden {
		t.Fatalf("plain HTTP reached unlock: %d", plain.Code)
	}
	browser := httptest.NewRequest("POST", "https://127.0.0.1/v1/unlock", nil)
	browser.Header.Set("Origin", "https://example.invalid")
	refused := httptest.NewRecorder()
	gate.ServeHTTP(refused, browser)
	if refused.Code != http.StatusForbidden {
		t.Fatalf("browser origin reached unlock: %d", refused.Code)
	}
	if _, err := NewClient("http://127.0.0.1:12345", cert); err == nil {
		t.Fatal("client accepted unencrypted HTTP")
	}
	if _, err := NewClient("https://192.0.2.1:12345", cert); err == nil {
		t.Fatal("client accepted a non-loopback destination")
	}
}

func TestVaultSeparateUnlockRevokesActiveRequest(t *testing.T) {
	const passphrase = "disposable vault streaming passphrase"
	verifier, err := NewVerifier([]byte(passphrase))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	gate, err := NewGate(verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		w.WriteHeader(http.StatusNoContent)
	}))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(gate)
	defer server.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	client, err := NewClient(server.URL, cert)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	token, err := client.Unlock(ctx, []byte(passphrase))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		resp, err := client.Get(ctx, "/api/active-turn", token)
		if err == nil {
			err = resp.Body.Close()
		}
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("protected request never began")
	}
	if err := client.Lock(ctx, token); err != nil {
		t.Fatalf("locking did not cancel and drain the active request: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
