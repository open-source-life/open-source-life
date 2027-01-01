package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/mesh"
)

const recordsSchemaSQL = `
CREATE TABLE IF NOT EXISTS records(
	key TEXT PRIMARY KEY,
	record TEXT NOT NULL CHECK(json_valid(record)),
	source TEXT NOT NULL,
	group_path TEXT NOT NULL,
	rid TEXT NOT NULL,
	month TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	UNIQUE(source, group_path, rid)
);
CREATE INDEX IF NOT EXISTS record_partition ON records(source, group_path, month);
CREATE TABLE IF NOT EXISTS versions(
	key TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	record TEXT NOT NULL,
	PRIMARY KEY(key, fingerprint)
);
CREATE TABLE IF NOT EXISTS timeline_index(
	key TEXT PRIMARY KEY,
	fingerprint TEXT NOT NULL,
	version INTEGER NOT NULL,
	start REAL,
	end REAL,
	entity TEXT,
	revision TEXT,
	observed TEXT,
	kind TEXT,
	canonical_id TEXT,
	data TEXT
);
CREATE INDEX IF NOT EXISTS timeline_dates ON timeline_index(start, end);
CREATE INDEX IF NOT EXISTS timeline_entities ON timeline_index(entity, observed);
CREATE INDEX IF NOT EXISTS timeline_canonical ON timeline_index(canonical_id);
CREATE INDEX IF NOT EXISTS timeline_source ON timeline_index(json_extract(data, '$.source'));
CREATE TABLE IF NOT EXISTS metadata(key TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT OR IGNORE INTO metadata VALUES('revision', '0');
CREATE TABLE IF NOT EXISTS migrations(path TEXT PRIMARY KEY, checksum TEXT NOT NULL, records INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS ingestion_receipts(source_id TEXT NOT NULL, batch_id TEXT NOT NULL, digest TEXT NOT NULL, receipt TEXT NOT NULL, PRIMARY KEY(source_id, batch_id));
CREATE TABLE IF NOT EXISTS ingestion_observations(key TEXT PRIMARY KEY, checked_at TEXT NOT NULL);
`

type ArchiveIndexRow struct {
	Fingerprint string   `json:"fingerprint"`
	Version     int      `json:"version"`
	Start       *float64 `json:"start,omitempty"`
	End         *float64 `json:"end,omitempty"`
	Entity      *string  `json:"entity,omitempty"`
	Revision    *string  `json:"revision,omitempty"`
	Observed    *string  `json:"observed,omitempty"`
	Kind        *string  `json:"kind,omitempty"`
	CanonicalID *string  `json:"canonical_id,omitempty"`
	Data        *string  `json:"data,omitempty"`
}

type ArchivePayload struct {
	Key         string           `json:"key"`
	Record      json.RawMessage  `json:"record"`
	Source      string           `json:"source"`
	GroupPath   string           `json:"group_path"`
	RID         string           `json:"rid"`
	Month       string           `json:"month"`
	Fingerprint string           `json:"fingerprint"`
	Index       *ArchiveIndexRow `json:"index,omitempty"`
}

// ArchiveBridge synchronizes collector Records.sqlite rows across all mesh nodes
// via signed archive.put ops so distributed collector nodes and passive backup
// nodes converge automatically in real time.
type ArchiveBridge struct {
	mu                    sync.Mutex
	publishMu             sync.Mutex
	app                   *app.App
	archive               *ingest.Archive
	dbPath                string
	db                    *sql.DB
	waitForProjection     bool
	publishedLoaded       bool
	published             map[string]publishedPair
	lastSig               string
	lastWaitForProjection bool
}

