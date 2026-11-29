package httpapi

import (
	"net/http"
	"strings"
)

type sessionHistoryTurn struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	Reply  string `json:"reply"`
}

// Only transfer the text needed by the side strip. Tool evidence and full
// messages stay in the database until the owner opens a turn.
func (s *sessionStore) historyTurns(sid string) ([]sessionHistoryTurn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT id, role, substr(content, 1, 320)
		FROM chat_messages
		WHERE session_id = ? AND reverted = 0 AND draft = 0 AND role IN ('user', 'assistant')
		ORDER BY created_at, rowid`, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	turns := []sessionHistoryTurn{}
	for rows.Next() {
		var id, role, text string
		if err := rows.Scan(&id, &role, &text); err != nil {
			return nil, err
		}
		if role == "user" {
			turns = append(turns, sessionHistoryTurn{ID: id, Number: len(turns) + 1, Title: text})
		} else if len(turns) != 0 && strings.TrimSpace(text) != "" {
			turns[len(turns)-1].Reply = text
		}
	}
	return turns, rows.Err()
}

// Read a bounded transcript around a stable message ID. Inserting newer
// messages or reverting a different message cannot move the jump target.
func (s *sessionStore) historyWindow(sid, mid string) ([]ChatMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		WITH target AS (
			SELECT created_at, rowid AS rid
			FROM chat_messages WHERE id = ? AND session_id = ? AND reverted = 0 AND role = 'user'
		), before AS (
			SELECT m.rowid AS rid FROM chat_messages m, target t
			WHERE m.session_id = ? AND m.reverted = 0 AND (m.created_at, m.rowid) < (t.created_at, t.rid)
			ORDER BY m.created_at DESC, m.rowid DESC LIMIT 12
		), after AS (
			SELECT m.rowid AS rid FROM chat_messages m, target t
			WHERE m.session_id = ? AND m.reverted = 0 AND (m.created_at, m.rowid) >= (t.created_at, t.rid)
			ORDER BY m.created_at, m.rowid LIMIT 68
		)
		SELECT id, role, content, thinking, tool_calls, tool_results, model, agent, tokens,
		       created_at, reverted, draft, request_id, COALESCE(reactions, '{}')
		FROM chat_messages WHERE rowid IN (SELECT rid FROM before UNION ALL SELECT rid FROM after)
		ORDER BY created_at, rowid`, mid, sid, sid, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatMessage{}
	for rows.Next() {
		msg, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, wireMessage(msg))
	}
	return out, rows.Err()
}

func (s *Server) handleSessionHistory(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Memory store not available"})
		return
	}
	sid := strings.TrimSpace(r.PathValue("id"))
	if mid := strings.TrimSpace(r.PathValue("msg_id")); mid != "" {
		rows, err := s.sessions.historyWindow(sid, mid)
		switch {
		case err != nil:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		case len(rows) == 0:
			writeJSON(w, http.StatusNotFound, map[string]string{"detail": "History message not found"})
		default:
			writeJSON(w, http.StatusOK, map[string]any{"messages": rows})
		}
		return
	}
	turns, err := s.sessions.historyTurns(sid)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"turns": turns})
}
