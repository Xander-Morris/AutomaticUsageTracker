//go:build !windows && !darwin && !linux

package main

import "time"

func getActiveWindowProcess() (string, string) { return "", "" }
func isUserIdle(time.Duration) bool            { return false }
