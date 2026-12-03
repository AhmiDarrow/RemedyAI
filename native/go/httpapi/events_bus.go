package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/events"
)

func (s *Server) openEventBus(home string) error {
	home = strings.TrimSpace(home)
	path := ""
	if home != "" {
		path = filepath.Join(home, "events.log")
	} else {
		dir, err := os.MkdirTemp("", "remedy-events-*")
		if err != nil {
			return err
		}
		s.busMu.Lock()
		s.ephemeralEventDir = dir
		s.busMu.Unlock()
		path = filepath.Join(dir, "events.log")
	}
	bus, err := events.Open(path)
	if err != nil {
		return err
	}
	s.busMu.Lock()
	s.bus = bus
	s.eventLogPath = path
	s.busMu.Unlock()
	return nil
}

func (s *Server) closeEventBus() {
	if s == nil {
		return
	}
	s.busMu.Lock()
	bus := s.bus
	s.bus = nil
	dir := s.ephemeralEventDir
	s.ephemeralEventDir = ""
	s.busMu.Unlock()
	if bus != nil {
		_ = bus.Close()
	}
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

// eventBus returns the live durable bus, or nil after Close.
func (s *Server) eventBus() *events.Bus {
	if s == nil {
		return nil
	}
	s.busMu.Lock()
	bus := s.bus
	s.busMu.Unlock()
	return bus
}

func (s *Server) publishBusEvent(ev events.Event) {
	if s == nil {
		return
	}
	s.busMu.Lock()
	bus := s.bus
	sched := s.sched
	s.busMu.Unlock()
	if bus == nil {
		return
	}
	published, err := bus.Publish(ev)
	if err != nil {
		return
	}
	if sched != nil {
		sched.HandleEvent(published)
	}
}

// handleEventsReplay serves GET /api/events?from=&limit= (durable bus ownership).
func (s *Server) handleEventsReplay(w http.ResponseWriter, r *http.Request) {
	bus := s.eventBus()
	if bus == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "event bus unavailable",
		})
		return
	}
	from := uint64(1)
	if raw := strings.TrimSpace(r.URL.Query().Get("from")); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid from"})
			return
		}
		from = n
	}
	limit := 1000
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid limit"})
			return
		}
		limit = n
	}
	rows := bus.Replay(from, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, ev := range rows {
		out = append(out, eventToMap(ev))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"events": out,
		"count":  len(out),
	})
}

// handleEventsStream serves GET /api/events/stream — live durable-bus SSE.
func (s *Server) handleEventsStream(w http.ResponseWriter, r *http.Request) {
	bus := s.eventBus()
	if bus == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "event bus unavailable",
		})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	hello, _ := json.Marshal(map[string]any{"ok": true, "ts": float64(time.Now().UnixNano()) / 1e9})
	_, _ = fmt.Fprintf(w, "event: hello\ndata: %s\n\n", hello)
	flusher.Flush()

	typesFilter := map[string]bool{}
	if raw := strings.TrimSpace(r.URL.Query().Get("type")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				typesFilter[part] = true
			}
		}
	}
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	sub := bus.Subscribe(events.Filter{Types: typesFilter, Source: source}, 64, events.DropOldest)
	defer sub.Close()

	ctx := r.Context()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			payload, err := json.Marshal(eventToMap(ev))
			if err != nil {
				continue
			}
			etype := ev.Type
			if etype == "" {
				etype = "event"
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", etype, payload)
			flusher.Flush()
		}
	}
}

func eventToMap(ev events.Event) map[string]any {
	m := map[string]any{
		"sequence": ev.Sequence,
		"type":     ev.Type,
		"source":   ev.Source,
		"at":       ev.At.UTC().Format(time.RFC3339Nano),
	}
	if len(ev.Data) > 0 {
		var raw any
		if json.Unmarshal(ev.Data, &raw) == nil {
			m["data"] = raw
		} else {
			m["data"] = json.RawMessage(append([]byte(nil), ev.Data...))
		}
	}
	return m
}

// eventLogDays is event_log_days: how many days of change notifications the
// event log keeps (default 7; 0 keeps them all). The log says what changed and
// when; the conversations, memory and settings themselves live elsewhere and
// are never touched by this.
func eventLogDays(cfg ConfigMap) int {
	return max(0, cfgInt(cfg, "event_log_days", 7))
}

// startEventLogCompaction trims the log at start and then once a day, so it
// and the runtime's memory stop growing for as long as the PC runs.
func (s *Server) startEventLogCompaction(ctx context.Context) {
	compact := func() {
		days := eventLogDays(LoadConfig(s.homeDir))
		bus := s.eventBus()
		if days == 0 || bus == nil {
			return
		}
		if n, err := bus.Compact(time.Now().Add(-time.Duration(days) * 24 * time.Hour)); err != nil {
			log.Printf("event log: compaction failed: %v", err)
		} else if n > 0 {
			log.Printf("event log: dropped %d notifications older than %d days", n, days)
		}
	}
	go func() {
		compact()
		pruneScratch(s.homeDir, time.Now())
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				compact()
				pruneScratch(s.homeDir, time.Now())
			}
		}
	}()
}
