//go:build darwin && desktop && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdint.h>
#include <stdlib.h>

void *oslCreateStatusBar(uintptr_t handle);
void oslUpdateStatusBar(
	void *ctrl,
	int running,
	int canEdit,
	const char *buttonTitle,
	const char *tooltip,
	const char *dotHex,
	const char *statusText,
	const char *detailText,
	const char *todayText,
	const char *continueTitle
);
void oslDestroyStatusBar(void *ctrl);
*/
import "C"

import (
	"context"
	"runtime/cgo"
	"sync"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	statusActionStart     = 1
	statusActionContinue  = 2
	statusActionStop      = 3
	statusActionOpenTimer = 4
	statusActionOpenApp   = 5
	statusActionQuit      = 6
)

type statusBarController struct {
	ctx        context.Context
	cancel     context.CancelFunc
	client     *timerAPIClient
	openWindow func()
	openTimer  func()
	quitApp    func()

	handle    cgo.Handle
	ctrl      unsafe.Pointer
	closeOnce sync.Once

	mu         sync.Mutex
	state      timerState
	closed     bool
	refreshCh  chan struct{}
	cadenceCh  chan struct{}
	actionBusy bool
}

func startStatusBar(dataDir, serviceOrigin string, openWindow, openTimer, quitApp func()) *statusBarController {
	if serviceOrigin == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	client := newTimerAPIClient(serviceOrigin, dataDir)

	s := &statusBarController{
		ctx:        ctx,
		cancel:     cancel,
		client:     client,
		openWindow: openWindow,
		openTimer:  openTimer,
		quitApp:    quitApp,
		refreshCh:  make(chan struct{}, 1),
		cadenceCh:  make(chan struct{}, 1),
	}

	if cached, deviceID, ok := loadCachedWidgetState(dataDir, time.Now()); ok {
		s.state = cached
		client.setDeviceID(deviceID)
	}

	s.handle = cgo.NewHandle(s)
	application.InvokeSync(func() {
		s.ctrl = C.oslCreateStatusBar(C.uintptr_t(s.handle))
	})

	s.renderNow()
	go s.tickLoop()
	go s.refreshLoop()
	go s.watchLoop()
	return s
}

func (s *statusBarController) RefreshNow() {
	if s == nil {
		return
	}
	select {
	case s.refreshCh <- struct{}{}:
	default:
	}
}

func (s *statusBarController) SyncAndRefresh() {
	if s == nil {
		return
	}
	s.RefreshNow()
	go func() {
		reqCtx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		defer cancel()
		_ = s.client.SyncMesh(reqCtx)
		s.RefreshNow()
	}()
}

func (s *statusBarController) signalCadence() {
	select {
	case s.cadenceCh <- struct{}{}:
	default:
	}
}

func (s *statusBarController) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.cancel()
		s.mu.Lock()
		s.closed = true
		ctrl := s.ctrl
		s.ctrl = nil
		handle := s.handle
		s.handle = 0
		s.mu.Unlock()

		if ctrl != nil {
			C.oslDestroyStatusBar(ctrl)
		} else if handle != 0 {
			handle.Delete()
		}
	})
}

func (s *statusBarController) renderNow() {
	s.mu.Lock()
	if s.closed || s.ctrl == nil {
		s.mu.Unlock()
		return
	}
	ctrl := s.ctrl
	state := s.state
	s.mu.Unlock()

	view := buildStatusBarView(state, time.Now(), s.client.canEdit())
	cButtonTitle := C.CString(view.ButtonTitle)
	cTooltip := C.CString(view.Tooltip)
	cDotColor := C.CString(view.DotColor)
	cStatusText := C.CString(view.StatusText)
	cDetailText := C.CString(view.DetailText)
	cTodayText := C.CString(view.TodayText)
	cContinueTitle := C.CString(view.ContinueTitle)
	defer func() {
		C.free(unsafe.Pointer(cButtonTitle))
		C.free(unsafe.Pointer(cTooltip))
		C.free(unsafe.Pointer(cDotColor))
		C.free(unsafe.Pointer(cStatusText))
		C.free(unsafe.Pointer(cDetailText))
		C.free(unsafe.Pointer(cTodayText))
		C.free(unsafe.Pointer(cContinueTitle))
	}()

	running := C.int(0)
	if view.Running {
		running = 1
	}
	canEdit := C.int(0)
	if view.CanEdit {
		canEdit = 1
	}
	C.oslUpdateStatusBar(
		ctrl,
		running,
		canEdit,
		cButtonTitle,
		cTooltip,
		cDotColor,
		cStatusText,
		cDetailText,
		cTodayText,
		cContinueTitle,
	)
}

func (s *statusBarController) setState(next timerState) {
	s.mu.Lock()
	prevRunning := s.state.Running != nil
	s.state = next
	nextRunning := next.Running != nil
	s.mu.Unlock()

	s.renderNow()
	if prevRunning != nextRunning {
		s.signalCadence()
	}
}

