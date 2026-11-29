//go:build !windows && !darwin && !linux

package httpapi

type unavailableGoogleProtector struct{}

func newGoogleCredentialProtector() googleCredentialProtector {
	return unavailableGoogleProtector{}
}

func (unavailableGoogleProtector) available(string) error {
	return errGoogleSecureStorageUnavailable
}

func (unavailableGoogleProtector) seal(string, []byte) (googleSecureEnvelope, error) {
	return googleSecureEnvelope{}, errGoogleSecureStorageUnavailable
}

func (unavailableGoogleProtector) open(string, googleSecureEnvelope) ([]byte, error) {
	return nil, errGoogleSecureStorageUnavailable
}
