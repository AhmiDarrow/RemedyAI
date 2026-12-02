package httpapi

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

// ChatSession matches memory/store.py chat_sessions + session_to_public JSON.
type ChatSession struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Model          *string `json:"model"`
	Agent          *string `json:"agent"`
	ProjectPath    *string `json:"project_path"`
	LLMProvider    *string `json:"llm_provider"`
	MessageCount   int     `json:"message_count"`
	OriginChannel  *string `json:"origin_channel"`
	ExternalChatID *string `json:"external_chat_id"`
	ExternalUser   *string `json:"external_user"`
	CreatedAt      *string `json:"created_at"`
	UpdatedAt      *string `json:"updated_at"`
	// Claimed is true while a turn holds this session's stream claim, and
	// ActiveRequestID names that turn — the pair the UI needs to show
	// "working" after a reload and to call GET .../stream/attach.
	Claimed         bool    `json:"claimed"`
	ActiveRequestID *string `json:"active_request_id"`
	// How the owner filed it. One value for every window (session_meta.go).
	Pinned   bool     `json:"pinned"`
	Archived bool     `json:"archived"`
	Tags     []string `json:"tags"`
	// ProjectMissing: project_path is set but that folder is gone (moved,
	// renamed or deleted). Every window can say so instead of hiding it.
	ProjectMissing bool `json:"project_missing,omitempty"`
}

type createSessionRequest struct {
	Title         string  `json:"title"`
	Model         *string `json:"model"`
	Agent         *string `json:"agent"`
	ProjectPath   *string `json:"project_path"`
	LLMProvider   *string `json:"llm_provider"`
	OriginChannel *string `json:"origin_channel"`
}

// optionalString distinguishes JSON null / omitted / string for PATCH.
type optionalString struct {
	Set   bool
	Value *string
}

func (o *optionalString) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	o.Value = &s
	return nil
}

type updateSessionRequest struct {
	Title       optionalString `json:"title"`
	Model       optionalString `json:"model"`
	Agent       optionalString `json:"agent"`
	ProjectPath optionalString `json:"project_path"`
	sessionMetaPatch
}

const chatSessionsSchema = `
CREATE TABLE IF NOT EXISTS chat_sessions (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL DEFAULT 'New Session',
    model TEXT,
    agent TEXT,
    project_path TEXT,
    llm_provider TEXT,
    message_count INTEGER NOT NULL DEFAULT 0,
    origin_channel TEXT,
    external_chat_id TEXT,
    external_user TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_chat_sessions_updated ON chat_sessions(updated_at);
CREATE INDEX IF NOT EXISTS idx_chat_sessions_origin
    ON chat_sessions(origin_channel, external_chat_id);
CREATE TABLE IF NOT EXISTS chat_messages (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'user',
    content TEXT NOT NULL DEFAULT '',
    thinking TEXT,
    tool_calls TEXT NOT NULL DEFAULT '[]',
    tool_results TEXT NOT NULL DEFAULT '[]',
    model TEXT,
    agent TEXT,
    tokens INTEGER,
    created_at TEXT NOT NULL,
    reverted INTEGER NOT NULL DEFAULT 0,
    request_id TEXT,
    draft INTEGER NOT NULL DEFAULT 0,
    reactions TEXT NOT NULL DEFAULT '{}',
    FOREIGN KEY (session_id) REFERENCES chat_sessions(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_chat_messages_session ON chat_messages(session_id, created_at);
`

type sessionStore struct {
	mu sync.Mutex
	db *sql.DB
	// memSchemaReady: the partner memory DDL ran once; later reads skip it.
	memSchemaReady atomic.Bool
}

