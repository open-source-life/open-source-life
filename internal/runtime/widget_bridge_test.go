package runtime_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/journal"
	"github.com/open-source-life/open-source-life/internal/model"
	runtime "github.com/open-source-life/open-source-life/internal/runtime"
)

func readWidgetSnapshot(t *testing.T, path string) runtime.WidgetSnapshot {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var snap runtime.WidgetSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return snap
}

func waitForWidgetSnapshot(t *testing.T, path string, match func(runtime.WidgetSnapshot) bool) runtime.WidgetSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last runtime.WidgetSnapshot
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(path); err == nil {
			var snap runtime.WidgetSnapshot
			if json.Unmarshal(raw, &snap) == nil {
				last = snap
				if match(snap) {
					return snap
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for widget snapshot condition; last=%+v", last)
	return last
}

func TestWidgetBridgeRealTimeStopwatchAndHypothesis(t *testing.T) {
	containerDir := t.TempDir()
	t.Setenv("OSL_WIDGET_CONTAINER_DIR", containerDir)

	dir := filepath.Join(t.TempDir(), "data")
	s, err := runtime.Start(context.Background(), runtime.Config{
		Mode:    "local",
		DataDir: dir,
		Listen:  "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Close(ctx)
	})

	statePath := filepath.Join(dir, "widget-state.json")
	snap := readWidgetSnapshot(t, statePath)

	if snap.ServiceURL != s.URL {
		t.Fatalf("service_url got %q want %q", snap.ServiceURL, s.URL)
	}
	if snap.WidgetToken == "" {
		t.Fatal("expected non-empty widget_token in local mode")
	}
	if snap.Hypothesis != nil {
		t.Fatalf("expected nil hypothesis on fresh empty node, got %+v", snap.Hypothesis)
	}

	// Create a weekly hypothesis and verify the widget snapshot updates in real time.
	client := &http.Client{Timeout: 5 * time.Second}
	cfg := journal.SiteConfig{
		Site:     "https://open-source-life.com/",
		Author:   "Researcher",
		Days:     []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		TimeZone: "UTC",
		Measures: map[string]journal.Measure{
			"focus_time": {Name: "Focus time", Unit: "s", Summary: "sum", Chart: "bar"},
		},
	}
	if _, err := s.App.Store.DB.ExecContext(context.Background(), "INSERT INTO preferences(key,json) VALUES(?,?)",
		"journal", app.JSON(model.Object{"revision": "pref-1", "value": cfg})); err != nil {
		t.Fatal(err)
	}
	f := func(v float64) *float64 { return &v }
	goal := 3600.0
	def, err := s.App.Definition(context.Background(), "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	weekItem, err := journal.WeekToItem("2026-w51", journal.Week{
		Title:      "Weekly Focus Protocol",
		Hypothesis: "Single-tasking raises daily focus time.",
		Method:     "Work in uninterrupted blocks.",
		Metrics: []journal.Metric{{
			Key:         "focus_time",
			DailyTarget: &journal.DailyTarget{Series: []float64{goal, goal, goal, goal, goal, goal, 0}},
			Values:      []*float64{f(4200), nil, nil, nil, nil, nil, nil},
		}},
	}, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	weekItem.Fields["status"] = "Draft"
	hypOp := map[string]any{
		"id":             "op-widget-hyp-1",
		"device_id":      "macos-widget-test",
		"kind":           "item.create",
		"item_id":        weekItem.ID,
		"base_revision":  "",
		"schema_version": 1,
		"edited_at":      time.Now().UTC().Format(time.RFC3339Nano),
		"dependencies":   []any{},
		"payload": map[string]any{
			"stream_id":          "hypotheses",
			"definition_version": 1,
			"fields":             weekItem.Fields,
			"body":               weekItem.Body,
		},
	}
	res, raw := request(t, client, "POST", s.URL+"/api/v1/operations", hypOp, map[string]string{
		"Authorization": "Bearer " + snap.WidgetToken,
	})
	status(t, res, raw, 200)

	hypSnap := waitForWidgetSnapshot(t, statePath, func(ws runtime.WidgetSnapshot) bool {
		return ws.Hypothesis != nil && ws.Hypothesis.WeekID == "2026-w51"
	})
	if hypSnap.Hypothesis.PrimaryMetric == nil || hypSnap.Hypothesis.PrimaryMetric.GoalDays != 6 {
		t.Fatalf("unexpected primary metric: %+v", hypSnap.Hypothesis.PrimaryMetric)
	}
	if hypSnap.Hypothesis.PrimaryMetric.DaysMet == nil || *hypSnap.Hypothesis.PrimaryMetric.DaysMet != 1 {
		t.Fatalf("days_met got %v want 1", hypSnap.Hypothesis.PrimaryMetric.DaysMet)
	}

	// Start a stopwatch using the widget bearer token (mirrors macOS AppIntent).
	startAt := time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339Nano)
	createOp := map[string]any{
		"id":             "op-widget-start-1",
		"device_id":      "macos-widget-test",
		"kind":           "item.create",
		"item_id":        "time_entries:widget-test-1",
		"base_revision":  "",
		"schema_version": 1,
		"edited_at":      startAt,
		"dependencies":   []any{},
		"payload": map[string]any{
			"stream_id":          "time_entries",
			"definition_version": 1,
			"fields": map[string]any{
				"title":         "Deep study",
				"project":       "Study",
				"project_color": "#0056d2",
				"start_time":    startAt,
				"end_time":      nil,
			},
			"body": "",
		},
	}
	res, raw = request(t, client, "POST", s.URL+"/api/v1/operations", createOp, map[string]string{
		"Authorization": "Bearer " + snap.WidgetToken,
	})
	status(t, res, raw, 200)

	runningSnap := waitForWidgetSnapshot(t, statePath, func(ws runtime.WidgetSnapshot) bool {
		return ws.Stopwatch.Running != nil && ws.Stopwatch.Running.ID == "time_entries:widget-test-1"
	})
	if runningSnap.Stopwatch.Running.Title != "Deep study" || runningSnap.Stopwatch.Running.Project != "Study" {
		t.Fatalf("unexpected running timer: %+v", runningSnap.Stopwatch.Running)
	}

	// Stop the stopwatch using the widget bearer token.
	stopAt := time.Now().UTC().Format(time.RFC3339Nano)
	stopOp := map[string]any{
		"id":             "op-widget-stop-1",
		"device_id":      "macos-widget-test",
		"kind":           "item.update",
		"item_id":        runningSnap.Stopwatch.Running.ID,
		"base_revision":  runningSnap.Stopwatch.Running.Revision,
		"schema_version": 1,
		"edited_at":      stopAt,
		"dependencies":   []any{},
		"payload": map[string]any{
			"fields": map[string]any{
				"end_time": stopAt,
			},
		},
	}
	res, raw = request(t, client, "POST", s.URL+"/api/v1/operations", stopOp, map[string]string{
		"Authorization": "Bearer " + snap.WidgetToken,
	})
	status(t, res, raw, 200)

	stoppedSnap := waitForWidgetSnapshot(t, statePath, func(ws runtime.WidgetSnapshot) bool {
		return ws.Stopwatch.Running == nil && ws.Stopwatch.Latest != nil && ws.Stopwatch.Latest.ID == "time_entries:widget-test-1"
	})
	if stoppedSnap.Stopwatch.TodayCompletedSeconds < 250 {
		t.Fatalf("expected today_completed_seconds >= 250, got %d", stoppedSnap.Stopwatch.TodayCompletedSeconds)
	}
}
