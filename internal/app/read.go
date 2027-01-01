package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/open-source-life/open-source-life/internal/embeddings"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
)

type Query struct {
	StreamID, Search, Start, End, Cursor, Scope string
	Limit                                       int
	Streams                                     []string
	Deleted                                     bool
	Filters                                     map[string]string
}
type cursor struct {
	Generation, Query string
	Offset            int
}

func (a *App) page(ctx context.Context, q Query) (int, int, string, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	gen := a.ReadGeneration(ctx)
	binding := q
	binding.Cursor = ""
	key := JSON(binding)
	offset := 0
	if q.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		var c cursor
		if err != nil || json.Unmarshal(b, &c) != nil || c.Query != key {
			return 0, 0, "", fault("invalid_cursor", "Cursor belongs to a different query")
		}
		if c.Generation != gen {
			return 0, 0, "", fault("cursor_expired", "Data changed; restart this query")
		}
		offset = c.Offset
		if offset < 0 {
			return 0, 0, "", fault("invalid_cursor", "Invalid offset")
		}
	}
	return limit, offset, gen, nil
}
func next(q Query, gen string, offset int) *string {
	q.Cursor = ""
	v := base64.RawURLEncoding.EncodeToString([]byte(JSON(cursor{gen, JSON(q), offset})))
	return &v
}

