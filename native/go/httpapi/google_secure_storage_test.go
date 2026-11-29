package httpapi

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
)

// useTestGoogleSecureStorage installs an in-memory OS keyring for serial OAuth
// fixtures. It exercises the same encryption and file handling used on Unix.
func useTestGoogleSecureStorage(t *testing.T) map[string]string {
	t.Helper()
	old := googleCredentialStorage
	t.Cleanup(func() { googleCredentialStorage = old })
	keys := map[string]string{}
	notFound := errors.New("test key not found")
	googleCredentialStorage = &googleKeyringProtector{
		get: func(service, account string) (string, error) {
			value, ok := keys[service+":"+account]
			if !ok {
				return "", notFound
			}
			return value, nil
		},
		set: func(service, account, key string) error {
			keys[service+":"+account] = key
			return nil
		},
		notFound: notFound,
	}
	return keys
}

func TestGoogleSecureStorageRejectsPlaintextAndDoesNotFallback(t *testing.T) {
	home := t.TempDir()
	path := googleTokensPath(home)
	legacy := []byte(`{"access_token":"plaintext-test-token"}`)
	if _, err := authDir(home); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	if payload, err := readGoogleSecureJSON(path); payload != nil || !errors.Is(err, errGoogleInsecureStorage) {
		t.Fatalf("legacy read returned payload or unexpected error: %v", err)
	}
	if encoding := googleSecureJSONEncoding(path); encoding != "legacy" {
		t.Fatalf("unexpected legacy encoding %q", encoding)
	}

	useTestGoogleSecureStorage(t)
	protector := googleCredentialStorage.(*googleKeyringProtector)
	protector.set = func(string, string, string) error { return errors.New("backend test detail") }
	if err := googleSecureStorageAvailable(home); !errors.Is(err, errGoogleSecureStorageUnavailable) {
		t.Fatalf("unavailable backend returned %v", err)
	}
	if err := writeGoogleSecureJSON(path, map[string]any{"access_token": "new-test-token"}); !errors.Is(err, errGoogleSecureStorageUnavailable) {
		t.Fatalf("backend write failure returned %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, legacy) {
		t.Fatalf("failed protection modified the legacy file: %v", err)
	}
}

func TestGoogleKeyringStorageProtectsLargeRecordsAndRejectsWrongScope(t *testing.T) {
	keys := useTestGoogleSecureStorage(t)
	home := t.TempDir()
	if err := googleSecureStorageAvailable(home); err != nil {
		t.Fatal(err)
	}
	path := googleTokensPath(home)
	appPath := googleAppConfigPath(home)
	token := strings.Repeat("large-disposable-token-", 200)
	if err := writeGoogleSecureJSON(path, map[string]any{"access_token": token}); err != nil {
		t.Fatal(err)
	}
	if encoding := googleSecureJSONEncoding(path); encoding != "keyring" {
		t.Fatalf("unexpected keyring encoding %q", encoding)
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("large-disposable-token")) {
		t.Fatalf("record encryption failed: %v", err)
	}
	if payload, err := readGoogleSecureJSON(path); err != nil || payload["access_token"] != token {
		t.Fatalf("large opaque record did not round-trip: %v", err)
	}
	if err := os.WriteFile(appPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if payload, err := readGoogleSecureJSON(appPath); payload != nil || !errors.Is(err, errGoogleSecureStorageInvalid) {
		t.Fatalf("record was accepted under a different credential kind: %v", err)
	}
	clear(keys)
	if err := googleSecureStorageAvailable(home); !errors.Is(err, errGoogleSecureStorageUnavailable) || len(keys) != 0 {
		t.Fatalf("availability replaced a missing key: %v", err)
	}
	if err := removeGoogleSecureJSON(path); err != nil {
		t.Fatal(err)
	}
	if _, err := readGoogleSecureJSON(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed record still present: %v", err)
	}
}

func TestGoogleSecureStorageReadsExistingDPAPI(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows DPAPI is required")
	}
	home := t.TempDir()
	path := googleTokensPath(home)
	if err := googleSecureStorageAvailable(home); err != nil {
		t.Fatal(err)
	}
	if err := writeSealedJSON(path, map[string]any{"access_token": "dpapi-probe-old"}); err != nil {
		t.Fatal(err)
	}
	if payload, err := readGoogleSecureJSON(path); err != nil || payload["access_token"] != "dpapi-probe-old" {
		t.Fatalf("could not read the existing DPAPI envelope: %v", err)
	}
	if err := writeGoogleSecureJSON(path, map[string]any{"access_token": "dpapi-probe-new"}); err != nil {
		t.Fatal(err)
	}
	if payload, err := readGoogleSecureJSON(path); err != nil || payload["access_token"] != "dpapi-probe-new" {
		t.Fatalf("could not read the new DPAPI envelope: %v", err)
	}
}
