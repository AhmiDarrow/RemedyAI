package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// OpenVaultProfile exposes only scoped storage operations. The caller must
// authenticate access and run under the Windows identity that owns the profile.
// It deliberately opens no tool registry, scheduler, bridge or model provider.
func OpenVaultProfile(home string) (http.Handler, func() error, error) {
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
	runner, err := openVaultModel(home)
	if err != nil {
		return nil, nil, err
	}
	store, err := openSessionStore(path)
	if err != nil {
		return nil, nil, err
	}
	s := &Server{homeDir: home, sessions: store, turns: newTurnHub(), claims: newStreamClaims(), protectedProfile: true}
	mux := http.NewServeMux()
	google := &vaultGoogle{home: home}
	mux.HandleFunc("POST /api/vault/google/start", google.start)
	mux.HandleFunc("POST /api/vault/google/finish", google.finish)
	mux.HandleFunc("GET /api/vault/google", s.handleGoogleStatus)
	mux.HandleFunc("POST /api/vault/google/app", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		s.handleGoogleSaveApp(w, r)
	})
	mux.HandleFunc("POST /api/vault/google/disconnect", s.handleGoogleDisconnect)
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.handleListMessages)
	if runner != nil {
		mux.HandleFunc("POST /api/sessions/{id}/host-tool-result/{call}", runner.host.receive)
		runner.tools.store = store
		runner.tools.home = home
		s.runner = runner
	}
	mux.HandleFunc("POST /api/sessions/{id}/messages/stream", func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(140 * time.Second))
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		s.handleStreamMessage(w, r)
	})
	mux.HandleFunc("GET /api/sessions/{id}/attachments/{filename}", s.handleGetAttachment)
	mux.HandleFunc("GET /api/sessions/{id}/stream/attach", s.handleStreamAttach)
	mux.HandleFunc("GET /api/sessions/{id}/turns/{request_id}/tools/{call_id}", s.handleTurnToolEvidence)
	mux.HandleFunc("GET /api/memory/search", s.handleMemorySearch)
	mux.HandleFunc("GET /api/memory/facts", s.handleMemoryFacts)
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		s.handleCreateSession(w, r)
	})
	mux.HandleFunc("POST /api/sessions/{id}/notes", s.handleVaultNote)
	mux.HandleFunc("POST /api/sessions/{id}/attachments", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, int64((maxAttachmentBytes+2)/3*4+(64<<10)))
		s.handleUploadAttachment(w, r)
	})
	mux.HandleFunc("POST /api/memory/notes", s.handleVaultMemoryNote)
	mux.HandleFunc("POST /api/sessions/{id}/turns/{request_id}/record", s.handleVaultTurnRecord)
	mux.HandleFunc("POST /api/profile/backup", s.handleVaultBackup)
	return mux, func() error { google.close(); return store.Close() }, nil
}

// handleVaultNote appends a user note through the same SQLite session store as
// the rest of Remedy. It does not start a model, tool or host process.
func (s *Server) handleVaultNote(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	if _, found, err := s.sessions.Get(sid); err != nil || !found {
		if err != nil {
			http.Error(w, "could not read session", http.StatusInternalServerError)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	var input struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil ||
		strings.TrimSpace(input.Content) == "" {
		http.Error(w, "a note is required", http.StatusBadRequest)
		return
	}
	message, err := s.sessions.AddMessage(sid, "user", input.Content, nil, nil)
	if err != nil {
		http.Error(w, "could not save note", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, message)
}

func (s *Server) handleVaultMemoryNote(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil ||
		strings.TrimSpace(input.Title) == "" || strings.TrimSpace(input.Content) == "" {
		http.Error(w, "a memory title and note are required", http.StatusBadRequest)
		return
	}
	if err := s.sessions.insertMemoryNote(input.Title, input.Content, "", 0.5, map[string]any{"authority": "owner"}); err != nil {
		http.Error(w, "could not save memory", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleVaultTurnRecord(w http.ResponseWriter, r *http.Request) {
	sid, requestID := r.PathValue("id"), r.PathValue("request_id")
	path := turnLogPath(s.homeDir, sid, requestID)
	if path == "" || safeSessionID(sid) != sid || safeTurnID(requestID) != requestID {
		http.Error(w, "invalid turn identity", http.StatusBadRequest)
		return
	}
	if _, found, err := s.sessions.Get(sid); err != nil || !found {
		if err != nil {
			http.Error(w, "could not read session", http.StatusInternalServerError)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	var record struct {
		Outcome string `json:"outcome"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&record); err != nil ||
		strings.TrimSpace(record.Outcome) == "" {
		http.Error(w, "a turn outcome is required", http.StatusBadRequest)
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		http.Error(w, "could not prepare turn directory", http.StatusInternalServerError)
		return
	}
	stage, err := createRecoveryFile(filepath.Dir(path))
	if err != nil {
		http.Error(w, "could not stage turn record", http.StatusInternalServerError)
		return
	}
	defer os.Remove(stage.Name())
	encoder := json.NewEncoder(stage)
	first := encoder.Encode(turnRecord{T: "status", Seq: 1, Text: record.Outcome, RequestID: requestID})
	last := encoder.Encode(turnRecord{T: "done", Seq: 2, Status: "completed", RequestID: requestID})
	if err := errors.Join(first, last, stage.Sync(), stage.Close()); err != nil {
		http.Error(w, "could not write turn record", http.StatusInternalServerError)
		return
	}
	if err := publishRecoveryFile(stage.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			http.Error(w, "turn record already exists", http.StatusConflict)
		} else {
			http.Error(w, "could not publish turn record", http.StatusInternalServerError)
		}
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) handleVaultBackup(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	passphrase, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	defer clear(passphrase)
	if err != nil || !utf8.Valid(passphrase) || utf8.RuneCount(passphrase) < 12 {
		http.Error(w, "use a backup passphrase of at least 12 characters", http.StatusBadRequest)
		return
	}
	dir, err := os.MkdirTemp(s.homeDir, ".vault-export-")
	if err != nil {
		http.Error(w, "could not stage encrypted vault backup", http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "profile.age")
	if err := BackupProfileArchive(r.Context(), s.homeDir, path, string(passphrase)); err != nil {
		http.Error(w, "could not back up the vault profile", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="remedy-vault-profile.age"`)
	http.ServeFile(w, r, path)
}
