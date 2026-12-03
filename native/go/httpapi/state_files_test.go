package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestADamagedStateFileIsKeptBesideTheNewOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	_ = os.WriteFile(path, []byte(`{"routines": [`), 0o600)
	var dest map[string]any
	if readJSONFile(path, &dest) == nil {
		t.Fatal("read a damaged file")
	}
	if raw, _ := os.ReadFile(path + ".unreadable"); string(raw) != `{"routines": [` {
		t.Fatalf("kept %q", raw)
	}
}

func TestAConnectorTokenGoesOnlyToItsServer(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://example.com/mcp": true, "http://127.0.0.1:9000/mcp": true, "http://localhost/mcp": true,
		"http://example.com/mcp": false, "http://127.0.0.1.example.com/mcp": false, "http://localhost.example.com": false,
		"file:///x": false,
	} {
		if _, err := mcpDial(mcpServerConfig{URL: url}, "tok"); (err == nil) != ok {
			t.Errorf("%s: %v", url, err)
		}
	}
	var got string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") }))
	defer other.Close()
	req, _ := http.NewRequest(http.MethodGet, other.URL, nil)
	resp, err := bearerTransport{token: "tok", host: "example.com", base: http.DefaultTransport}.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got != "" {
		t.Fatalf("the token went to another host: %q", got)
	}
}
