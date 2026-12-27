package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

type eventRecorder struct {
	*httptest.ResponseRecorder
	flushes int
	cancel  context.CancelFunc
}

func (w *eventRecorder) Flush() {
	w.ResponseRecorder.Flush()
	w.flushes++
	if w.flushes == 2 {
		w.cancel()
	}
}

func TestBootstrapEventCursorSkipsHistoryAndRetainsConcurrentChanges(t *testing.T) {
	for _, withHistory := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "with history"}[withHistory], func(t *testing.T) {
			ctx := context.Background()
			store, err := storage.Open(ctx, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			application, err := app.New(ctx, store, "local")
			if err != nil {
				t.Fatal(err)
			}
			mgr, err := auth.New(auth.Config{Mode: "local", DataDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			api := &API{App: application, Auth: mgr}
			create := func(id string) {
				t.Helper()
				_, err := application.Apply(ctx, model.Operation{
					ID: id, DeviceID: "test", Kind: "item.create", ItemID: id,
					SchemaVersion: 1, EditedAt: "2026-11-24T09:00:00Z", Dependencies: []string{},
					Payload: model.Object{"stream_id": "hypotheses", "definition_version": 1, "fields": model.Object{"title": id, "status": "Draft"}, "body": ""},
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if withHistory {
				create("old-item")
			}
			bootstrap := httptest.NewRecorder()
			bootReq := httptest.NewRequest("GET", "/api/v1/bootstrap", nil)
			bootReq.Header.Set("Authorization", "Bearer "+mgr.LocalWidgetToken())
			api.bootstrap(bootstrap, bootReq)
			var boot model.Bootstrap
			if err := json.Unmarshal(bootstrap.Body.Bytes(), &boot); err != nil {
				t.Fatal(err)
			}
			if boot.EventCursor != application.Generation(ctx) {
				t.Fatalf("bootstrap cursor %q does not match current events", boot.EventCursor)
			}

			// This change lands after bootstrap, before the event stream connects.
			create("new-item")
			streamCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			out := &eventRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
			request := httptest.NewRequest("GET", "/api/v1/events?cursor="+boot.EventCursor, nil).WithContext(streamCtx)
			api.events(out, request)
			body := out.Body.String()
			if strings.Count(body, "event: invalidate") != 1 || !strings.Contains(body, `"item_id":"new-item"`) || strings.Contains(body, "old-item") {
				t.Fatalf("stream replayed history or missed concurrent change: %s", body)
			}
		})
	}
}

func TestBootstrapBoundsIncludeNewestFractionalRecord(t *testing.T) {
	ctx := t.Context()
	store, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	application, err := app.New(ctx, store, "local")
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New(auth.Config{Mode: "local", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{App: application, Auth: mgr}
	for id, at := range map[string]string{
		"first": "2026-11-24T09:00:00Z",
		"last":  "2026-11-24T09:00:00.789123Z",
	} {
		_, err := application.Apply(ctx, model.Operation{
			ID: id, DeviceID: "test", Kind: "item.create", ItemID: id, SchemaVersion: 1, EditedAt: at,
			Payload: model.Object{"stream_id": "hypotheses", "definition_version": 1, "fields": model.Object{"title": id, "status": "Draft"}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	response := httptest.NewRecorder()
	bootReq := httptest.NewRequest("GET", "/api/v1/bootstrap", nil)
	bootReq.Header.Set("Authorization", "Bearer "+mgr.LocalWidgetToken())
	api.bootstrap(response, bootReq)
	var boot model.Bootstrap
	if err := json.Unmarshal(response.Body.Bytes(), &boot); err != nil {
		t.Fatal(err)
	}
	if boot.TimelineBounds == nil || boot.TimelineBounds.End != "2026-11-24T09:00:00.789123Z" {
		t.Fatalf("bootstrap lost the last fractional timestamp: %+v", boot.TimelineBounds)
	}
	request := httptest.NewRequest("GET", "/api/v1/timeline?start=2026-11-24T09:00:00.000Z&end=2026-11-24T09:00:00.790Z", nil)
	page, err := api.App.UnifiedQuery(request.Context(), api.Archive, unifiedParams(request), false)
	if err != nil || len(page.Items) != 2 || page.Items[0].ItemID != "last" || page.Items[1].ItemID != "first" {
		t.Fatalf("unexpected recent records %+v, %v", page, err)
	}
}

func TestEventsEmitResetOnVaultCloseOrStaleHigherCursor(t *testing.T) {
	ctx := t.Context()
	store, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	application, err := app.New(ctx, store, "local")
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New(auth.Config{Mode: "local", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{App: application, Auth: mgr}

	// 1. Reconnecting with a cursor from a higher-sequence vault emits reset immediately.
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := &eventRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	req := httptest.NewRequest("GET", "/api/v1/events?cursor=9999", nil).WithContext(streamCtx)
	api.events(out, req)
	if !strings.Contains(out.Body.String(), "event: reset") {
		t.Fatalf("expected event: reset for stale higher cursor, got: %s", out.Body.String())
	}

	// 2. Closing the active App (as on vault switch) emits event: reset and exits cleanly.
	doneOut := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		api.events(doneOut, httptest.NewRequest("GET", "/api/v1/events?cursor=0", nil).WithContext(ctx))
	}()
	// Give handler a moment to enter select, then close the App.
	application.Close()
	<-done
	if !strings.Contains(doneOut.Body.String(), "event: reset") {
		t.Fatalf("expected event: reset on App.Close(), got: %s", doneOut.Body.String())
	}
}