// sqliteFileSignature returns a fast, connection-free fingerprint of a SQLite
// database and its WAL sidecar so idle callers can skip scanning 200k+ rows.
// Any commit updates either the 4-byte SQLite header change counter (bytes 24..28)
// or the WAL file size/salt/tail checksum.
func sqliteFileSignature(path string) string {
	if path == "" {
		return ""
	}
	h := sha256.New()
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	fmt.Fprintf(h, "db:%d:%d;", info.Size(), info.ModTime().UnixNano())
	if f, err := os.Open(path); err == nil {
		var hdr [100]byte
		n, _ := io.ReadFull(f, hdr[:])
		if n > 0 {
			h.Write(hdr[:n])
		}
		f.Close()
	}
	walPath := path + "-wal"
	if winfo, err := os.Stat(walPath); err == nil {
		fmt.Fprintf(h, "|wal:%d:%d;", winfo.Size(), winfo.ModTime().UnixNano())
		if wf, err := os.Open(walPath); err == nil {
			var head [32]byte
			if n, _ := io.ReadFull(wf, head[:]); n > 0 {
				h.Write(head[:n])
			}
			if winfo.Size() > 32 {
				var tail [32]byte
				if n, _ := wf.ReadAt(tail[:], winfo.Size()-32); n > 0 {
					h.Write(tail[:n])
				}
			}
			wf.Close()
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func ensureRecordsDB(archiveDir string) (string, error) {
	dataDir := filepath.Join(archiveDir, "Data")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return "", err
	}
	dbPath := filepath.Join(dataDir, "Records.sqlite")
	db, err := openRecordsSQLite(dbPath, false)
	if err != nil {
		return "", err
	}
	defer db.Close()
	if _, err := db.Exec(recordsSchemaSQL); err != nil {
		return "", err
	}
	_ = os.Chmod(dbPath, 0600)
	return dbPath, nil
}

func openRecordsSQLite(path string, readOnly bool) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Add("_pragma", "busy_timeout(15000)")
	q.Add("_pragma", "cache_size(-16384)")
	q.Add("_pragma", "temp_store(MEMORY)")
	if readOnly {
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(NORMAL)")
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	return db, nil
}

func newArchiveBridge(a *app.App, archive *ingest.Archive, dbPath string) *ArchiveBridge {
	return &ArchiveBridge{app: a, archive: archive, dbPath: dbPath}
}

// recordsDB returns the single persistent SQLite handle for Records.sqlite.
// Reusing one connection (instead of opening/closing per batch) avoids Linux
// POSIX fcntl close() releasing WAL/SHM locks held by ingest.Archive in the
// same process and prevents SQLITE_IOERR_SHORT_READ (522) during sync.
// Caller must hold b.mu.
func (b *ArchiveBridge) recordsDB() (*sql.DB, error) {
	if b.db != nil {
		return b.db, nil
	}
	db, err := openRecordsSQLite(b.dbPath, false)
	if err != nil {
		return nil, err
	}
	b.db = db
	return db, nil
}

// Close closes the persistent Records.sqlite connection held by ArchiveBridge.
func (b *ArchiveBridge) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	db := b.db
	b.db = nil
	b.mu.Unlock()
	if db != nil {
		_ = db.Close()
	}
}

type publishedPair struct{ fp, idxFP string }

func (b *ArchiveBridge) ensurePublishedCache(ctx context.Context) error {
	if b.publishedLoaded {
		return nil
	}
	published := map[string]publishedPair{}
	pRows, err := b.app.Store.DB.QueryContext(ctx, "SELECT key, fingerprint, index_fp FROM archive_published")
	if err != nil {
		return err
	}
	for pRows.Next() {
		var k, fp, idxFP string
		if err := pRows.Scan(&k, &fp, &idxFP); err != nil {
			pRows.Close()
			return err
		}
		published[k] = publishedPair{fp: fp, idxFP: idxFP}
	}
	pRows.Close()
	if err := pRows.Err(); err != nil {
		return err
	}
	b.published = published
	b.publishedLoaded = true
	return nil
}

const metaArchivePublishedSigKey = "archive_published_sig"

func (b *ArchiveBridge) expectedPublishedSig(fileSig string) string {
	if fileSig == "" {
		return ""
	}
	wait := "0"
	if b.waitForProjection {
		wait = "1"
	}
	excl := ""
	if b.app != nil && b.app.Mesh != nil {
		if list := b.app.Mesh.SyncExclude(); len(list) > 0 {
			h := sha256.New()
			for _, s := range list {
				h.Write([]byte(s))
				h.Write([]byte{0})
			}
			excl = hex.EncodeToString(h.Sum(nil)[:8])
		}
	}
	return fileSig + "|" + wait + "|" + excl
}

func (b *ArchiveBridge) loadPersistedSig(ctx context.Context) string {
	if b.app == nil || b.app.Store == nil {
		return ""
	}
	return b.app.Meta(ctx, metaArchivePublishedSigKey)
}

func (b *ArchiveBridge) savePersistedSig(ctx context.Context, combined string) {
	if b.app == nil || b.app.Store == nil || combined == "" {
		return
	}
	_ = b.app.SetMeta(ctx, metaArchivePublishedSigKey, combined)
}

// ResetSignature clears the cached file signature so the next PublishChanges
// re-scans Records.sqlite (for example after re-enabling a synced stream).
func (b *ArchiveBridge) ResetSignature() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.lastSig = ""
	if b.app != nil && b.app.Store != nil {
		_, _ = b.app.Store.DB.Exec("DELETE FROM meta WHERE key=?", metaArchivePublishedSigKey)
	}
	b.mu.Unlock()
}

