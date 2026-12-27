package app

import (
	"context"
	"github.com/open-source-life/open-source-life/internal/model"
	"strings"
	"testing"
	"time"
)

func TestTimelineShowsCurrentItemOnceAndRetainsHistory(t *testing.T) {
	for _, stream := range []string{"hypotheses"} {
		t.Run(stream, func(t *testing.T) {
			a, _ := testApp(t, "local")
			ctx := context.Background()
			fields := model.Object{"title": "One item"}
			if stream == "hypotheses" {
				fields["status"] = "Draft"
			}
			item := createDocument(t, a, "edited", stream, fields)
			item = applyOK(t, a, command("item.update", item.ID, item.Revision, model.Object{"body": "Updated"})).Item
			page, err := a.Timeline(ctx, Query{Streams: []string{stream}})
			if err != nil || len(page.Items) != 1 || page.Items[0].Revision != item.Revision {
				t.Fatalf("duplicate saves: %+v %v", page, err)
			}
			points, err := a.TimelinePoints(ctx, "2026-11-24T00:00:00Z", "2026-11-25T00:00:00Z")
			if err != nil || len(points) != 1 {
				t.Fatalf("duplicate overview points: %+v %v", points, err)
			}
			history, err := a.History(ctx, item.ID)
			if err != nil || len(history.Items) != 2 {
				t.Fatalf("lost edit history: %+v %v", history, err)
			}
			applyOK(t, a, command("item.delete", item.ID, item.Revision, model.Object{"confirmed": true}))
			page, err = a.Timeline(ctx, Query{Streams: []string{stream}})
			if err != nil || len(page.Items) != 0 {
				t.Fatalf("deleted item left timeline copies: %+v %v", page, err)
			}
		})
	}
}

func TestTimelineFractionalSeconds(t *testing.T) {
	a, _ := testApp(t, "local")
	const second = "2026-11-24T09:00:00"
	for id, fraction := range map[string]string{"exact": "", "early": ".0001", "later": ".1", "latest": ".100001"} {
		op := command("item.create", id, "", model.Object{"stream_id": "hypotheses", "definition_version": 1, "fields": model.Object{"title": "fractional " + id, "status": "Draft"}})
		op.EditedAt = second + fraction + "Z"
		applyOK(t, a, op)
	}
	ctx := t.Context()
	minT, maxT, ok := a.TimelineBounds(ctx)
	if !ok || minT.Format(time.RFC3339Nano) != second+"Z" || maxT.Format(time.RFC3339Nano) != second+".100001Z" {
		t.Errorf("bounds %v to %v", minT, maxT)
	}
	for _, tc := range []struct {
		start, end, want string
	}{
		{second + ".000Z", second + ".001Z", "early exact"},
		{second + "Z", second + ".000100Z", "exact"},
		{second + ".00001Z", second + ".100001Z", "later early"},
		{"2026-11-24T12:00:00+03:00", "2026-11-24T12:00:01+03:00", "latest later early exact"},
	} {
		query := Query{Search: "fractional", Start: tc.start, End: tc.end, Limit: 1}
		points, err := a.TimelinePoints(ctx, tc.start, tc.end)
		if err != nil || len(points) != len(strings.Fields(tc.want)) {
			t.Errorf("overview %s to %s: %d points, %v", tc.start, tc.end, len(points), err)
		}
		for name, read := range map[string]func(context.Context, Query) (model.List[model.Record], error){"timeline": a.Timeline, "search": a.SearchRecords} {
			var ids []string
			q := query
			for len(ids) < 6 {
				page, err := read(ctx, q)
				if err != nil {
					t.Fatal(err)
				}
				for _, item := range page.Items {
					ids = append(ids, item.ItemID)
				}
				if page.NextCursor == nil {
					break
				}
				q.Cursor = *page.NextCursor
			}
			if got := strings.Join(ids, " "); got != tc.want {
				t.Errorf("%s %s to %s: got %q, want %q", name, tc.start, tc.end, got, tc.want)
			}
		}
	}
}

func TestTimelinePageTieUsesPublicRecordID(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := t.Context()
	const at = "2026-11-24T09:00:00Z"
	op := command("item.create", "normal", "", model.Object{"stream_id": "hypotheses", "definition_version": 1, "fields": model.Object{"title": "Normal", "status": "Draft"}})
	op.EditedAt = at
	applyOK(t, a, op)
	entry := command("item.create", "!entry", "", model.Object{"stream_id": "time_entries", "definition_version": 1, "fields": model.Object{"title": "Entry", "start_time": at}})
	entry.EditedAt = at
	applyOK(t, a, entry)
	q := Query{Limit: 1, Streams: []string{"hypotheses", "time_entries"}}
	first, err := a.Timeline(ctx, q)
	if err != nil || len(first.Items) != 1 || first.NextCursor == nil || !strings.HasPrefix(first.Items[0].ID, "event:") {
		t.Fatalf("expected event first, got %+v, %v", first, err)
	}
	q.Cursor = *first.NextCursor
	second, err := a.Timeline(ctx, q)
	if err != nil || len(second.Items) != 1 || second.NextCursor != nil || second.Items[0].ID != "item:!entry" {
		t.Fatalf("expected time entry next, got %+v, %v", second, err)
	}
}
