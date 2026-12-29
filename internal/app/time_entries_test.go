package app

import (
	"context"
	"github.com/open-source-life/open-source-life/internal/model"
	"testing"
	"time"
)

func TestTimeEntriesLifecycleValidationTimelineAndSearch(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()

	// Subscribe to commit notifications before writing.
	updates, unsub := a.Subscribe()
	defer unsub()

	// Create a running timer with a non-UTC offset; start_time must normalize to UTC.
	created := applyOK(t, a, command("item.create", "timer-1", "", model.Object{
		"stream_id":          "time_entries",
		"definition_version": 1,
		"fields": model.Object{
			"title":         "Deep work on sync",
			"start_time":    "2026-12-27T12:00:00+03:00",
			"end_time":      nil,
			"project":       "open-source-life",
			"project_color": "#0b57d0",
		},
		"body": "Focusing on realtime sync",
	}))
	if created.Item == nil {
		t.Fatal("missing created time entry")
	}
	if created.Item.Fields["start_time"] != "2026-12-27T09:00:00Z" {
		t.Fatalf("expected UTC normalized start_time, got %v", created.Item.Fields["start_time"])
	}
	select {
	case <-updates:
	case <-time.After(time.Second):
		t.Fatal("expected Notify signal after commit")
	}

	// Reject end_time before start_time.
	_, err := a.Apply(ctx, command("item.update", "timer-1", created.Revision, model.Object{
		"fields": model.Object{
			"end_time": "2026-12-27T08:30:00Z",
		},
	}))
	requireCode(t, err, "invalid_range")

	// Stop the timer validly.
	stopped := applyOK(t, a, command("item.update", "timer-1", created.Revision, model.Object{
		"fields": model.Object{
			"end_time": "2026-12-27T13:30:00+03:00",
		},
	}))
	if stopped.Item.Fields["end_time"] != "2026-12-27T10:30:00Z" {
		t.Fatalf("expected UTC normalized end_time, got %v", stopped.Item.Fields["end_time"])
	}

	// Create an older entry later; Items() must sort by start_time DESC, not updated_at!
	older := applyOK(t, a, command("item.create", "timer-older", "", model.Object{
		"stream_id":          "time_entries",
		"definition_version": 1,
		"fields": model.Object{
			"title":      "",
			"start_time": "2025-05-01T08:00:00Z",
			"end_time":   "2025-05-01T08:45:00Z",
			"project":    "Health",
		},
	}))
	if older.Item == nil {
		t.Fatal("expected empty-title time entry to succeed")
	}

	list, err := a.Items(ctx, Query{StreamID: "time_entries"})
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("unexpected time entries list: %+v %v", list, err)
	}
	if list.Items[0].ID != "timer-1" || list.Items[1].ID != "timer-older" {
		t.Fatalf("expected start_time DESC order, got %s then %s", list.Items[0].ID, list.Items[1].ID)
	}

	// Timeline must show each time entry once at start_time with EndTime set, not duplicated per edit.
	tl, err := a.Timeline(ctx, Query{Streams: []string{"time_entries"}})
	if err != nil || len(tl.Items) != 2 {
		t.Fatalf("expected 2 timeline records, got %+v %v", tl, err)
	}
	if tl.Items[0].ItemID != "timer-1" || tl.Items[0].EventTime == nil || *tl.Items[0].EventTime != "2026-12-27T09:00:00Z" || tl.Items[0].EndTime == nil || *tl.Items[0].EndTime != "2026-12-27T10:30:00Z" {
		t.Fatalf("unexpected timeline record bounds: %+v", tl.Items[0])
	}
	if tl.Items[0].Payload["project"] != "open-source-life" || tl.Items[0].Payload["status"] != "tracked" {
		t.Fatalf("missing time entry timeline metadata: %+v", tl.Items[0].Payload)
	}

	// Search must find by project/description and report start_time as EventTime.
	found, err := a.SearchRecords(ctx, Query{Search: "open-source-life", Streams: []string{"time_entries"}})
	if err != nil || len(found.Items) != 1 || found.Items[0].ItemID != "timer-1" || *found.Items[0].EventTime != "2026-12-27T09:00:00Z" {
		t.Fatalf("unexpected search results: %+v %v", found, err)
	}

	// TimelineBounds must include time entry start_time on both edges.
	minT, maxT, ok := a.TimelineBounds(ctx)
	if !ok || minT.Format("2006-01-02") != "2025-05-01" || maxT.Format("2006-01-02") != "2026-12-27" {
		t.Fatalf("unexpected bounds: %v to %v (ok=%v)", minT, maxT, ok)
	}

	// Deleting removes it from Timeline.
	applyOK(t, a, command("item.delete", "timer-1", stopped.Revision, model.Object{"confirmed": true}))
	tl, err = a.Timeline(ctx, Query{Streams: []string{"time_entries"}})
	if err != nil || len(tl.Items) != 1 || tl.Items[0].ItemID != "timer-older" {
		t.Fatalf("deleted time entry remained in timeline: %+v %v", tl, err)
	}
}

