package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t testing.TB) *Archive {
	t.Helper()
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "Data"), 0700)
	create := func(name, schema string) *sql.DB {
		db, e := sql.Open("sqlite", filepath.Join(root, "Data", name))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(schema); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	r := create("Records.sqlite", `CREATE TABLE records(key TEXT PRIMARY KEY,record TEXT NOT NULL,source TEXT NOT NULL,group_path TEXT,rid TEXT,month TEXT,fingerprint TEXT NOT NULL);CREATE TABLE versions(key TEXT,fingerprint TEXT,record TEXT,PRIMARY KEY(key,fingerprint));CREATE TABLE timeline_index(key TEXT PRIMARY KEY,fingerprint TEXT,version INTEGER,start REAL,end REAL,entity TEXT,revision TEXT,observed TEXT,kind TEXT,canonical_id TEXT,data TEXT);CREATE INDEX timeline_dates ON timeline_index(start,end);CREATE TABLE metadata(key TEXT PRIMARY KEY,value TEXT);INSERT INTO metadata VALUES('revision','1');`)
	start := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	for i, key := range []string{"a", "b", "undated"} {
		raw := `{"id":"` + key + `","source":"Fixture","schema":"osl.raw.v2","timestamp":"2026-11-23T13:00:00+03:00","text":"Unicode поиск record","fields":{"large_id":9223372036854775807}}`
		_, e := r.Exec("INSERT INTO records(key,record,source,fingerprint) VALUES(?,?,?,?)", key, raw, "Fixture", "rev-"+key)
		if e != nil {
			t.Fatal(e)
		}
		var at any = start.Add(time.Duration(i) * time.Hour).UnixMilli()
		if key == "undated" {
			at = nil
		}
		_, e = r.Exec("INSERT INTO timeline_index(key,start,end,data) VALUES(?,?,?,?)", key, at, at, `{"title":"Fixture","source":"Fixture"}`)
		if e != nil {
			t.Fatal(e)
		}
	}
	r.Exec("INSERT INTO versions VALUES('a','old','{\"id\":\"a\",\"source\":\"Fixture\",\"text\":\"old snapshot\"}')")
	a, e := Open(root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(a.Close)
	return a
}
func rangeQuery() Query {
	return Query{Start: time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC), Limit: 100}
}
func TestTimelineVisibilityUndatedAndBoundaries(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	q := rangeQuery()
	p, e := a.Timeline(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Items) != 2 {
		t.Fatalf("default count=%d", len(p.Items))
	}
	q = Query{Undated: true, Limit: 20}
	p, e = a.Timeline(ctx, q)
	if e != nil || len(p.Items) != 1 || p.Items[0].EventTime != nil {
		t.Fatalf("undated %+v %v", p, e)
	}
	q = rangeQuery()
	q.End = q.Start.Add(10 * time.Hour)
	p, e = a.Timeline(ctx, q)
	if e != nil || len(p.Items) != 0 {
		t.Fatalf("half-open count=%d error=%v", len(p.Items), e)
	}
}
func TestCursorBindsQueryAndGeneration(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	q := rangeQuery()
	q.Limit = 1
	p, e := a.Timeline(ctx, q)
	if e != nil || p.NextCursor == nil {
		t.Fatalf("page %+v %v", p, e)
	}
	first := p.Items[0].ID
	q.Cursor = *p.NextCursor
	p, e = a.Timeline(ctx, q)
	if e != nil || p.Items[0].ID == first {
		t.Fatalf("continuation %+v %v", p, e)
	}
	q.Limit = 2
	if _, e = a.Timeline(ctx, q); !errors.Is(e, ErrCursorExpired) {
		t.Fatalf("changed query: %v", e)
	}
	q.Limit = 1
	db, e := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.Exec("UPDATE metadata SET value='2'")
	if _, e = a.Timeline(ctx, q); !errors.Is(e, ErrCursorExpired) {
		t.Fatalf("changed generation: %v", e)
	}
}
func TestExactHistoryAndLargeIntegers(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	r, e := a.Record(ctx, "record:a", "old")
	if e != nil || r.Payload["text"] != "old snapshot" {
		t.Fatalf("snapshot %+v %v", r, e)
	}
	if _, e = a.Record(ctx, "record:a", "never-existed"); !errors.Is(e, ErrNotFound) {
		t.Fatalf("missing historical version: %v", e)
	}
	r, e = a.Record(ctx, "record:a", "")
	if e != nil {
		t.Fatal(e)
	}
	id := obj(obj(r.Payload, "original"), "fields")["large_id"]
	if id != "9223372036854775807" {
		t.Fatalf("large id %#v", id)
	}
}
func TestFTSIndexAndUnicode(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	if e := a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); e != nil {
		t.Fatal(e)
	}
	q := rangeQuery()
	q.Search = "поиск"
	if _, e := a.Search(ctx, q); !errors.Is(e, ErrSearchNotReady) {
		t.Fatalf("expected a pending search index, got %v", e)
	}
	if e := a.BuildSearchIndex(ctx, nil); e != nil {
		t.Fatal(e)
	}
	p, e := a.Search(ctx, q)
	if e != nil || len(p.Items) != 2 {
		t.Fatalf("search count=%d err=%v", len(p.Items), e)
	}
	q.Search = `" OR *`
	if _, e = a.Search(ctx, q); e != nil {
		t.Fatalf("literal query must not parse as FTS syntax: %v", e)
	}
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("CREATE VIRTUAL TABLE names USING fts5(name,tokenize='trigram');INSERT INTO names VALUES('example');"); e != nil {
		t.Fatalf("archive trigram unsupported: %v", e)
	}
}

