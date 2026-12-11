//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// appUserModelID ties every window of this app to one taskbar button. Without
// it Windows guesses from how the process was started, so a copy launched from
// a terminal or at login can show up beside the pinned icon instead of on it.
const appUserModelID = "XanderMorris.AutomaticUsageTracker"

var setAppUserModelID = windows.NewLazySystemDLL("shell32.dll").NewProc("SetCurrentProcessExplicitAppUserModelID")

// setTaskbarIdentity must run before any window is created.
func setTaskbarIdentity() {
	id, err := windows.UTF16PtrFromString(appUserModelID)
	if err != nil {
		return
	}
	_, _, _ = setAppUserModelID.Call(uintptr(unsafe.Pointer(id)))
}
