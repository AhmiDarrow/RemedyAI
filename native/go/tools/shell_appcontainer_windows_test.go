//go:build windows

package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/core"
)

func TestBashAppContainerStartsInScratchAndHidesPrivateData(t *testing.T) {
	core.ResetForTest()
	t.Cleanup(core.ResetForTest)
	if core.FindLibraryPath() == "" {
		t.Skip("remedy_core.dll not built")
	}
	t.Setenv("REMEDY_HOME", t.TempDir())
	t.Setenv("REMEDY_APP_CONTAINER_PRIVATE_FIXTURE", "outside-environment")
	private := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(private, []byte("outside-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	command := `(if defined REMEDY_APP_CONTAINER_PRIVATE_FIXTURE exit /b 31) & ` +
		`(type "` + private + `" >nul 2>&1 && exit /b 32) & ` +
		`(echo sandbox-scratch>probe.txt && type probe.txt)`
	input, err := json.Marshal(map[string]any{"command": command, "sandbox": true, "timeout_ms": 15000})
	if err != nil {
		t.Fatal(err)
	}
	result, err := executeBash(context.Background(), Request{Input: input})
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		ExitCode int    `json:"exit_code"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		Shell    string `json:"shell"`
	}
	if err := json.Unmarshal(result.Output, &output); err != nil {
		t.Fatal(err)
	}
	if output.ExitCode != 0 || strings.TrimSpace(output.Stdout) != "sandbox-scratch" || !strings.Contains(output.Shell, "AppContainer") {
		t.Fatalf("sandboxed command result = %+v", output)
	}
}
