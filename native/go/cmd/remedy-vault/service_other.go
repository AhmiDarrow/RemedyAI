//go:build !windows

package main

func serviceProcess(_ []string) (bool, error) {
	return false, nil
}
