//go:build !windows

package sysres

import (
	"os"
	"path/filepath"
)

// RealPath returns where an existing path really is, with symlinks resolved.
func RealPath(p string) (string, error) {
	return filepath.EvalSymlinks(p)
}

// FileRealPath resolves the file's name on platforms without Windows handles.
func FileRealPath(file *os.File) (string, error) {
	return RealPath(file.Name())
}
