package httpapi

import (
	"bytes"
	"encoding/base64"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

type googleDPAPIProtector struct{}

func newGoogleCredentialProtector() googleCredentialProtector {
	return googleDPAPIProtector{}
}

func (p googleDPAPIProtector) available(_ string) error {
	probe := []byte("Remedy Google secure storage probe")
	envelope, err := p.seal("", probe)
	if err != nil {
		return err
	}
	plain, err := p.open("", envelope)
	if err != nil || !bytes.Equal(plain, probe) {
		return errGoogleSecureStorageUnavailable
	}
	return nil
}

func (googleDPAPIProtector) seal(_ string, plain []byte) (googleSecureEnvelope, error) {
	ciphertext, err := secret.Protect(plain)
	if err != nil || len(ciphertext) == 0 {
		return googleSecureEnvelope{}, errGoogleSecureStorageUnavailable
	}
	return googleSecureEnvelope{
		Version: googleDPAPIVersion,
		DPAPI:   base64.StdEncoding.EncodeToString(ciphertext),
	}, nil
}

func (googleDPAPIProtector) open(_ string, envelope googleSecureEnvelope) ([]byte, error) {
	if envelope.Version != googleDPAPIVersion {
		return nil, errGoogleSecureStorageInvalid
	}
	ciphertext, err := base64.StdEncoding.DecodeString(envelope.DPAPI)
	if err != nil || len(ciphertext) == 0 {
		return nil, errGoogleSecureStorageInvalid
	}
	plain, err := secret.Unprotect(ciphertext)
	if err != nil || len(plain) == 0 {
		return nil, errGoogleSecureStorageInvalid
	}
	return plain, nil
}
