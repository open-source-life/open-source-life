// Package ingest reads collector-owned SQLite stores without copying their message bodies.
// All SQL names below are compiled registrations; client filters are parameters only.
package ingest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/model"
)

type archiveReaders struct {
	records, index *sql.DB
}

type Archive struct {
	Vault      string
	MediaRoots []string
	archiveReaders
	// Dedicated point-lookup pool so single-record detail reads never queue behind
	// range scans or background index maintenance.
	point *sql.DB
	// Indexed metadata seeks must not queue behind a long search or index build.
	metadata archiveReaders
	// Persistent lazy handle for Transcriptions.sqlite so detail views do not
	// open/ping/close a new SQLite pool on every media attachment.
	transcriptionsMu sync.Mutex
	transcriptions   *sql.DB
	registry         atomic.Pointer[sourceCatalog]
}

type Query struct {
	Start, End time.Time
	Streams    []string
	Limit      int
	Cursor     string
	Search     string
	Undated    bool
	Timezone   string
	NoHistory  bool
	DatedOnly  bool
}

// Records are indexed in whole milliseconds. For a half-open interval,
// both comparisons must round up so an instant cannot move to the next page.
func recordBound(t time.Time) int64 {
	ms := t.UnixMilli()
	if t.Nanosecond()%int(time.Millisecond) != 0 {
		ms++
	}
	return ms
}

type Page = model.List[model.Record]

type cursor struct {
	Query, Generation, ID string
	At                    *string
}

var ErrNotFound = errors.New("archive record not found")
var ErrCursorExpired = errors.New("archive cursor expired; refresh the query")
var ErrJournalGap = errors.New("source journal gap; rebuild index")

const journalBoundsWithZeroSQL = "SELECT (SELECT min(sequence) FROM osl_change_journal),(SELECT coalesce(max(sequence),0) FROM osl_change_journal)"

