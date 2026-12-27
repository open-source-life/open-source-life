// Package bundle implements fast, checksum-verified full-node export and import
// so an entire Open Source Life node (SQLite database, verifiable mesh log,
// collector archive, wiki blobs, and collector scripts) can be exported in one
// ZIP and deployed or imported into a new node in seconds.
package bundle

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
	_ "modernc.org/sqlite"
)

const (
	Format        = "open-source-life-node"
	FormatVersion = 1

	entryMainDB    = "node/open-source-life.sqlite"
	entryArchiveDB = "node/archive/Data/Records.sqlite"
	prefixBlobs    = "node/wiki-blobs/"
	prefixCollect  = "node/collectors/"
	manifestName   = "manifest.json"
)

// Manifest describes a frozen, checksum-verified full-node export bundle.
type Manifest struct {
	Format        string            `json:"format"`
	FormatVersion int               `json:"format_version"`
	ExportID      string            `json:"export_id,omitempty"`
	CreatedAt     string            `json:"created_at"`
	Release       string            `json:"release"`
	SchemaVersion int               `json:"schema_version"`
	OwnerOnly     bool              `json:"owner_only"`
	Counts        map[string]int64  `json:"counts"`
	Includes      map[string]bool   `json:"includes"`
	Files         map[string]string `json:"files"`
}

// ExportOptions configures a full-node ZIP export.
type ExportOptions struct {
	ExportID      string
	CreatedAt     string
	DB            *sql.DB // live main SQLite handle (optional if DataDir has open-source-life.sqlite)
	DataDir       string
	ArchivePath   string
	CollectorsDir string
	OutputPath    string
	Prepare       func(ctx context.Context) error
}

// ImportOptions configures importing a full-node ZIP bundle into a fresh or running node.
type ImportOptions struct {
	BundlePath    string
	DataDir       string
	ArchivePath   string
	WikiDir       string
	CollectorsDir string
	ClusterKey    string
	Force         bool
	DB            *sql.DB // nil = offline/fresh-node direct install; non-nil = live transactional merge
	AfterImport   func(ctx context.Context) error
}

// ImportResult summarizes what was verified and imported from a node bundle.
type ImportResult struct {
	Mode          string           `json:"mode"`
	ExportID      string           `json:"export_id,omitempty"`
	CreatedAt     string           `json:"created_at,omitempty"`
	Counts        map[string]int64 `json:"counts"`
	WikiRestored  int              `json:"wiki_restored"`
	BlobsImported int              `json:"blobs_imported"`
	Collectors    int              `json:"collectors"`
	ArchiveLoaded bool             `json:"archive_loaded"`
}

