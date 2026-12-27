package ingest

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const overviewZone = "UTC"
const overviewStatisticsVersion = "3"

func (a *Archive) overviewStatisticsCurrent(ctx context.Context) bool {
	var version string
	return a.index != nil && a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='overview_daily_version'").Scan(&version) == nil && version == overviewStatisticsVersion
}

// Statistics are derived only during maintenance. Public reads never populate a
// cache by scanning an unbounded archive. The explicit timezone is part of every
// stored bucket; other zones use the existing bounded projection calculation.
func (a *Archive) ensureOverviewStatistics(ctx context.Context) error {
	if a.index == nil {
		return errors.New("overview index required")
	}
	var version string
	if a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='overview_statistics_schema'").Scan(&version) == nil && version == "3" {
		return nil
	}
	tx, e := a.index.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS overview_daily(day INTEGER NOT NULL,source TEXT NOT NULL,metric TEXT NOT NULL,unit TEXT NOT NULL,grp TEXT NOT NULL,metric_day TEXT NOT NULL,method TEXT NOT NULL,n INTEGER NOT NULL,total REAL NOT NULL,last INTEGER NOT NULL,value REAL NOT NULL,sample TEXT NOT NULL,PRIMARY KEY(day,source,metric,unit,grp,metric_day,method));
 CREATE INDEX IF NOT EXISTS overview_mirrors ON overview_projection(json_extract(data,'$.mirrorOf'));
 CREATE TABLE IF NOT EXISTS overview_dirty(start REAL PRIMARY KEY);
 DROP TRIGGER IF EXISTS overview_dirty_insert;
 DROP TRIGGER IF EXISTS overview_dirty_delete;
 DROP TRIGGER IF EXISTS overview_dirty_update;
 CREATE TRIGGER overview_dirty_insert AFTER INSERT ON overview_projection BEGIN
 INSERT INTO overview_dirty SELECT new.start WHERE new.start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 INSERT INTO overview_dirty SELECT start FROM overview_projection WHERE entity=new.entity AND start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 INSERT INTO overview_dirty SELECT start FROM overview_projection WHERE json_extract(data,'$.mirrorOf')=new.entity AND start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 END;
 CREATE TRIGGER overview_dirty_delete AFTER DELETE ON overview_projection BEGIN
 INSERT INTO overview_dirty SELECT old.start WHERE old.start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 INSERT INTO overview_dirty SELECT start FROM overview_projection WHERE entity=old.entity AND start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 INSERT INTO overview_dirty SELECT start FROM overview_projection WHERE json_extract(data,'$.mirrorOf')=old.entity AND start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 END;
 CREATE TRIGGER overview_dirty_update AFTER UPDATE ON overview_projection BEGIN
 INSERT INTO overview_dirty SELECT old.start WHERE old.start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 INSERT INTO overview_dirty SELECT new.start WHERE new.start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 INSERT INTO overview_dirty SELECT start FROM overview_projection WHERE entity IN(old.entity,new.entity) AND start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 INSERT INTO overview_dirty SELECT start FROM overview_projection WHERE json_extract(data,'$.mirrorOf') IN(old.entity,new.entity) AND start IS NOT NULL ON CONFLICT(start) DO NOTHING;
 END;
 INSERT OR REPLACE INTO search_state VALUES('overview_statistics_schema','3');`)
	if e != nil {
		return e
	}
	return tx.Commit()
}

func (a *Archive) preferredMetrics() map[string]bool {
	out := map[string]bool{}
	for _, d := range a.sourceCatalog().definitions {
		for _, c := range d.Calculations {
			if c.ID == "preferred-source-per-day" {
				out[d.ID] = true
			}
		}
	}
	return out
}

// BuildOverviewStatistics upgrades the compact projection in one consistent owned
// transaction. Only sufficient daily statistics persist; source databases remain read-only.
func (a *Archive) BuildOverviewStatistics(ctx context.Context, progress func(int64)) error {
	if !a.OverviewCacheReady(ctx) {
		return errors.New("complete compact overview cache required")
	}
	if e := a.ensureOverviewStatistics(ctx); e != nil {
		return e
	}
	tx, e := a.index.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "DELETE FROM overview_daily"); e != nil {
		return e
	}
	if e = a.buildOverviewDays(ctx, tx, nil, progress); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM overview_dirty; INSERT OR REPLACE INTO search_state VALUES('overview_daily_zone',?),('overview_daily_version',?)", overviewZone, overviewStatisticsVersion); e != nil {
		return e
	}
	return tx.Commit()
}

func (a *Archive) buildOverviewDays(ctx context.Context, tx *sql.Tx, days map[int64]bool, progress func(int64)) error {
	zone, _ := location(overviewZone)
	groups, metrics := map[string]*aggregate{}, map[string]*aggregate{}
	preferred := a.preferredMetrics()
	addCount := func(source string, at time.Time, n int64, sample string) {
		from, to, _ := BucketBounds(at, "day", zone)
		id := StreamID(source)
		key := id + "|" + from.UTC().Format(time.RFC3339Nano)
		g := groups[key]
		if g == nil {
			g = &aggregate{stream: id, start: from, end: to, method: "count", sample: sample}
			groups[key] = g
		}
		g.count += n
	}
	var count int64
	scan := func(lo, hi *int64) error {
		where := currentProjection + " AND i.start IS NOT NULL"
		args := []any{}
		if lo != nil {
			where += " AND i.start>=? AND i.start<?"
			args = append(args, *lo, *hi)
		}
		rows, e := tx.QueryContext(ctx, "SELECT i.key,i.source,i.start,i.data FROM overview_projection i WHERE "+where+" ORDER BY i.start,i.key", args...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var key, source, raw string
			var start float64
			if e = rows.Scan(&key, &source, &start, &raw); e != nil {
				return e
			}
			if e = recordStatistics(key, source, int64(start), raw, "day", zone, preferred, metrics, addCount); e != nil {
				return e
			}
			count++
			if progress != nil && count%10000 == 0 {
				progress(count)
			}
		}
		return rows.Err()
	}
	if days == nil {
		if e := scan(nil, nil); e != nil {
			return e
		}
	} else {
		for day := range days {
			from := time.UnixMilli(day)
			_, to, _ := BucketBounds(from, "day", zone)
			hi := to.UnixMilli()
			if e := scan(&day, &hi); e != nil {
				return e
			}
			if _, e := tx.ExecContext(ctx, "DELETE FROM overview_daily WHERE day=?", day); e != nil {
				return e
			}
		}
	}
	stmt, e := tx.PrepareContext(ctx, "INSERT INTO overview_daily VALUES(?,?,?,?,?,?,?,?,?,?,?,?)")
	if e != nil {
		return e
	}
	defer stmt.Close()
	put := func(g *aggregate) error {
		source := a.sourceCatalog().sources[g.stream]
		_, e := stmt.ExecContext(ctx, g.start.UnixMilli(), source, g.key, g.unit, g.group, g.day, g.method, g.count, g.total, g.last, g.value, g.sample)
		return e
	}
	for _, g := range groups {
		if e = put(g); e != nil {
			return e
		}
	}
	for _, g := range metrics {
		if e = put(g); e != nil {
			return e
		}
	}
	if progress != nil {
		progress(count)
	}
	return nil
}

// RefreshOverviewStatistics recomputes only days affected by projection changes,
// including both ends of date moves and all retained versions of changed entities.
// Dirty markers and statistics are committed together. Incomplete refreshes keep
// their markers, so reads never claim the stale totals are current.
func (a *Archive) RefreshOverviewStatistics(ctx context.Context) error {
	if a.index == nil {
		return nil
	}
	if !a.overviewStatisticsCurrent(ctx) {
		if a.OverviewCacheReady(ctx) {
			return a.BuildOverviewStatistics(ctx, nil)
		}
		return nil
	}
	tx, e := a.index.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = a.refreshOverviewStatisticsTx(ctx, tx); e != nil {
		return e
	}
	return tx.Commit()
}

// cachedOverviewStats returns full calendar days and leaves exact partial-day
// boundaries for the same raw calculation used by fine-grained requests.
func (a *Archive) cachedOverviewStats(ctx context.Context, q Query, resolution string, zone *time.Location, preferred map[string]bool, metrics map[string]*aggregate, addCount func(string, time.Time, int64, string)) ([]Query, bool, error) {
	if a.index == nil || zone.String() != overviewZone || !dailyResolution(resolution) {
		return nil, false, nil
	}
	if !a.overviewStatisticsCurrent(ctx) {
		return nil, false, nil
	}
	lo, hi, edges := fullOverviewDays(q, zone)
	if !lo.Before(hi) {
		return nil, false, nil
	}
	tx, e := a.index.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, false, e
	}
	defer tx.Rollback()
	var dirty bool
	// Include stale entity days outside this interval through their trigger markers.
	if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM overview_dirty WHERE start>=? AND start<?)", lo.UnixMilli(), hi.UnixMilli()).Scan(&dirty); e != nil {
		return nil, false, e
	}
	if dirty {
		return nil, false, errors.New("overview statistics are catching up with source changes")
	}
	sf, sa := a.sourceFilter(q, "source")
	args := append([]any{lo.UnixMilli(), hi.UnixMilli()}, sa...)
	rows, e := tx.QueryContext(ctx, "SELECT day,source,metric,unit,grp,metric_day,method,n,total,last,value,sample FROM overview_daily WHERE day>=? AND day<?"+sf+" ORDER BY day,sample", args...)
	if e != nil {
		return nil, false, e
	}
	for rows.Next() {
		var day int64
		var source string
		g := aggregate{}
		if e = rows.Scan(&day, &source, &g.key, &g.unit, &g.group, &g.day, &g.method, &g.count, &g.total, &g.last, &g.value, &g.sample); e != nil {
			rows.Close()
			return nil, false, e
		}
		at := time.UnixMilli(day)
		if g.method == "count" {
			addCount(source, at, g.count, g.sample)
			continue
		}
		g.first = day
		g.stream = StreamID(source)
		g.start, g.end, _ = BucketBounds(at, resolution, zone)
		g.priority = metricPriority(g.group)
		key := strings.Join([]string{g.stream, g.group, g.key, g.unit, g.start.UTC().Format(time.RFC3339Nano)}, "|")
		if preferred[g.stream] {
			key += "|" + g.day
		}
		dest := metrics[key]
		if dest == nil {
			copy := g
			metrics[key] = &copy
		} else {
			dest.count += g.count
			dest.total += g.total
			if g.last >= dest.last {
				dest.last = g.last
				dest.value = g.value
			}
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, false, e
	}
	if e = tx.Commit(); e != nil {
		return nil, false, e
	}
	return edges, true, nil
}

func dailyResolution(resolution string) bool {
	return strings.Contains("|day|week|month|year|decade|", "|"+resolution+"|")
}

func fullOverviewDays(q Query, zone *time.Location) (time.Time, time.Time, []Query) {
	lo, _, _ := BucketBounds(q.Start, "day", zone)
	if lo.Before(q.Start) {
		_, lo, _ = BucketBounds(lo, "day", zone)
	}
	hi, _, _ := BucketBounds(q.End, "day", zone)
	edges := []Query{}
	if !lo.Before(hi) {
		return lo, hi, []Query{q}
	}
	if q.Start.Before(lo) {
		edge := q
		edge.End = lo
		edges = append(edges, edge)
	}
	if hi.Before(q.End) {
		edge := q
		edge.Start = hi
		edges = append(edges, edge)
	}
	return lo, hi, edges
}

// Journal ingestion publishes projections and their daily totals atomically.
func (a *Archive) refreshOverviewStatisticsTx(ctx context.Context, tx *sql.Tx) error {
	var version string
	if tx.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='overview_daily_version'").Scan(&version) != nil || version != overviewStatisticsVersion {
		return nil
	}
	rows, e := tx.QueryContext(ctx, "SELECT start FROM overview_dirty LIMIT 10000")
	if e != nil {
		return e
	}
	zone, _ := location(overviewZone)
	days := map[int64]bool{}
	starts := []float64{}
	for rows.Next() {
		var start float64
		if e = rows.Scan(&start); e != nil {
			rows.Close()
			return e
		}
		starts = append(starts, start)
		day, _, _ := BucketBounds(time.UnixMilli(int64(start)), "day", zone)
		days[day.UnixMilli()] = true
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if len(starts) == 0 {
		return nil
	}
	if e = a.buildOverviewDays(ctx, tx, days, nil); e != nil {
		return e
	}
	for _, start := range starts {
		if _, e = tx.ExecContext(ctx, "DELETE FROM overview_dirty WHERE start=?", start); e != nil {
			return e
		}
	}
	return nil
}
