package httpapi

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishRecoveryDirectory(source, destination string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE); err != nil {
		return &os.LinkError{Op: "publish recovered profile", Old: source, New: destination, Err: err}
	}
	return nil
}
