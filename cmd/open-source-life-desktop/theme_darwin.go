//go:build darwin && desktop && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
int oslInitialThemeMode(void);
int oslInitialThemeIsDark(void);
void oslInstallThemeBridge(void *window, const char *origin);
void oslRefreshSystemTheme(void *window);
*/
import "C"

import (
	"net/url"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func initialWindowBackgroundColour() application.RGBA {
	if C.oslInitialThemeIsDark() != 0 {
		return application.RGBA{Red: 14, Green: 19, Blue: 25, Alpha: 255}
	}
	return application.RGBA{Red: 248, Green: 249, Blue: 255, Alpha: 255}
}

func initialWindowAppearance() application.MacAppearanceType {
	switch C.oslInitialThemeMode() {
	case 1:
		return application.NSAppearanceNameAqua
	case 2:
		return application.NSAppearanceNameDarkAqua
	default:
		return application.DefaultAppearance
	}
}

// Keep NSWindow, its backing layers, and WKWebView.underPageBackgroundColor
// aligned with the active web theme so fast live resizing never flashes white.
func installThemeBridge(window *application.WebviewWindow, bootstrapURL string) {
	u, err := url.Parse(bootstrapURL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		return
	}
	origin := C.CString(u.Scheme + "://" + u.Host)
	defer C.free(unsafe.Pointer(origin))
	application.InvokeSync(func() {
		C.oslInstallThemeBridge(window.NativeWindow(), origin)
	})
}

func refreshWindowTheme(window *application.WebviewWindow) {
	application.InvokeAsync(func() {
		if native := window.NativeWindow(); native != nil {
			C.oslRefreshSystemTheme(native)
		}
	})
}
