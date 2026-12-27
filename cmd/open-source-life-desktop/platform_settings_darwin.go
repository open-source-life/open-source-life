//go:build darwin && desktop && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework ServiceManagement
#include <stdint.h>
#include <stdlib.h>

int oslMenuBarEnabled(void);
void oslSetMenuBarEnabled(int enabled);
int oslLaunchAtLoginSupported(void);
int oslLaunchAtLoginStatus(void);
int oslSetLaunchAtLogin(int enabled);
void oslRevealPathInFinder(const char *path);
void oslOpenSystemSettingsPane(const char *pane);
void oslInstallPlatformBridge(void *window, const char *origin, uintptr_t handle);
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"net/url"
	"runtime/cgo"
	"sync"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type macOSPlatformState struct {
	Platform                      string `json:"platform"`
	MenuBarStopwatch              bool   `json:"menuBarStopwatch"`
	LaunchAtLogin                 bool   `json:"launchAtLogin"`
	LaunchAtLoginSupported        bool   `json:"launchAtLoginSupported"`
	LaunchAtLoginRequiresApproval bool   `json:"launchAtLoginRequiresApproval,omitempty"`
	DataDir                       string `json:"dataDir,omitempty"`
}

type platformBridge struct {
	win           *application.WebviewWindow
	dataDir       string
	setMenuBar    func(bool)
	handle        cgo.Handle
	closeOnce     sync.Once
	mu            sync.Mutex
	closed        bool
}

func initialMenuBarEnabled() bool {
	return C.oslMenuBarEnabled() != 0
}

func newPlatformBridge(win *application.WebviewWindow, dataDir string, setMenuBar func(bool)) *platformBridge {
	b := &platformBridge{
		win:        win,
		dataDir:    dataDir,
		setMenuBar: setMenuBar,
	}
	b.handle = cgo.NewHandle(b)
	return b
}

func (b *platformBridge) Install(bootstrapURL string) {
	if b == nil || b.win == nil {
		return
	}
	u, err := url.Parse(bootstrapURL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		return
	}
	origin := C.CString(u.Scheme + "://" + u.Host)
	defer C.free(unsafe.Pointer(origin))
	application.InvokeSync(func() {
		if native := b.win.NativeWindow(); native != nil {
			C.oslInstallPlatformBridge(native, origin, C.uintptr_t(b.handle))
		}
	})
}

func (b *platformBridge) currentState() macOSPlatformState {
	loginStatus := int(C.oslLaunchAtLoginStatus())
	return macOSPlatformState{
		Platform:                      "macos",
		MenuBarStopwatch:              C.oslMenuBarEnabled() != 0,
		LaunchAtLogin:                 loginStatus == 1,
		LaunchAtLoginSupported:        C.oslLaunchAtLoginSupported() != 0,
		LaunchAtLoginRequiresApproval: loginStatus == 2,
		DataDir:                       b.dataDir,
	}
}

func (b *platformBridge) PushState() {
	if b == nil || b.win == nil {
		return
	}
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return
	}
	payload, err := json.Marshal(b.currentState())
	if err != nil {
		return
	}
	js := fmt.Sprintf("window.__oslPlatformState = %s; window.__oslPlatformStateChanged?.(%s);", payload, payload)
	application.InvokeAsync(func() {
		b.win.ExecJS(js)
	})
}

func (b *platformBridge) handleMessage(action string, enabled bool, arg string) {
	switch action {
	case "sync":
		b.PushState()
	case "setMenuBar":
		v := C.int(0)
		if enabled {
			v = 1
		}
		C.oslSetMenuBarEnabled(v)
		if b.setMenuBar != nil {
			b.setMenuBar(enabled)
		}
		b.PushState()
	case "setLaunchAtLogin":
		v := C.int(0)
		if enabled {
			v = 1
		}
		C.oslSetLaunchAtLogin(v)
		b.PushState()
	case "revealDataDir":
		if b.dataDir != "" {
			cPath := C.CString(b.dataDir)
			C.oslRevealPathInFinder(cPath)
			C.free(unsafe.Pointer(cPath))
		}
	case "openSystemSettings":
		cPane := C.CString(arg)
		C.oslOpenSystemSettingsPane(cPane)
		C.free(unsafe.Pointer(cPane))
	}
}

func (b *platformBridge) Close() {
	if b == nil {
		return
	}
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		h := b.handle
		b.handle = 0
		b.mu.Unlock()
		if h != 0 {
			h.Delete()
		}
	})
}

//export oslPlatformMessage
func oslPlatformMessage(handle C.uintptr_t, action *C.char, enabled C.int, arg *C.char) {
	if handle == 0 || action == nil {
		return
	}
	b, ok := cgo.Handle(handle).Value().(*platformBridge)
	if !ok || b == nil {
		return
	}
	go b.handleMessage(C.GoString(action), enabled != 0, C.GoString(arg))
}
