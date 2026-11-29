//go:build !windows

package livevault

func RegisteredForCurrentUser() (bool, error) { return false, nil }