func openSessionStore(path string) (*sessionStore, error) {
	if path == "" {
		path = ":memory:"
	} else if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("session db dir: %w", err)
		}
	}
	dsn := path
	if path != ":memory:" {
		// Pragmas in the DSN apply to every connection the pool ever opens; an
		// Exec below covers only the first, and a reopened one would lose WAL,
		// the busy timeout and cascade deletes.
		dsn = usageDSN(path) + "&_pragma=foreign_keys(1)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// modernc: single connection avoids concurrent-write races on one file.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA synchronous=NORMAL`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(sessionMetaSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(chatSessionsSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
	store := &sessionStore{db: db}
	if err := store.ensureChatMessageColumns(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.ensurePartnerMemorySchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// ensureChatMessageColumns adds the partial-persistence columns to a database
// created before drafts existed. New databases already have them.
func (s *sessionStore) ensureChatMessageColumns() error {
	rows, err := s.db.Query(`PRAGMA table_info(chat_messages)`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var (
			cid        int
			name, typ  string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultVal, &pk); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if !have["request_id"] {
		if _, err := s.db.Exec(`ALTER TABLE chat_messages ADD COLUMN request_id TEXT`); err != nil {
			return err
		}
	}
	if !have["draft"] {
		if _, err := s.db.Exec(
			`ALTER TABLE chat_messages ADD COLUMN draft INTEGER NOT NULL DEFAULT 0`,
		); err != nil {
			return err
		}
	}
	if !have["reactions"] {
		if _, err := s.db.Exec(`ALTER TABLE chat_messages ADD COLUMN reactions TEXT NOT NULL DEFAULT '{}'`); err != nil {
			return err
		}
	}
	_, err = s.db.Exec(
		`CREATE INDEX IF NOT EXISTS idx_chat_messages_request
		 ON chat_messages(session_id, request_id)`,
	)
	return err
}

func resolveDBPath(cfg Config) string {
	if strings.TrimSpace(cfg.DBPath) != "" {
		return cfg.DBPath
	}
	home := strings.TrimSpace(cfg.HomeDir)
	if home == "" {
		home = strings.TrimSpace(os.Getenv("REMEDY_HOME"))
	}
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil || userHome == "" {
			return ":memory:"
		}
		home = filepath.Join(userHome, ".remedy")
	}
	return filepath.Join(home, "memory.db")
}

func (s *sessionStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// isoLayout is fixed-width (always six fractional digits) because chat rows are
// ordered and range-compared as TEXT (ORDER BY created_at, revert's
// "created_at > ?"). A trimmed layout like .999999999 sorts "05.35Z" after
// "05.3512Z" ('Z' > '1'), so messages written in the same second could list
// out of order and a revert could hide the wrong rows. Microseconds match the
// Python writer (datetime.isoformat) and parse in Python and JavaScript.
const isoLayout = "2006-01-02T15:04:05.000000Z07:00"

func formatISO(t time.Time) string {
	return t.UTC().Format(isoLayout)
}

func nowISO() string {
	return formatISO(time.Now())
}

func newSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func normalizeProjectPath(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	// Empty, ".", volume roots, and the entire user profile are not
	// project folders — clear so turns fall back to ~/Remedy.
	if isUnsetProjectPath(trimmed) {
		return nil
	}
	// filepath.Clean collapses accidental double-escaped separators
	// (C:\\\\Users\\\\… → C:\Users\…) while preserving UNC prefixes.
	cleaned := filepath.Clean(trimmed)
	if isUnsetProjectPath(cleaned) {
		return nil
	}
	return &cleaned
}

func nullableTrim(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// FindByOrigin returns a session matching origin_channel + external_chat_id.
func (s *sessionStore) FindByOrigin(channel, externalChatID string) (ChatSession, bool, error) {
	ch := strings.ToLower(strings.TrimSpace(channel))
	ext := strings.TrimSpace(externalChatID)
	if ch == "" || ext == "" {
		return ChatSession{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRow(
		`SELECT id, title, model, agent, project_path, llm_provider, message_count,
			origin_channel, external_chat_id, external_user, created_at, updated_at
		 FROM chat_sessions
		 WHERE origin_channel = ? AND external_chat_id = ?
		 ORDER BY updated_at DESC LIMIT 1`,
		ch, ext,
	)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatSession{}, false, nil
	}
	if err != nil {
		return ChatSession{}, false, err
	}
	return sess, true, nil
}

// CreateMessenger inserts a messenger-backed session with a stable id.
func (s *sessionStore) CreateMessenger(id, title, originChannel, externalChatID string, externalUser *string) (ChatSession, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = newSessionID()
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "New Session"
	}
	now := nowISO()
	oc := strings.ToLower(strings.TrimSpace(originChannel))
	ext := strings.TrimSpace(externalChatID)
	sess := ChatSession{
		ID:             id,
		Title:          title,
		MessageCount:   0,
		OriginChannel:  nullableTrim(&oc),
		ExternalChatID: nullableTrim(&ext),
		ExternalUser:   nullableTrim(externalUser),
		CreatedAt:      &now,
		UpdatedAt:      &now,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`INSERT INTO chat_sessions (
			id, title, model, agent, project_path, llm_provider, message_count,
			origin_channel, external_chat_id, external_user, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.Title, nil, nil, nil, nil, sess.MessageCount,
		nullStr(sess.OriginChannel), nullStr(sess.ExternalChatID), nullStr(sess.ExternalUser),
		*sess.CreatedAt, *sess.UpdatedAt,
	)
	if err != nil {
		return ChatSession{}, err
	}
	return sess, nil
}

func (s *sessionStore) Create(req createSessionRequest) (ChatSession, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "New Session"
	}
	now := nowISO()
	sess := ChatSession{
		ID:            newSessionID(),
		Title:         title,
		Model:         nullableTrim(req.Model),
		Agent:         nullableTrim(req.Agent),
		ProjectPath:   normalizeProjectPath(req.ProjectPath),
		LLMProvider:   nullableTrim(req.LLMProvider),
		MessageCount:  0,
		OriginChannel: nullableTrim(req.OriginChannel),
		CreatedAt:     &now,
		UpdatedAt:     &now,
	}
	if sess.LLMProvider != nil {
		lower := strings.ToLower(*sess.LLMProvider)
		sess.LLMProvider = &lower
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`INSERT INTO chat_sessions (
			id, title, model, agent, project_path, llm_provider, message_count,
			origin_channel, external_chat_id, external_user, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.Title, nullStr(sess.Model), nullStr(sess.Agent),
		nullStr(sess.ProjectPath), nullStr(sess.LLMProvider), sess.MessageCount,
		nullStr(sess.OriginChannel), nullStr(sess.ExternalChatID), nullStr(sess.ExternalUser),
		*sess.CreatedAt, *sess.UpdatedAt,
	)
	if err != nil {
		return ChatSession{}, err
	}
	return sess, nil
}

func (s *sessionStore) Get(id string) (ChatSession, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRow(
		`SELECT id, title, model, agent, project_path, llm_provider, message_count,
			origin_channel, external_chat_id, external_user, created_at, updated_at
		 FROM chat_sessions WHERE id = ?`, id,
	)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatSession{}, false, nil
	}
	if err != nil {
		return ChatSession{}, false, err
	}
	return sess, true, nil
}

func (s *sessionStore) List(limit, offset int) ([]ChatSession, error) {
	if limit <= 0 {
		limit = 100
	}
	// No ceiling: a quiet clamp made has_more false while sessions remained.
	if offset < 0 {
		offset = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(
		`SELECT id, title, model, agent, project_path, llm_provider, message_count,
			origin_channel, external_chat_id, external_user, created_at, updated_at
		 FROM chat_sessions
		 -- Hive sessions are mother-private, never the owner sidebar. Filtered
		 -- here, not after LIMIT, so a page is full and has_more stays true.
		 WHERE substr(id, 1, 5) != 'hive_'
		 ORDER BY updated_at DESC LIMIT ? OFFSET ?`,
		limit, offset,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChatSession, 0)
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// SetMessengerOrigin patches origin_channel / external_chat_id / external_user.
// Empty channel/chatID leave that column unchanged; nil externalUser leaves user unchanged.
func (s *sessionStore) SetMessengerOrigin(id, channel, externalChatID string, externalUser *string) (ChatSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row := s.db.QueryRow(
		`SELECT id, title, model, agent, project_path, llm_provider, message_count,
			origin_channel, external_chat_id, external_user, created_at, updated_at
		 FROM chat_sessions WHERE id = ?`, id,
	)
	sess, err := scanSession(row)
	if err != nil {
		return ChatSession{}, err
	}
	sets := make([]string, 0, 4)
	args := make([]any, 0, 4)
	if ch := strings.TrimSpace(channel); ch != "" {
		sets = append(sets, "origin_channel = ?")
		args = append(args, ch)
		sess.OriginChannel = &ch
	}
	if ext := strings.TrimSpace(externalChatID); ext != "" {
		sets = append(sets, "external_chat_id = ?")
		args = append(args, ext)
		sess.ExternalChatID = &ext
	}
	if externalUser != nil {
		u := strings.TrimSpace(*externalUser)
		if len(u) > 120 {
			u = u[:120]
		}
		if u != "" {
			sets = append(sets, "external_user = ?")
			args = append(args, u)
			sess.ExternalUser = &u
		}
	}
	if len(sets) == 0 {
		return sess, nil
	}
	now := nowISO()
	sets = append(sets, "updated_at = ?")
	args = append(args, now)
	args = append(args, id)
	_, err = s.db.Exec(
		`UPDATE chat_sessions SET `+strings.Join(sets, ", ")+` WHERE id = ?`,
		args...,
	)
	if err != nil {
		return ChatSession{}, err
	}
	sess.UpdatedAt = &now
	return sess, nil
}

func (s *sessionStore) Update(id string, req updateSessionRequest) (ChatSession, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row := s.db.QueryRow(
		`SELECT id, title, model, agent, project_path, llm_provider, message_count,
			origin_channel, external_chat_id, external_user, created_at, updated_at
		 FROM chat_sessions WHERE id = ?`, id,
	)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatSession{}, false, nil
	}
	if err != nil {
		return ChatSession{}, false, err
	}

	sets := make([]string, 0, 5)
	args := make([]any, 0, 5)
	if req.Title.Set && req.Title.Value != nil {
		title := strings.TrimSpace(*req.Title.Value)
		if title == "" {
			title = "New Session"
		}
		sets = append(sets, "title = ?")
		args = append(args, title)
		sess.Title = title
	}
	if req.Model.Set && req.Model.Value != nil {
		sets = append(sets, "model = ?")
		args = append(args, *req.Model.Value)
		v := *req.Model.Value
		sess.Model = &v
	}
	if req.Agent.Set && req.Agent.Value != nil {
		sets = append(sets, "agent = ?")
		args = append(args, *req.Agent.Value)
		v := *req.Agent.Value
		sess.Agent = &v
	}
	if req.ProjectPath.Set {
		// project_path may be cleared to NULL (exclude_unset + null in Python).
		pp := normalizeProjectPath(req.ProjectPath.Value)
		sets = append(sets, "project_path = ?")
		args = append(args, nullStr(pp))
		sess.ProjectPath = pp
	}
	if len(sets) == 0 {
		return sess, true, nil
	}
	now := nowISO()
	sets = append(sets, "updated_at = ?")
	args = append(args, now)
	args = append(args, id)
	_, err = s.db.Exec(
		`UPDATE chat_sessions SET `+strings.Join(sets, ", ")+` WHERE id = ?`,
		args...,
	)
	if err != nil {
		return ChatSession{}, false, err
	}
	sess.UpdatedAt = &now
	return sess, true, nil
}

// SetProjectPath files many sessions under one project (nil = none) in one
// transaction. updated_at is left alone: filing a chat is not chatting.
func (s *sessionStore) SetProjectPath(ids []string, projectPath *string) (updated, missing []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	updated, missing = make([]string, 0, len(ids)), make([]string, 0)
	for _, id := range ids {
		res, err := tx.Exec(`UPDATE chat_sessions SET project_path = ? WHERE id = ?`, nullStr(projectPath), id)
		if err != nil {
			return nil, nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			missing = append(missing, id)
			continue
		}
		updated = append(updated, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return updated, missing, nil
}

func (s *sessionStore) Delete(id string) (bool, error) {
	sid := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	// One transaction: a failure part way never leaves a listed session whose
	// messages are already gone.
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM chat_messages WHERE session_id = ?`, sid); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`DELETE FROM session_meta WHERE session_id = ?`, sid); err != nil {
		return false, err
	}
	res, err := tx.Exec(`DELETE FROM chat_sessions WHERE id = ?`, sid)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return n > 0, nil
}

// HasProjectPath reports whether some session is already bound to path.
func (s *sessionStore) HasProjectPath(path string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	var err error
	if runtime.GOOS == "windows" {
		// Windows paths ignore case and take either slash: C:\Proj is c:/proj.
		err = s.db.QueryRow(
			`SELECT COUNT(*) FROM chat_sessions WHERE lower(replace(project_path, '/', '\')) = lower(?)`,
			filepath.Clean(path),
		).Scan(&n)
	} else {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM chat_sessions WHERE project_path = ?`, path).Scan(&n)
	}
	return n > 0, err
}

// sameProjectPath compares two project folders the way the OS does.
func sameProjectPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (s *sessionStore) Count() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM chat_sessions`).Scan(&n)
	return n, err
}

// CountOwner counts the sessions List can return (hive sessions excluded).
func (s *sessionStore) CountOwner() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM chat_sessions WHERE substr(id, 1, 5) != 'hive_'`).Scan(&n)
	return n, err
}

// StatusCounts returns memory_entries, session_summaries, chat_sessions.
// Optional Python tables are zero when absent (Go-only schema).
func (s *sessionStore) StatusCounts() (mem, summaries, chats int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM chat_sessions`).Scan(&chats); err != nil {
		return 0, 0, 0, err
	}
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM memory_entries`).Scan(&mem)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM session_summaries`).Scan(&summaries)
	return mem, summaries, chats, nil
}

type scannable interface {
	Scan(dest ...any) error
}

func scanSession(row scannable) (ChatSession, error) {
	var (
		sess                                   ChatSession
		model, agent, projectPath, llmProvider sql.NullString
		origin, extChat, extUser               sql.NullString
		created, updated                       string
	)
	err := row.Scan(
		&sess.ID, &sess.Title, &model, &agent, &projectPath, &llmProvider,
		&sess.MessageCount, &origin, &extChat, &extUser, &created, &updated,
	)
	if err != nil {
		return ChatSession{}, err
	}
	sess.Model = nullToPtr(model)
	sess.Agent = nullToPtr(agent)
	sess.ProjectPath = normalizeProjectPath(nullToPtr(projectPath))
	sess.LLMProvider = nullToPtr(llmProvider)
	sess.OriginChannel = nullToPtr(origin)
	sess.ExternalChatID = nullToPtr(extChat)
	sess.ExternalUser = nullToPtr(extUser)
	sess.CreatedAt = &created
	sess.UpdatedAt = &updated
	return sess, nil
}

func nullToPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	s := ns.String
	return &s
}

func nullStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Memory store not available"})
		return
	}
	limit := 100
	offset := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid limit"})
			return
		}
		limit = n
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid offset"})
			return
		}
		offset = n
	}
	sessions, err := s.sessions.List(limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	meta, err := s.sessions.AllMeta()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	missing := map[string]bool{} // one stat per distinct folder, not per session
	for i := range sessions {
		applyMeta(&sessions[i], meta[sessions[i].ID])
		s.decorateLiveness(&sessions[i])
		if pp := sessions[i].ProjectPath; pp != nil && !isUnsetProjectPath(*pp) {
			gone, seen := missing[*pp]
			if !seen {
				_, err := existingDir(*pp)
				gone = err != nil
				missing[*pp] = gone
			}
			sessions[i].ProjectMissing = gone
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": sessions,
		"offset":   offset,
		"limit":    limit,
		"has_more": len(sessions) >= limit,
	})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Memory store not available"})
		return
	}
	var req createSessionRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid JSON body"})
		return
	}
	if s.phoneNewProjectFolder(r, req.ProjectPath) {
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": phoneProjectFolderDetail})
		return
	}
	// The same resolution as a bulk move or import: absolute, ~ expanded,
	// protected folders refused. A relative path would follow the runtime's cwd.
	if req.ProjectPath != nil {
		pp, err := s.resolveSessionProject(req.ProjectPath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
			return
		}
		req.ProjectPath = pp
	}
	sess, err := s.sessions.Create(req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	title := sess.Title
	count := sess.MessageCount
	s.publishSessionEvent(SessionEvent{
		Type:          "session_created",
		SessionID:     sess.ID,
		OriginChannel: sess.OriginChannel,
		Title:         &title,
		MessageCount:  &count,
	})
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Memory store not available"})
		return
	}
	id := r.PathValue("id")
	sess, ok, err := s.sessions.Get(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Session not found"})
		return
	}
	meta, err := s.sessions.Meta(sess.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	applyMeta(&sess, meta)
	s.decorateLiveness(&sess)
	writeJSON(w, http.StatusOK, sess)
}

