package main

import "golang.org/x/sys/windows"

func vaultWorkspaceUser() bool {
	return !windows.GetCurrentProcessToken().IsElevated()
}