// Export creates a consistent, checksum-verified full-node ZIP atomically at opts.OutputPath.
func Export(ctx context.Context, opts ExportOptions) (Manifest, error) {
	if opts.DataDir == "" || opts.OutputPath == "" {
		return Manifest{}, errors.New("bundle export requires DataDir and OutputPath")
	}
	if opts.Prepare != nil {
		if err := opts.Prepare(ctx); err != nil {
			return Manifest{}, err
		}
	}
	if opts.CreatedAt == "" {
		opts.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if opts.ArchivePath == "" {
		opts.ArchivePath = filepath.Join(opts.DataDir, "archive")
	}
	if opts.CollectorsDir == "" {
		opts.CollectorsDir = filepath.Join(opts.DataDir, "collectors")
	}

	workDir, err := os.MkdirTemp("", "osl-bundle-export-*")
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(workDir)

	// 1. Online-consistent snapshot of open-source-life.sqlite, scrubbed of node-local identity/runtime rows.
	mainSnap := filepath.Join(workDir, "open-source-life.sqlite")
	if err := snapshotMainDB(ctx, opts.DB, filepath.Join(opts.DataDir, "open-source-life.sqlite"), mainSnap); err != nil {
		return Manifest{}, fmt.Errorf("snapshot database: %w", err)
	}
	counts, err := sanitizeAndCountMainDB(ctx, mainSnap)
	if err != nil {
		return Manifest{}, fmt.Errorf("prepare database snapshot: %w", err)
	}

	// 2. Online-consistent snapshot of Records.sqlite (if present).
	archiveSrc := filepath.Join(opts.ArchivePath, "Data", "Records.sqlite")
	archiveSnap := filepath.Join(workDir, "Records.sqlite")
	hasArchive := false
	if info, err := os.Stat(archiveSrc); err == nil && info.Mode().IsRegular() {
		if err := snapshotSQLiteFile(ctx, archiveSrc, archiveSnap); err != nil {
			return Manifest{}, fmt.Errorf("snapshot archive: %w", err)
		}
		if err := countArchiveDB(ctx, archiveSnap, counts); err != nil {
			return Manifest{}, fmt.Errorf("inspect archive snapshot: %w", err)
		}
		hasArchive = true
	}

	// 3. Stream everything into a private temp ZIP next to OutputPath, hashing each entry in one pass.
	outDir := filepath.Dir(opts.OutputPath)
	if err := os.MkdirAll(outDir, 0700); err != nil {
		return Manifest{}, err
	}
	tmpZip, err := os.CreateTemp(outDir, ".bundle-*.zip")
	if err != nil {
		return Manifest{}, err
	}
	tmpPath := tmpZip.Name()
	defer os.Remove(tmpPath)
	defer tmpZip.Close()

	z := zip.NewWriter(tmpZip)
	files := map[string]string{}

	if err := zipFile(z, entryMainDB, mainSnap, zip.Deflate, 0600, files); err != nil {
		return Manifest{}, err
	}
	if hasArchive {
		if err := zipFile(z, entryArchiveDB, archiveSnap, zip.Deflate, 0600, files); err != nil {
			return Manifest{}, err
		}
	}

	blobCount, err := zipWikiBlobs(z, filepath.Join(opts.DataDir, "wiki-blobs"), files)
	if err != nil {
		return Manifest{}, fmt.Errorf("pack wiki blobs: %w", err)
	}
	counts["wiki_blobs"] = int64(blobCount)

	collectorCount, err := zipCollectors(z, opts.CollectorsDir, files)
	if err != nil {
		return Manifest{}, fmt.Errorf("pack collectors: %w", err)
	}
	counts["collectors"] = int64(collectorCount)

	manifest := Manifest{
		Format:        Format,
		FormatVersion: FormatVersion,
		ExportID:      opts.ExportID,
		CreatedAt:     opts.CreatedAt,
		Release:       model.Version,
		SchemaVersion: 1,
		OwnerOnly:     true,
		Counts:        counts,
		Includes: map[string]bool{
			"database":   true,
			"archive":    hasArchive,
			"wiki_blobs": blobCount > 0,
			"collectors": collectorCount > 0,
		},
		Files: files,
	}
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	entry, err := z.CreateHeader(&zip.FileHeader{Name: manifestName, Method: zip.Deflate, Modified: time.Now().UTC()})
	if err != nil {
		return Manifest{}, err
	}
	if _, err := entry.Write(rawManifest); err != nil {
		return Manifest{}, err
	}
	if err := z.Close(); err != nil {
		return Manifest{}, err
	}
	if err := tmpZip.Sync(); err != nil {
		return Manifest{}, err
	}
	if err := tmpZip.Close(); err != nil {
		return Manifest{}, err
	}
	if err := os.Chmod(tmpPath, 0600); err != nil {
		return Manifest{}, err
	}
	if err := os.Rename(tmpPath, opts.OutputPath); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// Import verifies and restores a full-node ZIP bundle into a fresh node (opts.DB == nil)
// or merges it into a live running node (opts.DB != nil).
func Import(ctx context.Context, opts ImportOptions) (ImportResult, error) {
	if opts.BundlePath == "" || opts.DataDir == "" {
		return ImportResult{}, errors.New("bundle import requires BundlePath and DataDir")
	}
	absData, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return ImportResult{}, err
	}
	opts.DataDir = absData
	if opts.ArchivePath == "" {
		opts.ArchivePath = filepath.Join(opts.DataDir, "archive")
	}
	if opts.WikiDir == "" {
		opts.WikiDir = filepath.Join(opts.DataDir, "wiki")
	}
	if opts.CollectorsDir == "" {
		opts.CollectorsDir = filepath.Join(opts.DataDir, "collectors")
	}

	zr, err := zip.OpenReader(opts.BundlePath)
	if err != nil {
		return ImportResult{}, fmt.Errorf("open bundle zip: %w", err)
	}
	defer zr.Close()

	entries := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return ImportResult{}, fmt.Errorf("bundle contains disallowed symlink %q", f.Name)
		}
		if err := validateZipName(f.Name); err != nil {
			return ImportResult{}, err
		}
		entries[f.Name] = f
	}

	manifestFile, ok := entries[manifestName]
	if !ok {
		return ImportResult{}, errors.New("bundle missing manifest.json")
	}
	manifest, err := readManifest(manifestFile)
	if err != nil {
		return ImportResult{}, err
	}
	if _, ok := entries[entryMainDB]; !ok {
		return ImportResult{}, errors.New("bundle missing node/open-source-life.sqlite")
	}
	if _, ok := manifest.Files[entryMainDB]; !ok {
		return ImportResult{}, errors.New("manifest missing checksum for node/open-source-life.sqlite")
	}
	// Every declared checksum in manifest.json must exist in the ZIP.
	for name := range manifest.Files {
		if _, ok := entries[name]; !ok {
			return ImportResult{}, fmt.Errorf("bundle missing declared file %q", name)
		}
	}

	if opts.DB == nil {
		return importOffline(ctx, opts, manifest, entries)
	}
	return importLive(ctx, opts, manifest, entries)
}

