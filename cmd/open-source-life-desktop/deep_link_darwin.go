//go:build darwin && desktop && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit
void oslFocusWebView(void *window);
*/
import "C"

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var weekIDLinkRe = regexp.MustCompile(`^\d{4}-w(?:0[1-9]|[1-4]\d|5[0-3])$`)

func parseDeepLinkPath(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "open-source-life") {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	switch host {
	case "stopwatch", "timer":
		return "/?view=collection&stream=time_entries&focus=title"
	case "hypothesis", "week":
		weekID := strings.Trim(u.Path, "/")
		if weekIDLinkRe.MatchString(weekID) {
			return "/" + weekID + "/"
		}
		return "/"
	default:
		return ""
	}
}

func focusDesktopWebView(window *application.WebviewWindow) {
	if window == nil {
		return
	}
	if native := window.NativeWindow(); native != nil {
		C.oslFocusWebView(native)
	}
}