func (s *statusBarController) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Running != nil
}

func (s *statusBarController) tickLoop() {
	intervalFor := func(running bool) time.Duration {
		if running {
			return time.Second
		}
		return time.Minute
	}
	timer := time.NewTimer(intervalFor(s.isRunning()))
	defer timer.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
			s.renderNow()
			timer.Reset(intervalFor(s.isRunning()))
		case <-s.cadenceCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(intervalFor(s.isRunning()))
		}
	}
}

func (s *statusBarController) refreshLoop() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.refreshCh:
			reqCtx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			state, err := s.client.FetchState(reqCtx, time.Now())
			cancel()
			if err == nil {
				s.setState(state)
			}
		}
	}
}

func (s *statusBarController) watchLoop() {
	backoff := time.Second
	var cursor string

	for {
		if s.ctx.Err() != nil {
			return
		}
		if cursor == "" {
			bootCtx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			if c, err := s.client.Bootstrap(bootCtx); err == nil {
				cursor = c
			}
			cancel()
		}
		s.RefreshNow()

		nextCursor, err := s.client.WatchEvents(s.ctx, cursor, s.RefreshNow)
		if err == nil {
			cursor = nextCursor
		} else if nextCursor != "" {
			cursor = nextCursor
		}
		if s.ctx.Err() != nil {
			return
		}
		if err == nil {
			backoff = time.Second
			if cursor == "" {
				// Immediate re-bootstrap & reconnect on vault switch reset.
				continue
			}
		}
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 15*time.Second {
			backoff *= 2
			if backoff > 15*time.Second {
				backoff = 15 * time.Second
			}
		}
	}
}

func (s *statusBarController) handleAction(action int) {
	switch action {
	case statusActionStart:
		go s.runStart(false)
	case statusActionContinue:
		go s.runStart(true)
	case statusActionStop:
		go s.runStop()
	case statusActionOpenTimer:
		if s.openTimer != nil {
			s.openTimer()
		}
	case statusActionOpenApp:
		if s.openWindow != nil {
			s.openWindow()
		}
	case statusActionQuit:
		if s.quitApp != nil {
			s.quitApp()
		}
	}
}

func (s *statusBarController) runStart(continueLast bool) {
	s.mu.Lock()
	if s.actionBusy || s.closed {
		s.mu.Unlock()
		return
	}
	s.actionBusy = true
	prev := s.state
	var seed *timerEntry
	if continueLast && prev.Latest != nil {
		copyEntry := *prev.Latest
		seed = &copyEntry
	}
	now := time.Now()
	optimistic := timerEntry{
		ID:      "pending",
		StartAt: now,
	}
	if seed != nil {
		optimistic.Title = seed.Title
		optimistic.Project = seed.Project
		optimistic.ProjectColor = seed.ProjectColor
	}
	next := prev
	next.Running = &optimistic
	next.DayKey = localDayKey(now)
	s.state = next
	s.mu.Unlock()

	s.renderNow()
	s.signalCadence()

	defer func() {
		s.mu.Lock()
		s.actionBusy = false
		s.mu.Unlock()
	}()

	reqCtx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
	defer cancel()
	if fresh, err := s.client.StartTimer(reqCtx, seed, now); err == nil {
		s.setState(fresh)
	} else {
		s.RefreshNow()
	}
}

func (s *statusBarController) runStop() {
	s.mu.Lock()
	if s.actionBusy || s.closed {
		s.mu.Unlock()
		return
	}
	s.actionBusy = true
	prev := s.state
	now := time.Now()
	next := timerState{
		Running:               nil,
		Latest:                prev.Latest,
		TodayCompletedSeconds: prev.todayTotalSeconds(now),
		DayKey:                localDayKey(now),
	}
	if prev.Running != nil && prev.Running.displayLabel() != "" {
		ended := *prev.Running
		t := now
		ended.EndAt = &t
		next.Latest = &ended
	}
	s.state = next
	s.mu.Unlock()

	s.renderNow()
	s.signalCadence()

	defer func() {
		s.mu.Lock()
		s.actionBusy = false
		s.mu.Unlock()
	}()

	reqCtx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
	defer cancel()
	if fresh, err := s.client.StopTimer(reqCtx, now); err == nil {
		s.setState(fresh)
	} else {
		s.RefreshNow()
	}
}

//export oslStatusBarAction
func oslStatusBarAction(handle C.uintptr_t, action C.int) {
	if handle == 0 {
		return
	}
	s, ok := cgo.Handle(handle).Value().(*statusBarController)
	if !ok || s == nil {
		return
	}
	s.handleAction(int(action))
}

//export oslStatusBarDestroyed
func oslStatusBarDestroyed(handle C.uintptr_t) {
	if handle != 0 {
		cgo.Handle(handle).Delete()
	}
}
