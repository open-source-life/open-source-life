package ingest

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMetricCatalogPreservesColumnsOutsideVisibleRange(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE records SET source='Sensor' WHERE key IN ('a','b'); UPDATE timeline_index SET data=? WHERE key IN ('a','b')", `{"source":"Sensor","group":"pulse","dense":true,"metrics":[{"key":"heart_rate","label":"Heart rate","unit":"bpm","aggregate":"mean","value":70}]}`); err != nil {
		t.Fatal(err)
	}
	if err = a.RefreshSources(ctx); err != nil {
		t.Fatal(err)
	}
	if err = a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); err != nil {
		t.Fatal(err)
	}
	if err = a.BuildOverviewCache(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.BuildOverviewStatistics(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.RefreshSources(ctx); err != nil {
		t.Fatal(err)
	}
	for _, stream := range a.Streams() {
		if stream.ID != StreamID("Sensor") {
			continue
		}
		if len(stream.Metrics) != 1 {
			t.Fatalf("metric catalog: %+v", stream.Metrics)
		}
		m := stream.Metrics[0]
		if m.Key != "heart_rate" || m.Label != "Heart rate" || m.Unit != "bpm" || m.Group != "pulse" {
			t.Fatalf("lost measurement metadata: %+v", m)
		}
		return
	}
	t.Fatal("source missing from registry")
}