// decorateLiveness stamps claimed / active_request_id onto a session row so a
// client that reloads mid-build can show "working" and re-attach to the turn.
func (s *Server) decorateLiveness(sess *ChatSession) {
	if s == nil || sess == nil || s.claims == nil {
		return
	}
	sess.Claimed = s.claims.IsClaimed(sess.ID)
	if rid := s.claims.ActiveRequest(sess.ID); rid != "" {
		sess.ActiveRequestID = &rid
	}
}

func (s *Server) handleUpdateSession(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Memory store not available"})
		return
	}
	id := r.PathValue("id")
	var req updateSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid JSON body"})
		return
	}
	if req.ProjectPath.Set && s.phoneNewProjectFolder(r, req.ProjectPath.Value) {
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": phoneProjectFolderDetail})
		return
	}
	if req.ProjectPath.Set && req.ProjectPath.Value != nil {
		pp, err := s.resolveSessionProject(req.ProjectPath.Value)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
			return
		}
		req.ProjectPath.Value = pp
	}
	sess, ok, err := s.sessions.Update(id, req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Session not found"})
		return
	}
	meta, err := s.sessions.Meta(sess.ID)
	if err == nil && !req.sessionMetaPatch.empty() {
		meta, err = s.sessions.PatchMeta(sess.ID, req.sessionMetaPatch)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	applyMeta(&sess, meta)
	title := sess.Title
	count := sess.MessageCount
	s.publishSessionEvent(SessionEvent{
		Type:          "session_updated",
		SessionID:     sess.ID,
		OriginChannel: sess.OriginChannel,
		Title:         &title,
		MessageCount:  &count,
	})
	// PATCH returns a subset (matches Python crud.update_chat_session).
	writeJSON(w, http.StatusOK, map[string]any{
		"id":           sess.ID,
		"title":        sess.Title,
		"model":        sess.Model,
		"agent":        sess.Agent,
		"project_path": sess.ProjectPath,
		"llm_provider": sess.LLMProvider,
		"updated_at":   sess.UpdatedAt,
		"pinned":       sess.Pinned,
		"archived":     sess.Archived,
		"tags":         sess.Tags,
	})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Memory store not available"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	// Stop in-flight turn + drop claim before removing the row (Python crud parity).
	if s.claims != nil {
		s.claims.Abort(id, nil, nil)
		s.claims.Release(id, nil)
		// Wait for the detached turn to finish DB writes before DELETE.
		s.claims.WaitSessionTurn(id)
	}
	ok, err := s.sessions.Delete(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Session not found"})
		return
	}
	s.publishSessionEvent(SessionEvent{
		Type:      "session_deleted",
		SessionID: id,
	})
	// The delete dialog promises the session's attachments go too. Only this
	// session's own folder under attachments/, never the root itself.
	cascade := map[string]any{}
	home := s.attachmentHomeDir()
	if safeSessionID(id) != id {
		// Its folder name is a cleaned-up form of the id that another session's
		// id could share; never remove what may be someone else's files.
		cascade["attachments_kept"] = "this chat's attachment folder may be shared with another chat, so it was kept"
	} else if dir, root := sessionAttachmentsDir(id, home), attachmentsRoot(home); dir != "" && root != "" &&
		filepath.Clean(dir) != filepath.Clean(root) && pathUnder(dir, root) {
		if err := os.RemoveAll(dir); err != nil {
			cascade["attachments_error"] = err.Error()
		} else {
			cascade["attachments"] = true
		}
	}
	// Its own folder too: the turn logs (every tool output) and script state.
	// Same rule as the attachments: only a folder that is unmistakably this
	// chat's own.
	if safeSessionID(id) == id {
		if root := strings.TrimSpace(ResolveHomeDir(s.homeDir)); root != "" {
			sessionsRoot := filepath.Join(root, "sessions")
			dir := filepath.Join(sessionsRoot, id)
			if filepath.Clean(dir) != filepath.Clean(sessionsRoot) && pathUnder(dir, sessionsRoot) {
				if err := os.RemoveAll(dir); err != nil {
					cascade["session_files_error"] = err.Error()
				} else {
					cascade["session_files"] = true
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "deleted",
		"session_id": id,
		"cascade":    cascade,
	})
}

// RebindProvider moves every conversation bound to provider `from` onto
// provider `to` (and model, when given). Returns how many rows changed.
func (s *sessionStore) RebindProvider(from, to, model string) (int, error) {
	from = strings.ToLower(strings.TrimSpace(from))
	to = strings.ToLower(strings.TrimSpace(to))
	if from == "" || to == "" || from == to {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		res sql.Result
		err error
	)
	if m := strings.TrimSpace(model); m != "" {
		res, err = s.db.Exec(`UPDATE chat_sessions SET llm_provider = ?, model = ? WHERE lower(llm_provider) = ?`, to, m, from)
	} else {
		res, err = s.db.Exec(`UPDATE chat_sessions SET llm_provider = ?, model = NULL WHERE lower(llm_provider) = ?`, to, from)
	}
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
