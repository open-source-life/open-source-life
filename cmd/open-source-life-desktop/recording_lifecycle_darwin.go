//go:build darwin && desktop && cgo

package main

/*
#include <stdint.h>
void oslPrepareRecordingClose(void *window, uintptr_t callback);
*/
import "C"

import (
	"runtime/cgo"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Native close/Quit does not await beforeunload or component destruction.
// Keep the WebView alive until the recorder has finalized and saved/backed up.
func prepareRecordingClose(window *application.WebviewWindow, done func(bool)) {
	handle := cgo.NewHandle(done)
	application.InvokeAsync(func() {
		C.oslPrepareRecordingClose(window.NativeWindow(), C.uintptr_t(handle))
	})
}

//export oslRecordingCloseReady
func oslRecordingCloseReady(callback C.uintptr_t, safe C.int) {
	handle := cgo.Handle(callback)
	done := handle.Value().(func(bool))
	handle.Delete()
	// Wails Close/Quit may synchronously hop to the main thread.
	go done(safe != 0)
}
