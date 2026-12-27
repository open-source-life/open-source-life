package ingest

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestTimelineDeduplicatesIdentifiedEventsBeforePagingAndCounts(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := rangeQuery().Start.Add(10 * time.Hour).UnixMilli()
	if _, err = db.Exec(`UPDATE timeline_index SET entity='same-occurrence',kind='event',observed='2026-11-23T10:00:00Z',start=?,end=?,data='{"source":"Fixture","title":"Same observation"}' WHERE key IN ('a','b')`, at, at+60000); err != nil {
		t.Fatal(err)
	}
	q := rangeQuery()
	q.Streams = []string{StreamID("Fixture")}
	q.Limit = 1
	page, err := a.Timeline(ctx, q)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "record:a" || page.NextCursor != nil {
		t.Fatalf("duplicate crossed pagination: %+v %v", page, err)
	}
	if _, err = a.Record(ctx, "record:b", ""); err != nil {
		t.Fatalf("original duplicate must remain readable: %v", err)
	}
	for _, cached := range []bool{false, true} {
		if cached {
			if err = a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); err != nil {
				t.Fatal(err)
			}
			if err = a.BuildOverviewCache(ctx, nil); err != nil {
				t.Fatal(err)
			}
			if err = a.BuildOverviewStatistics(ctx, nil); err != nil {
				t.Fatal(err)
			}
		}
		slots, err := a.Slots(ctx, q)
		if err != nil || len(slots) != 1 || fmt.Sprint(slots[0]["count"]) != "1" {
			t.Fatalf("cached=%v: duplicate placeholder: %+v %v", cached, slots, err)
		}
		for _, resolution := range []string{"hour", "day", "month"} {
			buckets, err := a.Overview(ctx, q, resolution)
			if err != nil || len(buckets) != 1 || fmt.Sprint(buckets[0]["count"]) != "1" {
				t.Fatalf("cached=%v resolution=%s: duplicate count: %+v %v", cached, resolution, buckets, err)
			}
		}
	}
	// An already-installed cache must not continue serving counts computed with
	// the old visibility rule. Maintenance upgrades it without touching originals.
	if _, err = a.index.Exec("UPDATE overview_daily SET n=2; UPDATE search_state SET value='1' WHERE key='overview_daily_version'"); err != nil {
		t.Fatal(err)
	}
	buckets, err := a.Overview(ctx, q, "day")
	if err != nil || len(buckets) != 1 || fmt.Sprint(buckets[0]["count"]) != "1" {
		t.Fatalf("stale cached count leaked: %+v %v", buckets, err)
	}
	if err = a.RefreshOverviewStatistics(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.overviewStatisticsCurrent(ctx) {
		t.Fatal("maintenance did not upgrade old visibility counts")
	}
}

func TestTimelineUsesCurrentSnapshotsBeforePagingAndSlots(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The current state has moved outside the requested day. An observation of
	// the same entity is still an independent event and must remain visible.
	_, err = db.Exec(`UPDATE timeline_index SET entity='fixture:one',kind='state',observed='2026-11-23T00:00:00Z' WHERE key='a';
	 UPDATE timeline_index SET entity='fixture:one',kind='state',observed='2026-11-24T00:00:00Z',start=start+86400000 WHERE key='b';
	 UPDATE timeline_index SET entity='fixture:one',kind='observation',start=?,data='{"source":"Fixture","title":"Observation"}' WHERE key='undated'`, rangeQuery().Start.Add(12*time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	q := rangeQuery()
	q.Streams = []string{StreamID("Fixture")}
	q.Limit = 1
	page, err := a.Timeline(ctx, q)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "record:undated" || page.NextCursor != nil {
		t.Fatalf("superseded snapshot affected pagination: %+v %v", page, err)
	}
	// Direct record/history access remains unchanged.
	if _, err = a.Record(ctx, "record:a", ""); err != nil {
		t.Fatal(err)
	}
	for _, cached := range []bool{false, true} {
		if cached {
			if err = a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); err != nil {
				t.Fatal(err)
			}
			if err = a.BuildOverviewCache(ctx, nil); err != nil {
				t.Fatal(err)
			}
		}
		slots, err := a.Slots(ctx, q)
		if err != nil || len(slots) != 1 || slots[0]["start"] != "2026-11-23T12:00:00Z" {
			t.Fatalf("cached=%v: superseded placeholder: %+v %v", cached, slots, err)
		}
	}
}
