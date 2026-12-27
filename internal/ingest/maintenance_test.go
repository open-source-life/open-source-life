package ingest

import (
	"context"
	"path/filepath"
	"testing"
)

func TestIndexStepPreservesIndexesWhenMetadataReadFails(t *testing.T) {
	ctx := context.Background()
	a := fixture(t)
	if err := a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); err != nil {
		t.Fatal(err)
	}
	if err := a.BuildSearchIndex(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.index.Exec("INSERT INTO search_documents VALUES('retained','1','','')"); err != nil {
		t.Fatal(err)
	}
	if err := a.metadata.index.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.IndexStep(ctx); err == nil {
		t.Error("maintenance ignored a failed status read")
	}
	if _, err := a.SyncSearchIndex(ctx); err == nil {
		t.Error("journal sync ignored a failed status read")
	}
	var count int
	if err := a.index.QueryRow("SELECT count(*) FROM search_documents WHERE key='retained'").Scan(&count); err != nil || count != 1 {
		t.Fatal("index was rebuilt after a failed status read", count, err)
	}
}

func TestIndexStepBuildsOnce(t *testing.T) {
	ctx := context.Background()
	a := fixture(t)
	if err := a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.index.Exec(`CREATE TABLE writes(kind TEXT);
 CREATE TRIGGER record_insert AFTER INSERT ON search_metadata BEGIN INSERT INTO writes VALUES('metadata'); END;
 CREATE TRIGGER daily_build AFTER INSERT ON search_state WHEN new.key='overview_daily_version' BEGIN INSERT INTO writes VALUES('daily'); END;`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if n, err := a.IndexStep(ctx); err != nil || n != 0 {
			t.Fatal("initial build and idle step", n, err)
		}
	}
	status := a.SearchIndexStatus(ctx)
	if status != (IndexProgress{Complete: true, Checkpoint: "1", Records: 3}) {
		t.Fatal("missing initial index", status)
	}
	for kind, want := range map[string]int{"metadata": 3, "daily": 1} {
		var got int
		if err := a.index.QueryRow("SELECT count(*) FROM writes WHERE kind=?", kind).Scan(&got); err != nil || got != want {
			t.Errorf("%s writes: got %d, want %d: %v", kind, got, want, err)
		}
	}
}
