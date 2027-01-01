package app

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Authored items and events are first-class Timeline data.
const authoredTimelineSQL = `
 SELECT 'event' kind,json,event_time at,id,json_extract(json,'$.stream_id') stream FROM events e
 WHERE coalesce(json_extract(json,'$.stream_id'),'')!='' AND kind NOT IN ('record.import','preferences.update','source.changed')
 AND NOT EXISTS (SELECT 1 FROM items i WHERE i.id=e.item_id AND
 (i.deleted=1 OR i.revision!=e.revision OR i.stream_id IN ('time_entries','mood')))
 UNION ALL SELECT 'item',json,json_extract(json,'$.fields.start_time'),id,stream_id FROM items
 WHERE deleted=0 AND stream_id='time_entries' AND coalesce(json_extract(json,'$.fields.start_time'),'')!=''
 UNION ALL SELECT 'item',json,coalesce(nullif(json_extract(json,'$.fields.recorded_at'),''), updated_at),id,stream_id FROM items
 WHERE deleted=0 AND stream_id='mood' AND coalesce(nullif(json_extract(json,'$.fields.recorded_at'),''), updated_at)!=''
`

type TimelinePoint struct{ ID, Stream, At string }

// Stored UTC timestamps use RFC3339Nano. "12Z" sorts after "12.001Z" as
// plain text. Seek the indexed whole seconds, then compare any fractional
// bounds without the terminator. Keep the end of each window exclusive.
func timelineWindow(start, end string) (string, []any) {
	var where string
	var args []any
	for _, bound := range []struct{ raw, op string }{{start, ">="}, {end, "<"}} {
		if bound.raw == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, bound.raw)
		if err != nil {
			where += " AND at" + bound.op + "?"
			args = append(args, bound.raw)
			continue
		}
		edge := at.UTC().Truncate(time.Second)
		if bound.op == "<" && at.Nanosecond() != 0 {
			edge = edge.Add(time.Second)
		}
		where += " AND at" + bound.op + "?"
		args = append(args, edge.Format("2006-01-02T15:04:05"))
		if at.Nanosecond() != 0 {
			where += " AND rtrim(at,'Z')" + bound.op + "?"
			args = append(args, strings.TrimSuffix(at.UTC().Format(time.RFC3339Nano), "Z"))
		}
	}
	return where, args
}

func (a *App) TimelinePoints(ctx context.Context, start, end string) ([]TimelinePoint, error) {
	window, bounds := timelineWindow(start, end)
	rows, err := a.Store.Read().QueryContext(ctx, "SELECT id,stream,at FROM ("+authoredTimelineSQL+") WHERE 1=1"+window, bounds...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []TimelinePoint{}
	for rows.Next() {
		var p TimelinePoint
		if err = rows.Scan(&p.ID, &p.Stream, &p.At); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

// TimelineBounds returns the earliest and latest known authored timeline timestamps
// via indexed seeks so the Timeline canvas height is fixed up front.
func (a *App) TimelineBounds(ctx context.Context) (time.Time, time.Time, bool) {
	var minT, maxT time.Time
	var ok bool
	consider := func(raw string) {
		if raw == "" {
			return
		}
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			t, err = time.Parse("2006-01-02T15:04:05", raw)
			if err != nil {
				return
			}
		}
		t = t.UTC()
		if !ok {
			minT, maxT, ok = t, t, true
			return
		}
		if t.Before(minT) {
			minT = t
		}
		if t.After(maxT) {
			maxT = t
		}
	}
	minISO := "1970-01-02T00:00:00Z"
	maxISO := time.Now().UTC().AddDate(20, 0, 0).Format(time.RFC3339)
	// Only compare fractions within the first or last second of each index.
	for _, timestamps := range []string{
		"SELECT event_time FROM events",
		"SELECT json_extract(json,'$.fields.start_time') FROM items WHERE deleted=0 AND stream_id='time_entries'",
		"SELECT coalesce(nullif(json_extract(json,'$.fields.recorded_at'),''), updated_at) FROM items WHERE deleted=0 AND stream_id='mood'",
	} {
		for _, order := range []string{"ASC", "DESC"} {
			var raw sql.NullString
			query := `WITH stamps(at) AS NOT MATERIALIZED (` + timestamps + `),
				edge AS (SELECT substr(at,1,19) AS stamp FROM stamps
					WHERE at>=? AND at<=? ORDER BY at ` + order + ` LIMIT 1)
				SELECT at FROM edge CROSS JOIN stamps
				WHERE at>=stamp AND at<=stamp||'Z'
				ORDER BY rtrim(at,'Z') ` + order + ` LIMIT 1`
			if a.Store.Read().QueryRowContext(ctx, query, minISO, maxISO).Scan(&raw) == nil && raw.Valid {
				consider(raw.String)
			}
		}
	}
	return minT, maxT, ok
}
