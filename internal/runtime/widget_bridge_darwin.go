//go:build darwin

package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const macWidgetBundleID = "com.open-source-life.desktop.widgets"

var (
	reloadMu      sync.Mutex
	lastReload    time.Time
	reloadPending bool
	reloadDataDir string
)

const macWidgetReloadCooldown = 250 * time.Millisecond

func macWidgetContainerDir(dataDir string) string {
	if override := strings.TrimSpace(os.Getenv("OSL_WIDGET_CONTAINER_DIR")); override != "" {
		return override
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	defaultDataDir := filepath.Clean(filepath.Join(base, "open-source-life"))
	if filepath.Clean(dataDir) != defaultDataDir {
		// Isolated test/custom data directories must not clobber the user's live widgets.
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Library", "Containers", macWidgetBundleID, "Data", "Library", "Application Support", "open-source-life")
}

func syncPlatformWidgetSnapshot(dataDir string, snap WidgetSnapshot, reload bool) {
	containerDir := macWidgetContainerDir(dataDir)
	if containerDir == "" {
		return
	}
	_ = writeJSONAtomic(filepath.Join(containerDir, "widget-state.json"), snap)
	if reload {
		go triggerMacWidgetReload(dataDir)
	}
}

func triggerMacWidgetReload(dataDir string) {
	// Coalesce bursts without dropping a trailing reload so rapid timer transitions
	// (e.g. a live tick followed immediately by a stop) always reach WidgetKit.
	reloadMu.Lock()
	elapsed := time.Since(lastReload)
	if elapsed < macWidgetReloadCooldown {
		reloadDataDir = dataDir
		if !reloadPending {
			reloadPending = true
			delay := macWidgetReloadCooldown - elapsed
			time.AfterFunc(delay, func() {
				reloadMu.Lock()
				dir := reloadDataDir
				reloadPending = false
				lastReload = time.Now()
				reloadMu.Unlock()
				runMacWidgetReloadHelper(dir)
			})
		}
		reloadMu.Unlock()
		return
	}
	lastReload = time.Now()
	reloadMu.Unlock()
	runMacWidgetReloadHelper(dataDir)
}

func runMacWidgetReloadHelper(dataDir string) {
	helper := findMacWidgetReloadHelper(dataDir)
	if helper == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, helper).Run()
}

func findMacWidgetReloadHelper(dataDir string) string {
	candidates := []string{}
	if raw, err := os.ReadFile(filepath.Join(dataDir, "desktop-app-path")); err == nil {
		appPath := strings.TrimSpace(string(raw))
		if appPath != "" {
			candidates = append(candidates, filepath.Join(appPath, "Contents", "MacOS", "open-source-life-widget-reload"))
		}
	}
	if strings.TrimSpace(os.Getenv("OSL_WIDGET_CONTAINER_DIR")) == "" {
		candidates = append(candidates, "/Applications/Open Source Life.app/Contents/MacOS/open-source-life-widget-reload")
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates, filepath.Join(home, "Applications", "Open Source Life.app", "Contents", "MacOS", "open-source-life-widget-reload"))
		}
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return path
		}
	}
	return ""
}
