//go:build darwin && desktop && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
void oslShowStartupError(const char *title, const char *message);
*/
import "C"

import (
	"log"
	"os"
	"runtime"
	"unsafe"
)

func init() {
	runtime.LockOSThread()
}

func fatalStartup(err error) {
	if err == nil {
		return
	}
	log.Print(err)
	title := C.CString("Open Source Life could not start")
	msg := C.CString(err.Error())
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(msg))
	C.oslShowStartupError(title, msg)
	os.Exit(1)
}