func TestCalendarDSTAndOverview(t *testing.T) {
	zone, e := time.LoadLocation("America/New_York")
	if e != nil {
		t.Fatal(e)
	}
	start, end, e := BucketBounds(time.Date(2026, 3, 8, 12, 0, 0, 0, zone), "day", zone)
	if e != nil || end.Sub(start) != 23*time.Hour {
		t.Fatalf("DST day=%s error=%v", end.Sub(start), e)
	}
	a := fixture(t)
	q := rangeQuery()
	q.Timezone = "UTC"
	b, e := a.Overview(context.Background(), q, "day")
	if e != nil || len(b) != 1 {
		t.Fatalf("overview %v error=%v", b, e)
	}
	q.End = q.Start.AddDate(100, 0, 0)
	if _, e = a.Overview(context.Background(), q, "day"); e == nil {
		t.Fatal("unbounded overview allowed")
	}
}
func TestFrozenExportIncludesRetainedHistory(t *testing.T) {
	a := fixture(t)
	var current, history strings.Builder
	points, e := a.ExportSnapshot(context.Background(), Query{}, &current, &history)
	if e != nil {
		t.Fatal(e)
	}
	if len(points) != 1 || points[0].Records != 3 || points[0].Revisions != 1 {
		t.Fatalf("checkpoints %+v", points)
	}
	if !strings.Contains(history.String(), "old snapshot") {
		t.Fatal("export lost history")
	}
	first := current.String()
	db, _ := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	defer db.Close()
	db.Exec("DELETE FROM records WHERE key='a'")
	if current.String() != first {
		t.Fatal("export changed after source mutation")
	}
}

func TestOverviewCacheAndJournalUseSameCalculation(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	if e := a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); e != nil {
		t.Fatal(e)
	}
	q := rangeQuery()
	before, e := a.Overview(ctx, q, "day")
	if e != nil {
		t.Fatal(e)
	}
	if e = a.BuildOverviewCache(ctx, nil); e != nil {
		t.Fatal(e)
	}
	after, e := a.Overview(ctx, q, "day")
	if e != nil {
		t.Fatal(e)
	}
	b1, _ := json.Marshal(before)
	b2, _ := json.Marshal(after)
	if string(b1) != string(b2) {
		t.Fatalf("cache changed scientific meaning: %s != %s", b1, b2)
	}
}

