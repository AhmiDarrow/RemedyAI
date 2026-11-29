package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

// OpenVaultProfileReader exposes only saved profile data. The caller must
// authenticate access and run under the Windows identity that owns the profile.
// It deliberately opens no tool registry, scheduler, bridge or model provider.
func OpenVaultProfileReader(home string) (http.Handler, func() error, error) {
	if !filepath.IsAbs(home) {
		return nil, nil, errors.New("vault profile path must be absolute")
	}
	path := filepath.Join(home, "memory.db")
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("vault profile must contain a regular memory.db")
	}
	store, err := openSessionStore(path)
	if err != nil {
		return nil, nil, err
	}
	s := &Server{homeDir: home, sessions: store, turns: newTurnHub()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.handleListMessages)
	mux.HandleFunc("GET /api/sessions/{id}/attachments/{filename}", s.handleGetAttachment)
	mux.HandleFunc("GET /api/sessions/{id}/stream/attach", s.handleStreamAttach)
	mux.HandleFunc("GET /api/sessions/{id}/turns/{request_id}/tools/{call_id}", s.handleTurnToolEvidence)
	mux.HandleFunc("GET /api/memory/search", s.handleMemorySearch)
	mux.HandleFunc("GET /api/memory/facts", s.handleMemoryFacts)
	return mux, store.Close, nil
}