// PublishChanges scans Records.sqlite for rows not yet emitted to mesh_ops (or
// whose fingerprint / timeline_index updated) and publishes them in bounded batches
// in sequential rowid order, yielding b.mu between batches so ApplyOps never starves.
func (b *ArchiveBridge) PublishChanges(ctx context.Context) (int, error) {
	if b == nil || b.app == nil || b.app.Mesh == nil || b.dbPath == "" {
		return 0, nil
	}
	b.publishMu.Lock()
	defer b.publishMu.Unlock()

	b.mu.Lock()
	sig := sqliteFileSignature(b.dbPath)
	combinedSig := b.expectedPublishedSig(sig)
	if combinedSig != "" {
		if b.publishedLoaded && sig == b.lastSig && b.lastWaitForProjection == b.waitForProjection {
			b.mu.Unlock()
			return 0, nil
		}
		if !b.publishedLoaded && b.loadPersistedSig(ctx) == combinedSig {
			b.lastSig = sig
			b.lastWaitForProjection = b.waitForProjection
			b.mu.Unlock()
			return 0, nil
		}
	}
	if err := b.ensurePublishedCache(ctx); err != nil {
		b.mu.Unlock()
		return 0, err
	}
	rdb, err := b.recordsDB()
	if err != nil {
		b.mu.Unlock()
		return 0, err
	}

	// Lightweight rowid/key/fingerprint scan only (no JSON blobs).
	scanRows, err := rdb.QueryContext(ctx, `
		SELECT r.rowid, r.key, r.fingerprint, i.fingerprint, coalesce(nullif(json_extract(i.data, '$.source'), ''), r.source)
		FROM records r
		LEFT JOIN timeline_index i ON i.key = r.key`)
	if err != nil {
		b.mu.Unlock()
		return 0, err
	}
	var changedRowIDs []int64
	for scanRows.Next() {
		var rowID int64
		var key, fp, src string
		var idxFP sql.NullString
		if err := scanRows.Scan(&rowID, &key, &fp, &idxFP, &src); err != nil {
			scanRows.Close()
			b.mu.Unlock()
			return 0, err
		}
		if src != "" && !b.app.Mesh.AllowsScope(ingest.StreamID(src)) {
			continue
		}
		hasMatchingIndex := idxFP.Valid && idxFP.String == fp
		if b.waitForProjection && !hasMatchingIndex {
			continue
		}
		wantIdxFP := ""
		if hasMatchingIndex {
			wantIdxFP = idxFP.String
		}
		if cur, ok := b.published[key]; ok && cur.fp == fp && cur.idxFP == wantIdxFP {
			continue
		}
		changedRowIDs = append(changedRowIDs, rowID)
	}
	scanRows.Close()
	if err := scanRows.Err(); err != nil {
		b.mu.Unlock()
		return 0, err
	}
	if len(changedRowIDs) == 0 {
		b.lastSig = sig
		b.lastWaitForProjection = b.waitForProjection
		b.savePersistedSig(ctx, combinedSig)
		b.mu.Unlock()
		return 0, nil
	}
	b.mu.Unlock()

	// Sort by rowid so table reads stay sequential across large multi-GB SQLite files.
	sort.Slice(changedRowIDs, func(i, j int) bool { return changedRowIDs[i] < changedRowIDs[j] })

	total := 0
	const batchSize = 500
	for start := 0; start < len(changedRowIDs); start += batchSize {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		end := start + batchSize
		if end > len(changedRowIDs) {
			end = len(changedRowIDs)
		}
		n, err := b.publishRowIDBatch(ctx, changedRowIDs[start:end])
		total += n
		if err != nil {
			return total, err
		}
	}

	b.mu.Lock()
	finalSig := sqliteFileSignature(b.dbPath)
	b.lastSig = finalSig
	b.lastWaitForProjection = b.waitForProjection
	b.savePersistedSig(ctx, b.expectedPublishedSig(finalSig))
	b.mu.Unlock()
	return total, nil
}

