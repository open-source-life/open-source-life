package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
)

func historyQuery(kind, id string, options []Query) Query {
	q := Query{Scope: kind, StreamID: id}
	if len(options) > 0 {
		q.Limit, q.Cursor = options[0].Limit, options[0].Cursor
	}
	return q
}

// readHistoryPage applies the same generation-bound, bounded pagination to each
// immutable/current-history table. SQL is selected by compiled callers only.
func readHistoryPage[T any](ctx context.Context, a *App, q Query, statement string, args ...any) (model.List[T], error) {
	out := model.List[T]{Items: []T{}}
	limit, offset, generation, err := a.page(ctx, q)
	if err != nil {
		return out, err
	}
	out.Generation = generation
	args = append(args, limit+1, offset)
	rows, err := a.Store.DB.QueryContext(ctx, statement+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var value T
		if err = rows.Scan(&raw); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(raw), &value); err != nil {
			return out, err
		}
		out.Items = append(out.Items, value)
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.NextCursor = next(q, generation, offset+limit)
	}
	return out, rows.Err()
}

func (a *App) History(ctx context.Context, id string, options ...Query) (model.List[model.Event], error) {
	return readHistoryPage[model.Event](ctx, a, historyQuery("item-history", id, options), "SELECT json_set(json,'$.sequence',CAST(seq AS TEXT)) FROM events WHERE item_id=? AND kind NOT IN ('draft.save','preferences.update','source.changed') ORDER BY seq DESC", id)
}

func (a *App) RecordHistory(ctx context.Context, id string, options ...Query) (model.List[model.Record], error) {
	return a.recordHistory(ctx, id, options...)
}

func (a *App) recordHistory(ctx context.Context, id string, options ...Query) (model.List[model.Record], error) {
	q := historyQuery("record-history", id, options)
	if strings.HasPrefix(id, "item:") {
		page, err := readHistoryPage[model.Item](ctx, a, q, "SELECT json FROM revisions WHERE item_id=? ORDER BY rowid DESC", strings.TrimPrefix(id, "item:"))
		out := model.List[model.Record]{Items: []model.Record{}, Generation: page.Generation, NextCursor: page.NextCursor}
		for _, item := range page.Items {
			out.Items = append(out.Items, ItemRecord(item))
		}
		return out, err
	}
	if strings.HasPrefix(id, "event:") {
		var itemID string
		if err := a.Store.DB.QueryRowContext(ctx, "SELECT item_id FROM events WHERE id=? AND kind NOT IN ('draft.save','preferences.update','source.changed')", strings.TrimPrefix(id, "event:")).Scan(&itemID); err != nil {
			return model.List[model.Record]{Items: []model.Record{}}, fault("not_found", "Event unavailable")
		}
		page, err := readHistoryPage[model.Event](ctx, a, q, "SELECT json FROM events WHERE item_id=? AND kind NOT IN ('draft.save','preferences.update','source.changed') ORDER BY seq DESC", itemID)
		out := model.List[model.Record]{Items: []model.Record{}, Generation: page.Generation, NextCursor: page.NextCursor}
		for _, event := range page.Items {
			var payload model.Object
			if err := json.Unmarshal(event.Snapshot, &payload); err != nil {
				return out, err
			}
			var at *string
			if event.EventTime != "" {
				value := event.EventTime
				at = &value
			}
			out.Items = append(out.Items, model.Record{ID: "event:" + event.ID, ItemID: event.ItemID, StreamID: event.StreamID, DefinitionVersion: intValue(payload, "definition_version"), DefinitionRevision: stringValue(payload, "definition_revision"), SchemaVersion: 1, Origin: "authored", EventTime: at, Revision: event.Revision, Payload: payload, Provenance: model.Object{"kind": event.Kind}, Media: []model.Media{}})
		}
		return out, err
	}
	return model.List[model.Record]{Items: []model.Record{}}, fault("not_found", "Record unavailable")
}
