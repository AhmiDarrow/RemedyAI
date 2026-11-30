//go:build !windows

package sysres

import "os"

func CreateRecoveryFile(dir string) (*os.File, error) {
	return os.CreateTemp(dir, ".remedy-recovery-*.partial")
}

// Linking the finished copy publishes it atomically without replacing an
// existing destination. The caller unlinks the staging name afterward.
func PublishRecoveryFile(source, destination string) error {
	return os.Link(source, destination)
}
