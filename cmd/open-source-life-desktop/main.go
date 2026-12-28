//go:build darwin && desktop

// The native shell owns only lifecycle. All application behavior is served by
// the same loopback HTTP runtime used by the standalone service.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	oslruntime "github.com/open-source-life/open-source-life/internal/runtime"
)

func recordDesktopAppPath(dataDir, executable string) {
	// executable is .../Open Source Life.app/Contents/MacOS/open-source-life-desktop
	macOSDir := filepath.Dir(executable)
	contentsDir := filepath.Dir(macOSDir)
	bundleDir := filepath.Dir(contentsDir)
	if filepath.Base(macOSDir) == "MacOS" && filepath.Base(contentsDir) == "Contents" && strings.HasSuffix(bundleDir, ".app") {
		_ = os.MkdirAll(dataDir, 0700)
		_ = os.WriteFile(filepath.Join(dataDir, "desktop-app-path"), []byte(bundleDir+"\n"), 0600)
	}
}

func main() {
	dataDir := os.Getenv("OSL_DATA_DIR")
	if dataDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			fatalStartup(err)
		}
		dataDir = filepath.Join(base, "open-source-life")
	}
	archivePath := os.Getenv("OSL_ARCHIVE_PATH")
	if archivePath == "" {
		if b, e := os.ReadFile(filepath.Join(dataDir, "archive-path")); e == nil {
			archivePath = strings.TrimSpace(string(b))
		}
	}
	executable, err := os.Executable()
	if err != nil {
		fatalStartup(err)
	}
	recordDesktopAppPath(dataDir, executable)
	bootstrapURL, err := oslruntime.EnsureBackground(dataDir, archivePath, filepath.Join(filepath.Dir(executable), "open-source-life"))
	if err != nil {
		fatalStartup(err)
	}
	serviceOrigin := ""
	if parsed, e := url.Parse(bootstrapURL); e == nil && parsed.Scheme != "" && parsed.Host != "" {
		serviceOrigin = parsed.Scheme + "://" + parsed.Host
	}
	var canQuit, checkingClose atomic.Bool
	var requestClose func(bool)
	var statusBar atomic.Pointer[statusBarController]
	app := application.New(application.Options{Name: "Open Source Life", Description: "A personal timeline",
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		ShouldQuit: func() bool {
			if canQuit.Load() || requestClose == nil {
				if sb := statusBar.Swap(nil); sb != nil {
					sb.Close()
				}
				return true
			}
			requestClose(true)
			return false
		},
	})
	webviewPreferences := application.MacWebviewPreferences{
		ApplicationNameForUserAgent: "open-source-life-Desktop (+https://open-source-life.com)",
	}
	// Keep all controls reachable with Tab, independently of macOS keyboard navigation settings.
	webviewPreferences.TabFocusesLinks.Set(true)
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Open Source Life",
		Width:            1360,
		Height:           900,
		MinWidth:         320,
		MinHeight:        360,
		URL:              bootstrapURL,
		BackgroundColour: initialWindowBackgroundColour(),
		Mac: application.MacWindow{
			Appearance:         initialWindowAppearance(),
			TitleBar:           application.MacTitleBarHiddenInsetUnified,
			WebviewPreferences: webviewPreferences,
		},
	})
	requestClose = func(quit bool) {
		if !checkingClose.CompareAndSwap(false, true) {
			return
		}
		prepareRecordingClose(win, func(safe bool) {
			checkingClose.Store(false)
			if !safe {
				return
			}
			if quit {
				canQuit.Store(true)
				if sb := statusBar.Swap(nil); sb != nil {
					sb.Close()
				}
				app.Quit()
			} else {
				application.InvokeAsync(func() {
					win.Hide()
				})
			}
		})
	}
	win.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if canQuit.Load() {
			return
		}
		event.Cancel()
		requestClose(false)
	})
	syncFullscreenAttr := func(fullscreen bool) {
		if fullscreen {
			win.ExecJS(`document.documentElement.dataset.desktopFullscreen = "true";`)
		} else {
			win.ExecJS(`delete document.documentElement.dataset.desktopFullscreen;`)
		}
	}
	win.OnWindowEvent(events.Mac.WindowWillEnterFullScreen, func(_ *application.WindowEvent) {
		syncFullscreenAttr(true)
	})
	win.OnWindowEvent(events.Mac.WindowWillExitFullScreen, func(_ *application.WindowEvent) {
		syncFullscreenAttr(false)
	})
	win.OnWindowEvent(events.Mac.WindowDidChangeEffectiveAppearance, func(_ *application.WindowEvent) {
		refreshWindowTheme(win)
	})
	app.Event.OnApplicationEvent(events.Mac.ApplicationDidChangeEffectiveAppearance, func(_ *application.ApplicationEvent) {
		refreshWindowTheme(win)
	})
	showWindow := func() {
		application.InvokeAsync(func() {
			win.Show()
			win.Focus()
			focusDesktopWebView(win)
		})
	}
	var navMu sync.Mutex
	var navReady bool
	var deferredPath string
	navigateToPath := func(path string) {
		if serviceOrigin == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
			return
		}
		navMu.Lock()
		ready := navReady
		if !ready {
			deferredPath = path
		}
		navMu.Unlock()
		if !ready {
			showWindow()
			return
		}
		application.InvokeAsync(func() {
			win.Show()
			win.Focus()
			focusDesktopWebView(win)
			pathJSON, err1 := json.Marshal(path)
			targetJSON, err2 := json.Marshal(serviceOrigin + path)
			if err1 == nil && err2 == nil {
				win.ExecJS(fmt.Sprintf(
					`window.focus(); if (!(window.__oslNavigate && window.__oslNavigate(%s))) { window.location.assign(%s); }`,
					string(pathJSON),
					string(targetJSON),
				))
			} else {
				win.SetURL(serviceOrigin + path)
			}
		})
	}
	var statusBarMu sync.Mutex
	setStatusBarEnabled := func(enabled bool) {
		statusBarMu.Lock()
		defer statusBarMu.Unlock()
		if enabled {
			if statusBar.Load() == nil {
				sb := startStatusBar(
					dataDir,
					serviceOrigin,
					showWindow,
					func() { navigateToPath(timerPanelPath) },
					func() { requestClose(true) },
				)
				statusBar.Store(sb)
			}
		} else if sb := statusBar.Swap(nil); sb != nil {
			sb.Close()
		}
	}
	platform := newPlatformBridge(win, dataDir, setStatusBarEnabled)
	var statusBarOnce sync.Once
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		statusBarOnce.Do(func() {
			if initialMenuBarEnabled() {
				setStatusBarEnabled(true)
			}
		})
	})
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(_ *application.ApplicationEvent) {
		showWindow()
	})
	app.Event.OnApplicationEvent(events.Mac.ApplicationDidBecomeActive, func(_ *application.ApplicationEvent) {
		platform.PushState()
	})
	app.Event.OnApplicationEvent(events.Common.SystemDidWake, func(_ *application.ApplicationEvent) {
		if sb := statusBar.Load(); sb != nil {
			sb.SyncAndRefresh()
		} else if serviceOrigin != "" {
			go func() {
				client := newTimerAPIClient(serviceOrigin, dataDir)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = client.SyncMesh(ctx)
			}()
		}
	})
	app.Event.OnApplicationEvent(events.Mac.ApplicationWillTerminate, func(_ *application.ApplicationEvent) {
		platform.Close()
		setStatusBarEnabled(false)
	})
	app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(event *application.ApplicationEvent) {
		if event == nil {
			return
		}
		if path := parseDeepLinkPath(event.Context().URL()); path != "" {
			navigateToPath(path)
		}
	})

	win.OnWindowEvent(events.Mac.WebViewDidStartProvisionalNavigation, func(_ *application.WindowEvent) {
		installThemeBridge(win, bootstrapURL)
		installMediaPermissionDialog(win, bootstrapURL)
		platform.Install(bootstrapURL)
	})
	win.OnWindowEvent(events.Mac.WebViewDidFinishNavigation, func(_ *application.WindowEvent) {
		installThemeBridge(win, bootstrapURL)
		installMediaPermissionDialog(win, bootstrapURL)
		platform.Install(bootstrapURL)
		syncFullscreenAttr(win.IsFullscreen())
		win.ExecJS(`window.__oslSyncTheme?.();`)
		platform.PushState()
		navMu.Lock()
		navReady = true
		queued := deferredPath
		deferredPath = ""
		navMu.Unlock()
		if queued != "" {
			navigateToPath(queued)
		}
	})
	if err = app.Run(); err != nil {
		log.Print(err)
	}
}