func TestTimerCommandRollbackAndHistory(t *testing.T) {
	a, _ := testApp(t, "local")
	now := time.Now()
	ctx := context.Background()
	for i := 0; i < 32; i++ {
		_, err := a.ChangeTimer(ctx, true, TimerCommand{Title: "Focus"}, now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
	}
	sw, err := a.TimerState(ctx, now)
	if err != nil || sw.Running == nil || len(sw.Recent) != 1 {
		t.Fatalf("%+v %v", sw, err)
	}
	if _, err = a.ChangeTimer(ctx, true, TimerCommand{ID: sw.Running.ID}, now); err == nil {
		t.Fatal("expected conflicting start")
	}
	after, err := a.TimerState(ctx, now)
	if err != nil || after.Running == nil || after.Running.Revision != sw.Running.Revision {
		t.Fatalf("stop was not rolled back: %+v %v", after, err)
	}

	// Starting a new timer with an earlier start_time cleanly stops the running timer at that same timestamp.
	handoffAt := now.Add(25 * time.Minute)
	switched, err := a.ChangeTimer(ctx, true, TimerCommand{
		Title:     "Review",
		StartTime: handoffAt.UTC().Format(time.RFC3339Nano),
	}, now.Add(35*time.Minute))
	if err != nil {
		t.Fatalf("switch with earlier start_time: %v", err)
	}
	if switched.Running == nil || switched.Running.Title != "Review" {
		t.Fatalf("expected Review running, got %+v", switched.Running)
	}
	if switched.Running.StartTime != handoffAt.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("expected Review start_time %s, got %s", handoffAt.UTC().Format(time.RFC3339Nano), switched.Running.StartTime)
	}
	// Previous timer started at now+31m (> handoffAt), so its end_time is clamped to its own start_time.
	for _, it := range switched.Items {
		if it.ID == after.Running.ID {
			if it.Fields["end_time"] != after.Running.StartTime {
				t.Fatalf("expected clamped end_time %s, got %v", after.Running.StartTime, it.Fields["end_time"])
			}
		}
	}
	// Now switch from Review (started at +25m) to Walk at +30m (now is +35m): Review ends at +30m cleanly.
	walkAt := now.Add(30 * time.Minute)
	switched2, err := a.ChangeTimer(ctx, true, TimerCommand{
		Title:     "Walk",
		StartTime: walkAt.UTC().Format(time.RFC3339Nano),
	}, now.Add(35*time.Minute))
	if err != nil {
		t.Fatalf("switch Review -> Walk: %v", err)
	}
	for _, it := range switched2.Items {
		if it.ID == switched.Running.ID {
			if it.Fields["end_time"] != walkAt.UTC().Format(time.RFC3339Nano) {
				t.Fatalf("expected Review end_time %s, got %v", walkAt.UTC().Format(time.RFC3339Nano), it.Fields["end_time"])
			}
		}
	}
}
