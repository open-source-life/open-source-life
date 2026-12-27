package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"

	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
)

func TestFormatHelpers(t *testing.T) {
	if got := formatTimerClock(0); got != "0:00:00" {
		t.Fatalf("formatTimerClock(0) = %q, want 0:00:00", got)
	}
	if got := formatTimerClock(3725 * time.Second); got != "1:02:05" {
		t.Fatalf("formatTimerClock(3725s) = %q, want 1:02:05", got)
	}
	if got := formatTimerClock(-5 * time.Second); got != "0:00:00" {
		t.Fatalf("formatTimerClock(-5s) = %q, want 0:00:00", got)
	}

	cases := []struct {
		sec  int64
		want string
	}{
		{0, "0m"},
		{45, "45s"},
		{60, "1m"},
		{3600, "1h"},
		{8100, "2h 15m"},
	}
	for _, tc := range cases {
		if got := formatCompactDuration(tc.sec); got != tc.want {
			t.Fatalf("formatCompactDuration(%d) = %q, want %q", tc.sec, got, tc.want)
		}
	}

	if got := truncateRunes("Deep study session on distributed systems", 15); got != "Deep study ses…" {
		t.Fatalf("truncateRunes = %q", got)
	}
	if got := truncateRunes("Short", 15); got != "Short" {
		t.Fatalf("truncateRunes short = %q", got)
	}
}

func TestSummarizeTimeEntriesAndBuildStatusBarView(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.Local)
	startRunning := now.Add(-15*time.Minute - 7*time.Second)
	startDone := now.Add(-2 * time.Hour)
	endDone := now.Add(-1 * time.Hour)

	items := []model.Item{
		{
			ID:       "time_entries:run",
			StreamID: timeStreamID,
			Revision: "r1",
			Fields: map[string]any{
				"title":         "Deep study",
				"project":       "Study",
				"project_color": "#0056d2",
				"start_time":    startRunning.UTC().Format(time.RFC3339Nano),
				"end_time":      nil,
			},
		},
		{
			ID:       "time_entries:done",
			StreamID: timeStreamID,
			Revision: "r2",
			Fields: map[string]any{
				"title":         "Morning review",
				"project":       "Planning",
				"project_color": "#036c4a",
				"start_time":    startDone.UTC().Format(time.RFC3339Nano),
				"end_time":      endDone.UTC().Format(time.RFC3339Nano),
			},
		},
		{
			ID:       "time_entries:deleted",
			StreamID: timeStreamID,
			Deleted:  true,
			Fields: map[string]any{
				"title":      "Deleted",
				"start_time": now.Add(-10 * time.Minute).UTC().Format(time.RFC3339Nano),
			},
		},
	}

	state := summarizeTimeEntries(items, now)
	if state.Running == nil || state.Running.ID != "time_entries:run" {
		t.Fatalf("expected running entry time_entries:run, got %+v", state.Running)
	}
	if state.Latest == nil || state.Latest.ID != "time_entries:done" {
		t.Fatalf("expected latest entry time_entries:done, got %+v", state.Latest)
	}
	if state.TodayCompletedSeconds != 3600 {
		t.Fatalf("TodayCompletedSeconds = %d, want 3600", state.TodayCompletedSeconds)
	}

	view := buildStatusBarView(state, now, true)
	if !view.Running {
		t.Fatalf("expected Running=true")
	}
	if view.ButtonTitle != "0:15:07 · Deep study" {
		t.Fatalf("ButtonTitle = %q, want %q", view.ButtonTitle, "0:15:07 · Deep study")
	}
	if view.DotColor != "#0056d2" {
		t.Fatalf("DotColor = %q, want #0056d2", view.DotColor)
	}
	if view.StatusText != "Running · 0:15:07" {
		t.Fatalf("StatusText = %q", view.StatusText)
	}
	if view.TodayText != "Today: 1h 15m" {
		t.Fatalf("TodayText = %q, want Today: 1h 15m", view.TodayText)
	}

	// Running state with no title or project
	untitledRunning := *state.Running
	untitledRunning.Title = ""
	untitledRunning.Project = ""
	untitledState := state
	untitledState.Running = &untitledRunning
	untitledView := buildStatusBarView(untitledState, now, true)
	if untitledView.ButtonTitle != "0:15:07 · Untitled timer" {
		t.Fatalf("untitled running ButtonTitle = %q, want %q", untitledView.ButtonTitle, "0:15:07 · Untitled timer")
	}

	// Idle state with today total
	state.Running = nil
	idleView := buildStatusBarView(state, now, true)
	if idleView.Running {
		t.Fatalf("expected Running=false")
	}
	if idleView.ButtonTitle != "No timer · Today 1h" {
		t.Fatalf("idle ButtonTitle = %q, want %q", idleView.ButtonTitle, "No timer · Today 1h")
	}
	if idleView.StatusText != "Stopwatch · Idle" {
		t.Fatalf("idle StatusText = %q", idleView.StatusText)
	}
	if idleView.ContinueTitle != "Continue “Morning review · Planning”" {
		t.Fatalf("idle ContinueTitle = %q", idleView.ContinueTitle)
	}
	if idleView.TodayText != "Today: 1h" {
		t.Fatalf("idle TodayText = %q", idleView.TodayText)
	}

	// Idle state with no today total
	state.TodayCompletedSeconds = 0
	emptyIdleView := buildStatusBarView(state, now, true)
	if emptyIdleView.ButtonTitle != "No timer running" {
		t.Fatalf("empty idle ButtonTitle = %q, want %q", emptyIdleView.ButtonTitle, "No timer running")
	}
}

