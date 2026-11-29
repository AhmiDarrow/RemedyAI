//go:build windows

package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

func TestAppContainerSpawnIsolatesPrivateFilesAndProvidesScratch(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	if FindLibraryPath() == "" {
		t.Skip("remedy_core.dll not built")
	}
	key, err := secret.EnsureHostSigningKey(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := EnsureSigningKey(key); err != nil {
		t.Fatal(err)
	}
	systemRoot := os.Getenv("SystemRoot")
	exe := filepath.Join(systemRoot, "System32", "cmd.exe")
	env := map[string]string{"SystemRoot": systemRoot}

	run := func(argv ...string) (uint32, string) {
		t.Helper()
		token, now, err := IssueAppContainerSpawnToken(argv, env)
		if err != nil {
			t.Fatal(err)
		}
		if escaped, err := ProcessSpawnPipedAuthorized(argv, "", env, true, token,
			DefaultSpawnSubject, appContainerSpawnScope, false, now); err == nil {
			in, out, stderr := escaped.Files()
			in.Close()
			out.Close()
			stderr.Close()
			ProcessClose(escaped.Handle)
			t.Fatal("the unsandboxed spawn accepted an AppContainer token")
		}
		child, err := ProcessSpawnAppContainerAuthorized(argv, env, token, now)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if child.Handle != 0 {
				_ = ProcessClose(child.Handle)
			}
		})
		in, out, stderr := child.Files()
		in.Close()
		defer out.Close()
		defer stderr.Close()
		status, err := ProcessWait(child.Handle, 5000)
		if err != nil || status == nil {
			t.Fatalf("worker did not finish: %v", err)
		}
		data, err := io.ReadAll(out)
		if err != nil {
			t.Fatal(err)
		}
		closeErr := ProcessClose(child.Handle)
		child.Handle = 0
		if closeErr != nil {
			t.Fatalf("cleaning isolated scratch: %v", closeErr)
		}
		return *status, string(data)
	}

	status, output := run(exe, "/d", "/c", "echo isolated-scratch>probe.txt & type probe.txt")
	if status != 0 || strings.TrimSpace(output) != "isolated-scratch" {
		t.Fatalf("AppContainer could not write and read scratch, code=%d output=%q", status, output)
	}

	privateFile := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(privateFile, []byte("private fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	status, output = run(exe, "/d", "/c", `type "`+privateFile+`"`)
	if status == 0 || strings.Contains(output, "private fixture") {
		t.Fatal("AppContainer read a file outside its scratch")
	}

	curl := filepath.Join(systemRoot, "System32", "curl.exe")
	if _, err := os.Stat(curl); err == nil {
		var received atomic.Bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			received.Store(true)
			w.WriteHeader(http.StatusNoContent)
		}))
		defer server.Close()
		status, _ = run(curl, "--noproxy", "*", "--connect-timeout", "1", "--max-time", "2", server.URL)
		if received.Load() || (status != 7 && status != 28) {
			t.Fatalf("AppContainer did not block a loopback connection, curl exit %d", status)
		}
	}
}
