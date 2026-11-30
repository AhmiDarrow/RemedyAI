//go:build !windows

package sysres

func VaultRegisteredForCurrentUser() (bool, error) { return false, nil }
