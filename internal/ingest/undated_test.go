package ingest

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestUndatedPaginationIncludesMissingProjection(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	writer, e := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = writer.Exec(`INSERT INTO records(key,record,source,fingerprint) VALUES('no-projection','{"id":"no-projection","source":"Fixture","text":"untimed"}','Fixture','missing')`)
	writer.Close()
	if e != nil {
		t.Fatal(e)
	}
	if e = a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); e != nil {
		t.Fatal(e)
	}
	if e = a.BuildSearchIndex(ctx, nil); e != nil {
		t.Fatal(e)
	}
	if e = a.BuildOverviewCache(ctx, nil); e != nil {
		t.Fatal(e)
	}
	query := Query{Undated: true, Limit: 1, Streams: []string{StreamID("Fixture")}}
	seen := map[string]bool{}
	for {
		p, err := a.Timeline(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Items {
			if seen[r.ID] || r.EventTime != nil {
				t.Fatalf("duplicate or dated result: %s", r.ID)
			}
			seen[r.ID] = true
		}
		if p.NextCursor == nil {
			break
		}
		query.Cursor = *p.NextCursor
	}
	if len(seen) != 2 || !seen["record:no-projection"] || !seen["record:undated"] {
		t.Fatalf("incomplete undated identities: %v", seen)
	}
}
