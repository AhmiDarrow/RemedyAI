package httpapi

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

const googleKeyringService = "com.remedy.oauth.google"

// Store a fixed-size encryption key in the credential store. Google OAuth
// responses can exceed the size limit of the macOS keyring interface.
type googleKeyringProtector struct {
	mu       sync.Mutex
	get      func(service, account string) (string, error)
	set      func(service, account, key string) error
	notFound error
}

func (p *googleKeyringProtector) available(home string) error {
	key, err := p.key(home, true)
	clear(key)
	return err
}

func (p *googleKeyringProtector) seal(path string, plain []byte) (googleSecureEnvelope, error) {
	aead, err := p.cipher(path, true)
	if err != nil {
		return googleSecureEnvelope{}, err
	}
	sealed := aead.Seal(nil, nil, plain, googleKeyringContext(path))
	return googleSecureEnvelope{
		Version:    googleKeyringVersion,
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	}, nil
}

func (p *googleKeyringProtector) open(path string, envelope googleSecureEnvelope) ([]byte, error) {
	if envelope.Version != googleKeyringVersion {
		return nil, errGoogleSecureStorageInvalid
	}
	sealed, err := base64.StdEncoding.DecodeString(envelope.Ciphertext)
	if err != nil {
		return nil, errGoogleSecureStorageInvalid
	}
	aead, err := p.cipher(path, false)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, nil, sealed, googleKeyringContext(path))
	if err != nil {
		return nil, errGoogleSecureStorageInvalid
	}
	return plain, nil
}

func googleKeyringContext(path string) []byte {
	return []byte(googleKeyringService + "\x00" + filepath.Base(path))
}

func (p *googleKeyringProtector) cipher(path string, create bool) (cipher.AEAD, error) {
	key, err := p.key(googleSecureProfile(path), create)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errGoogleSecureStorageInvalid
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (p *googleKeyringProtector) key(home string, create bool) ([]byte, error) {
	home, err := filepath.Abs(home)
	if err != nil {
		return nil, errGoogleSecureStorageUnavailable
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errGoogleSecureStorageUnavailable
	}
	sum := sha256.Sum256([]byte(home))
	account := hex.EncodeToString(sum[:])
	// The runtime lease permits one process per profile. Serialize key
	// provisioning within that process so concurrent calls use the same key.
	p.mu.Lock()
	defer p.mu.Unlock()
	encoded, err := p.get(googleKeyringService, account)
	if err == nil {
		return decodeGoogleKeyringKey(encoded)
	}
	if !create || !errors.Is(err, p.notFound) {
		return nil, errGoogleSecureStorageUnavailable
	}
	// An existing encrypted file belongs to the missing key. Preserve it for
	// recovery instead of provisioning a new key that could overwrite it.
	for _, path := range []string{googleTokensPath(home), googleAppConfigPath(home)} {
		envelope, err := readGoogleSecureEnvelope(path)
		if err == nil && envelope.Version == googleKeyringVersion {
			return nil, errGoogleSecureStorageUnavailable
		}
	}
	key := make([]byte, 32)
	defer clear(key)
	rand.Read(key)
	if err := p.set(googleKeyringService, account, base64.RawStdEncoding.EncodeToString(key)); err != nil {
		return nil, errGoogleSecureStorageUnavailable
	}
	// Ensure the OS store committed and can retrieve the exact key before
	// writing any payload, including when macOS used its interactive client.
	encoded, err = p.get(googleKeyringService, account)
	if err != nil {
		return nil, errGoogleSecureStorageUnavailable
	}
	saved, err := decodeGoogleKeyringKey(encoded)
	if err != nil || subtle.ConstantTimeCompare(key, saved) != 1 {
		clear(saved)
		return nil, errGoogleSecureStorageUnavailable
	}
	return saved, nil
}

func decodeGoogleKeyringKey(encoded string) ([]byte, error) {
	key, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, errGoogleSecureStorageInvalid
	}
	return key, nil
}
