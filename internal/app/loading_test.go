package app

import (
	"context"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/model"
)

// These are performance regressions: an index can exist while SQLite still
// chooses a full scan or sorts every note body. Check the actual access plans,
// including the shared predicates used by history, collections, and Timeline.
func TestLoadingQueriesUseBoundedIndexes(t *testing.T) {
	a, _ := testApp(t, "local")
	for _, test := range []struct {
		name, query, index string
	}{
		{"history", "SELECT json_set(json,'$.sequence',CAST(seq AS TEXT)) FROM events WHERE item_id='item' AND kind NOT IN ('draft.save','preferences.update','source.changed') ORDER BY seq DESC LIMIT 101", "events_item_history"},
		{"generation", "SELECT coalesce(max(seq),0) FROM events WHERE kind!='source.changed'", "events_read_generation"},
		{"collection", "SELECT i.json FROM items i WHERE i.deleted=0 AND i.stream_id='notes' ORDER BY i.updated_at DESC,json_extract(i.json,'$.fields.title') COLLATE NOCASE,i.id LIMIT 101", "items_collection_order"},
		{"time entries collection", "SELECT i.json FROM items i WHERE i.deleted=0 AND i.stream_id='time_entries' ORDER BY json_extract(i.json,'$.fields.start_time') DESC,i.id LIMIT 101", "items_time_entries_start"},
		{"time entries bounds", "SELECT json_extract(json,'$.fields.start_time') FROM items WHERE deleted=0 AND stream_id='time_entries' AND json_extract(json,'$.fields.start_time')>='2020' AND json_extract(json,'$.fields.start_time')<='2030' ORDER BY json_extract(json,'$.fields.start_time') DESC LIMIT 1", "items_time_entries_start"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows, err := a.Store.DB.Query("EXPLAIN QUERY PLAN " + test.query)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var plan strings.Builder
			for rows.Next() {
				var id, parent, auxiliary int
				var detail string
				if err := rows.Scan(&id, &parent, &auxiliary, &detail); err != nil {
					t.Fatal(err)
				}
				plan.WriteString(detail + "\n")
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(plan.String(), "INDEX "+test.index) || strings.Contains(plan.String(), "TEMP B-TREE") || strings.Contains(plan.String(), "SCAN ") {
				t.Fatalf("loading query must seek its index without scanning or sorting unrelated records:\n%s", plan.String())
			}
		})
	}
}

func TestTimelineBoundsRetainTimeEntriesAndExcludeDeleted(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	for _, entry := range []struct {
		id, at  string
		deleted bool
	}{
		{"first", "2022-01-02T03:04:05Z", false},
		{"last", "2025-12-01T04:05:06Z", false},
		{"deleted", "2000-01-01T00:00:00Z", true},
		{"undated", "", false},
		{"invalid-low", "1960-01-01T00:00:00Z", false},
		{"invalid-high", "9999-01-01T00:00:00Z", false},
	} {
		item := model.Item{ID: entry.id, StreamID: "time_entries", Deleted: entry.deleted, Fields: model.Object{"start_time": entry.at}}
		if _, err := a.Store.DB.Exec("INSERT INTO items(id,stream_id,revision,json,updated_at,deleted) VALUES(?,?,?,?,?,?)", item.ID, item.StreamID, "1", JSON(item), "2026-01-01T00:00:00Z", item.Deleted); err != nil {
			t.Fatal(err)
		}
	}
	start, end, ok := a.TimelineBounds(ctx)
	if !ok || start.Format("2006-01-02T15:04:05Z") != "2022-01-02T03:04:05Z" || end.Format("2006-01-02T15:04:05Z") != "2025-12-01T04:05:06Z" {
		t.Fatalf("time_entries bounds: %v %v %v", start, end, ok)
	}
}
