package sysres

import "golang.org/x/sys/windows"

func StandardWindowsProcess() bool {
	return !windows.GetCurrentProcessToken().IsElevated()
}