func importOffline(ctx context.Context, opts ImportOptions, manifest Manifest, entries map[string]*zip.File) (ImportResult, error) {
	mainPath := filepath.Join(opts.DataDir, "open-source-life.sqlite")
	if !opts.Force {
		if _, err := os.Stat(mainPath); err == nil {
			return ImportResult{}, fmt.Errorf("data directory already contains open-source-life.sqlite (pass --force to overwrite)")
		}
	}
	if err := os.MkdirAll(opts.DataDir, 0700); err != nil {
		return ImportResult{}, err
	}

	// Stage DBs into a temp dir inside DataDir first so a bad checksum never corrupts existing files.
	stageDir, err := os.MkdirTemp(opts.DataDir, ".import-stage-*")
	if err != nil {
		return ImportResult{}, err
	}
	defer os.RemoveAll(stageDir)

	stagedMain := filepath.Join(stageDir, "open-source-life.sqlite")
	if err := extractVerified(entries[entryMainDB], stagedMain, manifest.Files[entryMainDB], 0600); err != nil {
		return ImportResult{}, err
	}

	var stagedArchive string
	if f, ok := entries[entryArchiveDB]; ok {
		stagedArchive = filepath.Join(stageDir, "Records.sqlite")
		if err := extractVerified(f, stagedArchive, manifest.Files[entryArchiveDB], 0600); err != nil {
			return ImportResult{}, err
		}
	}

	// Extract verified wiki-blobs and collectors.
	blobsCount, err := extractBlobs(entries, manifest.Files, filepath.Join(opts.DataDir, "wiki-blobs"))
	if err != nil {
		return ImportResult{}, err
	}
	collectorsCount, err := extractCollectors(entries, manifest.Files, opts.CollectorsDir)
	if err != nil {
		return ImportResult{}, err
	}

	// Remove stale WAL/SHM sidecars before swapping in the clean snapshot.
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(mainPath + suffix)
	}
	if err := os.Rename(stagedMain, mainPath); err != nil {
		return ImportResult{}, err
	}

	archiveLoaded := false
	if stagedArchive != "" {
		archiveDataDir := filepath.Join(opts.ArchivePath, "Data")
		if err := os.MkdirAll(archiveDataDir, 0700); err != nil {
			return ImportResult{}, err
		}
		archiveTarget := filepath.Join(archiveDataDir, "Records.sqlite")
		for _, suffix := range []string{"-wal", "-shm"} {
			_ = os.Remove(archiveTarget + suffix)
		}
		if err := moveFile(stagedArchive, archiveTarget); err != nil {
			return ImportResult{}, err
		}
		archiveLoaded = true
	}

	// Open with storage.Open to reconcile schema automatically, scrub node-local meta, and materialize live wiki files.
	st, err := storage.Open(ctx, opts.DataDir)
	if err != nil {
		return ImportResult{}, fmt.Errorf("verify imported database: %w", err)
	}
	defer st.Close()

	if _, err := st.DB.ExecContext(ctx, "DELETE FROM meta WHERE key IN ('node_id','device_id','wiki_dir','node_public','node_name')"); err != nil {
		return ImportResult{}, err
	}

	wikiRestored, err := materializeWikiFiles(ctx, st.DB, filepath.Join(opts.DataDir, "wiki-blobs"), opts.WikiDir)
	if err != nil {
		return ImportResult{}, fmt.Errorf("materialize wiki files: %w", err)
	}

	if key := strings.TrimSpace(opts.ClusterKey); key != "" {
		privDir := filepath.Join(opts.DataDir, "private")
		if err := os.MkdirAll(privDir, 0700); err != nil {
			return ImportResult{}, err
		}
		if err := os.WriteFile(filepath.Join(privDir, "cluster-key"), []byte(key+"\n"), 0600); err != nil {
			return ImportResult{}, err
		}
	}

	return ImportResult{
		Mode:          "offline",
		ExportID:      manifest.ExportID,
		CreatedAt:     manifest.CreatedAt,
		Counts:        manifest.Counts,
		WikiRestored:  wikiRestored,
		BlobsImported: blobsCount,
		Collectors:    collectorsCount,
		ArchiveLoaded: archiveLoaded,
	}, nil
}

