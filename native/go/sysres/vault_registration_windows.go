package sysres

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// VaultRegisteredForCurrentUser checks the administrator-controlled opt-in. A
// present registration blocks the old runtime even if its value is invalid.
func VaultRegisteredForCurrentUser() (bool, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\RemedyAI\Vault`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read vault registration: %w", err)
	}
	defer key.Close()
	_, _, err = key.GetStringValue(user.User.Sid.String())
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return false, nil
	}
	if err != nil && !errors.Is(err, registry.ErrUnexpectedType) {
		return false, fmt.Errorf("read vault registration: %w", err)
	}
	return true, nil
}
