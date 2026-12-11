//go:build linux

package main

import (
	"os/exec"
	"syscall"
)

// configureServerProcess asks Linux to stop the model server if the tracker exits.
func configureServerProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}

func attachServerProcess(*exec.Cmd) {}
