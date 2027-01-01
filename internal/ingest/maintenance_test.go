package ingest

import (
	"context"
	"database/sql"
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

func TestIndexStepWithoutJournalUpdatesIncrementally(t *testing.T) {
	ctx := context.Background()
	a := fixture(t)
	if err := a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.IndexStep(ctx); err != nil {
		t.Fatal(err)
	}
	// Track overview_projection deletes/writes after the initial build.
	if _, err := a.index.Exec(`CREATE TABLE ov_events(kind TEXT, key TEXT);
 CREATE TRIGGER ov_del AFTER DELETE ON overview_projection BEGIN INSERT INTO ov_events VALUES('delete', old.key); END;
 CREATE TRIGGER ov_ins AFTER INSERT ON overview_projection BEGIN INSERT INTO ov_events VALUES('insert', new.key); END;`); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO records(key,record,source,fingerprint) VALUES('c','{"id":"c","source":"Fixture","text":"incremental"}','Fixture','rev-c');
 INSERT INTO timeline_index(key,start,end,data) VALUES('c',1795435200000,1795435200000,'{"title":"New","source":"Fixture"}');
 UPDATE metadata SET value='2' WHERE key='revision';`); err != nil {
		t.Fatal(err)
	}
	changed, err := a.IndexStep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if changed != 1 {
		t.Fatalf("expected 1 incrementally updated key, got %d", changed)
	}
	var deletes, inserts int
	if err := a.index.QueryRow("SELECT count(*) FROM ov_events WHERE kind='delete'").Scan(&deletes); err != nil || deletes != 0 {
		t.Fatalf("incremental sync must not wipe existing overview_projection rows: deletes=%d err=%v", deletes, err)
	}
	if err := a.index.QueryRow("SELECT count(*) FROM ov_events WHERE kind='insert'").Scan(&inserts); err != nil || inserts != 1 {
		t.Fatalf("expected exactly 1 new overview_projection insert, got %d err=%v", inserts, err)
	}
	status := a.SearchIndexStatus(ctx)
	if status != (IndexProgress{Complete: true, Checkpoint: "2", Records: 4}) {
		t.Fatalf("unexpected index status after incremental sync: %+v", status)
	}
}
