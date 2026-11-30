//go:build !windows

package sysres

import "context"

func RunWindowsService(_ string, _ func(context.Context, func()) error) (bool, error) {
	return false, nil
}
