package ingest

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
)

type historyCursor struct {
	Query      string
	Generation string
	Offset     int
}

// HistoryPage exposes every retained revision with a generation/query-bound
// continuation; absent historical snapshots never alias the current item.
func (a *Archive) HistoryPage(ctx context.Context, id string, limit int, token string) (model.List[model.Record], error) {
	page := model.List[model.Record]{Items: []model.Record{}}
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 500 {
		return page, errors.New("history limit must be between 1 and 500")
	}
	prefix, key, ok := strings.Cut(id, ":")
	db := a.pointRecords()
	if !ok || prefix != "record" || db == nil {
		return page, ErrNotFound
	}
	generation, e := a.Generation(ctx)
	if e != nil {
		return page, e
	}
	page.Generation = generation
	cursor := historyCursor{Query: hash("history:" + id + ":" + strconv.Itoa(limit)), Generation: generation}
	if token != "" {
		raw, e := base64.RawURLEncoding.DecodeString(token)
		if e != nil {
			return page, ErrCursorExpired
		}
		var old historyCursor
		if json.Unmarshal(raw, &old) != nil || old.Query != cursor.Query || old.Generation != generation || old.Offset < 0 || old.Offset > 10000000 {
			return page, ErrCursorExpired
		}
		cursor = old
	}
	current, e := a.Record(ctx, id, "")
	hasCurrent := e == nil
	if e != nil && !errors.Is(e, ErrNotFound) {
		return page, e
	}
	offset := cursor.Offset
	if hasCurrent {
		if offset == 0 {
			page.Items = append(page.Items, current)
		} else {
			offset--
		}
	}
	args := []any{key}
	query := "SELECT record,fingerprint FROM versions WHERE key=?"
	if hasCurrent {
		query += " AND fingerprint<>?"
		args = append(args, current.Revision)
	}
	query += " ORDER BY fingerprint LIMIT ? OFFSET ?"
	args = append(args, limit+1, offset)
	rows, e := db.QueryContext(ctx, query, args...)
	if e != nil {
		return page, e
	}
	for rows.Next() {
		var raw, revision string
		if e = rows.Scan(&raw, &revision); e != nil {
			rows.Close()
			return page, e
		}
		record, e := a.record(key, raw, revision, "", sql.NullFloat64{}, sql.NullFloat64{})
		if e == nil {
			temporal := obj(obj(obj(record.Payload, "original"), "fields"), "temporal")
			record.EventTime = timestamp(str(temporal, "event_time"))
			record.EndTime = record.EventTime
		}
		if e != nil {
			rows.Close()
			return page, e
		}
		page.Items = append(page.Items, record)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return page, e
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		cursor.Offset += limit
		raw, _ := json.Marshal(cursor)
		next := base64.RawURLEncoding.EncodeToString(raw)
		page.NextCursor = &next
	}
	after, e := a.Generation(ctx)
	if e != nil {
		return page, e
	}
	if after != generation {
		return model.List[model.Record]{Items: []model.Record{}}, ErrCursorExpired
	}
	return page, nil
}
