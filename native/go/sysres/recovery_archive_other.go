//go:build !windows && !linux && !darwin

package sysres

import "errors"

func PublishRecoveryDirectory(_, _ string) error {
	return errors.New("atomic profile recovery is unavailable on this platform")
}
