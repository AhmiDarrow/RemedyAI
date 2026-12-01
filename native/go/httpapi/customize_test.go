package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/connect"
)

func TestCustomizeNewNeverOverwrites(t *testing.T) {
	s := newHeadTestServer(t, &stubRunner{})
	post := func(body string, phone bool) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, "/api/customize/new", strings.NewReader(body))
		if phone {
			req.Header.Set(connect.ConnectHopHeader, "1")
		}
		rec := httptest.NewRecorder()
		s.handleCustomizeNew(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out := post(`{"kind":"command","scope":"you","name":"review"}`, false)
	path, _ := out["path"].(string)
	if code != http.StatusOK || out["exists"] != false || path == "" {
		t.Fatalf("create: %d %v", code, out)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, out := post(`{"kind":"command","scope":"you","name":"review"}`, false); out["exists"] != true {
		t.Fatalf("second create must report the existing file: %v", out)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "mine" {
		t.Fatalf("an existing file was overwritten: %q", raw)
	}
	if code, _ := post(`{"kind":"agent","scope":"you","name":"../evil"}`, false); code != http.StatusBadRequest {
		t.Fatalf("a path in the name must be refused, got %d", code)
	}
	if code, _ := post(`{"kind":"rule","scope":"you"}`, true); code != http.StatusForbidden {
		t.Fatalf("the phone must not create files, got %d", code)
	}
}
