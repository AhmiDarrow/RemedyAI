//go:build !windows && !linux && !darwin

package httpapi

import "errors"

func publishRecoveryDirectory(_, _ string) error {
	return errors.New("atomic profile recovery is unavailable on this platform")
}
