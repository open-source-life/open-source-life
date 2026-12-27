package ingest

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func insertTimelineFixture(t testing.TB, a *Archive, name, statement string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(a.Vault, "Data", name))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(statement, args...); err != nil {
		t.Fatal(err)
	}
}

func TestTimelineCursorAcrossEqualRecordTimes(t *testing.T) {
	a := fixture(t)
	q := rangeQuery()
	at := q.Start.Add(10*time.Hour + 30*time.Minute)
	q.Start, q.End = at.Add(-time.Minute), at.Add(time.Minute)
	insertTimelineFixture(t, a, "Records.sqlite", "UPDATE timeline_index SET start=? WHERE key IN ('a','b')", at.UnixMilli())
	assertTimelinePages(t, a, q, []string{"record:a", "record:b"})
}

func TestWideSourceReadKeepsLegacyProjections(t *testing.T) {
	a := fixture(t)
	q := rangeQuery()
	q.Start = q.Start.AddDate(0, 0, -29)
	q.Streams = []string{StreamID("Fixture")}
	insertTimelineFixture(t, a, "Records.sqlite", `
		UPDATE timeline_index SET data='{}' WHERE key='b';
		INSERT INTO records(key,record,source,fingerprint) VALUES ('other','{}','Other','v');
		INSERT INTO timeline_index(key,start,data) SELECT 'other',start,'{}' FROM timeline_index WHERE key='b';
	`)
	want := []string{"record:b", "record:a"}
	if a.smallSource(t.Context(), "Fixture") {
		t.Fatal("expected a date seek without the source index")
	}
	assertTimelinePages(t, a, q, want)
	insertTimelineFixture(t, a, "Records.sqlite", "CREATE INDEX timeline_source ON timeline_index(json_extract(data,'$.source'))")
	if !a.smallSource(t.Context(), "Fixture") {
		t.Fatal("expected indexed candidates for the sparse source")
	}
	assertTimelinePages(t, a, q, want)
}

func TestTimelineCursorCannotWidenExclusiveEnd(t *testing.T) {
	a := fixture(t)
	q := rangeQuery()
	q.End = q.Start.Add(10 * time.Hour)
	for _, offset := range []time.Duration{0, time.Hour} {
		at := q.End.Add(offset).Format(time.RFC3339Nano)
		rows, err := a.queryRecords(t.Context(), q, cursor{At: &at, ID: "record:0"})
		if err != nil || len(rows) != 0 {
			t.Fatalf("records cursor %s widened range: %v %v", at, rows, err)
		}
	}
}

func TestTimelineSearchCursorContinuesIntoUndated(t *testing.T) {
	a := fixture(t)
	if err := a.AttachSearchIndex(filepath.Join(t.TempDir(), "index.sqlite")); err != nil {
		t.Fatal(err)
	}
	if err := a.BuildSearchIndex(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	assertTimelinePages(t, a, Query{Search: "поиск"}, []string{
		"record:b", "record:a", "record:undated",
	})
}

func assertTimelinePages(t *testing.T, a *Archive, q Query, want []string) {
	t.Helper()
	for _, limit := range []int{1, 2, 3} {
		q.Limit, q.Cursor = limit, ""
		var got []string
		for {
			page, err := a.Timeline(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range page.Items {
				got = append(got, row.ID)
			}
			if page.NextCursor == nil {
				break
			}
			if len(page.Items) == 0 || len(got) >= len(want) {
				t.Fatalf("unexpected continuation at limit %d: %v", limit, got)
			}
			q.Cursor = *page.NextCursor
		}
		if !slices.Equal(got, want) {
			t.Fatalf("limit %d: got %v, want %v", limit, got, want)
		}
	}
}

// A cursor near the start of the day should cost about as much as the first page.
func BenchmarkTimelinePageDepth(b *testing.B) {
	a := fixture(b)
	q := rangeQuery()
	q.Limit = 25
	const ticks = `WITH RECURSIVE ticks(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM ticks WHERE n<29999) `
	insertTimelineFixture(b, a, "Records.sqlite", ticks+`INSERT INTO records(key,record,source,fingerprint)
 SELECT printf('tick-%05d',n),'{"source":"Fixture"}','Fixture','1' FROM ticks`)
	insertTimelineFixture(b, a, "Records.sqlite", ticks+`INSERT INTO timeline_index(key,start,data)
 SELECT printf('tick-%05d',n),?+n*1000,'{"source":"Fixture"}' FROM ticks`, q.Start.UnixMilli())
	at := q.Start.Add(15 * time.Minute).Format(time.RFC3339Nano)
	for _, page := range []struct {
		name   string
		cursor cursor
	}{{"first", cursor{}}, {"deep", cursor{At: &at, ID: "record:tick-00900"}}} {
		b.Run("records/"+page.name, func(b *testing.B) {
			for b.Loop() {
				rows, err := a.queryRecords(b.Context(), q, page.cursor)
				if err != nil || len(rows) != q.Limit+1 {
					b.Fatalf("read %d rows: %v", len(rows), err)
				}
				if page.name == "deep" && rows[0].SourceRef != "tick-00899" {
					b.Fatalf("unexpected continuation at %q", rows[0].SourceRef)
				}
			}
		})
	}
}

func TestRecordWindowsRetainSubMillisecondBounds(t *testing.T) {
	a := fixture(t)
	at := rangeQuery().Start.Add(10 * time.Hour)
	for _, test := range []struct {
		start, end time.Time
		want       int
	}{
		{at, at.Add(500 * time.Microsecond), 1},
		{at.Add(500 * time.Microsecond), at.Add(time.Millisecond), 0},
	} {
		q := Query{Start: test.start, End: test.end, Limit: 10}
		page, err := a.Timeline(t.Context(), q)
		if err != nil || len(page.Items) != test.want {
			t.Errorf("timeline at %s: %d items, want %d, %v", test.start, len(page.Items), test.want, err)
		}
		slots, err := a.Slots(t.Context(), q)
		if err != nil || len(slots) != test.want {
			t.Errorf("slots at %s: %d items, want %d, %v", test.start, len(slots), test.want, err)
		}
		buckets, err := a.Overview(t.Context(), q, "hour")
		if err != nil || len(buckets) != test.want {
			t.Errorf("overview at %s: %d items, want %d, %v", test.start, len(buckets), test.want, err)
		}
	}
}
