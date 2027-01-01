package ingest

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
)

type slotEntry struct {
	streamID string
	startMs  int64
	endMs    int64
	count    int
}

// Slots returns lightweight exact-timestamp card positions for a bounded range so
// the Timeline can render placeholders only where real cards exist while full
// per-stream record payloads are loading.
func (a *Archive) Slots(ctx context.Context, q Query) ([]model.Object, error) {
	if q.Start.IsZero() || q.End.IsZero() || !q.Start.Before(q.End) {
		return nil, errors.New("slots require a valid bounded range")
	}
	const maxSlots = 2000
	byBucket := map[string]*slotEntry{}
	add := func(streamID string, startMs, endMs int64) {
		if endMs < startMs {
			endMs = startMs
		}
		// Coalesce rapid bursts within the same stream & minute while preserving exact
		// first timestamp and full interval span.
		minuteKey := streamID + "|" + strconv.FormatInt(startMs/60000, 10)
		if existing, ok := byBucket[minuteKey]; ok {
			if startMs < existing.startMs {
				existing.startMs = startMs
			}
			if endMs > existing.endMs {
				existing.endMs = endMs
			}
			existing.count++
			return
		}
		if len(byBucket) >= maxSlots {
			return
		}
		byBucket[minuteKey] = &slotEntry{
			streamID: streamID,
			startMs:  startMs,
			endMs:    endMs,
			count:    1,
		}
	}

	if a.records != nil && sourceSelected(q.Streams, a.sourceCatalog().recordSourceIDs) {
		var rows *sql.Rows
		var err error
		if a.OverviewCacheReady(ctx) {
			sf, sa := a.sourceFilter(q, "i.source")
			args := append([]any{float64(recordBound(q.Start)), float64(recordBound(q.End))}, sa...)
			rows, err = a.index.QueryContext(ctx,
				"SELECT i.source,i.start,i.end FROM overview_projection i WHERE "+currentProjection+" AND i.start>=? AND i.start<? AND coalesce(json_extract(i.data,'$.unscheduled'),0)=0 AND NOT (coalesce(json_extract(i.data,'$.dense'),0)=1 AND coalesce(json_array_length(i.data,'$.metrics'),0)>0 AND coalesce(json_extract(i.data,'$.skipMetrics'),0)=0)"+sf+" ORDER BY i.start LIMIT 8000",
				args...)
		} else {
			idxSF, idxSA := a.sourceIndexFilter(q, "json_extract(i.data,'$.source')")
			sf, sa := a.sourceFilter(q, "coalesce(json_extract(i.data,'$.source'),r.source)")
			args := append([]any{float64(recordBound(q.Start)), float64(recordBound(q.End))}, idxSA...)
			args = append(args, sa...)
			rows, err = a.records.QueryContext(ctx,
				"SELECT coalesce(json_extract(i.data,'$.source'),r.source),i.start,i.end FROM timeline_index i INDEXED BY timeline_dates CROSS JOIN records r ON r.key=i.key WHERE "+currentRecordProjection+" AND i.start>=? AND i.start<? AND i.data IS NOT NULL AND coalesce(json_extract(i.data,'$.unscheduled'),0)=0 AND NOT (coalesce(json_extract(i.data,'$.dense'),0)=1 AND coalesce(json_array_length(i.data,'$.metrics'),0)>0 AND coalesce(json_extract(i.data,'$.skipMetrics'),0)=0)"+idxSF+sf+" ORDER BY i.start LIMIT 8000",
				args...)
		}
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var source string
			var start, end sql.NullFloat64
			if err = rows.Scan(&source, &start, &end); err != nil {
				rows.Close()
				return nil, err
			}
			if !start.Valid || source == "" {
				continue
			}
			sMs := int64(start.Float64)
			eMs := sMs
			if end.Valid && int64(end.Float64) > sMs {
				eMs = int64(end.Float64)
			}
			add(StreamID(source), sMs, eMs)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	list := make([]*slotEntry, 0, len(byBucket))
	for _, s := range byBucket {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].startMs != list[j].startMs {
			return list[i].startMs < list[j].startMs
		}
		return list[i].streamID < list[j].streamID
	})

	out := make([]model.Object, 0, len(list))
	for _, s := range list {
		out = append(out, model.Object{
			"stream_id":   s.streamID,
			"start":       time.UnixMilli(s.startMs).UTC().Format(time.RFC3339Nano),
			"end":         time.UnixMilli(s.endMs).UTC().Format(time.RFC3339Nano),
			"count":       strconv.Itoa(s.count),
			"calculation": model.Calculation{ID: "slot", Version: 1},
			"coverage":    model.Object{"complete": true},
		})
	}
	return out, nil
}
