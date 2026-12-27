package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
)

func TestDailyOverviewStatisticsPreserveMetricsAndDirtyDays(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	for i := range a.sourceCatalog().definitions {
		if a.sourceCatalog().definitions[i].ID == StreamID("Fixture") {
			a.sourceCatalog().definitions[i].Calculations = []model.Calculation{{ID: "preferred-source-per-day"}}
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	insert := func(key, day, group string, v float64) {
		at, e := time.Parse(time.RFC3339, day)
		if e != nil {
			t.Fatal(e)
		}
		raw := fmt.Sprintf(`{"dense":true,"group":%q,"metrics":[{"key":"steps","unit":"count","value":%v,"aggregate":"sum"},{"key":"pulse","unit":"bpm","value":%v,"aggregate":"mean"},{"key":"weight","unit":"kg","value":%v,"aggregate":"last"}]}`, group, v, v, v)
		if _, e = db.Exec("INSERT INTO records(key,record,source,fingerprint) VALUES(?,?,'Fixture','r1')", key, `{}`); e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec("INSERT INTO timeline_index(key,start,data) VALUES(?,?,?)", key, at.UnixMilli(), raw); e != nil {
			t.Fatal(e)
		}
	}
	insert("m1", "2026-11-01T00:30:00Z", "a-primary", 10)
	insert("m2", "2026-11-01T10:00:00Z", "a-primary", 15)
	insert("m3", "2026-11-01T12:00:00Z", "b-secondary", 999)
	insert("m4", "2026-11-02T11:00:00Z", "a-primary", 7)
	if e = a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); e != nil {
		t.Fatal(e)
	}
	if e = a.BuildOverviewCache(ctx, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = a.index.Exec("DELETE FROM search_state WHERE key='overview_daily_version'"); e != nil {
		t.Fatal(e)
	}
	zone, _ := location(overviewZone)
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, zone)
	queries := []Query{{Start: start, End: start.AddDate(0, 0, 3)}, {Start: start.Add(time.Hour), End: start.AddDate(0, 0, 3).Add(12 * time.Hour)}, {Start: start, End: start.AddDate(0, 0, 3), Timezone: "America/New_York"}}
	expected := [][]model.Object{}
	for _, q := range queries {
		got, e := a.Overview(ctx, q, "month")
		if e != nil {
			t.Fatal(e)
		}
		expected = append(expected, got)
	}
	if e = a.BuildOverviewStatistics(ctx, nil); e != nil {
		t.Fatal(e)
	}
	compare := func(want, got []model.Object) {
		t.Helper()
		if len(want) != len(got) {
			t.Fatalf("buckets %d != %d", len(want), len(got))
		}
		for i := range want {
			for _, k := range []string{"count", "metric", "unit", "group", "start", "end"} {
				if fmt.Sprint(want[i][k]) != fmt.Sprint(got[i][k]) {
					t.Fatalf("%s mismatch: %#v != %#v", k, want[i], got[i])
				}
			}
			if v, ok := want[i]["value"].(float64); ok && math.Abs(v-got[i]["value"].(float64)) > 1e-10 {
				t.Fatalf("metric mismatch: %#v != %#v", want[i], got[i])
			}
		}
	}
	for i, q := range queries {
		got, e := a.Overview(ctx, q, "month")
		if e != nil {
			t.Fatal(e)
		}
		compare(expected[i], got)
	}
	got, e := a.Overview(ctx, queries[0], "month")
	if e != nil {
		t.Fatal(e)
	}
	for _, bucket := range got {
		switch bucket["metric"] {
		case "steps":
			if bucket["value"] != float64(32) {
				t.Fatal(bucket)
			}
		case "pulse":
			if bucket["value"] != float64(32)/3 {
				t.Fatal(bucket)
			}
		case "weight":
			if bucket["value"] != float64(7) {
				t.Fatal(bucket)
			}
		}
	}
	// Move a preferred source row to another day. Both old and new buckets must be
	// invalidated, and incomplete refresh must never publish stale totals.
	if _, e = db.Exec("UPDATE timeline_index SET start=start+86400000 WHERE key='m2'"); e != nil {
		t.Fatal(e)
	}
	sourceTx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	targetTx, e := a.index.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = updateOverviewRecord(ctx, sourceTx, targetTx, "m2"); e != nil {
		t.Fatal(e)
	}
	if e = targetTx.Commit(); e != nil {
		t.Fatal(e)
	}
	if e = sourceTx.Commit(); e != nil {
		t.Fatal(e)
	}
	if _, e = a.Overview(ctx, queries[0], "month"); e == nil {
		t.Fatal("dirty totals presented as current")
	}
	if e = a.RefreshOverviewStatistics(ctx); e != nil {
		t.Fatal(e)
	}
	cached, e := a.Overview(ctx, queries[0], "month")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.index.Exec("DELETE FROM search_state WHERE key='overview_daily_version'"); e != nil {
		t.Fatal(e)
	}
	raw, e := a.Overview(ctx, queries[0], "month")
	if e != nil {
		t.Fatal(e)
	}
	compare(raw, cached)
}

func TestOverviewDailyEntityInvalidationAndDelete(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	if e := a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); e != nil {
		t.Fatal(e)
	}
	if e := a.BuildOverviewCache(ctx, nil); e != nil {
		t.Fatal(e)
	}
	zone, _ := location(overviewZone)
	day := time.Date(2026, 11, 21, 0, 0, 0, 0, zone)
	q := Query{Start: day, End: day.AddDate(0, 0, 4), Streams: []string{StreamID("Fixture")}}
	if _, e := a.index.Exec("UPDATE overview_projection SET entity='one',kind='state',observed=key,start=? WHERE key IN ('a','b')", day.UnixMilli()); e != nil {
		t.Fatal(e)
	}
	if e := a.BuildOverviewStatistics(ctx, nil); e != nil {
		t.Fatal(e)
	}
	before, e := a.Overview(ctx, q, "day")
	if e != nil || len(before) != 1 || before[0]["count"] != "1" {
		t.Fatal(before, e)
	}
	if _, e = a.index.Exec("DELETE FROM overview_projection WHERE key='b'"); e != nil {
		t.Fatal(e)
	}
	if e = a.RefreshOverviewStatistics(ctx); e != nil {
		t.Fatal(e)
	}
	after, e := a.Overview(ctx, q, "day")
	if e != nil || len(after) != 1 || after[0]["count"] != "1" {
		t.Fatal(after, e)
	}
	raw, _ := json.Marshal(after[0]["coverage"])
	if string(raw) == "" {
		t.Fatal("missing provenance")
	}
}