func importLive(ctx context.Context, opts ImportOptions, manifest Manifest, entries map[string]*zip.File) (ImportResult, error) {
	stageDir, err := os.MkdirTemp("", "osl-live-import-*")
	if err != nil {
		return ImportResult{}, err
	}
	defer os.RemoveAll(stageDir)

	stagedMain := filepath.Join(stageDir, "open-source-life.sqlite")
	if err := extractVerified(entries[entryMainDB], stagedMain, manifest.Files[entryMainDB], 0600); err != nil {
		return ImportResult{}, err
	}
	// Reconcile the staged DB schema to match the current binary before attaching.
	reconciled, err := storage.Open(ctx, stageDir)
	if err != nil {
		return ImportResult{}, fmt.Errorf("reconcile bundle database: %w", err)
	}
	reconciled.Close()

	var stagedArchive string
	if f, ok := entries[entryArchiveDB]; ok {
		stagedArchive = filepath.Join(stageDir, "Records.sqlite")
		if err := extractVerified(f, stagedArchive, manifest.Files[entryArchiveDB], 0600); err != nil {
			return ImportResult{}, err
		}
	}

	// Extract verified blobs & collectors before committing DB rows so materialized files exist immediately.
	blobsDir := filepath.Join(opts.DataDir, "wiki-blobs")
	blobsCount, err := extractBlobs(entries, manifest.Files, blobsDir)
	if err != nil {
		return ImportResult{}, err
	}
	collectorsCount, err := extractCollectors(entries, manifest.Files, opts.CollectorsDir)
	if err != nil {
		return ImportResult{}, err
	}

	// Merge main SQLite in one fast transactional ATTACH pass.
	if err := mergeMainDB(ctx, opts.DB, stagedMain); err != nil {
		return ImportResult{}, fmt.Errorf("merge database: %w", err)
	}

	archiveLoaded := false
	if stagedArchive != "" {
		archiveTarget := filepath.Join(opts.ArchivePath, "Data", "Records.sqlite")
		if err := mergeArchiveDB(ctx, archiveTarget, stagedArchive); err != nil {
			return ImportResult{}, fmt.Errorf("merge archive database: %w", err)
		}
		archiveLoaded = true
	}

	wikiRestored, err := materializeWikiFiles(ctx, opts.DB, blobsDir, opts.WikiDir)
	if err != nil {
		return ImportResult{}, fmt.Errorf("materialize wiki files: %w", err)
	}

	if opts.AfterImport != nil {
		if err := opts.AfterImport(ctx); err != nil {
			return ImportResult{}, err
		}
	}

	return ImportResult{
		Mode:          "live",
		ExportID:      manifest.ExportID,
		CreatedAt:     manifest.CreatedAt,
		Counts:        manifest.Counts,
		WikiRestored:  wikiRestored,
		BlobsImported: blobsCount,
		Collectors:    collectorsCount,
		ArchiveLoaded: archiveLoaded,
	}, nil
}

