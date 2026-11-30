package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

// PublicPaths need no Bearer token (health / readiness / loopback bootstrap).
var PublicPaths = map[string]struct{}{
	"/api/ping":                      {},
	"/api/status":                    {},
	"/api/turn-active":               {},
	"/api/auth/local-bootstrap":      {},
	"/api/assistant/google/callback": {}, // browser OAuth redirect; state is one-time
}

const unauthorizedDetail = "Missing or invalid Bearer token. " +
	"Desktop loads it automatically; CLI: REMEDY_API_KEY."

// bootstrapPath is the loopback token handout route.
const bootstrapPath = "/api/auth/local-bootstrap"

// AuthEnabled mirrors Python local_auth.auth_enabled().
func AuthEnabled() bool {
	flag := strings.ToLower(strings.TrimSpace(os.Getenv("REMEDY_API_AUTH")))
	switch flag {
	case "0", "false", "no", "off", "disable", "disabled":
		return false
	default:
		return true
	}
}

// ResolveToken returns REMEDY_API_KEY or the on-disk local API token
// (plaintext, DPAPI v2 / legacy envelopes, or local_api_token.posix fallback).
func ResolveToken(homeDir string) string {
	if !AuthEnabled() {
		return ""
	}
	if env := strings.TrimSpace(os.Getenv("REMEDY_API_KEY")); env != "" {
		return env
	}
	home := strings.TrimSpace(homeDir)
	if home == "" {
		home = strings.TrimSpace(os.Getenv("REMEDY_HOME"))
	}
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil || userHome == "" {
			return ""
		}
		home = filepath.Join(userHome, ".remedy")
	}
	return secret.ReadLocalAPIToken(home)
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		if hdr, forwarded := forwardedHopHeader(r); forwarded && !isWebhookPath(r.URL.Path) {
			logForwardedRefusal(hdr, r)
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "Forbidden",
				"detail": "This server is loopback-only. A request carrying " + hdr +
					" reached a non-webhook path; only /api/webhooks/* is exposed through a tunnel.",
			})
			return
		}
		if r.URL.Path == bootstrapPath && s.tunnelRunning() {
			log.Printf("auth: token bootstrap refused while the messenger tunnel is running")
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "tunnel_running",
				"detail": "Browser token bootstrap is disabled while the messenger " +
					"tunnel is running. Stop the tunnel (Settings → Messengers) " +
					"before handing the API token to a browser.",
			})
			return
		}
		if _, ok := PublicPaths[r.URL.Path]; ok {
			next.ServeHTTP(w, r)
			return
		}
		if !pathNeedsAPIAuth(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if s.token == "" {
			if AuthEnabled() {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{
					"error":  "local_api_auth_unavailable",
					"detail": "Remedy could not load or create the local API token.",
				})
				return
			}
			// Explicitly disabled auth (REMEDY_API_AUTH=0) leaves the Host and
			// Origin as the only barrier: without this, any web page could
			// drive the API via DNS rebinding or a no-cors POST.
			if !sameMachineBrowserRequest(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{
					"error": "Forbidden",
					"detail": "API auth is off (REMEDY_API_AUTH=0), so only loopback " +
						"Host and Origin values are accepted.",
				})
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if !requestAuthorized(r, s.token) {
			writeUnauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func pathNeedsAPIAuth(path string) bool {
	if !strings.HasPrefix(path, "/api/") {
		return false
	}
	// Platform messengers authenticate inside the route (HMAC / JWT / verify token).
	if isWebhookPath(path) {
		return false
	}
	return true
}

// isWebhookPath reports whether a path is one of the platform webhook routes.
// These are the only routes a quick tunnel is allowed to reach; each one
// authenticates its own caller (HMAC / signed JWT / verify token).
func isWebhookPath(path string) bool {
	return strings.HasPrefix(path, "/api/webhooks/") || strings.HasPrefix(path, "/api/webhook/")
}

// forwardedHopHeader names the proxy header a request arrived with, if any.
// A loopback-only server has no legitimate reverse proxy in front of it, so
// these headers mean the request came through the quick tunnel.
func forwardedHopHeader(r *http.Request) (string, bool) {
	for _, name := range []string{"Cf-Connecting-Ip", "X-Forwarded-For"} {
		if strings.TrimSpace(r.Header.Get(name)) != "" {
			return name, true
		}
	}
	return "", false
}

// logForwardedRefusal makes a tunnelled probe visible to the owner without
// echoing attacker-controlled header values into the log.
func logForwardedRefusal(header string, r *http.Request) {
	log.Printf("auth: refused tunnelled request %s %s (%s present; only webhooks are exposed)",
		r.Method, r.URL.Path, header)
}

func requestAuthorized(r *http.Request, token string) bool {
	auth := r.Header.Get("Authorization")
	want := "Bearer " + token
	if secretEquals(auth, want) {
		return true
	}
	alt := r.Header.Get("X-Remedy-Token")
	return alt != "" && secretEquals(alt, token)
}

func secretEquals(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":  "Unauthorized",
		"detail": unauthorizedDetail,
	})
}

// sameMachineBrowserRequest reports whether the Host header names this machine
// and any Origin is loopback or an allowed desktop origin. A DNS-rebinding page
// keeps its own hostname in Host; a cross-site form or fetch carries its Origin.
func sameMachineBrowserRequest(r *http.Request) bool {
	if !loopbackHostPort(r.Host) {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	if _, ok := allowedOrigins()[origin]; ok {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return loopbackHostPort(u.Host)
}

// loopbackHostPort accepts localhost, 127.0.0.0/8 and ::1, with or without a port.
func loopbackHostPort(hostport string) bool {
	host := strings.TrimSpace(hostport)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
