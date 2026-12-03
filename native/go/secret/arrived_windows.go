package secret

import (
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// ArrivedAt is when the file at path was put there. A copy or an unpacked file
// keeps the write date of its original.
func ArrivedAt(path string) (time.Time, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return time.Time{}, err
	}
	if !strings.HasPrefix(path, `\\`) {
		path = `\\?\` + path // build output goes deeper than 260 characters
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return time.Time{}, err
	}
	// Reads the folder's entry, so a file in use or a link is no trouble.
	var found windows.Win32finddata
	h, err := windows.FindFirstFile(name, &found)
	if err != nil {
		return time.Time{}, err
	}
	_ = windows.FindClose(h)
	return time.Unix(0, found.CreationTime.Nanoseconds()), nil
}
