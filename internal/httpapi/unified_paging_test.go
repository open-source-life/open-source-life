package httpapi

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func TestUnifiedTimelineInterleavedPages(t *testing.T) {
	ctx := t.Context()
	store, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	application, err := app.New(ctx, store, "local")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	for id, second := range map[string]int{"new": 10, "middle": 7, "old": 1} {
		at := start.Add(time.Duration(second) * time.Second).Format(time.RFC3339)
		err := application.ImportItem(ctx, model.Item{
			ID: id, StreamID: "time_entries", DefinitionVersion: 1, UpdatedAt: at,
			Fields: model.Object{"title": id, "start_time": at},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "Data"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "Data", "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`
		CREATE TABLE metadata(key TEXT PRIMARY KEY,value TEXT);
		INSERT INTO metadata VALUES('revision','1');
		CREATE TABLE records(key TEXT PRIMARY KEY,source TEXT,record TEXT,fingerprint TEXT);
		CREATE TABLE timeline_index(key TEXT PRIMARY KEY,start REAL,end REAL,entity TEXT,kind TEXT,observed TEXT,data TEXT);
		CREATE INDEX timeline_dates ON timeline_index(start,end);
		INSERT INTO timeline_index(key,start,data) VALUES
			('9',9000,'{}'),('8',8000,'{}'),('7b',7000,'{}'),('7a',7000,'{}'),
			('6',6000,'{}'),('5',5000,'{}'),('4',4000,'{}'),('3',3000,'{}');
		INSERT INTO records SELECT key,'Fixture','{"source":"Fixture"}',key FROM timeline_index;
		UPDATE timeline_index SET start=start+?`, start.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	archive, err := ingest.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	api := &API{App: application, Archive: archive}
	const path = "/api/v1/timeline?start=2026-11-24T09:00:00Z&end=2026-11-24T09:01:00Z"
	// At limit 3 the first page leaves one imported row. Its successor must
	// precede the oldest note even though that note is already in the app page.
	want := []string{"item:new", "record:9", "record:8", "item:middle", "record:7a", "record:7b",
		"record:6", "record:5", "record:4", "record:3", "item:old"}
	for _, limit := range []int{1, 2, 3, 4, 5} {
		t.Run(fmt.Sprintf("limit-%d", limit), func(t *testing.T) {
			url := fmt.Sprintf("%s&limit=%d", path, limit)
			next := url
			var got []string
			for {
				req := httptest.NewRequest("GET", next, nil)
				page, err := api.App.UnifiedQuery(req.Context(), api.Archive, unifiedParams(req), false)
				if err != nil {
					t.Fatal(err)
				}
				if len(page.Items) != min(limit, len(want)-len(got)) {
					t.Fatalf("unexpected page size %d after %v", len(page.Items), got)
				}
				for _, row := range page.Items {
					got = append(got, row.ID)
				}
				if page.NextCursor == nil {
					break
				}
				if len(got) >= len(want) {
					t.Fatalf("unexpected continuation after %v", got)
				}
				next = url + "&cursor=" + *page.NextCursor
			}
			if !slices.Equal(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
	t.Run("single-stream", func(t *testing.T) {
		for _, tc := range []struct {
			stream string
			count  int
		}{{"time_entries", 3}, {ingest.StreamID("Fixture"), 8}} {
			req := httptest.NewRequest("GET", path+"&stream_id="+tc.stream, nil)
			page, err := api.App.UnifiedQuery(req.Context(), api.Archive, unifiedParams(req), false)
			if err != nil || len(page.Items) != tc.count || page.NextCursor != nil {
				t.Fatalf("stream %s got %d, want %d: %v", tc.stream, len(page.Items), tc.count, err)
			}
			for _, row := range page.Items {
				if row.StreamID != tc.stream {
					t.Fatalf("stream %s included %s", tc.stream, row.StreamID)
				}
			}
		}
	})
	t.Run("archive-change", func(t *testing.T) {
		const url = path + "&limit=3"
		req := httptest.NewRequest("GET", url, nil)
		page, err := api.App.UnifiedQuery(req.Context(), api.Archive, unifiedParams(req), false)
		if err != nil || page.NextCursor == nil {
			t.Fatalf("missing first continuation: %v", err)
		}
		if _, err := db.Exec("UPDATE metadata SET value='2' WHERE key='revision'"); err != nil {
			t.Fatal(err)
		}
		req2 := httptest.NewRequest("GET", url+"&cursor="+*page.NextCursor, nil)
		_, err = api.App.UnifiedQuery(req2.Context(), api.Archive, unifiedParams(req2), false)
		var problem *model.Error
		if !errors.As(err, &problem) || problem.Code != "cursor_expired" {
			t.Fatalf("expected expired cursor after import, got %v", err)
		}
	})
}
