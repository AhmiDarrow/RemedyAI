//go:build darwin || linux

package httpapi

import "github.com/zalando/go-keyring"

func newGoogleCredentialProtector() googleCredentialProtector {
	return &googleKeyringProtector{
		get:      keyring.Get,
		set:      keyring.Set,
		notFound: keyring.ErrNotFound,
	}
}
