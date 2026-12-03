//go:build windows

package secret

import (
	"errors"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// replaceBudget bounds how long replaceFile keeps retrying a destination that
// another handle holds open. Go opens files without FILE_SHARE_DELETE, so a
// reader polling the destination (the host bridge's Wait loop reads job files
// every 20-50ms) makes MoveFileEx fail with ERROR_ACCESS_DENIED until that
// read finishes. Reads are short, so a brief retry turns a silently lost write
// into a slightly later one.
var replaceBudget = 10 * time.Second

func isTransientReplaceError(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// extendedPath gives MoveFileEx the \\?\ form of a long absolute path, as
// os.Rename does: without it, a path of 260+ characters fails on a PC that
// has not enabled long paths (the Windows default).
func extendedPath(p string) string {
	if len(p) < 248 || strings.HasPrefix(p, `\\?\`) || !filepath.IsAbs(p) {
		return p
	}
	p = filepath.Clean(p)
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(p, `\\`)
	}
	return `\\?\` + p
}

func replaceFile(source, destination string) error {
	from, err := windows.UTF16PtrFromString(extendedPath(source))
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(extendedPath(destination))
	if err != nil {
		return err
	}
	deadline := time.Now().Add(replaceBudget)
	for {
		err = windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		if err == nil || !isTransientReplaceError(err) || time.Now().After(deadline) {
			return err
		}
		// Short and uneven, never backing off: the gaps between several readers are
		// brief, and waits that grow to 50 ms leave too few tries to land in one.
		time.Sleep(200*time.Microsecond + rand.N(1800*time.Microsecond))
	}
}
