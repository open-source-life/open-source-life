package ingest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var ErrSearchNotReady = errors.New("archive search is not ready")

// AttachSearchIndex opens an owned, rebuildable FTS5 projection. Original records
// and all message bodies stay in their source databases. BuildSearchIndex is an
// explicit maintenance action and must never be run by anonymous HTTP reads.
func (a *Archive) AttachSearchIndex(path string) error {
	var pathErr error
	path, pathErr = filepath.Abs(path)
	if pathErr != nil {
		return pathErr
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{"_pragma": {"journal_mode(WAL)", "busy_timeout(30000)", "foreign_keys(ON)", "synchronous(NORMAL)", "cache_size(-16384)", "temp_store(MEMORY)"}}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(2)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS search_documents(key TEXT PRIMARY KEY,revision TEXT NOT NULL,title TEXT NOT NULL,text TEXT NOT NULL);
 CREATE VIRTUAL TABLE IF NOT EXISTS archive_search USING fts5(title,text,content='search_documents',content_rowid='rowid',tokenize='unicode61');
 CREATE TRIGGER IF NOT EXISTS search_insert AFTER INSERT ON search_documents BEGIN INSERT INTO archive_search(rowid,title,text) VALUES(new.rowid,new.title,new.text); END;
 CREATE TRIGGER IF NOT EXISTS search_delete AFTER DELETE ON search_documents BEGIN INSERT INTO archive_search(archive_search,rowid,title,text) VALUES('delete',old.rowid,old.title,old.text); END;
 CREATE TRIGGER IF NOT EXISTS search_update AFTER UPDATE ON search_documents BEGIN INSERT INTO archive_search(archive_search,rowid,title,text) VALUES('delete',old.rowid,old.title,old.text); INSERT INTO archive_search(rowid,title,text) VALUES(new.rowid,new.title,new.text); END;
 CREATE TABLE IF NOT EXISTS search_state(key TEXT PRIMARY KEY,value TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS search_metadata(key TEXT PRIMARY KEY REFERENCES search_documents(key) ON DELETE CASCADE,docid INTEGER NOT NULL UNIQUE,source TEXT,start REAL,end REAL);
 CREATE INDEX IF NOT EXISTS search_metadata_sources ON search_metadata(source);
 CREATE INDEX IF NOT EXISTS search_metadata_dates ON search_metadata(start DESC,key);`)
	if err != nil {
		db.Close()
		return err
	}
	a.metadata.index, err = metadataReader(path)
	if err != nil {
		db.Close()
		return err
	}
	a.index = db
	return nil
}

type IndexProgress struct {
	Records    int64  `json:"records"`
	Checkpoint string `json:"checkpoint"`
	Complete   bool   `json:"complete"`
}

// SearchDocument is a compact archive record projection ready for vector embedding.
type SearchDocument struct {
	Key      string
	StreamID string
	Text     string
}

// SearchDocuments returns up to limit recent searchable archive documents.
// It prefers the indexed search_documents projection when built and falls back
// to reading recent records directly.
func (a *Archive) SearchDocuments(ctx context.Context, limit int) ([]SearchDocument, error) {
	if a == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 5000
	}
	if a.index != nil {
		rows, err := a.index.QueryContext(ctx, `
			SELECT d.key, coalesce(m.source,''), d.title, d.text
			FROM search_documents d
			LEFT JOIN search_metadata m ON m.key = d.key
			ORDER BY coalesce(m.start, 0) DESC, d.key DESC
			LIMIT ?`, limit)
		if err == nil {
			defer rows.Close()
			var out []SearchDocument
			for rows.Next() {
				var key, source, title, text string
				if rows.Scan(&key, &source, &title, &text) != nil {
					continue
				}
				combined := strings.TrimSpace(strings.TrimSpace(title) + "\n" + strings.TrimSpace(text))
				if combined == "" {
					continue
				}
				sid := ""
				if source != "" {
					sid = StreamID(source)
				}
				out = append(out, SearchDocument{Key: key, StreamID: sid, Text: combined})
			}
			if len(out) > 0 {
				return out, rows.Err()
			}
		}
	}
	if a.records == nil {
		return nil, nil
	}
	rows, err := a.records.QueryContext(ctx, `
		SELECT r.key, r.source, r.record
		FROM records r
		LEFT JOIN timeline_index i ON i.key = r.key
		ORDER BY coalesce(i.start, 0) DESC, r.key DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchDocument
	for rows.Next() {
		var key, source, raw string
		if rows.Scan(&key, &source, &raw) != nil {
			continue
		}
		rec, err := decode(raw)
		if err != nil {
			continue
		}
		title := strings.TrimSpace(str(rec, "title"))
		if title == "" {
			title = strings.TrimSpace(str(rec, "group_title"))
		}
		text := strings.TrimSpace(str(rec, "text"))
		combined := strings.TrimSpace(title + "\n" + text)
		if combined == "" {
			continue
		}
		out = append(out, SearchDocument{Key: key, StreamID: StreamID(source), Text: combined})
	}
	return out, rows.Err()
}

// BuildSearchIndex holds a consistent per-source read transaction and commits the
// index in bounded batches. A failed/restarted build remains explicitly incomplete.
// It never labels a snapshot of a changing source a live, complete journal replica.
func (a *Archive) BuildSearchIndex(ctx context.Context, progress func(IndexProgress)) error {
	if a.index == nil || a.records == nil {
		return errors.New("record source and search index required")
	}
	tx, err := a.records.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var checkpoint string
	if err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&checkpoint); err != nil {
		return err
	}
	var journalEpoch string
	var journalSequence int64
	if e := tx.QueryRowContext(ctx, "SELECT value FROM osl_journal_meta WHERE key='epoch'").Scan(&journalEpoch); e == nil {
		if e = tx.QueryRowContext(ctx, "SELECT coalesce(max(sequence),0) FROM osl_change_journal").Scan(&journalSequence); e != nil {
			return e
		}
	}

	_, err = a.index.ExecContext(ctx, "INSERT OR REPLACE INTO search_state VALUES('complete','false'),('checkpoint',?)", checkpoint)
	if err != nil {
		return err
	}

	existingRows, err := a.index.QueryContext(ctx, "SELECT key,revision FROM search_documents")
	if err != nil {
		return err
	}
	existing := map[string]string{}
	for existingRows.Next() {
		var key, rev string
		if err = existingRows.Scan(&key, &rev); err != nil {
			existingRows.Close()
			return err
		}
		existing[key] = rev
	}
	err = existingRows.Err()
	existingRows.Close()
	if err != nil {
		return err
	}
	var last, count int64
	for {
		rows, e := tx.QueryContext(ctx, "SELECT rowid,key,fingerprint FROM records WHERE rowid>? ORDER BY rowid LIMIT 1000", last)
		if e != nil {
			return e
		}
		type doc struct {
			id                    int64
			key, rev, title, text string
		}
		batch := []doc{}
		for rows.Next() {
			var d doc
			if e = rows.Scan(&d.id, &d.key, &d.rev); e != nil {
				rows.Close()
				return e
			}
			batch = append(batch, d)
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
		for _, d := range batch {
			old, found := existing[d.key]
			delete(existing, d.key)
			if !found || old != d.rev {
				e = tx.QueryRowContext(ctx, "SELECT coalesce(json_extract(i.data,'$.title'),json_extract(r.record,'$.group_title'),''),coalesce(json_extract(r.record,'$.text'),'') FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE r.key=?", d.key).Scan(&d.title, &d.text)
				if e != nil {
					target.Rollback()
					return e
				}
				_, e = target.ExecContext(ctx, "INSERT INTO search_documents(key,revision,title,text) VALUES(?,?,?,?) ON CONFLICT(key) DO UPDATE SET revision=excluded.revision,title=excluded.title,text=excluded.text", d.key, d.rev, d.title, d.text)
				if e != nil {
					target.Rollback()
					return e
				}
			}
			last = d.id
			count++
		}
		if e = target.Commit(); e != nil {
			return e
		}
		if progress != nil {
			progress(IndexProgress{Records: count, Checkpoint: checkpoint})
		}
	}
	for key := range existing {
		if _, err = a.index.ExecContext(ctx, "DELETE FROM search_documents WHERE key=?", key); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	target, err := a.index.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, err = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_state VALUES('complete','true'),('checkpoint',?),('count',?),('journal_epoch',?),('journal_sequence',?)", checkpoint, fmt.Sprint(count), journalEpoch, fmt.Sprint(journalSequence))
	if err != nil {
		target.Rollback()
		return err
	}
	err = target.Commit()
	if err == nil && progress != nil {
		progress(IndexProgress{Records: count, Checkpoint: checkpoint, Complete: true})
	}
	return err
}

// Missing state is normal on a fresh index. A read failure must stop
// maintenance before it can clear an existing projection.
func (a *Archive) indexState(ctx context.Context, key string) (string, error) {
	if a.metadata.index == nil {
		return "", errors.New("search index required")
	}
	var value string
	err := a.metadata.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key=?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read index state %s: %w", key, err)
	}
	return value, nil
}

func (a *Archive) SearchIndexStatus(ctx context.Context) IndexProgress {
	var p IndexProgress
	if a.metadata.index == nil {
		return p
	}
	// Report progress from one snapshot even if a batch commits during startup.
	err := a.metadata.index.QueryRowContext(ctx, `SELECT
 COALESCE((SELECT value FROM search_state WHERE key='complete'),'false')='true',
 COALESCE((SELECT value FROM search_state WHERE key='checkpoint'),''),
 COALESCE((SELECT value FROM search_state WHERE key='count'),0)`).Scan(&p.Complete, &p.Checkpoint, &p.Records)
	if err != nil {
		return IndexProgress{}
	}
	return p
}

func (a *Archive) indexedKeys(ctx context.Context, text string) ([]string, error) {
	if a.index == nil {
		return nil, ErrSearchNotReady
	}
	complete, err := a.indexState(ctx, "complete")
	if err != nil {
		return nil, err
	}
	if complete != "true" {
		return nil, ErrSearchNotReady
	}
	rows, err := a.index.QueryContext(ctx, "SELECT d.key FROM archive_search f JOIN search_documents d ON d.rowid=f.rowid WHERE archive_search MATCH ? LIMIT 100001", "\""+strings.ReplaceAll(text, "\"", "\"\"")+"\"")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	if len(keys) > 100000 {
		return nil, errors.New("search has too many matches; refine your text")
	}
	return keys, rows.Err()
}

// SyncSearchIndex consumes complete transaction-boundary journal batches. It
// rejects gaps/epoch changes and never treats a maximum event timestamp as CDC.
// Run from a bounded maintenance worker, never anonymous archive requests.
func (a *Archive) SyncSearchIndex(ctx context.Context) (int, error) {
	if a.index == nil || a.records == nil {
		return 0, errors.New("source and search index required")
	}
	complete, err := a.indexState(ctx, "complete")
	if err != nil {
		return 0, err
	}
	if complete != "true" {
		return 0, errors.New("search index bootstrap incomplete")
	}
	var epoch string
	var after int64
	if err := a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='journal_epoch'").Scan(&epoch); err != nil || epoch == "" {
		return a.syncWithoutJournal(ctx)
	}
	if err := a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='journal_sequence'").Scan(&after); err != nil {
		return 0, err
	}
	overview, err := a.indexState(ctx, "overview_complete")
	if err != nil {
		return 0, err
	}
	hasOverview := overview == "true"
	if hasOverview {
		if err := a.ensureOverviewStatistics(ctx); err != nil {
			return 0, err
		}
	}
	if hasOverview {
		var overviewEpoch string
		var overviewSeq int64
		a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='overview_journal_epoch'").Scan(&overviewEpoch)
		a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='overview_journal_sequence'").Scan(&overviewSeq)
		if overviewEpoch != epoch {
			return 0, ErrJournalGap
		}
		if overviewSeq < after {
			after = overviewSeq
		}
	}
	tx, err := a.records.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var actualEpoch, revision string
	var low sql.NullInt64
	var high int64
	if err = tx.QueryRowContext(ctx, "SELECT value FROM osl_journal_meta WHERE key='epoch'").Scan(&actualEpoch); err != nil {
		return 0, err
	}
	if epoch != actualEpoch {
		return 0, ErrJournalGap
	}
	if err = tx.QueryRowContext(ctx, journalBoundsWithZeroSQL).Scan(&low, &high); err != nil {
		return 0, err
	}
	if low.Valid && after < low.Int64-1 || after > high {
		return 0, ErrJournalGap
	}
	if err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&revision); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT sequence,table_name,key_json FROM osl_change_journal WHERE sequence>? ORDER BY sequence LIMIT 1000", after)
	if err != nil {
		return 0, err
	}
	keys := map[string]bool{}
	count := 0
	for rows.Next() {
		var table, keyJSON string
		if err = rows.Scan(&after, &table, &keyJSON); err != nil {
			rows.Close()
			return 0, err
		}
		if table == "records" || table == "timeline_index" {
			key, err := decode(keyJSON)
			if err != nil {
				rows.Close()
				return 0, err
			}
			keys[str(key, "key")] = true
		}
		count++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	target, err := a.index.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer target.Rollback()
	for key := range keys {
		if hasOverview {
			if err = updateOverviewRecord(ctx, tx, target, key); err != nil {
				return 0, err
			}
		}
		var rev, title, text string
		err = tx.QueryRowContext(ctx, "SELECT r.fingerprint,coalesce(json_extract(i.data,'$.title'),json_extract(r.record,'$.group_title'),''),coalesce(json_extract(r.record,'$.text'),'') FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE r.key=?", key).Scan(&rev, &title, &text)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = target.ExecContext(ctx, "DELETE FROM search_documents WHERE key=?", key)
		} else if err == nil {
			_, err = target.ExecContext(ctx, "INSERT INTO search_documents(key,revision,title,text) VALUES(?,?,?,?) ON CONFLICT(key) DO UPDATE SET revision=excluded.revision,title=excluded.title,text=excluded.text", key, rev, title, text)
		}
		if err != nil {
			return 0, err
		}
		var label string
		var from, to sql.NullFloat64
		e := tx.QueryRowContext(ctx, "SELECT coalesce(json_extract(i.data,'$.source'),r.source),i.start,i.end FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE r.key=?", key).Scan(&label, &from, &to)
		if e == nil {
			if _, err = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_metadata SELECT key,rowid,?,?,? FROM search_documents WHERE key=?", label, from, to, key); err != nil {
				return 0, err
			}
		} else if !errors.Is(e, sql.ErrNoRows) {
			return 0, e
		}
	}
	if _, err = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_state VALUES('journal_sequence',?)", fmt.Sprint(after)); err != nil {
		return 0, err
	}
	if hasOverview {
		if _, err = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_state VALUES('overview_journal_sequence',?)", fmt.Sprint(after)); err != nil {
			return 0, err
		}
	}
	if after == high {
		if _, err = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_state VALUES('checkpoint',?),('count',(SELECT CAST(count(*) AS TEXT) FROM search_documents))", revision); err != nil {
			return 0, err
		}
	}
	if hasOverview && after == high {
		if _, err = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_state VALUES('overview_checkpoint',?)", revision); err != nil {
			return 0, err
		}
	}
	if hasOverview {
		if err = a.refreshOverviewStatisticsTx(ctx, target); err != nil {
			return 0, err
		}
	}
	if err = target.Commit(); err != nil {
		return 0, err
	}
	return count, tx.Commit()
}

