package httpapi

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishRecoveryDirectory(source, destination string) error {
	if err := unix.RenamexNp(source, destination, unix.RENAME_EXCL); err != nil {
		return &os.LinkError{Op: "publish recovered profile", Old: source, New: destination, Err: err}
	}
	return nil
}
