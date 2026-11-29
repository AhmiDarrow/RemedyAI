package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestVaultMemoryWriteStaysSearchableAfterBackup(t *testing.T) {
	home := t.TempDir()
	legacy, err := OpenCLIStore(filepath.Join(home, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	broker, closeProfile, err := OpenVaultProfile(home)
	if err != nil {
		t.Fatal(err)
	}
	defer closeProfile()
	request := httptest.NewRequest(http.MethodPost, "/api/memory/notes", strings.NewReader(`{"title":"Vault note","content":"ultramarine searchable vault fixture"}`))
	response := httptest.NewRecorder()
	broker.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("protected memory write failed: %d %s", response.Code, response.Body.String())
	}
	archive := t.TempDir()
	backup := filepath.Join(archive, "vault.age")
	const phrase = "disposable vault fixture archive"
	if err := BackupProfileArchive(t.Context(), home, backup, phrase); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(archive, "restored")
	if err := RecoverProfileArchive(t.Context(), backup, restored, phrase); err != nil {
		t.Fatal(err)
	}
	store, err := OpenCLIStore(filepath.Join(restored, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	matches, err := store.Search("ultramarine", 10)
	if err != nil || len(matches) != 1 || matches[0].Content != "ultramarine searchable vault fixture" {
		t.Fatalf("protected memory disappeared from recovered search: %v %v", matches, err)
	}
}