func TestFileURLPreservesEscapedHashAndExcludesFragment(t *testing.T) {
	a := fixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "part.mp4#2.mp4")
	for _, file := range []string{path, filepath.Join(dir, "part.mp4")} {
		if err := os.WriteFile(file, []byte(filepath.Base(file)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	target := (&url.URL{Scheme: "file", Path: path, Fragment: "t=3"}).String()
	data, _ := json.Marshal(map[string]any{"media": []any{map[string]any{"target": target}}})
	insertTimelineFixture(t, a, "Records.sqlite", "UPDATE timeline_index SET data=? WHERE key='a'", string(data))
	manifest := filepath.Join(dir, "media.json")
	if _, err := a.WriteMediaManifest(t.Context(), manifest, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.LoadMediaManifest(manifest); err != nil {
		t.Fatal(err)
	}
	id := mediaID("record:a", 0, target)
	file, err := a.MediaLocation(t.Context(), id)
	real, _ := filepath.EvalSymlinks(path)
	if err != nil || file.Path != real || file.Media.MIME != "video/mp4" || file.Media.Size != "14" {
		t.Fatalf("wrong file or type: %+v, %v", file, err)
	}
}

func TestExactMediaManifestRejectsChangedExternalOriginal(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	external := filepath.Join(t.TempDir(), "clip.mp4")
	if e := os.WriteFile(external, []byte("original-media"), 0600); e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	projection, _ := json.Marshal(map[string]any{"title": "Clip", "media": []any{map[string]any{"target": external, "type": "video"}}})
	if _, e = db.Exec("UPDATE timeline_index SET data=? WHERE key='a'", string(projection)); e != nil {
		t.Fatal(e)
	}
	manifest := filepath.Join(t.TempDir(), "media.json")
	summary, e := a.WriteMediaManifest(ctx, manifest, 1024)
	if e != nil || summary.Available != 1 || summary.Checksummed != 1 {
		t.Fatalf("manifest %+v %v", summary, e)
	}
	if _, e = a.LoadMediaManifest(manifest); e != nil {
		t.Fatal(e)
	}
	r, e := a.Record(ctx, "record:a", "")
	if e != nil || len(r.Media) != 1 || !r.Media[0].Local {
		t.Fatalf("media %+v %v", r.Media, e)
	}
	if _, e = a.MediaLocation(ctx, r.Media[0].ID); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(external, []byte("replaced-original-media"), 0600)
	if _, e = a.MediaLocation(ctx, r.Media[0].ID); !errors.Is(e, ErrNotFound) {
		t.Fatalf("changed original served: %v", e)
	}
}

func TestHistoryPageReachesBeyondTwoHundredAndBindsQuery(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()
	db, e := sql.Open("sqlite", filepath.Join(a.Vault, "Data", "Records.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 450; i++ {
		rev := fmt.Sprintf("history-%04d", i)
		raw := fmt.Sprintf(`{"source":"Fixture","id":"a","text":"revision %d"}`, i)
		if _, e = tx.Exec("INSERT INTO versions VALUES('a',?,?)", rev, raw); e != nil {
			t.Fatal(e)
		}
	}
	tx.Commit()
	seen := map[string]bool{}
	token := ""
	count := 0
	for {
		page, e := a.HistoryPage(ctx, "record:a", 73, token)
		if e != nil {
			t.Fatal(e)
		}
		for _, record := range page.Items {
			if seen[record.Revision] {
				t.Fatal("duplicate revision")
			}
			seen[record.Revision] = true
			count++
		}
		if page.NextCursor == nil {
			break
		}
		token = *page.NextCursor
	}
	if count != 452 {
		t.Fatalf("retained history truncated: %d", count)
	}
	if _, e = a.HistoryPage(ctx, "record:b", 73, token); !errors.Is(e, ErrCursorExpired) {
		t.Fatalf("cursor reused for other item: %v", e)
	}
}

func TestArchiveMetadataWhileDataReadersBusy(t *testing.T) {
	a := fixture(t)
	if err := a.AttachSearchIndex(filepath.Join(t.TempDir(), "search.sqlite")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, pool := range []*sql.DB{a.records, a.index} {
		for i := 0; i < pool.Stats().MaxOpenConnections; i++ {
			conn, err := pool.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
		}
	}
	start, end, ok := a.TimelineBounds(ctx)
	if !ok || !start.Equal(rangeQuery().Start.Add(10*time.Hour)) || !end.Equal(start.Add(time.Hour)) {
		t.Fatalf("bounds while busy: %v %v %v", start, end, ctx.Err())
	}
	coverage := a.Coverage(ctx)
	if len(coverage) != 1 || coverage[0].Checkpoint != "1" {
		t.Fatalf("coverage while busy: %+v", coverage)
	}
	if _, err := a.QueryGeneration(ctx, Query{Search: "test"}); err != nil {
		t.Fatal(err)
	}
	for _, reader := range []*sql.DB{a.metadata.records, a.metadata.index} {
		var queryOnly int
		if err := reader.QueryRowContext(ctx, "PRAGMA query_only").Scan(&queryOnly); err != nil || queryOnly != 1 {
			t.Fatalf("expected read-only metadata connection: %v", err)
		}
	}
}
