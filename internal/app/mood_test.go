package app

import (
	"context"
	"testing"

	"github.com/open-source-life/open-source-life/internal/model"
)

func TestMoodSnapshotCreateOrderAndTimeline(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()

	def, err := a.Definition(ctx, "mood", 0, "")
	if err != nil {
		t.Fatalf("mood definition missing: %v", err)
	}
	if def.Origin != "authored" || def.Display.Renderer != "metric" {
		t.Fatalf("unexpected mood definition: %+v", def)
	}

	// Create Gloria Willcox outer-ring feeling -> core, secondary, ring, valence, arousal, title auto-populated.
	res1 := applyOK(t, a, command("item.create", "mood-1", "", model.Object{
		"stream_id":          "mood",
		"definition_version": 1,
		"fields": model.Object{
			"emotion":     "relaxed",
			"recorded_at": "2026-12-27T09:30:00+03:00",
		},
		"body": "Calm morning walk.",
	}))
	if res1.Item == nil {
		t.Fatal("expected created mood item")
	}
	if res1.Item.Fields["title"] != "Relaxed" || res1.Item.Fields["core"] != "peaceful" || res1.Item.Fields["secondary"] != "content" {
		t.Fatalf("unexpected derived fields: %+v", res1.Item.Fields)
	}
	if res1.Item.Fields["ring"] != 3 && res1.Item.Fields["ring"] != float64(3) {
		t.Fatalf("ring = %v, want 3", res1.Item.Fields["ring"])
	}
	if res1.Item.Fields["recorded_at"] != "2026-12-27T06:30:00Z" {
		t.Fatalf("normalized recorded_at = %v, want UTC RFC3339", res1.Item.Fields["recorded_at"])
	}
	if res1.Item.Body != "Calm morning walk." {
		t.Fatalf("body = %q, want Calm morning walk.", res1.Item.Body)
	}

	// Create multi-feeling snapshot without optional note text.
	res2 := applyOK(t, a, command("item.create", "mood-2", "", model.Object{
		"stream_id":          "mood",
		"definition_version": 1,
		"fields": model.Object{
			"emotion":     "confident",
			"emotions":    []string{"confident", "thankful"},
			"title":       "Confident + Thankful",
			"recorded_at": "2026-12-27T11:00:00Z",
		},
	}))
	if res2.Item == nil || res2.Item.Fields["core"] != "powerful" || res2.Item.Body != "" {
		t.Fatalf("unexpected second mood item: %+v", res2.Item)
	}

	// Out-of-range ring is rejected by schema.
	if _, err := a.Apply(ctx, command("item.create", "mood-bad", "", model.Object{
		"stream_id":          "mood",
		"definition_version": 1,
		"fields":             model.Object{"emotion": "joyful", "ring": 5},
	})); err == nil {
		t.Fatal("expected ring 5 to fail schema validation")
	}

	// Items are ordered newest recorded_at first.
	list, err := a.Items(ctx, Query{StreamID: "mood", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 2 || list.Items[0].ID != "mood-2" || list.Items[1].ID != "mood-1" {
		t.Fatalf("unexpected mood item ordering: %+v", list.Items)
	}

	// Timeline includes both mood snapshots at their recorded_at timestamps with numeric payload.value & Willcox metadata.
	tl, err := a.Timeline(ctx, Query{
		Start:   "2026-12-27T00:00:00Z",
		End:     "2026-12-28T00:00:00Z",
		Streams: []string{"mood"},
		Limit:   10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Items) != 2 {
		t.Fatalf("timeline mood count = %d, want 2", len(tl.Items))
	}
	if tl.Items[0].ID != "item:mood-2" || tl.Items[0].Payload["emotion"] != "confident" || tl.Items[0].Payload["core"] != "powerful" {
		t.Fatalf("unexpected first timeline mood record: %+v", tl.Items[0])
	}
	if tl.Items[1].EventTime == nil || *tl.Items[1].EventTime != "2026-12-27T06:30:00Z" {
		t.Fatalf("unexpected mood-1 event_time: %+v", tl.Items[1].EventTime)
	}
}
