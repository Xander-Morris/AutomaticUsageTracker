//go:build darwin && !cgo

package main

import "time"

func getActiveWindowProcess() (string, string) { return "", "" }
func isUserIdle(time.Duration) bool            { return false }
