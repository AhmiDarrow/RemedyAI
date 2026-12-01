package connect

import (
	"os"
	"path/filepath"
	"strings"
)

// ResolveHome returns the Remedy home directory.
// Explicit home wins; otherwise REMEDY_HOME; otherwise ~/.remedy.
func ResolveHome(home string) string {
	home = strings.TrimSpace(home)
	if home != "" {
		return expandTilde(home)
	}
	env := strings.TrimSpace(strings.Trim(os.Getenv("REMEDY_HOME"), "\"'"))
	if env != "" {
		return expandTilde(env)
	}
	userHome, err := os.UserHomeDir()
	if err != nil || userHome == "" {
		return ".remedy"
	}
	return filepath.Join(userHome, ".remedy")
}

// expandTilde resolves "~/..." to the user's home; a literal "~" would be
// relative to the working directory (the install folder for the sidecar).
func expandTilde(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if uh, err := os.UserHomeDir(); err == nil && uh != "" {
			return filepath.Join(uh, p[1:])
		}
	}
	return p
}

// ConnectRoot is ~/.remedy/auth/connect (creates the directory).
func ConnectRoot(home string) (string, error) {
	root := filepath.Join(ResolveHome(home), "auth", "connect")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(root, 0o700)
	return root, nil
}
