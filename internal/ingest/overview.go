package ingest

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
	"github.com/open-source-life/open-source-life/internal/model"
)

var zones sync.Map

func location(name string) (*time.Location, error) {
	if name == "" {
		name = "UTC"
	}
	if value, ok := zones.Load(name); ok {
		return value.(*time.Location), nil
	}
	zone, e := time.LoadLocation(name)
	if e == nil {
		zones.Store(name, zone)
	}
	return zone, e
}
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("osl_calendar_bucket", 3, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		raw, ok := args[0].(string)
		if !ok || raw == "" {
			return nil, nil
		}
		resolution, _ := args[1].(string)
		timezone, _ := args[2].(string)
		zone, e := location(timezone)
		if e != nil {
			return nil, e
		}
		at, e := time.Parse(time.RFC3339Nano, raw)
		if e != nil {
			return nil, nil
		}
		start, _, e := BucketBounds(at, resolution, zone)
		if e != nil {
			return nil, e
		}
		return start.UTC().Format(time.RFC3339Nano), nil
	})
}

// BucketBounds uses calendar arithmetic, including 23/25-hour DST days. Inputs
// are instants; unknown/date-only source event times are excluded, not fabricated.
func BucketBounds(at time.Time, resolution string, zone *time.Location) (time.Time, time.Time, error) {
	if zone == nil {
		zone = time.UTC
	}
	at = at.In(zone)
	y, m, d := at.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, zone)
	switch resolution {
	case "hour":
		start = time.Date(y, m, d, at.Hour(), 0, 0, 0, zone)
		return start, start.Add(time.Hour), nil
	case "3h", "6h", "12h":
		hours, _ := strconv.Atoi(strings.TrimSuffix(resolution, "h"))
		start = time.Date(y, m, d, at.Hour()/hours*hours, 0, 0, 0, zone)
		return start, start.Add(time.Duration(hours) * time.Hour), nil
	case "day":
		return start, start.AddDate(0, 0, 1), nil
	case "week":
		days := (int(start.Weekday()) + 6) % 7
		start = start.AddDate(0, 0, -days)
		return start, start.AddDate(0, 0, 7), nil
	case "month":
		start = time.Date(y, m, 1, 0, 0, 0, 0, zone)
		return start, start.AddDate(0, 1, 0), nil
	case "year":
		start = time.Date(y, 1, 1, 0, 0, 0, 0, zone)
		return start, start.AddDate(1, 0, 0), nil
	case "decade":
		start = time.Date(y/10*10, 1, 1, 0, 0, 0, 0, zone)
		return start, start.AddDate(10, 0, 0), nil
	default:
		return time.Time{}, time.Time{}, errors.New("unsupported overview resolution")
	}
}

type aggregate struct {
	stream, key, unit, method, group string
	start, end                       time.Time
	count                            int64
	total, value                     float64
	last, first                      int64
	sample                           string
	priority                         string
	day                              string
}

