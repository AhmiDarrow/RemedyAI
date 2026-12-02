//go:build windows

package tools

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	testUser32                    = windows.NewLazySystemDLL("user32.dll")
	procGetProcessWindowStation   = testUser32.NewProc("GetProcessWindowStation")
	procGetUserObjectInformationW = testUser32.NewProc("GetUserObjectInformationW")
)

// visibleDesktop reports whether this process's window station has a desktop a
// person could see (WSF_VISIBLE). A gate started over SSH, by WMI or as a
// service runs in one without, where screen capture and UI Automation fail.
func visibleDesktop() bool {
	const uoiFlags, wsfVisible = 1, 1
	var flags struct {
		Inherit  int32
		Reserved int32
		Flags    uint32
	}
	h, _, _ := procGetProcessWindowStation.Call()
	if h == 0 {
		return false
	}
	var need uint32
	ok, _, _ := procGetUserObjectInformationW.Call(h, uoiFlags,
		uintptr(unsafe.Pointer(&flags)), unsafe.Sizeof(flags), uintptr(unsafe.Pointer(&need)))
	return ok != 0 && flags.Flags&wsfVisible != 0
}