func (b *ArchiveBridge) publishRowIDBatch(ctx context.Context, rowIDs []int64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	rdb, err := b.recordsDB()
	if err != nil {
		return 0, err
	}
	stmt, err := rdb.PrepareContext(ctx, `
		SELECT r.key, r.record, r.source, r.group_path, r.rid, r.month, r.fingerprint,
		       i.fingerprint, i.version, i.start, i.end, i.entity, i.revision, i.observed, i.kind, i.canonical_id, i.data
		FROM records r
		LEFT JOIN timeline_index i ON i.key = r.key
		WHERE r.rowid = ?`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	batch := make([]mesh.LocalOp, 0, len(rowIDs))
	track := make([]struct{ key, fp, idxFP string }, 0, len(rowIDs))

	for _, rowID := range rowIDs {
		var p ArchivePayload
		var rawRec string
		var idxFP sql.NullString
		var idxVer sql.NullInt64
		var idxStart, idxEnd sql.NullFloat64
		var idxEntity, idxRev, idxObs, idxKind, idxCanon, idxData sql.NullString
		err := stmt.QueryRowContext(ctx, rowID).Scan(
			&p.Key, &rawRec, &p.Source, &p.GroupPath, &p.RID, &p.Month, &p.Fingerprint,
			&idxFP, &idxVer, &idxStart, &idxEnd, &idxEntity, &idxRev, &idxObs, &idxKind, &idxCanon, &idxData,
		)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		effectiveSource := p.Source
		if idxData.Valid && idxData.String != "" {
			var projected struct {
				Source string `json:"source"`
			}
			if json.Unmarshal([]byte(idxData.String), &projected) == nil && projected.Source != "" {
				effectiveSource = projected.Source
			}
		}
		if effectiveSource != "" && !b.app.Mesh.AllowsScope(ingest.StreamID(effectiveSource)) {
			continue
		}
		hasMatchingIndex := idxFP.Valid && idxFP.String == p.Fingerprint
		if b.waitForProjection && !hasMatchingIndex {
			continue
		}
		wantIdxFP := ""
		if hasMatchingIndex {
			wantIdxFP = idxFP.String
		}
		if cur, ok := b.published[p.Key]; ok && cur.fp == p.Fingerprint && cur.idxFP == wantIdxFP {
			continue
		}
		p.Record = json.RawMessage(rawRec)
		if hasMatchingIndex {
			idx := &ArchiveIndexRow{
				Fingerprint: idxFP.String,
				Version:     int(idxVer.Int64),
			}
			if idxStart.Valid {
				v := idxStart.Float64
				idx.Start = &v
			}
			if idxEnd.Valid {
				v := idxEnd.Float64
				idx.End = &v
			}
			if idxEntity.Valid {
				v := idxEntity.String
				idx.Entity = &v
			}
			if idxRev.Valid {
				v := idxRev.String
				idx.Revision = &v
			}
			if idxObs.Valid {
				v := idxObs.String
				idx.Observed = &v
			}
			if idxKind.Valid {
				v := idxKind.String
				idx.Kind = &v
			}
			if idxCanon.Valid {
				v := idxCanon.String
				idx.CanonicalID = &v
			}
			if idxData.Valid {
				v := idxData.String
				idx.Data = &v
			}
			p.Index = idx
		}
		batch = append(batch, mesh.LocalOp{
			Kind:     mesh.KindArchivePut,
			EntityID: p.Key,
			Payload:  p,
		})
		track = append(track, struct{ key, fp, idxFP string }{key: p.Key, fp: p.Fingerprint, idxFP: wantIdxFP})
	}
	if len(batch) == 0 {
		return 0, nil
	}
	n, err := b.app.Mesh.RecordLocalBatch(ctx, batch)
	if err != nil {
		return 0, err
	}
	tx, err := b.app.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, item := range track {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO archive_published(key,fingerprint,index_fp) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET fingerprint=excluded.fingerprint,index_fp=excluded.index_fp",
			item.key, item.fp, item.idxFP,
		); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	for _, item := range track {
		b.published[item.key] = publishedPair{fp: item.fp, idxFP: item.idxFP}
	}
	return n, nil
}

// ApplyOp merges an incoming signed archive.put op into local Records.sqlite,
// preserving prior fingerprints in versions and avoiding re-emission loops.
func (b *ArchiveBridge) ApplyOp(ctx context.Context, op mesh.Op) error {
	return b.ApplyOps(ctx, []mesh.Op{op})
}

// ApplyOps merges a batch of signed archive.put ops into local Records.sqlite
// in a single transaction instead of opening and fsyncing per op.
func (b *ArchiveBridge) ApplyOps(ctx context.Context, ops []mesh.Op) error {
	if b == nil || b.dbPath == "" || len(ops) == 0 {
		return nil
	}
	payloads := make([]ArchivePayload, 0, len(ops))
	for _, op := range ops {
		var p ArchivePayload
		if err := json.Unmarshal(op.Payload, &p); err != nil {
			return err
		}
		if p.Key == "" || p.Fingerprint == "" || len(p.Record) == 0 {
			return errors.New("incomplete archive mesh payload")
		}
		payloads = append(payloads, p)
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	rdb, err := b.recordsDB()
	if err != nil {
		return err
	}

	tx, err := rdb.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	changed := false
	hasNewSource := false
	type pubTrack struct{ key, fp, idxFP string }
	tracked := make([]pubTrack, 0, len(payloads))
	for _, p := range payloads {
		if b.archive != nil && !hasNewSource {
			effectiveSource := p.Source
			if p.Index != nil && p.Index.Data != nil && *p.Index.Data != "" {
				var projected struct {
					Source string `json:"source"`
				}
				if json.Unmarshal([]byte(*p.Index.Data), &projected) == nil && projected.Source != "" {
					effectiveSource = projected.Source
				}
			}
			if effectiveSource != "" && !b.archive.HasSource(effectiveSource) {
				hasNewSource = true
			}
		}
		var oldRec, oldFP string
		err = tx.QueryRowContext(ctx, "SELECT record, fingerprint FROM records WHERE key=?", p.Key).Scan(&oldRec, &oldFP)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err = tx.ExecContext(ctx,
				"INSERT INTO records(key,record,source,group_path,rid,month,fingerprint) VALUES(?,?,?,?,?,?,?)",
				p.Key, string(p.Record), p.Source, p.GroupPath, p.RID, p.Month, p.Fingerprint,
			); err != nil {
				return err
			}
			changed = true
		} else if err != nil {
			return err
		} else if oldFP != p.Fingerprint {
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO versions(key,fingerprint,record) VALUES(?,?,?)", p.Key, oldFP, oldRec); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM versions WHERE key=? AND fingerprint=?", p.Key, p.Fingerprint); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx,
				"UPDATE records SET record=?, source=?, group_path=?, rid=?, month=?, fingerprint=? WHERE key=?",
				string(p.Record), p.Source, p.GroupPath, p.RID, p.Month, p.Fingerprint, p.Key,
			); err != nil {
				return err
			}
			changed = true
		}

		idxFP := ""
		if p.Index != nil && (p.Index.Fingerprint == "" || p.Index.Fingerprint == p.Fingerprint) {
			idxFP = p.Index.Fingerprint
			if _, err = tx.ExecContext(ctx,
				`INSERT OR REPLACE INTO timeline_index(key,fingerprint,version,start,end,entity,revision,observed,kind,canonical_id,data)
				 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
				p.Key, p.Index.Fingerprint, p.Index.Version, p.Index.Start, p.Index.End,
				p.Index.Entity, p.Index.Revision, p.Index.Observed, p.Index.Kind, p.Index.CanonicalID, p.Index.Data,
			); err != nil {
				return err
			}
			changed = true
		}
		tracked = append(tracked, pubTrack{key: p.Key, fp: p.Fingerprint, idxFP: idxFP})
	}

	var rev string
	if changed {
		_, _ = tx.ExecContext(ctx, "UPDATE metadata SET value=CAST(value AS INTEGER)+1 WHERE key='revision'")
	}
	_ = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&rev)
	if err = tx.Commit(); err != nil {
		return err
	}

	// Mark all applied records as already published in one transaction so this node
	// never re-emits what it received from a peer.
	if b.app != nil && b.app.Store != nil && len(tracked) > 0 {
		if ptx, err := b.app.Store.DB.BeginTx(ctx, nil); err == nil {
			for _, t := range tracked {
				_, _ = ptx.ExecContext(ctx,
					"INSERT INTO archive_published(key,fingerprint,index_fp) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET fingerprint=excluded.fingerprint,index_fp=excluded.index_fp",
					t.key, t.fp, t.idxFP,
				)
			}
			if ptx.Commit() == nil && b.publishedLoaded {
				for _, t := range tracked {
					b.published[t.key] = publishedPair{fp: t.fp, idxFP: t.idxFP}
				}
			}
		}
	}
	if changed {
		// All rows applied by this peer batch are now recorded in archive_published;
		// if the database was already cleanly published before this batch, advance
		// the persisted signature so restarts do not re-scan Records.sqlite.
		if b.lastSig != "" || b.loadPersistedSig(ctx) != "" {
			afterSig := sqliteFileSignature(b.dbPath)
			b.lastSig = afterSig
			b.lastWaitForProjection = b.waitForProjection
			b.savePersistedSig(ctx, b.expectedPublishedSig(afterSig))
		} else {
			b.lastSig = ""
		}
	}

	if changed && b.archive != nil {
		if hasNewSource {
			_ = b.archive.RefreshSources(ctx)
			for _, d := range b.archive.Streams() {
				_ = b.app.StoreDefinition(ctx, d)
			}
		}
		if rev != "" {
			_ = b.app.ObserveSource(ctx, "records:"+rev)
		}
	}
	return nil
}