func (a *Archive) Overview(ctx context.Context, q Query, resolution string) ([]model.Object, error) {
	out := []model.Object{}
	if q.Start.IsZero() || q.End.IsZero() || !q.Start.Before(q.End) {
		return nil, errors.New("overview requires a valid bounded range")
	}
	zone, e := location(q.Timezone)
	if e != nil {
		return nil, e
	}
	lo, _, e := BucketBounds(q.Start, resolution, zone)
	if e != nil {
		return nil, e
	}
	for n, t := 0, lo; t.Before(q.End); n++ {
		if n >= 512 {
			return nil, errors.New("choose a coarser resolution for this range")
		}
		_, t, e = BucketBounds(t, resolution, zone)
		if e != nil {
			return nil, e
		}
	}
	generation, e := a.QueryGeneration(ctx, q)
	if e != nil {
		return nil, e
	}
	groups := map[string]*aggregate{}
	metrics := map[string]*aggregate{}
	preferred := a.preferredMetrics()
	addCount := func(source string, start time.Time, count int64, sample string) {
		from, to, _ := BucketBounds(start, resolution, zone)
		id := StreamID(source)
		key := id + "|" + from.UTC().Format(time.RFC3339Nano)
		g := groups[key]
		if g == nil {
			g = &aggregate{stream: id, start: from, end: to, method: "count", sample: sample, first: start.UnixMilli()}
			groups[key] = g
		}
		if sample != "" && start.UnixMilli() < g.first {
			g.sample = sample
			g.first = start.UnixMilli()
		}
		g.count += count
	}
	recordRanges := []Query{q}
	if edges, cached, err := a.cachedOverviewStats(ctx, q, resolution, zone, preferred, metrics, addCount); err != nil {
		return nil, err
	} else if cached {
		recordRanges = edges
	}
	if a.records != nil {
		for _, q := range recordRanges {
			if q.End.Sub(q.Start) > 7*24*time.Hour {
				return nil, errors.New("wide overview statistics are not prepared for this timezone")
			}
			where := "i.start>=? AND i.start<? AND i.data IS NOT NULL AND " + currentRecordProjection
			args := []any{recordBound(q.Start), recordBound(q.End)}
			if idxSF, idxSA := a.sourceIndexFilter(q, "json_extract(i.data,'$.source')"); idxSF != "" {
				where += idxSF
				args = append(args, idxSA...)
			}
			sf, sa := a.sourceFilter(q, "coalesce(json_extract(i.data,'$.source'),r.source)")
			where += sf
			args = append(args, sa...)
			db := a.records
			query := "SELECT r.key,coalesce(json_extract(i.data,'$.source'),r.source),i.start,i.data FROM timeline_index i JOIN records r ON r.key=i.key WHERE " + where + " ORDER BY i.start,r.key"
			if a.OverviewCacheReady(ctx) {
				db = a.index
				cacheWhere := "i.start>=? AND i.start<? AND " + currentProjection
				cacheFilter, cacheArgs := a.sourceFilter(q, "i.source")
				args = append([]any{recordBound(q.Start), recordBound(q.End)}, cacheArgs...)
				query = "SELECT i.key,i.source,i.start,i.data FROM overview_projection i WHERE " + cacheWhere + cacheFilter + " ORDER BY i.start,i.key"
			} else if q.End.Sub(q.Start) > 7*24*time.Hour {
				return nil, errors.New("wide overview is being prepared; build the compact archive overview index")
			}
			rows, err := db.QueryContext(ctx, query, args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var key, source, raw string
				var indexedMillis float64
				if e = rows.Scan(&key, &source, &indexedMillis, &raw); e != nil {
					rows.Close()
					return nil, e
				}
				if e = recordStatistics(key, source, int64(indexedMillis), raw, resolution, zone, preferred, metrics, addCount); e != nil {
					rows.Close()
					return nil, e
				}
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return nil, e
			}
		}
	}
	// Select the preferred group separately for each metric/unit/day, then
	// combine selected daily sufficient statistics into the requested resolution.
	winners := map[string]string{}
	for _, g := range metrics {
		if preferred[g.stream] {
			key := strings.Join([]string{g.stream, g.key, g.unit, g.day}, "|")
			if old, ok := winners[key]; !ok || g.priority < old {
				winners[key] = g.priority
			}
		}
	}
	combined := map[string]*aggregate{}
	for _, g := range metrics {
		group := g.group
		if preferred[g.stream] {
			key := strings.Join([]string{g.stream, g.key, g.unit, g.day}, "|")
			if winners[key] != g.priority {
				continue
			}
			group = "preferred"
		}
		key := strings.Join([]string{g.stream, group, g.key, g.unit, g.start.UTC().Format(time.RFC3339Nano)}, "|")
		dest := combined[key]
		if dest == nil {
			copy := *g
			copy.group = group
			combined[key] = &copy
			continue
		}
		dest.count += g.count
		dest.total += g.total
		if g.last >= dest.last {
			dest.last = g.last
			dest.value = g.value
		}
	}
	makeBucket := func(g *aggregate) model.Object {
		start, end := g.start.UTC().Format(time.RFC3339Nano), g.end.UTC().Format(time.RFC3339Nano)
		params := url.Values{"start": {start}, "end": {end}, "streams": {g.stream}}
		b := model.Object{"stream_id": g.stream, "start": start, "end": end, "count": strconv.FormatInt(g.count, 10), "calculation": model.Calculation{ID: g.method, Version: 1, Field: g.key, Unit: g.unit, Missingness: "only observed finite values; unrecorded is not zero"}, "coverage": model.Object{"checkpoint": generation, "timezone": zone.String(), "complete": false, "source_gaps": "See bootstrap coverage", "sample_id": g.sample, "denominator": strconv.FormatInt(g.count, 10)}, "drilldown": "/api/v1/timeline?" + params.Encode()}
		if g.method != "count" {
			value := g.total
			if g.method == "mean" {
				value /= float64(g.count)
			} else if g.method == "last" {
				value = g.value
			}
			b["value"] = value
			b["unit"] = g.unit
			b["metric"] = g.key
			b["group"] = g.group
		}
		return b
	}
	for _, g := range groups {
		out = append(out, makeBucket(g))
	}
	for _, g := range combined {
		out = append(out, makeBucket(g))
	}
	sort.Slice(out, func(i, j int) bool {
		return fmt.Sprint(out[i]["start"], out[i]["stream_id"], out[i]["metric"], out[i]["group"]) < fmt.Sprint(out[j]["start"], out[j]["stream_id"], out[j]["metric"], out[j]["group"])
	})
	after, e := a.QueryGeneration(ctx, q)
	if e != nil {
		return nil, e
	}
	if after != generation {
		return nil, ErrCursorExpired
	}
	return out, nil
}
func metricPriority(group string) string {
	return group
}