// syncWithoutJournal incrementally reconciles search_documents, search_metadata,
// overview_projection, and dirty overview_daily days when Records.sqlite has no
// osl_change_journal (e.g. synced mesh nodes), avoiding full 700k-row rebuilds on
// every revision bump.
func (a *Archive) syncWithoutJournal(ctx context.Context) (int, error) {
	var indexedRev, overviewRev, currentRev string
	_ = a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='checkpoint'").Scan(&indexedRev)
	_ = a.index.QueryRowContext(ctx, "SELECT value FROM search_state WHERE key='overview_checkpoint'").Scan(&overviewRev)
	_ = a.records.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&currentRev)
	overview, err := a.indexState(ctx, "overview_complete")
	if err != nil {
		return 0, err
	}
	if overview != "true" {
		if err := a.BuildSearchIndex(ctx, nil); err != nil {
			return 0, err
		}
		if err := a.BuildOverviewCache(ctx, nil); err != nil {
			return 0, err
		}
		return 1, nil
	}
	if currentRev != "" && currentRev == indexedRev && overviewRev == currentRev {
		return 0, nil
	}
	if err := a.ensureOverviewStatistics(ctx); err != nil {
		return 0, err
	}
	statsCurrent := a.overviewStatisticsCurrent(ctx)

	type indexedState struct {
		rev         string
		startValid  bool
		start       float64
		hasOverview bool
	}
	existing := map[string]indexedState{}
	existingRows, err := a.index.QueryContext(ctx, `
		SELECT d.key, d.revision, m.start, (p.key IS NOT NULL)
		FROM search_documents d
		LEFT JOIN search_metadata m ON m.key = d.key
		LEFT JOIN overview_projection p ON p.key = d.key`)
	if err != nil {
		return 0, err
	}
	for existingRows.Next() {
		var key, rev string
		var start sql.NullFloat64
		var hasOv bool
		if err = existingRows.Scan(&key, &rev, &start, &hasOv); err != nil {
			existingRows.Close()
			return 0, err
		}
		existing[key] = indexedState{rev: rev, startValid: start.Valid, start: start.Float64, hasOverview: hasOv}
	}
	err = existingRows.Err()
	existingRows.Close()
	if err != nil {
		return 0, err
	}

	tx, err := a.records.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&currentRev); err != nil {
		return 0, err
	}

	var last int64
	var totalCount int64
	var changedKeys []string
	for {
		rows, e := tx.QueryContext(ctx, `
			SELECT r.rowid, r.key, r.fingerprint, (i.key IS NOT NULL), i.start
			FROM records r
			LEFT JOIN timeline_index i ON i.key = r.key
			WHERE r.rowid > ?
			ORDER BY r.rowid
			LIMIT 5000`, last)
		if e != nil {
			return 0, e
		}
		nRows := 0
		for rows.Next() {
			var rowID int64
			var key, fp string
			var hasIdx bool
			var idxStart sql.NullFloat64
			if e = rows.Scan(&rowID, &key, &fp, &hasIdx, &idxStart); e != nil {
				rows.Close()
				return 0, e
			}
			last = rowID
			totalCount++
			nRows++
			old, found := existing[key]
			if found {
				delete(existing, key)
			}
			if !found || old.rev != fp || old.hasOverview != hasIdx || old.startValid != idxStart.Valid || (idxStart.Valid && old.start != idxStart.Float64) {
				changedKeys = append(changedKeys, key)
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return 0, e
		}
		if nRows == 0 {
			break
		}
	}

	deletedKeys := make([]string, 0, len(existing))
	for k := range existing {
		deletedKeys = append(deletedKeys, k)
	}

	const batchSize = 500
	for i := 0; i < len(changedKeys); i += batchSize {
		endIdx := i + batchSize
		if endIdx > len(changedKeys) {
			endIdx = len(changedKeys)
		}
		target, e := a.index.BeginTx(ctx, nil)
		if e != nil {
			return 0, e
		}
		for _, key := range changedKeys[i:endIdx] {
			if e = updateOverviewRecord(ctx, tx, target, key); e != nil {
				target.Rollback()
				return 0, e
			}
			var rev, title, text, label string
			var from, to sql.NullFloat64
			e = tx.QueryRowContext(ctx, "SELECT r.fingerprint,coalesce(json_extract(i.data,'$.title'),json_extract(r.record,'$.group_title'),''),coalesce(json_extract(r.record,'$.text'),''),coalesce(json_extract(i.data,'$.source'),r.source),i.start,i.end FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE r.key=?", key).Scan(&rev, &title, &text, &label, &from, &to)
			if errors.Is(e, sql.ErrNoRows) {
				_, e = target.ExecContext(ctx, "DELETE FROM search_documents WHERE key=?", key)
			} else if e == nil {
				if _, e = target.ExecContext(ctx, "INSERT INTO search_documents(key,revision,title,text) VALUES(?,?,?,?) ON CONFLICT(key) DO UPDATE SET revision=excluded.revision,title=excluded.title,text=excluded.text", key, rev, title, text); e == nil {
					_, e = target.ExecContext(ctx, "INSERT OR REPLACE INTO search_metadata SELECT key,rowid,?,?,? FROM search_documents WHERE key=?", label, from, to, key)
				}
			}
			if e != nil {
				target.Rollback()
				return 0, e
			}
		}
		if e = target.Commit(); e != nil {
			return 0, e
		}
	}

	for i := 0; i < len(deletedKeys); i += batchSize {
		endIdx := i + batchSize
		if endIdx > len(deletedKeys) {
			endIdx = len(deletedKeys)
		}
		target, e := a.index.BeginTx(ctx, nil)
		if e != nil {
			return 0, e
		}
		for _, key := range deletedKeys[i:endIdx] {
			if _, e = target.ExecContext(ctx, "DELETE FROM overview_projection WHERE key=?", key); e != nil {
				target.Rollback()
				return 0, e
			}
			if _, e = target.ExecContext(ctx, "DELETE FROM search_documents WHERE key=?", key); e != nil {
				target.Rollback()
				return 0, e
			}
		}
		if e = target.Commit(); e != nil {
			return 0, e
		}
	}

	target, err := a.index.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer target.Rollback()
	if statsCurrent && (len(changedKeys) > 0 || len(deletedKeys) > 0) {
		if err = a.refreshOverviewStatisticsTx(ctx, target); err != nil {
			return 0, err
		}
	}
	if _, err = target.ExecContext(ctx,
		"INSERT OR REPLACE INTO search_state VALUES('checkpoint',?),('overview_checkpoint',?),('count',?),('search_metadata_complete','true')",
		currentRev, currentRev, fmt.Sprint(totalCount),
	); err != nil {
		return 0, err
	}
	if err = target.Commit(); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return len(changedKeys) + len(deletedKeys), nil
}

