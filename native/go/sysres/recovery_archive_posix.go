//go:build !windows

package sysres

import "os"

func CreateProfileRecoveryDir(dir string) (string, error) {
	return os.MkdirTemp(dir, ".remedy-profile-*.partial")
}