func recordStatistics(key, source string, millis int64, raw, resolution string, zone *time.Location, preferred map[string]bool, metrics map[string]*aggregate, addCount func(string, time.Time, int64, string)) error {
	p, e := decode(raw)
	if e != nil {
		return e
	}
	if b, _ := p["unscheduled"].(bool); b {
		return nil
	}
	at := time.UnixMilli(millis)
	metricValues := values(p["metrics"])
	dense, _ := p["dense"].(bool)
	if !dense || len(metricValues) == 0 {
		addCount(source, at, 1, "record:"+key)
	}
	if skip, _ := p["skipMetrics"].(bool); skip {
		return nil
	}
	from, to, _ := BucketBounds(at, resolution, zone)
	stream := StreamID(source)
	group := str(p, "group")
	day := at.In(zone).Format("2006-01-02")
	for _, value := range metricValues {
		metric, _ := value.(map[string]any)
		number, ok := metric["value"].(json.Number)
		if !ok {
			continue
		}
		v, err := number.Float64()
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		method := str(metric, "aggregate")
		if method != "sum" && method != "last" && method != "mean" && method != "average" && method != "avg" {
			continue
		}
		if method == "average" || method == "avg" {
			method = "mean"
		}
		metricKey, unit := str(metric, "key"), str(metric, "unit")
		mapKey := strings.Join([]string{stream, group, metricKey, unit, from.UTC().Format(time.RFC3339Nano)}, "|")
		if preferred[stream] {
			mapKey += "|" + day
		}
		g := metrics[mapKey]
		if g == nil {
			g = &aggregate{stream: stream, key: metricKey, unit: unit, method: method, group: group, start: from, end: to, sample: "record:" + key, day: day, priority: metricPriority(group), last: math.MinInt64, first: millis}
			metrics[mapKey] = g
		}
		if millis < g.first {
			g.sample = "record:" + key
			g.first = millis
		}
		g.count++
		g.total += v
		if millis >= g.last {
			g.last = millis
			g.value = v
		}
	}
	return nil
}