func (a *Archive) indexedPageKeys(ctx context.Context, q Query, c cursor) ([]string, bool, error) {
	ready, err := a.indexState(ctx, "search_metadata_complete")
	if err != nil {
		return nil, false, err
	}
	if ready != "true" {
		return nil, false, nil
	}
	where := "1=1"
	args := []any{}
	from := "search_metadata m"
	if q.Search != "" {
		from = "archive_search f JOIN search_metadata m ON m.docid=f.rowid"
		where = "archive_search MATCH ?"
		args = append(args, "\""+strings.ReplaceAll(q.Search, "\"", "\"\"")+"\"")
	}
	if q.Undated {
		where += " AND m.start IS NULL"
	} else {
		if q.DatedOnly {
			where += " AND m.start IS NOT NULL"
		}
		if !q.Start.IsZero() {
			where += " AND m.start>=?"
			args = append(args, recordBound(q.Start))
		}
		if !q.End.IsZero() {
			where += " AND m.start<?"
			args = append(args, recordBound(q.End))
		}
	}
	sf, sa := a.sourceFilter(q, "m.source")
	where += sf
	args = append(args, sa...)
	if c.ID != "" {
		if c.At == nil {
			where += " AND m.start IS NULL AND 'record:'||m.key>?"
			args = append(args, c.ID)
		} else {
			at, e := time.Parse(time.RFC3339Nano, *c.At)
			if e != nil {
				return nil, true, ErrCursorExpired
			}
			where += " AND (m.start<? OR (m.start=? AND 'record:'||m.key>?)"
			args = append(args, at.UnixMilli(), at.UnixMilli(), c.ID)
			if q.Start.IsZero() && !q.DatedOnly {
				where += " OR m.start IS NULL"
			}
			where += ")"
		}
	}
	args = append(args, q.Limit+1)
	rows, e := a.index.QueryContext(ctx, "SELECT m.key FROM "+from+" WHERE "+where+" ORDER BY m.start DESC,m.key LIMIT ?", args...)
	if e != nil {
		return nil, true, e
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var k string
		if e = rows.Scan(&k); e != nil {
			return nil, true, e
		}
		keys = append(keys, k)
	}
	return keys, true, rows.Err()
}