// mergeMainDB attaches srcPath and merges all domain, mesh, collector, and wiki tables
// into dst in a single atomic transaction using deterministic HLC precedence.
func mergeMainDB(ctx context.Context, dst *sql.DB, srcPath string) error {
	conn, err := dst.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS import_src", srcPath); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "DETACH DATABASE import_src")

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	stmts := []string{
		`INSERT OR IGNORE INTO main.definitions(stream_id,revision,json)
		 SELECT stream_id,revision,json FROM import_src.definitions`,

		`INSERT INTO main.definition_heads(stream_id,revision,hlc)
		 SELECT stream_id,revision,hlc FROM import_src.definition_heads WHERE true
		 ON CONFLICT(stream_id) DO UPDATE SET revision=excluded.revision, hlc=excluded.hlc
		 WHERE main.definition_heads.hlc = '' OR excluded.hlc >= main.definition_heads.hlc`,

		`INSERT INTO main.items(id,stream_id,revision,hlc,json,updated_at,deleted)
		 SELECT id,stream_id,revision,hlc,json,updated_at,deleted FROM import_src.items WHERE true
		 ON CONFLICT(id) DO UPDATE SET
		   stream_id=excluded.stream_id, revision=excluded.revision, hlc=excluded.hlc,
		   json=excluded.json, updated_at=excluded.updated_at, deleted=excluded.deleted
		 WHERE main.items.hlc = '' OR excluded.hlc >= main.items.hlc`,

		`INSERT OR IGNORE INTO main.revisions(item_id,revision,json)
		 SELECT item_id,revision,json FROM import_src.revisions`,

		`INSERT OR IGNORE INTO main.events(id,item_id,revision,event_time,kind,json)
		 SELECT id,item_id,revision,event_time,kind,json FROM import_src.events ORDER BY seq ASC`,

		`INSERT OR IGNORE INTO main.operations(id,hash,json,result,state)
		 SELECT id,hash,json,result,state FROM import_src.operations ORDER BY seq ASC`,

		`INSERT INTO main.preferences(key,hlc,json)
		 SELECT key,hlc,json FROM import_src.preferences WHERE true
		 ON CONFLICT(key) DO UPDATE SET hlc=excluded.hlc, json=excluded.json
		 WHERE main.preferences.hlc = '' OR excluded.hlc >= main.preferences.hlc`,

		`INSERT OR IGNORE INTO main.drafts(id,json)
		 SELECT id,json FROM import_src.drafts`,

		`INSERT OR IGNORE INTO main.processing_results(id,processor,fingerprint,json)
		 SELECT id,processor,fingerprint,json FROM import_src.processing_results`,

		`INSERT OR IGNORE INTO main.collector_sources(id,config,checked_at,changed_at,received_at,detail)
		 SELECT id,config,checked_at,changed_at,received_at,detail FROM import_src.collector_sources`,

		`INSERT OR IGNORE INTO main.mesh_ops(id,author,prev,hlc,node_id,kind,entity_id,payload,sig,received_at)
		 SELECT id,author,prev,hlc,node_id,kind,entity_id,payload,sig,received_at FROM import_src.mesh_ops ORDER BY seq ASC`,

		`INSERT OR IGNORE INTO main.mesh_witnesses(root,tree_size,witness_author,witness_pub,timestamp,sig)
		 SELECT root,tree_size,witness_author,witness_pub,timestamp,sig FROM import_src.mesh_witnesses`,

		`INSERT INTO main.archive_published(key,fingerprint,index_fp)
		 SELECT key,fingerprint,index_fp FROM import_src.archive_published WHERE true
		 ON CONFLICT(key) DO UPDATE SET fingerprint=excluded.fingerprint, index_fp=excluded.index_fp`,

		`INSERT INTO main.collector_files(path,sha256,hlc,deleted)
		 SELECT path,sha256,hlc,deleted FROM import_src.collector_files WHERE true
		 ON CONFLICT(path) DO UPDATE SET sha256=excluded.sha256, hlc=excluded.hlc, deleted=excluded.deleted
		 WHERE main.collector_files.hlc = '' OR excluded.hlc >= main.collector_files.hlc`,

		`INSERT INTO main.collector_secrets(collector_id,hlc,ciphertext,updated_at)
		 SELECT collector_id,hlc,ciphertext,updated_at FROM import_src.collector_secrets WHERE true
		 ON CONFLICT(collector_id) DO UPDATE SET hlc=excluded.hlc, ciphertext=excluded.ciphertext, updated_at=excluded.updated_at
		 WHERE main.collector_secrets.hlc = '' OR excluded.hlc >= main.collector_secrets.hlc`,

		`INSERT INTO main.wiki_files(path,sha256,size,mime,mtime,hlc,deleted)
		 SELECT path,sha256,size,mime,mtime,hlc,deleted FROM import_src.wiki_files WHERE true
		 ON CONFLICT(path) DO UPDATE SET
		   sha256=excluded.sha256, size=excluded.size, mime=excluded.mime,
		   mtime=excluded.mtime, hlc=excluded.hlc, deleted=excluded.deleted
		 WHERE main.wiki_files.hlc = '' OR excluded.hlc >= main.wiki_files.hlc`,

		`INSERT INTO main.wiki_history(path,sha256,size,mime,recorded_at,hlc,deleted)
		 SELECT s.path,s.sha256,s.size,s.mime,s.recorded_at,s.hlc,s.deleted
		 FROM import_src.wiki_history s
		 WHERE NOT EXISTS (
		   SELECT 1 FROM main.wiki_history m
		   WHERE m.path=s.path AND m.hlc=s.hlc AND m.sha256=s.sha256 AND m.deleted=s.deleted
		 )
		 ORDER BY s.seq ASC`,
	}

	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	// Rebuild FTS5 authored search index for all active items so search reflects HLC winners cleanly.
	if _, err := conn.ExecContext(ctx, "DELETE FROM main.search"); err != nil {
		return err
	}
	rows, err := conn.QueryContext(ctx, "SELECT json FROM main.items WHERE deleted = 0")
	if err != nil {
		return err
	}
	var active []model.Item
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var item model.Item
		if err := json.Unmarshal([]byte(raw), &item); err == nil {
			active = append(active, item)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range active {
		fieldsJSON, _ := json.Marshal(item.Fields)
		if _, err := conn.ExecContext(ctx, "INSERT INTO main.search(id,stream_id,text) VALUES(?,?,?)", item.ID, item.StreamID, string(fieldsJSON)+"\n"+item.Body); err != nil {
			return err
		}
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}

func mergeArchiveDB(ctx context.Context, dstPath, srcPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0700); err != nil {
		return err
	}
	if _, err := os.Stat(dstPath); errors.Is(err, os.ErrNotExist) {
		return copyFileAtomic(srcPath, dstPath, 0600)
	}
	db, err := openSQLite(dstPath)
	if err != nil {
		return err
	}
	defer db.Close()

	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS import_src", srcPath); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "DETACH DATABASE import_src")

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	// Preserve any replaced local record version before updating current records.
	stmts := []string{
		`INSERT OR IGNORE INTO main.versions(key,fingerprint,record)
		 SELECT m.key, m.fingerprint, m.record
		 FROM main.records m
		 JOIN import_src.records s ON s.key = m.key
		 WHERE m.fingerprint != s.fingerprint`,

		`INSERT INTO main.records(key,record,source,group_path,rid,month,fingerprint)
		 SELECT key,record,source,group_path,rid,month,fingerprint FROM import_src.records WHERE true
		 ON CONFLICT(key) DO UPDATE SET
		   record=excluded.record, source=excluded.source, group_path=excluded.group_path,
		   rid=excluded.rid, month=excluded.month, fingerprint=excluded.fingerprint`,

		`INSERT OR IGNORE INTO main.versions(key,fingerprint,record)
		 SELECT key,fingerprint,record FROM import_src.versions`,

		`INSERT OR REPLACE INTO main.timeline_index(key,fingerprint,version,start,end,entity,revision,observed,kind,canonical_id,data)
		 SELECT key,fingerprint,version,start,end,entity,revision,observed,kind,canonical_id,data FROM import_src.timeline_index`,

		`INSERT OR IGNORE INTO main.migrations(path,checksum,records)
		 SELECT path,checksum,records FROM import_src.migrations`,

		`INSERT OR IGNORE INTO main.ingestion_receipts(source_id,batch_id,digest,receipt)
		 SELECT source_id,batch_id,digest,receipt FROM import_src.ingestion_receipts`,

		`INSERT OR IGNORE INTO main.ingestion_observations(key,checked_at)
		 SELECT key,checked_at FROM import_src.ingestion_observations`,

		`INSERT OR IGNORE INTO main.metadata(key,value) VALUES('revision','0')`,
		`UPDATE main.metadata SET value = CAST(value AS INTEGER) + 1 WHERE key = 'revision'`,
	}
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}

func snapshotMainDB(ctx context.Context, liveDB *sql.DB, srcPath, dstPath string) error {
	if liveDB != nil {
		_, err := liveDB.ExecContext(ctx, "VACUUM INTO ?", dstPath)
		return err
	}
	return snapshotSQLiteFile(ctx, srcPath, dstPath)
}

func snapshotSQLiteFile(ctx context.Context, srcPath, dstPath string) error {
	db, err := openSQLite(srcPath)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", dstPath)
	return err
}

func openSQLite(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func sanitizeAndCountMainDB(ctx context.Context, snapPath string) (map[string]int64, error) {
	db, err := openSQLite(snapPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// Scrub node-local identity & ephemeral runtime tables so a new node gets a clean
	// cryptographic identity while keeping 100% of historical mesh ops, witnesses, and data.
	for _, stmt := range []string{
		"DELETE FROM meta WHERE key IN ('node_id','device_id','wiki_dir','node_public','node_name')",
		"DELETE FROM exports",
		"DELETE FROM mesh_peers",
		"DELETE FROM processing_jobs",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return nil, err
		}
	}

	counts := map[string]int64{}
	queries := map[string]string{
		"items":             "SELECT count(*) FROM items",
		"revisions":         "SELECT count(*) FROM revisions",
		"events":            "SELECT count(*) FROM events",
		"definitions":       "SELECT count(*) FROM definitions",
		"mesh_ops":          "SELECT count(*) FROM mesh_ops",
		"mesh_witnesses":    "SELECT count(*) FROM mesh_witnesses",
		"wiki_files":        "SELECT count(*) FROM wiki_files WHERE deleted = 0",
		"collector_files":   "SELECT count(*) FROM collector_files WHERE deleted = 0",
		"collector_secrets": "SELECT count(*) FROM collector_secrets",
	}
	for k, q := range queries {
		var n int64
		if err := db.QueryRowContext(ctx, q).Scan(&n); err == nil {
			counts[k] = n
		}
	}
	_, _ = db.ExecContext(ctx, "VACUUM")
	return counts, nil
}

func countArchiveDB(ctx context.Context, snapPath string, counts map[string]int64) error {
	db, err := openSQLite(snapPath)
	if err != nil {
		return err
	}
	defer db.Close()
	var n int64
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM records").Scan(&n); err == nil {
		counts["archive_records"] = n
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM versions").Scan(&n); err == nil {
		counts["archive_versions"] = n
	}
	return nil
}

func zipFile(z *zip.Writer, zipName, diskPath string, method uint16, mode os.FileMode, checks map[string]string) error {
	f, err := os.Open(diskPath)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	hdr := &zip.FileHeader{
		Name:     zipName,
		Method:   method,
		Modified: fi.ModTime().UTC(),
	}
	hdr.SetMode(mode)
	w, err := z.CreateHeader(hdr)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, h), f); err != nil {
		return err
	}
	checks[zipName] = hex.EncodeToString(h.Sum(nil))
	return nil
}

