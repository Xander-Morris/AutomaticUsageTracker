//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics -framework Foundation
#import <CoreGraphics/CoreGraphics.h>
#include <stdlib.h>
const char *frontmost_app_name(void);
double seconds_since_input(void);
*/
import "C"

import (
	"time"
	"unsafe"
)

func getActiveWindowProcess() (string, string) {
	name := C.frontmost_app_name()
	if name == nil {
		return "", ""
	}
	defer C.free(unsafe.Pointer(name))
	return C.GoString(name), ""
}

func isUserIdle(threshold time.Duration) bool {
	return time.Duration(float64(time.Second)*float64(C.seconds_since_input())) >= threshold
}
