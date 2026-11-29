package httpapi

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

var (
	errGoogleSecureStorageUnavailable = errors.New("Google secure storage is unavailable")
	errGoogleInsecureStorage          = errors.New("legacy plaintext Google credentials are disabled")
	errGoogleSecureStorageInvalid     = errors.New("Google secure storage data could not be opened")
)

const (
	googleDPAPIVersion   = 2
	googleKeyringVersion = 3
)

type googleSecureEnvelope struct {
	Version    int    `json:"v"`
	DPAPI      string `json:"dpapi,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
}

type googleCredentialProtector interface {
	available(home string) error
	seal(path string, plain []byte) (googleSecureEnvelope, error)
	open(path string, envelope googleSecureEnvelope) ([]byte, error)
}

var googleCredentialStorage = newGoogleCredentialProtector()

func googleSecureStorageAvailable(home string) error {
	home = ResolveHomeDir(home)
	if home == "" {
		return errGoogleSecureStorageUnavailable
	}
	return googleCredentialStorage.available(home)
}

func readGoogleSecureEnvelope(path string) (googleSecureEnvelope, error) {
	var envelope googleSecureEnvelope
	raw, err := os.ReadFile(path)
	if err != nil {
		return envelope, err
	}
	defer clear(raw)
	if json.Unmarshal(raw, &envelope) != nil {
		return envelope, errGoogleSecureStorageInvalid
	}
	switch {
	case envelope.Version == googleDPAPIVersion && envelope.DPAPI != "" && envelope.Ciphertext == "":
		return envelope, nil
	case envelope.Version == googleKeyringVersion && envelope.DPAPI == "" && envelope.Ciphertext != "":
		return envelope, nil
	case envelope.Version == 0 && envelope.DPAPI == "" && envelope.Ciphertext == "":
		return envelope, errGoogleInsecureStorage
	default:
		return envelope, errGoogleSecureStorageInvalid
	}
}

func googleSecureJSONEncoding(path string) string {
	envelope, err := readGoogleSecureEnvelope(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "missing"
	case errors.Is(err, errGoogleInsecureStorage):
		return "legacy"
	case err != nil:
		return "unreadable"
	case envelope.Version == googleDPAPIVersion:
		return "dpapi"
	default:
		return "keyring"
	}
}

func readGoogleSecureJSON(path string) (map[string]any, error) {
	envelope, err := readGoogleSecureEnvelope(path)
	if err != nil {
		return nil, err
	}
	plain, err := googleCredentialStorage.open(path, envelope)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var payload map[string]any
	if json.Unmarshal(plain, &payload) != nil || payload == nil {
		return nil, errGoogleSecureStorageInvalid
	}
	return payload, nil
}

func writeGoogleSecureJSON(path string, payload map[string]any) error {
	if payload == nil {
		payload = map[string]any{}
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return errGoogleSecureStorageInvalid
	}
	defer clear(plain)
	envelope, err := googleCredentialStorage.seal(path, plain)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return errGoogleSecureStorageInvalid
	}
	return secret.WriteFileAtomic(path, encoded, 0o600)
}

func removeGoogleSecureJSON(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func googleSecureProfile(path string) string {
	return filepath.Dir(filepath.Dir(path))
}