func zipWikiBlobs(z *zip.Writer, blobsDir string, checks map[string]string) (int, error) {
	info, err := os.Stat(blobsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		return 0, nil
	}
	var paths []string
	err = filepath.WalkDir(blobsDir, func(full string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		name := d.Name()
		if !isHexSHA256(name) {
			return nil
		}
		paths = append(paths, full)
		return nil
	})
	if err != nil {
		return 0, err
	}
	sort.Strings(paths)
	count := 0
	for _, full := range paths {
		fi, err := os.Stat(full)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		sha := filepath.Base(full)
		zipName := prefixBlobs + sha[:2] + "/" + sha
		// Small blobs (Markdown, JSON, text) compress well; large blobs are typically media and store fast.
		method := zip.Store
		if fi.Size() <= 256<<10 {
			method = zip.Deflate
		}
		if err := zipFile(z, zipName, full, method, 0600, checks); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func zipCollectors(z *zip.Writer, dir string, checks map[string]string) (int, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		return 0, nil
	}
	type item struct {
		rel  string
		full string
		mode os.FileMode
	}
	var list []item
	err = filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if err != nil || full == dir {
			return nil
		}
		name := d.Name()
		if isIgnoredCollectorSegment(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, full)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		mode := os.FileMode(0600)
		if fi.Mode()&0111 != 0 {
			mode = 0755
		}
		list = append(list, item{rel: rel, full: full, mode: mode})
		return nil
	})
	if err != nil {
		return 0, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].rel < list[j].rel })
	for _, it := range list {
		if err := zipFile(z, prefixCollect+it.rel, it.full, zip.Deflate, it.mode, checks); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

func readManifest(f *zip.File) (Manifest, error) {
	rc, err := f.Open()
	if err != nil {
		return Manifest{}, err
	}
	defer rc.Close()
	var m Manifest
	if err := json.NewDecoder(io.LimitReader(rc, 64<<20)).Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("invalid manifest.json: %w", err)
	}
	if m.Format != Format {
		return Manifest{}, fmt.Errorf("unsupported bundle format %q (expected %q)", m.Format, Format)
	}
	if m.FormatVersion != FormatVersion {
		return Manifest{}, fmt.Errorf("unsupported bundle format version %d", m.FormatVersion)
	}
	return m, nil
}

