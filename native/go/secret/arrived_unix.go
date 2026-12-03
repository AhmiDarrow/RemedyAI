//go:build !windows

package secret

import (
	"time"

	"golang.org/x/sys/unix"
)

// ArrivedAt is when the file at path was put there or last changed. A copy or
// an unpacked file keeps the write date of its original.
func ArrivedAt(path string) (time.Time, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return time.Time{}, err
	}
	return time.Unix(st.Ctim.Unix()), nil
}
