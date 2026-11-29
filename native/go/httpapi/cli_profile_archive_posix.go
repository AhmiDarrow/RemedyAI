//go:build !windows

package httpapi

import "os"

func createProfileRecoveryDir(dir string) (string, error) {
	return os.MkdirTemp(dir, ".remedy-profile-*.partial")
}
