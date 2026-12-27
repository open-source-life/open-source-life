package app

import (
	"context"
	"sync"

	"github.com/open-source-life/open-source-life/internal/model"
)

// Subscribe registers a non-blocking notification channel that receives a signal
// whenever a committed write adds an event to this App instance.
func (a *App) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	a.notifyMu.Lock()
	if a.watchers == nil {
		a.watchers = map[chan struct{}]struct{}{}
	}
	a.watchers[ch] = struct{}{}
	a.notifyMu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			a.notifyMu.Lock()
			delete(a.watchers, ch)
			a.notifyMu.Unlock()
		})
	}
	return ch, unsubscribe
}

// Done returns a channel closed when this App instance is shut down (e.g. vault switch or server stop).
func (a *App) Done() <-chan struct{} {
	a.notifyMu.Lock()
	if a.closed == nil {
		a.closed = make(chan struct{})
	}
	ch := a.closed
	a.notifyMu.Unlock()
	return ch
}

// Close signals all active subscribers/SSE listeners to disconnect.
func (a *App) Close() {
	a.closedOnce.Do(func() {
		a.notifyMu.Lock()
		if a.closed == nil {
			a.closed = make(chan struct{})
		}
		close(a.closed)
		a.notifyMu.Unlock()
	})
}

// Notify wakes all active subscribers after a committed event write.
func (a *App) Notify() {
	a.notifyMu.Lock()
	for ch := range a.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	a.notifyMu.Unlock()
}

// NotifyWikiChanged records a lightweight invalidation event and wakes SSE listeners.
func (a *App) NotifyWikiChanged(ctx context.Context, relPath string) {
	if a == nil || a.Store == nil {
		return
	}
	a.mu.Lock()
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err == nil {
		_ = saveEvent(ctx, tx, model.Event{
			ID:        "wiki:" + ID(),
			ItemID:    "wiki:" + relPath,
			Revision:  Now(),
			Kind:      "source.changed",
			EventTime: Now(),
		})
		_ = tx.Commit()
	}
	a.mu.Unlock()
	a.Notify()
}
