package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/open-source-life/open-source-life/internal/model"
)

// compactProjectionObject retains sufficient input for the same count/metric functions
// used by live overview, omitting long text/media previews from the range index.
func compactProjectionObject(p model.Object) (string, error) {
	out := model.Object{}
	for _, key := range []string{"group", "metrics", "skipMetrics", "dense", "unscheduled", "mirrorOf"} {
		if v, ok := p[key]; ok {
			out[key] = v
		}
	}
	b, e := json.Marshal(out)
	return string(b), e
}

func compactProjection(raw string) (string, error) {
	p, e := decode(raw)
	if e != nil {
		return "", e
	}
	return compactProjectionObject(p)
}
func (a *Archive) OverviewCacheReady(ctx context.Context) bool {
	if a.index == nil {
		return false
	}
	var complete string
	a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='overview_complete'").Scan(&complete)
	return complete == "true"
}

// BuildOverviewCache is explicit maintenance over a consistent source snapshot.
// The cache contains projections, not raw source records or conversation bodies.
func (a *Archive) BuildOverviewCache(ctx context.Context, progress func(int64)) error {
	if a.index == nil || a.records == nil {
		return errors.New("source and index required")
	}
	if _, e := a.index.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS overview_projection(key TEXT PRIMARY KEY,source TEXT NOT NULL,start REAL,end REAL,entity TEXT,kind TEXT,observed TEXT,data TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS overview_dates ON overview_projection(start,source);
 CREATE INDEX IF NOT EXISTS overview_entities ON overview_projection(entity,observed);
 DROP TRIGGER IF EXISTS overview_dirty_insert;
 DROP TRIGGER IF EXISTS overview_dirty_delete;
 DROP TRIGGER IF EXISTS overview_dirty_update;
 DELETE FROM search_state WHERE key IN ('overview_daily_version','overview_statistics_schema');
 INSERT OR REPLACE INTO search_state VALUES('overview_complete','false');
 DELETE FROM overview_projection;`); e != nil {
		return e
	}
	tx, e := a.records.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var checkpoint, epoch string
	var seq int64
	if e = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&checkpoint); e != nil {
		return e
	}
	if e = tx.QueryRowContext(ctx, "SELECT value FROM osl_journal_meta WHERE key='epoch'").Scan(&epoch); e == nil {
		if e = tx.QueryRowContext(ctx, "SELECT coalesce(max(sequence),0) FROM osl_change_journal").Scan(&seq); e != nil {
			return e
		}
	}
	var last, count int64
	for {
		rows, e := tx.QueryContext(ctx, "SELECT rowid,key,start,end,entity,kind,observed,data FROM timeline_index WHERE rowid>? ORDER BY rowid LIMIT 1000", last)
		if e != nil {
			return e
		}
		type row struct {
			rowid                  int64
			key, data              string
			start, end             sql.NullFloat64
			entity, kind, observed sql.NullString
		}
		batch := []row{}
		for rows.Next() {
			var r row
			if e = rows.Scan(&r.rowid, &r.key, &r.start, &r.end, &r.entity, &r.kind, &r.observed, &r.data); e != nil {
				rows.Close()
				return e
			}
			batch = append(batch, r)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if len(batch) == 0 {
			break
		}
		target, e := a.index.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		for _, r := range batch {
			p, e := decode(r.data)
			if e != nil {
				target.Rollback()
				return e
			}
			original := str(p, "source")
			if original == "" {
				if e = tx.QueryRowContext(ctx, "SELECT source FROM records WHERE key=?", r.key).Scan(&original); errors.Is(e, sql.ErrNoRows) {
					last = r.rowid
					continue
				} else if e != nil {
					target.Rollback()
					return e
				}
			}

			compact, e := compactProjectionObject(p)
			if e != nil {
				target.Rollback()
				return e
			}
			if _, e = target.ExecContext(ctx, "INSERT OR REPLACE INTO overview_projection VALUES(?,?,?,?,?,?,?,?)", r.key, original, r.start, r.end, r.entity, r.kind, r.observed, compact); e != nil {
				target.Rollback()
				return e
			}
			if _, e = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_metadata SELECT key,rowid,?,?,? FROM search_documents WHERE key=?", original, r.start, r.end, r.key); e != nil {
				target.Rollback()
				return e
			}
			last = r.rowid
			count++
		}
		if e = target.Commit(); e != nil {
			return e
		}
		if progress != nil {
			progress(count)
		}
	}
	missing, e := a.index.QueryContext(ctx, "SELECT d.key FROM search_documents d LEFT JOIN search_metadata m ON m.key=d.key WHERE m.key IS NULL")
	if e != nil {
		return e
	}
	missingKeys := []string{}
	for missing.Next() {
		var k string
		if e = missing.Scan(&k); e != nil {
			missing.Close()
			return e
		}
		missingKeys = append(missingKeys, k)
	}
	e = missing.Err()
	missing.Close()
	if e != nil {
		return e
	}
	for i := 0; i < len(missingKeys); i += 1000 {
		endIdx := i + 1000
		if endIdx > len(missingKeys) {
			endIdx = len(missingKeys)
		}
		target, e := a.index.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		for _, key := range missingKeys[i:endIdx] {
			var label string
			var start, end sql.NullFloat64
			e = tx.QueryRowContext(ctx, "SELECT coalesce(json_extract(i.data,'$.source'),r.source),i.start,i.end FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE r.key=?", key).Scan(&label, &start, &end)
			if errors.Is(e, sql.ErrNoRows) {
				continue
			}
			if e != nil {
				target.Rollback()
				return e
			}
			if _, e = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_metadata SELECT key,rowid,?,?,? FROM search_documents WHERE key=?", label, start, end, key); e != nil {
				target.Rollback()
				return e
			}
		}
		if e = target.Commit(); e != nil {
			return e
		}
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	_, e = a.index.ExecContext(ctx, "INSERT OR REPLACE INTO search_state VALUES('overview_complete','true'),('search_metadata_complete','true'),('overview_checkpoint',?),('overview_journal_epoch',?),('overview_journal_sequence',?)", checkpoint, epoch, fmt.Sprint(seq))
	if e != nil {
		return e
	}
	return a.BuildOverviewStatistics(ctx, nil)
}
func updateOverviewRecord(ctx context.Context, source, target *sql.Tx, key string) error {
	var label, raw string
	var start, end sql.NullFloat64
	var entity, kind, observed sql.NullString
	e := source.QueryRowContext(ctx, "SELECT coalesce(json_extract(i.data,'$.source'),r.source),i.start,i.end,i.entity,i.kind,i.observed,i.data FROM records r JOIN timeline_index i ON i.key=r.key WHERE r.key=?", key).Scan(&label, &start, &end, &entity, &kind, &observed, &raw)
	if errors.Is(e, sql.ErrNoRows) {
		_, e = target.ExecContext(ctx, "DELETE FROM overview_projection WHERE key=?", key)
		return e
	}
	if e != nil {
		return e
	}
	compact, e := compactProjection(raw)
	if e != nil {
		return e
	}
	_, e = target.ExecContext(ctx, "INSERT INTO overview_projection VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET source=excluded.source,start=excluded.start,end=excluded.end,entity=excluded.entity,kind=excluded.kind,observed=excluded.observed,data=excluded.data", key, label, start, end, entity, kind, observed, compact)
	return e
}