// AtOffset resumes a merged read after the authored rows actually returned.
func (q Query) AtOffset(generation string, offset int) Query {
	q.Cursor = ""
	if offset > 0 {
		q.Cursor = *next(q, generation, offset)
	}
	return q
}
func (a *App) Items(ctx context.Context, q Query) (model.List[model.Item], error) {
	out := model.List[model.Item]{Items: []model.Item{}}
	limit, offset, gen, err := a.page(ctx, q)
	if err != nil {
		return out, err
	}
	out.Generation = gen
	where := " WHERE 1=1"
	args := []any{}
	if !q.Deleted {
		where += " AND i.deleted=0"
	}
	if q.StreamID != "" {
		where += " AND i.stream_id=?"
		args = append(args, q.StreamID)
	}
	for field, value := range q.Filters {
		if strings.ContainsAny(field, "\x00[]\"' ") {
			return out, fault("invalid_filter", "Invalid field filter")
		}
		where += " AND json_extract(i.json,?)=?"
		args = append(args, "$.fields."+field, value)
	}
	var vecIDs []string
	if q.Search != "" {
		var streams []string
		if q.StreamID != "" {
			streams = []string{q.StreamID}
		}
		vecIDs = a.semanticDocIDs(ctx, q.Search, "item", streams, max(limit*3, 60))
		clause, cArgs := hybridSearchClause("i.id", q.Search, vecIDs)
		where += " AND " + clause
		args = append(args, cArgs...)
	}
	orderBy := " ORDER BY i.updated_at DESC,json_extract(i.json,'$.fields.title') COLLATE NOCASE,i.id"
	if q.StreamID == "time_entries" {
		orderBy = " ORDER BY json_extract(i.json,'$.fields.start_time') DESC,i.id"
	} else if q.StreamID == "mood" {
		orderBy = " ORDER BY coalesce(nullif(json_extract(i.json,'$.fields.recorded_at'),''), i.updated_at) DESC,i.id"
	}
	if len(vecIDs) > 0 {
		ftsIDs := a.ftsItemIDs(ctx, q.Search)
		rows, err := a.Store.Read().QueryContext(ctx, "SELECT i.json FROM items i"+where+orderBy, args...)
		if err != nil {
			return out, err
		}
		byID := map[string]model.Item{}
		var fallbackOrder []string
		for rows.Next() {
			var raw string
			var item model.Item
			if err = rows.Scan(&raw); err != nil {
				rows.Close()
				return out, err
			}
			if err = json.Unmarshal([]byte(raw), &item); err != nil {
				rows.Close()
				return out, err
			}
			byID[item.ID] = item
			fallbackOrder = append(fallbackOrder, item.ID)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		fused := embeddings.FuseRRF(ftsIDs, vecIDs, 60)
		ordered := make([]model.Item, 0, len(byID))
		seen := make(map[string]bool, len(byID))
		for _, id := range fused {
			if it, ok := byID[id]; ok && !seen[id] {
				seen[id] = true
				ordered = append(ordered, it)
			}
		}
		for _, id := range fallbackOrder {
			if !seen[id] {
				ordered = append(ordered, byID[id])
			}
		}
		if offset < len(ordered) {
			end := offset + limit
			if end < len(ordered) {
				out.NextCursor = next(q, gen, end)
			} else {
				end = len(ordered)
			}
			out.Items = ordered[offset:end]
		}
		return out, nil
	}
	args = append(args, limit+1, offset)
	rows, err := a.Store.Read().QueryContext(ctx, "SELECT i.json FROM items i"+where+orderBy+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var item model.Item
		if err = rows.Scan(&raw); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.NextCursor = next(q, gen, offset+limit)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, nil
}
func quoteFTS(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func (a *App) semanticDocIDs(ctx context.Context, query, kind string, streams []string, limit int) []string {
	if a == nil || a.Embeddings == nil || !a.Embeddings.Enabled(ctx) || strings.TrimSpace(query) == "" {
		return nil
	}
	hits, err := a.Embeddings.Search(ctx, query, kind, streams, limit)
	if err != nil || len(hits) == 0 {
		return nil
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.DocID
	}
	return ids
}

func (a *App) ftsItemIDs(ctx context.Context, query string) []string {
	if strings.TrimSpace(query) == "" {
		return nil
	}
	rows, err := a.Store.Read().QueryContext(ctx, "SELECT id FROM search WHERE search MATCH ? ORDER BY bm25(search) LIMIT 200", quoteFTS(query))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func hybridSearchClause(idCol, query string, vecIDs []string) (string, []any) {
	if len(vecIDs) == 0 {
		return idCol + " IN (SELECT id FROM search WHERE search MATCH ?)", []any{quoteFTS(query)}
	}
	marks := make([]string, len(vecIDs))
	args := make([]any, 0, 1+len(vecIDs))
	args = append(args, quoteFTS(query))
	for i, id := range vecIDs {
		marks[i] = "?"
		args = append(args, id)
	}
	return "(" + idCol + " IN (SELECT id FROM search WHERE search MATCH ?) OR " + idCol + " IN (" + strings.Join(marks, ",") + "))", args
}
func (a *App) Preferences(ctx context.Context) model.Object {
	return a.preferences(ctx, false)
}
func (a *App) OwnerPreferences(ctx context.Context) model.Object {
	return a.preferences(ctx, true)
}
func (a *App) preferences(ctx context.Context, owner bool) model.Object {
	out := model.Object{}
	query := "SELECT key,json FROM preferences"
	if !owner {
		query += " WHERE key='timeline'"
	}
	rows, err := a.Store.Read().QueryContext(ctx, query)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var key, raw string
		rows.Scan(&key, &raw)
		var v model.Object
		json.Unmarshal([]byte(raw), &v)
		out[key] = v
	}
	return out
}

// Match model.RecordBefore even if a page boundary splits a timestamp tie.
// Events and items receive their public ID prefix on read.
const recordPageOrder = ` ORDER BY nullif(rtrim(at,'Z'),'') DESC, kind||':'||id LIMIT ? OFFSET ?`

func (a *App) Timeline(ctx context.Context, q Query) (model.List[model.Record], error) {
	out := model.List[model.Record]{Items: []model.Record{}}
	limit, offset, gen, err := a.page(ctx, q)
	if err != nil {
		return out, err
	}
	out.Generation = gen
	where := " WHERE 1=1"
	args := []any{}
	window, bounds := timelineWindow(q.Start, q.End)
	where += window
	args = append(args, bounds...)
	if len(q.Streams) > 0 {
		marks := []string{}
		for _, id := range q.Streams {
			marks = append(marks, "?")
			args = append(args, id)
		}
		where += " AND stream IN (" + strings.Join(marks, ",") + ")"
	}
	args = append(args, limit+1, offset)
	rows, err := a.Store.Read().QueryContext(ctx, `SELECT kind,json FROM (`+authoredTimelineSQL+`)`+where+recordPageOrder, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, raw string
		if err = rows.Scan(&kind, &raw); err != nil {
			return out, err
		}
		var record model.Record
		if kind == "item" {
			var item model.Item
			json.Unmarshal([]byte(raw), &item)
			record = ItemRecord(item)
		} else {
			var event model.Event
			json.Unmarshal([]byte(raw), &event)
			var payload model.Object
			json.Unmarshal(event.Snapshot, &payload)
			defVer := intValue(payload, "definition_version")
			if defVer == 0 {
				defVer = 1
			}
			record = model.Record{ID: "event:" + event.ID, ItemID: event.ItemID, StreamID: event.StreamID, DefinitionVersion: defVer, DefinitionRevision: stringValue(payload, "definition_revision"), SchemaVersion: 1, Origin: "authored", EventTime: &event.EventTime, Revision: event.Revision, Payload: payload, Provenance: model.Object{"kind": event.Kind, "operation_id": event.OperationID}, Media: []model.Media{}}
		}
		out.Items = append(out.Items, record)
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.NextCursor = next(q, gen, offset+limit)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, nil
}
func ItemRecord(item model.Item) model.Record {
	payload := model.Object{"fields": item.Fields, "body": item.Body, "title": item.Fields["title"]}
	var at *string
	var end *string
	if item.UpdatedAt != "" {
		v := item.UpdatedAt
		at = &v
	}
	if item.StreamID == "time_entries" {
		if start := stringValue(item.Fields, "start_time"); start != "" {
			at = &start
		}
		if stop := stringValue(item.Fields, "end_time"); stop != "" {
			end = &stop
			payload["status"] = "tracked"
		} else {
			payload["status"] = "running"
		}
		if project := stringValue(item.Fields, "project"); project != "" {
			payload["project"] = project
		}
		if color := stringValue(item.Fields, "project_color"); color != "" {
			payload["project_color"] = color
		}
	}
	if item.StreamID == "mood" {
		if recorded := stringValue(item.Fields, "recorded_at"); recorded != "" {
			at = &recorded
		}
		for _, k := range []string{"emotion", "core", "secondary", "ring", "emotions", "valence", "arousal", "value"} {
			if v, ok := item.Fields[k]; ok {
				payload[k] = v
			}
		}
	}
	return model.Record{ID: "item:" + item.ID, ItemID: item.ID, StreamID: item.StreamID, DefinitionVersion: item.DefinitionVersion, DefinitionRevision: item.DefinitionRevision, SchemaVersion: 1, Origin: "authored", EventTime: at, EndTime: end, Revision: item.Revision, Payload: payload, Provenance: model.Object{}, Media: []model.Media{}}
}
func (a *App) SearchRecords(ctx context.Context, q Query) (model.List[model.Record], error) {
	out := model.List[model.Record]{Items: []model.Record{}}
	limit, offset, gen, err := a.page(ctx, q)
	if err != nil {
		return out, err
	}
	out.Generation = gen
	if strings.TrimSpace(q.Search) == "" && q.Scope != "undated" {
		return out, fault("invalid_query", "Search text is required")
	}
	where := " WHERE 1=1"
	args := []any{}
	if strings.TrimSpace(q.Search) != "" {
		streams := q.Streams
		if q.StreamID != "" && len(streams) == 0 {
			streams = []string{q.StreamID}
		}
		vecIDs := a.semanticDocIDs(ctx, q.Search, "item", streams, max(limit*3, 60))
		clause, cArgs := hybridSearchClause("id", q.Search, vecIDs)
		where += " AND " + clause
		args = append(args, cArgs...)
	}
	if q.StreamID != "" {
		where += " AND stream_id=?"
		args = append(args, q.StreamID)
	}
	if len(q.Streams) > 0 {
		marks := []string{}
		for _, id := range q.Streams {
			marks = append(marks, "?")
			args = append(args, id)
		}
		where += " AND stream_id IN (" + strings.Join(marks, ",") + ")"
	}
	if q.Scope == "undated" {
		where += " AND (at IS NULL OR at='')"
	}
	if q.Scope == "dated" {
		where += " AND at IS NOT NULL AND at!=''"
	}
	window, bounds := timelineWindow(q.Start, q.End)
	where += window
	args = append(args, bounds...)
	args = append(args, limit+1, offset)
	rows, err := a.Store.Read().QueryContext(ctx, `SELECT kind,json FROM (
 SELECT 'item' kind,id,stream_id,json,CASE
  WHEN stream_id='time_entries' THEN json_extract(json,'$.fields.start_time')
  WHEN stream_id='mood' THEN coalesce(nullif(json_extract(json,'$.fields.recorded_at'),''), updated_at)
  ELSE updated_at END at FROM items WHERE deleted=0)`+where+recordPageOrder, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, raw string
		rows.Scan(&kind, &raw)
		var item model.Item
		json.Unmarshal([]byte(raw), &item)
		out.Items = append(out.Items, ItemRecord(item))
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.NextCursor = next(q, gen, offset+limit)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, nil
}
func (a *App) Record(ctx context.Context, id, rev string) (model.Record, error) {
	if strings.HasPrefix(id, "item:") {
		item, err := a.Item(ctx, strings.TrimPrefix(id, "item:"), rev)
		return ItemRecord(item), err
	}
	if strings.HasPrefix(id, "event:") {
		var raw string
		err := a.Store.Read().QueryRowContext(ctx, "SELECT json FROM events WHERE id=? AND kind NOT IN ('preferences.update','source.changed')", strings.TrimPrefix(id, "event:")).Scan(&raw)
		if err != nil {
			return model.Record{}, fault("not_found", "Event unavailable")
		}
		var e model.Event
		json.Unmarshal([]byte(raw), &e)
		if rev != "" && rev != e.Revision {
			return model.Record{}, fault("historical_unavailable", "Requested historical version unavailable")
		}
		var payload model.Object
		json.Unmarshal(e.Snapshot, &payload)
		record := model.Record{ID: id, ItemID: e.ItemID, StreamID: e.StreamID, DefinitionVersion: intValue(payload, "definition_version"), DefinitionRevision: stringValue(payload, "definition_revision"), SchemaVersion: 1, Origin: "authored", EventTime: &e.EventTime, Revision: e.Revision, Payload: payload, Provenance: model.Object{"kind": e.Kind}, Media: []model.Media{}}
		return record, nil
	}
	return model.Record{}, fault("not_found", "Record unavailable")
}
func (a *App) ImportItem(ctx context.Context, item model.Item) error {
	return a.commitEdit(ctx, func(tx *sql.Tx) ([]mesh.LocalOp, error) {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM items WHERE id=?", item.ID).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, nil
		}
		if item.DefinitionRevision == "" {
			if d, e := lookupDefinition(ctx, tx, item.StreamID, item.DefinitionVersion, ""); e == nil {
				item.DefinitionRevision = d.Revision
			}
		}
		if item.Revision == "" {
			item.Revision = "import:" + item.ID
		}
		item.SyncStatus = "synced"
		hlc := a.nextHLC()
		if err := saveItem(ctx, tx, item, hlc); err != nil {
			return nil, err
		}
		return []mesh.LocalOp{{HLC: hlc, Kind: mesh.KindItemPut, EntityID: item.ID, Payload: item}}, nil
	})
}
