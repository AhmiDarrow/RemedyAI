package httpapi

import (
	"fmt"
	"os"
	"testing"
)

// No test may reach the developer's own ~/.remedy: one that did filled the
// owner's memory with "likes oat milk", and Remedy acted on it. A test that
// names its own home is not affected.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "remedy-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if os.Getenv("REMEDY_HOME") == "" {
		_ = os.Setenv("REMEDY_HOME", home)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
