package httpapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestADownloadEndsWhenItStallsNotWhenItIsSlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 6; i++ {
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			time.Sleep(200 * time.Millisecond)
		}
		if r.URL.Path == "/stalls" {
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	get := func(path string) (int, error) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := startDownload(req, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return len(b), err
	}
	if n, err := get("/slow"); n != 6 || err != nil {
		t.Fatalf("slower than the stall limit in all, but steady: %d bytes, %v", n, err)
	}
	if n, err := get("/stalls"); n != 6 || !errors.Is(err, errDownloadStalled) {
		t.Fatalf("stalled: %d bytes, %v", n, err)
	}
}