func extractVerified(f *zip.File, dstPath, wantSHA string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0700); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".extract-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), rc); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if wantSHA != "" && got != wantSHA {
		return fmt.Errorf("checksum mismatch for %s: got %s want %s", f.Name, got, wantSHA)
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return err
	}
	return os.Rename(tmpPath, dstPath)
}

func extractBlobs(entries map[string]*zip.File, checks map[string]string, blobsDir string) (int, error) {
	if err := os.MkdirAll(blobsDir, 0700); err != nil {
		return 0, err
	}
	count := 0
	for name, f := range entries {
		if !strings.HasPrefix(name, prefixBlobs) {
			continue
		}
		rel := strings.TrimPrefix(name, prefixBlobs)
		parts := strings.Split(rel, "/")
		if len(parts) != 2 || !isHexSHA256(parts[1]) || parts[0] != parts[1][:2] {
			return count, fmt.Errorf("invalid wiki blob path %q", name)
		}
		sha := parts[1]
		dst := filepath.Join(blobsDir, sha[:2], sha)
		// Fast path: identical content-addressed blob already on disk.
		if _, err := os.Stat(dst); err == nil {
			count++
			continue
		}
		want := checks[name]
		if want == "" {
			want = sha
		} else if want != sha {
			return count, fmt.Errorf("blob manifest mismatch for %s", name)
		}
		if err := extractVerified(f, dst, sha, 0600); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func extractCollectors(entries map[string]*zip.File, checks map[string]string, dir string) (int, error) {
	count := 0
	for name, f := range entries {
		if !strings.HasPrefix(name, prefixCollect) {
			continue
		}
		rel := strings.TrimPrefix(name, prefixCollect)
		for _, seg := range strings.Split(rel, "/") {
			if isIgnoredCollectorSegment(seg) {
				return count, fmt.Errorf("disallowed collector path %q", name)
			}
		}
		mode := os.FileMode(0600)
		if f.Mode()&0111 != 0 {
			mode = 0755
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := extractVerified(f, dst, checks[name], mode); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func materializeWikiFiles(ctx context.Context, db *sql.DB, blobsDir, wikiDir string) (int, error) {
	rows, err := db.QueryContext(ctx, "SELECT path, sha256, deleted FROM wiki_files")
	if err != nil {
		return 0, err
	}
	type wf struct {
		rel     string
		sha     string
		deleted int
	}
	var list []wf
	for rows.Next() {
		var w wf
		if err := rows.Scan(&w.rel, &w.sha, &w.deleted); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(wikiDir, 0755); err != nil {
		return 0, err
	}

	restored := 0
	for _, item := range list {
		if err := validateRelPath(item.rel); err != nil {
			continue
		}
		dst := filepath.Join(wikiDir, filepath.FromSlash(item.rel))
		if item.deleted != 0 {
			_ = os.Remove(dst)
			continue
		}
		if !isHexSHA256(item.sha) {
			continue
		}
		src := filepath.Join(blobsDir, item.sha[:2], item.sha)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyFileAtomic(src, dst, 0644); err != nil {
			return restored, err
		}
		if fi, err := os.Stat(dst); err == nil {
			mtime := fi.ModTime().UTC().Format(time.RFC3339Nano)
			_, _ = db.ExecContext(ctx, "UPDATE wiki_files SET mtime=? WHERE path=?", mtime, item.rel)
		}
		restored++
	}
	return restored, nil
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".copy-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return err
	}
	return os.Rename(tmpPath, dst)
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyFileAtomic(src, dst, 0600); err != nil {
		return err
	}
	_ = os.Remove(src)
	return nil
}

func validateZipName(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("invalid zip entry %q", name)
	}
	cleaned := path.Clean(name)
	if cleaned != name || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return fmt.Errorf("unsafe zip entry %q", name)
	}
	return nil
}

func validateRelPath(rel string) error {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || strings.ContainsRune(rel, '\x00') {
		return errors.New("invalid relative path")
	}
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return errors.New("path escapes root")
	}
	return nil
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isIgnoredCollectorSegment(seg string) bool {
	return seg == "" ||
		strings.HasPrefix(seg, ".") ||
		seg == "__pycache__" ||
		seg == "node_modules" ||
		seg == "venv" ||
		strings.HasSuffix(seg, ".pyc") ||
		strings.HasSuffix(seg, ".pyo") ||
		strings.HasSuffix(seg, ".tmp")
}
