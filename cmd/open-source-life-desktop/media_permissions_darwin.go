//go:build darwin && desktop && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
void oslInstallMediaPermissionDialog(void *window, const char *origin);
*/
import "C"

import (
	"net/url"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Keep WebKit's origin-scoped consent, but use the bundle's display name for
// our own main frame. macOS camera/microphone consent is still required too.
func installMediaPermissionDialog(window *application.WebviewWindow, bootstrapURL string) {
	u, err := url.Parse(bootstrapURL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		return
	}
	origin := C.CString(u.Scheme + "://" + u.Host)
	defer C.free(unsafe.Pointer(origin))
	application.InvokeSync(func() {
		C.oslInstallMediaPermissionDialog(window.NativeWindow(), origin)
	})
}
