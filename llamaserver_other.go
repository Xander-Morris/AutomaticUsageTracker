//go:build !windows && !linux

package main

import "os/exec"

// On macOS the server is stopped after each batch and when the app quits.
func configureServerProcess(*exec.Cmd) {}

func attachServerProcess(*exec.Cmd) {}