// Open keeps two data connections and one metadata reader for Records.sqlite. SQLite may create
// its own WAL/SHM sidecars if absent, but query_only forbids application content writes.
func Open(vault string) (*Archive, error) {
	a := &Archive{Vault: vault}
	path := filepath.Join(vault, "Data", "Records.sqlite")
	if _, e := os.Stat(path); e == nil {
		var err error
		a.records, err = openSource(path)
		if err == nil {
			a.point, err = openPointPool(path)
		}
		if err == nil {
			a.metadata.records, err = metadataReader(path)
		}
		if err != nil {
			a.Close()
			return nil, fmt.Errorf("open Records.sqlite: %w", err)
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.loadDefinitions(ctx); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

// Open lazily. Workers that never request metadata pay no extra connection cost.
func metadataReader(path string) (*sql.DB, error) {
	db, err := sourcePool(path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	return db, nil
}

func sourcePool(path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{"mode": {"rw"}, "_pragma": {"query_only(ON)", "busy_timeout(5000)", "cache_size(-32768)", "temp_store(MEMORY)"}}
	u.RawQuery = q.Encode()
	return sql.Open("sqlite", u.String())
}

func openSource(path string) (*sql.DB, error) {
	db, err := sourcePool(path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(12)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	if err = db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
func openPointPool(path string) (*sql.DB, error) {
	db, err := sourcePool(path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	return db, nil
}
func (a *Archive) pointRecords() *sql.DB {
	if a.point != nil {
		return a.point
	}
	return a.records
}
func (a *Archive) Close() {
	a.transcriptionsMu.Lock()
	tdb := a.transcriptions
	a.transcriptions = nil
	a.transcriptionsMu.Unlock()
	if tdb != nil {
		tdb.Close()
	}
	if a.point != nil {
		a.point.Close()
	}
	for _, pools := range []archiveReaders{a.archiveReaders, a.metadata} {
		for _, db := range []*sql.DB{pools.index, pools.records} {
			if db != nil {
				db.Close()
			}
		}
	}
}

// StreamID derives a stable, non-executable namespace from the collector's source
// identity. The full source spelling is preserved in each record's provenance.
func StreamID(source string) string {
	sum := sha256.Sum256([]byte(source))
	return "archive." + hex.EncodeToString(sum[:8])
}
func (a *Archive) loadDefinitions(ctx context.Context) error {
	catalog := &sourceCatalog{sources: map[string]string{}, recordSourceIDs: map[string]bool{}}
	// Loose index seeks discover each distinct source once instead of scanning
	// millions of duplicate labels at every desktop launch.
	projectionQuery := "SELECT source FROM records WHERE 0"
	if a.records != nil {
		var n int
		a.records.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name='timeline_source'").Scan(&n)
		if n > 0 {
			projectionQuery = "SELECT json_extract(data,'$.source') FROM timeline_index WHERE json_extract(data,'$.source')>? ORDER BY json_extract(data,'$.source') LIMIT 1"
		} else {
			projectionQuery = "SELECT source FROM records WHERE source>? AND 0"
		}
	}
	for _, src := range []struct {
		db    *sql.DB
		query string
	}{{a.index, "SELECT source FROM search_metadata WHERE source>? ORDER BY source LIMIT 1"}, {a.records, projectionQuery}, {a.records, "SELECT source FROM records WHERE source>? ORDER BY source LIMIT 1"}} {
		if src.db == nil {
			continue
		}
		last := ""
		for {
			var source string
			err := src.db.QueryRowContext(ctx, src.query, last).Scan(&source)
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			if err != nil {
				return err
			}
			last = source
			id := StreamID(source)
			catalog.recordSourceIDs[id] = true
			if _, ok := catalog.sources[id]; ok {
				continue
			}
			catalog.sources[id] = source
			catalog.definitions = append(catalog.definitions, model.Definition{ID: id, DefinitionVersion: 1, Label: source, SchemaRef: "archive.record.v1", Origin: "imported", Description: "Collector-owned original with retained source fields and provenance.", Fields: []model.Field{{Path: "title", Label: "Title", Type: "string"}, {Path: "text", Label: "Text", Type: "string"}, {Path: "original", Label: "Original", Type: "object"}}, Filters: []string{"time", "text", "undated"}, Capabilities: []string{"read", "history", "search", "export"}, Behaviors: []model.Behavior{}, Display: model.Display{Renderer: "structured", TitleField: "title", BodyField: "text"}})
		}
	}
	for i := range catalog.definitions {
		// Display hints come from the same parsed records as the Timeline.
		if a.records != nil && catalog.recordSourceIDs[catalog.definitions[i].ID] {
			var raw string
			if a.records.QueryRowContext(ctx, "SELECT i.data FROM records r JOIN timeline_index i ON i.key=r.key WHERE r.source=? LIMIT 1", catalog.sources[catalog.definitions[i].ID]).Scan(&raw) == nil {
				if p, e := decode(raw); e == nil && p["latitude"] != nil && p["longitude"] != nil {
					catalog.definitions[i].Display.LatitudeField = "latitude"
					catalog.definitions[i].Display.LongitudeField = "longitude"
				}
			}
		}
	}
	if err := a.loadMetricDefinitions(ctx, catalog); err != nil {
		return err
	}
	for i := range catalog.definitions {
		catalog.definitions[i].Revision = contracts.DefinitionRevision(catalog.definitions[i])
	}
	sort.Slice(catalog.definitions, func(i, j int) bool { return catalog.definitions[i].Label < catalog.definitions[j].Label })
	a.registry.Store(catalog)
	return nil
}
func (a *Archive) Streams() []model.Definition {
	return append([]model.Definition(nil), a.sourceCatalog().definitions...)
}

func (a *Archive) Generation(ctx context.Context) (string, error) {
	return a.sourceGeneration(ctx, nil)
}
func (a *Archive) sourceGeneration(ctx context.Context, streams []string) (string, error) {
	if a.metadata.records == nil || !sourceSelected(streams, a.sourceCatalog().recordSourceIDs) {
		return "", nil
	}
	var rev string
	if err := a.metadata.records.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&rev); err != nil {
		return "", fmt.Errorf("source records checkpoint: %w", err)
	}
	var epoch string
	var sequence int64
	if e := a.metadata.records.QueryRowContext(ctx, "SELECT value FROM osl_journal_meta WHERE key='epoch'").Scan(&epoch); e == nil {
		if e = a.metadata.records.QueryRowContext(ctx, "SELECT coalesce(max(sequence),0) FROM osl_change_journal").Scan(&sequence); e != nil {
			return "", e
		}
		rev += "@" + epoch + ":" + strconv.FormatInt(sequence, 10)
	}
	return "records:" + rev, nil
}

func validateQuery(q *Query) error {
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.Limit < 1 || q.Limit > 500 {
		return errors.New("limit must be between 1 and 500")
	}
	if len(q.Search) > 512 {
		return errors.New("search is too long")
	}
	if !q.Undated && q.Search == "" && (q.Start.IsZero() || q.End.IsZero()) {
		return errors.New("timeline requires start and end")
	}
	if !q.Start.IsZero() && !q.End.IsZero() && !q.Start.Before(q.End) {
		return errors.New("end must follow start")
	}
	if q.Search == "" && !q.Undated && q.End.Sub(q.Start) > 366*24*time.Hour {
		return errors.New("record range exceeds one year; use overview")
	}
	return nil
}
func queryHash(q Query) string {
	q.Cursor = ""
	b, _ := json.Marshal(q)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// CursorAfter can also resume a partial page when another source was interleaved.
func (q Query) CursorAfter(generation string, last model.Record) string {
	b, _ := json.Marshal(cursor{Query: queryHash(q), Generation: generation, ID: last.ID, At: last.EventTime})
	return base64.RawURLEncoding.EncodeToString(b)
}

func (a *Archive) Timeline(ctx context.Context, q Query) (Page, error) {
	p := Page{Items: []model.Record{}}
	if err := validateQuery(&q); err != nil {
		return p, err
	}
	gen, err := a.QueryGeneration(ctx, q)
	if err != nil {
		return p, err
	}
	p.Generation = gen
	c := cursor{Query: queryHash(q), Generation: gen}
	if q.Cursor != "" {
		raw, e := base64.RawURLEncoding.DecodeString(q.Cursor)
		if e != nil {
			return p, ErrCursorExpired
		}
		var old cursor
		if json.Unmarshal(raw, &old) != nil || old.Query != c.Query || old.Generation != gen {
			return p, ErrCursorExpired
		}
		c = old
	}
	if a.records != nil {
		rows, e := a.queryRecords(ctx, q, c)
		if e != nil {
			return p, e
		}
		p.Items = append(p.Items, rows...)
	}
	sort.Slice(p.Items, func(i, j int) bool {
		return model.RecordBefore(&p.Items[i], &p.Items[j])
	})
	if len(p.Items) > q.Limit {
		p.Items = p.Items[:q.Limit]
		s := q.CursorAfter(gen, p.Items[len(p.Items)-1])
		p.NextCursor = &s
	}
	after, err := a.QueryGeneration(ctx, q)
	if err != nil {
		return p, err
	}
	if after != gen {
		return Page{Items: []model.Record{}}, ErrCursorExpired
	}
	return p, nil
}
func (a *Archive) Search(ctx context.Context, q Query) (Page, error) {
	if strings.TrimSpace(q.Search) == "" {
		return Page{}, errors.New("search text is required")
	}
	return a.Timeline(ctx, q)
}

func (a *Archive) sourceFilter(q Query, column string) (string, []any) {
	if len(q.Streams) == 0 {
		return "", nil
	}
	args := []any{}
	marks := []string{}
	for _, id := range q.Streams {
		if source, ok := a.sourceCatalog().sources[id]; ok {
			args = append(args, source)
			marks = append(marks, "?")
		}
	}
	if len(args) == 0 {
		return " AND 0", nil
	}
	return " AND " + column + " IN (" + strings.Join(marks, ",") + ")", args
}

// sourceIndexFilter pushes the source predicate onto timeline_index alone so SQLite
// skips joining the multi-GB records table for non-matching rows, while keeping NULL
// projection sources eligible for the authoritative coalesce(..., r.source) check.
func (a *Archive) sourceIndexFilter(q Query, expr string) (string, []any) {
	if len(q.Streams) == 0 {
		return "", nil
	}
	args := []any{}
	marks := []string{}
	for _, id := range q.Streams {
		if source, ok := a.sourceCatalog().sources[id]; ok {
			args = append(args, source)
			marks = append(marks, "?")
		}
	}
	if len(args) == 0 {
		return " AND 0", nil
	}
	return " AND (" + expr + " IN (" + strings.Join(marks, ",") + ") OR " + expr + " IS NULL)", args
}

// For a long window on one sparse source, intersect two covering indexes
// before reading JSON or joining records. Include legacy projections with no
// source so the authoritative coalesce(..., r.source) filter still applies.
const sourceCandidates = `SELECT rowid FROM timeline_index INDEXED BY timeline_source WHERE json_extract(data,'$.source')=?
 UNION ALL SELECT rowid FROM timeline_index INDEXED BY timeline_source WHERE json_extract(data,'$.source') IS NULL`

func (a *Archive) smallSource(ctx context.Context, source any) bool {
	// Bound the temporary rowid set. Dense sources and older databases
	// without the expression index use the usual date seek.
	var one int
	err := a.records.QueryRowContext(ctx, "SELECT 1 FROM ("+sourceCandidates+") LIMIT 1 OFFSET 32768", source).Scan(&one)
	return errors.Is(err, sql.ErrNoRows)
}

func (a *Archive) queryRecords(ctx context.Context, q Query, c cursor) ([]model.Record, error) {
	if !sourceSelected(q.Streams, a.sourceCatalog().recordSourceIDs) {
		return []model.Record{}, nil
	}
	where := currentRecordProjection
	if q.DatedOnly {
		where += " AND i.start IS NOT NULL"
	}
	args := []any{}
	if q.Undated {
		where += " AND i.start IS NULL"
	} else if !q.Start.IsZero() {
		where += " AND i.start>=?"
		args = append(args, float64(recordBound(q.Start)))
	}
	useEnd := !q.Undated && !q.End.IsZero()
	if c.ID != "" {
		if c.At == nil {
			where += " AND i.start IS NULL AND 'record:'||r.key>?"
			args = append(args, c.ID)
		} else {
			t, e := time.Parse(time.RFC3339Nano, *c.At)
			if e != nil {
				return nil, ErrCursorExpired
			}
			at := float64(t.UnixMilli())
			// Give SQLite just one upper bound. With both, it can seek to
			// the original range end and scan all prior pages again.
			if q.Search == "" && useEnd && at < float64(recordBound(q.End)) {
				where += " AND i.start<=?"
				args = append(args, at)
				useEnd = false
			}
			where += " AND (i.start<? OR (i.start=? AND 'record:'||r.key>?)"
			args = append(args, at, at, c.ID)
			if q.Search != "" && q.Start.IsZero() {
				where += " OR i.start IS NULL"
			}
			where += ")"
		}
	}
	if useEnd {
		where += " AND i.start<?"
		args = append(args, float64(recordBound(q.End)))
	}
	if idxSF, idxSA := a.sourceIndexFilter(q, "json_extract(i.data,'$.source')"); idxSF != "" {
		where += idxSF
		args = append(args, idxSA...)
	}
	sf, sa := a.sourceFilter(q, "coalesce(json_extract(i.data,'$.source'),r.source)")
	where += sf
	args = append(args, sa...)
	// Existing Records.sqlite has no FTS table. A bounded date scope keeps this
	// compatible fallback useful; its explicit coverage flag discloses this gap.
	if q.Search != "" || q.Undated && a.index != nil {
		var keys []string
		var err error
		var indexed bool
		if a.index != nil {
			keys, indexed, err = a.indexedPageKeys(ctx, q, c)
		}
		if !indexed && err == nil && q.Search != "" {
			keys, err = a.indexedKeys(ctx, q.Search)
		}
		if err != nil {
			return nil, err
		}
		if indexed || q.Search != "" {
			raw, _ := json.Marshal(keys)
			where += " AND r.key IN (SELECT value FROM json_each(?))"
			args = append(args, string(raw))
		}
	}
	args = append(args, q.Limit+1)
	from := "records r LEFT JOIN timeline_index i ON i.key=r.key"
	if q.Search == "" && !q.Undated && (!q.Start.IsZero() || !q.End.IsZero()) {
		// A stream IN filter can make SQLite choose records_source and inspect the
		// whole archive before applying the date bound. Keep the bounded time seek
		// outermost; the CROSS JOIN fixes loop order without changing row semantics.
		from = "timeline_index i INDEXED BY timeline_dates CROSS JOIN records r ON r.key=i.key"
		if len(sa) == 1 && q.End.Sub(q.Start) >= 7*24*time.Hour && a.smallSource(ctx, sa[0]) {
			where = "i.rowid IN (" + sourceCandidates + ") AND " + where
			args = append([]any{sa[0]}, args...)
		}
	}
	rows, err := a.records.QueryContext(ctx, "WITH chosen AS MATERIALIZED (SELECT r.key,i.start,i.end FROM "+from+" WHERE "+where+" ORDER BY i.start DESC,r.key LIMIT ?) SELECT r.key,r.record,r.fingerprint,i.data,c.start,c.end FROM chosen c JOIN records r ON r.key=c.key LEFT JOIN timeline_index i ON i.key=c.key ORDER BY c.start DESC,c.key", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Record{}
	for rows.Next() {
		var key, raw, rev string
		var data sql.NullString
		var start, end sql.NullFloat64
		if err = rows.Scan(&key, &raw, &rev, &data, &start, &end); err != nil {
			return nil, err
		}
		r, e := a.record(key, raw, rev, data.String, start, end)
		if e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func decode(raw string) (model.Object, error) {
	var o model.Object
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	err := d.Decode(&o)
	if err == nil {
		makePortableNumbers(o)
	}
	return o, err
}
func str(o model.Object, key string) string { s, _ := o[key].(string); return s }
func obj(o model.Object, key string) model.Object {
	v, _ := o[key].(map[string]any)
	if v == nil {
		return model.Object{}
	}
	return v
}
func timestamp(value string) *string {
	if value == "" {
		return nil
	}
	t, e := time.Parse(time.RFC3339Nano, value)
	if e != nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return &s
}
func millis(n sql.NullFloat64) *string {
	if !n.Valid {
		return nil
	}
	s := time.UnixMilli(int64(n.Float64)).UTC().Format(time.RFC3339Nano)
	return &s
}
func hash(raw string) string { s := sha256.Sum256([]byte(raw)); return hex.EncodeToString(s[:]) }
func (a *Archive) record(key, raw, rev, projection string, start, end sql.NullFloat64) (model.Record, error) {
	original, e := decode(raw)
	if e != nil {
		return model.Record{}, e
	}
	p := model.Object{}
	if projection != "" {
		p, e = decode(projection)
		if e != nil {
			return model.Record{}, e
		}
	}
	p["original"] = original
	p["text"] = str(original, "text")
	if str(p, "title") == "" {
		p["title"] = str(original, "group_title")
	}
	if rev == "" {
		rev = hash(raw)
	}
	fields := obj(original, "fields")
	temporal := obj(fields, "temporal")
	collected := timestamp(str(temporal, "observed_at"))
	if collected == nil {
		collected = timestamp(str(p, "observed"))
	}
	source := str(p, "source")
	if source == "" {
		source = str(original, "source")
	}
	r := model.Record{ID: "record:" + key, StreamID: StreamID(source), DefinitionVersion: 1, SchemaVersion: 1, Origin: "imported", EventTime: millis(start), EndTime: millis(end), CollectedAt: collected, Revision: rev, Payload: p, Provenance: model.Object{"source": str(original, "source"), "source_id": str(original, "id"), "source_schema": str(original, "schema"), "original_timestamp": original["timestamp"], "timestamp_precision": original["timestamp_precision"], "source_provenance": fields["provenance"], "history": "retained-versions-only", "projection": "collector.timeline_index"}, SourceRef: key, Media: []model.Media{}}
	r.DefinitionRevision = a.definitionRevision(r.StreamID)
	r.Media = a.mediaFromProjection(r.ID, p)
	// A date-only, ambiguous, or explicitly unscheduled source stays undated even
	// when the old renderer indexed its collection time as a display fallback.
	if b, _ := p["unscheduled"].(bool); b {
		r.EventTime = nil
		r.EndTime = nil
	}
	return r, nil
}

func (a *Archive) Record(ctx context.Context, id, revision string) (model.Record, error) {
	prefix, key, ok := strings.Cut(id, ":")
	db := a.pointRecords()
	if !ok || prefix != "record" || db == nil {
		return model.Record{}, ErrNotFound
	}
	var raw, rev string
	var data sql.NullString
	var start, end sql.NullFloat64
	err := db.QueryRowContext(ctx, "SELECT r.record,r.fingerprint,i.data,i.start,i.end FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE r.key=?", key).Scan(&raw, &rev, &data, &start, &end)
	if revision != "" && (errors.Is(err, sql.ErrNoRows) || err == nil && revision != rev) {
		err = db.QueryRowContext(ctx, "SELECT record,fingerprint FROM versions WHERE key=? AND fingerprint=?", key, revision).Scan(&raw, &rev)
		data = sql.NullString{}
		start = sql.NullFloat64{}
		end = sql.NullFloat64{}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return model.Record{}, ErrNotFound
	}
	if err != nil {
		return model.Record{}, err
	}
	r, e := a.record(key, raw, rev, data.String, start, end)
	if e == nil && data.String == "" {
		temporal := obj(obj(obj(r.Payload, "original"), "fields"), "temporal")
		r.EventTime = timestamp(str(temporal, "event_time"))
		r.EndTime = r.EventTime
	}
	return r, e
}

// Coverage is explicit about missing complete journals, history, and search indexes.
// Counting the multi-gigabyte source is an inventory operation, not a bootstrap read.
func (a *Archive) Coverage(ctx context.Context) []model.Coverage {
	out := []model.Coverage{}
	if a.metadata.records == nil {
		return out
	}
	var revision string
	a.metadata.records.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&revision)
	missing := []string{"historical versions exist only where captured"}
	var epoch, baseline, schema string
	journalErr := a.metadata.records.QueryRowContext(ctx, "SELECT (SELECT value FROM osl_journal_meta WHERE key='epoch'),(SELECT value FROM osl_journal_meta WHERE key='baseline_revision'),(SELECT value FROM osl_journal_meta WHERE key='schema_version')").Scan(&epoch, &baseline, &schema)
	if journalErr != nil || epoch == "" || baseline == "" {
		missing = append(missing, "ordered source-change journal unavailable")
	} else {
		missing = append(missing, "ordered capture begins at source revision "+baseline+"; earlier changes are limited to retained history")
		if schema != "3" {
			missing = append(missing, "source journal requires schema upgrade")
		}
	}
	status := a.SearchIndexStatus(ctx)
	if !status.Complete {
		missing = append(missing, "full-text index unavailable or still building")
	} else if status.Checkpoint != revision {
		missing = append(missing, "full-text index reflects an earlier source checkpoint")
	}
	out = append(out, model.Coverage{SourceID: "records", Checkpoint: revision, Records: "unknown", Complete: false, Missing: missing})
	return out
}

// TimelineBounds returns the earliest and latest known dated record timestamps
// using indexed O(log N) seeks so the Timeline canvas can use a fixed known height.
func (a *Archive) TimelineBounds(ctx context.Context) (time.Time, time.Time, bool) {
	var minT, maxT time.Time
	var ok bool
	consider := func(t time.Time) {
		if t.IsZero() {
			return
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
	minSane := time.Date(1970, 1, 2, 0, 0, 0, 0, time.UTC)
	maxSane := time.Now().UTC().AddDate(20, 0, 0)
	if a.metadata.records != nil {
		minMs := float64(minSane.UnixMilli())
		maxMs := float64(maxSane.UnixMilli())
		for _, order := range []string{"ASC", "DESC"} {
			var ms sql.NullFloat64
			if a.metadata.records.QueryRowContext(ctx, "SELECT start FROM timeline_index WHERE start>=? AND start<=? ORDER BY start "+order+" LIMIT 1", minMs, maxMs).Scan(&ms) == nil && ms.Valid {
				consider(time.UnixMilli(int64(ms.Float64)))
			}
		}
	}
	return minT, maxT, ok
}

// JSON identifiers and large integers must survive JavaScript transport exactly.
func makePortableNumbers(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, n := range x {
			if j, ok := n.(json.Number); ok {
				if i, e := strconv.ParseInt(string(j), 10, 64); e == nil && (i > 9007199254740991 || i < -9007199254740991) {
					x[k] = string(j)
				} else if e != nil && !strings.ContainsAny(string(j), ".eE") {
					x[k] = string(j)
				}
			} else {
				makePortableNumbers(n)
			}
		}
	case []any:
		for i, n := range x {
			if j, ok := n.(json.Number); ok {
				if k, e := strconv.ParseInt(string(j), 10, 64); e == nil && (k > 9007199254740991 || k < -9007199254740991) {
					x[i] = string(j)
				}
			} else {
				makePortableNumbers(n)
			}
		}
	}
}

func sourceSelected(wanted []string, available map[string]bool) bool {
	if len(wanted) == 0 {
		return true
	}
	for _, id := range wanted {
		if available[id] {
			return true
		}
	}
	return false
}

func (a *Archive) QueryGeneration(ctx context.Context, q Query) (string, error) {
	generation, e := a.sourceGeneration(ctx, q.Streams)
	if e != nil {
		return "", e
	}
	if q.Search == "" && !q.Undated || a.metadata.index == nil {
		return generation, nil
	}
	rows, e := a.metadata.index.QueryContext(ctx, "SELECT key,value FROM search_state WHERE key IN ('checkpoint','journal_sequence','search_metadata_complete') ORDER BY key")
	if e != nil {
		return "", e
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if e = rows.Scan(&key, &value); e != nil {
			return "", e
		}
		generation += ";" + key + ":" + value
	}
	return generation, rows.Err()
}

func (a *Archive) definitionRevision(id string) string {
	for _, definition := range a.sourceCatalog().definitions {
		if definition.ID == id {
			return definition.Revision
		}
	}
	return ""
}
