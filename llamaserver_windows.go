//go:build windows

package main

import (
	"log"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// configureServerProcess keeps the model server from opening a console window.
func configureServerProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

var (
	serverJobOnce sync.Once
	serverJob     windows.Handle
)

// attachServerProcess puts the model server in a job that Windows closes when
// the tracker exits, so the server can never outlive the app, even after a crash.
func attachServerProcess(cmd *exec.Cmd) {
	serverJobOnce.Do(func() {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			log.Printf("create model server job: %v", err)
			return
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			log.Printf("configure model server job: %v", err)
			windows.CloseHandle(job)
			return
		}
		serverJob = job
	})
	if serverJob == 0 || cmd.Process == nil {
		return
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		log.Printf("open model server process: %v", err)
		return
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(serverJob, process); err != nil {
		log.Printf("attach model server to job: %v", err)
	}
}
