// Package livevault authorizes local clients to a data-only profile broker.
package livevault

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

const (
	maxPassphraseBytes = 1024
	leaseDuration      = 15 * time.Minute
	attemptInterval    = time.Second
)

// Verifier belongs in the broker's private directory. It never contains the
// original unlock passphrase. Parameters are fixed for this schema version.
type Verifier struct {
	Version int      `json:"version"`
	Salt    [16]byte `json:"salt"`
	Hash    [32]byte `json:"hash"`
}

func NewVerifier(passphrase []byte) (Verifier, error) {
	if !validPassphrase(passphrase) {
		return Verifier{}, errors.New("vault passphrase must have at least 16 characters and no more than 1024 bytes")
	}
	v := Verifier{Version: 1}
	rand.Read(v.Salt[:])
	derived := derive(passphrase, v.Salt[:])
	copy(v.Hash[:], derived)
	clear(derived)
	return v, nil
}

func validPassphrase(phrase []byte) bool {
	return len(phrase) <= maxPassphraseBytes && utf8.Valid(phrase) && utf8.RuneCount(phrase) >= 16
}

func derive(phrase, salt []byte) []byte {
	return secret.DeriveVaultUnlock(phrase, salt)
}

type Gate struct {
	data     http.Handler
	verifier Verifier
	now      func() time.Time

	// Unlock attempts are global and limited before expensive derivation.
	attemptMu   sync.Mutex
	nextAttempt time.Time

	// The barrier serializes exports against profile operations. The separate
	// lease pointer lets lock cancel active requests before taking the barrier.
	leaseMu sync.RWMutex
	active  atomic.Pointer[leaseState]
}

type leaseState struct {
	hash    [32]byte
	expires time.Time
	ctx     context.Context
	cancel  context.CancelFunc
}

func NewGate(verifier Verifier, data http.Handler) (*Gate, error) {
	if verifier.Version != 1 || verifier.Salt == [16]byte{} || verifier.Hash == [32]byte{} || data == nil {
		return nil, errors.New("invalid vault verifier or data handler")
	}
	return &Gate{data: data, verifier: verifier, now: time.Now}, nil
}

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// No plain HTTP, CORS, or browser-origin requests reach the unlock or data
	// handlers. The client must authenticate the TLS endpoint independently.
	if r.TLS == nil || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		http.Error(w, "vault requires a trusted local client over TLS", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case "/v1/unlock":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		g.unlock(w, r)
	case "/v1/lock":
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		lease := g.authorized(r)
		if lease == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		lease.cancel()
		g.leaseMu.Lock()
		defer g.leaseMu.Unlock()
		g.active.CompareAndSwap(lease, nil)
		w.WriteHeader(http.StatusNoContent)
	default:
		// A host-tool reply completes an existing read-barrier operation. It
		// changes no profile state and must reach a turn while an export waits.
		parts := strings.Split(r.URL.Path, "/")
		hostReply := r.Method == http.MethodPost && r.URL.RawPath == "" &&
			len(parts) == 6 && parts[0] == "" && parts[1] == "api" && parts[2] == "sessions" &&
			parts[4] == "host-tool-result" && validHostReplySegment(parts[3]) && validHostReplySegment(parts[5])
		if r.URL.Path == "/api/profile/backup" {
			// Take a consistent snapshot across the database, attachments, and logs.
			g.leaseMu.Lock()
			defer g.leaseMu.Unlock()
		} else if !hostReply {
			g.leaseMu.RLock()
			defer g.leaseMu.RUnlock()
		}
		lease := g.authorized(r)
		if lease == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stop := context.AfterFunc(lease.ctx, cancel)
		defer stop()
		g.data.ServeHTTP(w, r.WithContext(ctx))
	}
}

func validHostReplySegment(segment string) bool {
	return segment != "" && segment != "." && segment != ".."
}

func (g *Gate) unlock(w http.ResponseWriter, r *http.Request) {
	// A text payload avoids decoding a passphrase into multiple immutable
	// strings. It is bounded even when a peer sends chunked input.
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if !g.attemptMu.TryLock() {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	defer g.attemptMu.Unlock()
	if g.now().Before(g.nextAttempt) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	g.nextAttempt = g.now().Add(attemptInterval)
	phrase, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPassphraseBytes))
	defer clear(phrase)
	if err != nil || !validPassphrase(phrase) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	actual := derive(phrase, g.verifier.Salt[:])
	defer clear(actual)
	if subtle.ConstantTimeCompare(actual, g.verifier.Hash[:]) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	var secret [32]byte
	rand.Read(secret[:])
	token := hex.EncodeToString(secret[:])
	clear(secret[:])
	if previous := g.active.Load(); previous != nil {
		previous.cancel()
	}
	g.leaseMu.Lock()
	defer g.leaseMu.Unlock()
	expires := g.now().Add(leaseDuration)
	ctx, cancel := context.WithDeadline(context.Background(), expires)
	g.active.Store(&leaseState{hash: sha256.Sum256([]byte(token)), expires: expires, ctx: ctx, cancel: cancel})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}{Token: token, ExpiresAt: expires})
}

func (g *Gate) authorized(r *http.Request) *leaseState {
	lease := g.active.Load()
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if lease == nil || !ok || len(token) != 64 || !g.now().Before(lease.expires) || lease.ctx.Err() != nil {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(sum[:], lease.hash[:]) != 1 {
		return nil
	}
	return lease
}
