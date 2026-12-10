//go:build windows

package main

import (
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getLastInputInfo = windows.NewLazySystemDLL("user32.dll").NewProc("GetLastInputInfo")
var getTickCount = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount")

func getActiveWindowProcess() string {
	hwnd := windows.GetForegroundWindow()
	if hwnd == 0 {
		return ""
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 {
		return ""
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(process)
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(process, 0, &buf[0], &size); err != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:size]))
}

func isUserIdle(threshold time.Duration) bool {
	var info struct {
		Size uint32
		Tick uint32
	}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := getLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return false
	}
	tick, _, _ := getTickCount.Call()
	return uint32(uint32(tick)-info.Tick) >= uint32(threshold/time.Millisecond)
}