func TestReadSSEInvalidations(t *testing.T) {
	stream := strings.Join([]string{
		": connected",
		"",
		"id: 10",
		"event: invalidate",
		`data: {"stream_id":"notes","kind":"item.create"}`,
		"",
		"id: 11",
		"event: invalidate",
		`data: {"stream_id":"time_entries","kind":"item.update"}`,
		"",
		": heartbeat",
		"",
	}, "\n")

	var hits int
	cursor, err := readSSEInvalidations(strings.NewReader(stream), "9", func() {
		hits++
	})
	if err != nil {
		t.Fatalf("readSSEInvalidations error: %v", err)
	}
	if cursor != "11" {
		t.Fatalf("cursor = %q, want 11", cursor)
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}

	resetStream := strings.Join([]string{
		": connected",
		"",
		"event: reset",
		"data: {}",
		"",
	}, "\n")
	var resetHits int
	resetCursor, err := readSSEInvalidations(strings.NewReader(resetStream), "500", func() {
		resetHits++
	})
	if err != nil {
		t.Fatalf("readSSEInvalidations reset error: %v", err)
	}
	if resetCursor != "" {
		t.Fatalf("resetCursor = %q, want empty", resetCursor)
	}
	if resetHits != 1 {
		t.Fatalf("resetHits = %d, want 1", resetHits)
	}
}

func TestTimerAPIClientStartStopAndSSE(t *testing.T) {
	tmp := t.TempDir()
	priv := filepath.Join(tmp, "private")
	if err := os.MkdirAll(priv, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(priv, "widget-token"), []byte("secret-token\n"), 0600); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bootstrap":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_id":    "dev-1",
				"event_cursor": "42",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/timer/start":
			var cmd map[string]any
			if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
				t.Error(err)
			}
			cmd["id"] = "timer"
			cmd["revision"] = "rev"
			_ = json.NewEncoder(w).Encode(map[string]any{"running": cmd})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/timer/stop":
			_ = json.NewEncoder(w).Encode(map[string]any{"latest": map[string]string{"id": "timer", "title": "Focus", "start_time": time.Now().Format(time.RFC3339Nano)}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := newTimerAPIClient(srv.URL, tmp)
	ctx := context.Background()

	cursor, err := client.Bootstrap(ctx)
	if err != nil {
		t.Fatalf("Bootstrap error: %v", err)
	}
	if cursor != "42" {
		t.Fatalf("cursor = %q, want 42", cursor)
	}
	if got := client.getDeviceID(); got != "dev-1" {
		t.Fatalf("deviceID = %q, want dev-1", got)
	}

	now := time.Now()
	started, err := client.StartTimer(ctx, &timerEntry{Title: "Focus", Project: "Work", ProjectColor: "#0056d2"}, now)
	if err != nil {
		t.Fatalf("StartTimer error: %v", err)
	}
	if started.Running == nil || started.Running.Title != "Focus" || started.Running.Project != "Work" {
		t.Fatalf("unexpected started state: %+v", started.Running)
	}

	stopped, err := client.StopTimer(ctx, now.Add(30*time.Second))
	if err != nil {
		t.Fatalf("StopTimer error: %v", err)
	}
	if stopped.Running != nil {
		t.Fatalf("expected nil Running after stop, got %+v", stopped.Running)
	}
	if stopped.Latest == nil || stopped.Latest.Title != "Focus" {
		t.Fatalf("expected Latest Focus after stop, got %+v", stopped.Latest)
	}
}
