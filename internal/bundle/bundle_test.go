package bundle

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/storage"
)

func seedSourceNode(t *testing.T, ctx context.Context, root string) {
	t.Helper()
	st, err := storage.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Seed node-local meta that MUST be scrubbed, plus domain/mesh/wiki/collector data that MUST be preserved.
	stmts := []string{
		`INSERT OR REPLACE INTO meta(key,value) VALUES('node_id','old-node-id'),('device_id','old-device-id'),('wiki_dir','/old/vault'),('node_public','true'),('node_name','OldMac')`,
		`INSERT INTO definitions(stream_id,revision,json) VALUES('hypotheses','rev-def-1','{"id":"hypotheses","revision":"rev-def-1","definition_version":1,"origin":"authored"}')`,
		`INSERT INTO definition_heads(stream_id,revision,hlc) VALUES('hypotheses','rev-def-1','2026-12-27T10:00:00Z-0001-old')`,
		`INSERT INTO items(id,stream_id,revision,hlc,json,updated_at,deleted) VALUES('hyp-1','hypotheses','rev-1','2026-12-27T10:00:00Z-0002-old','{"id":"hyp-1","stream_id":"hypotheses","revision":"rev-1","fields":{"title":"Sleep earlier"},"body":"Track bedtime","updated_at":"2026-12-27T10:00:00Z"}','2026-12-27T10:00:00Z',0)`,
		`INSERT INTO revisions(item_id,revision,json) VALUES('hyp-1','rev-1','{"id":"hyp-1","stream_id":"hypotheses","revision":"rev-1","fields":{"title":"Sleep earlier"},"body":"Track bedtime"}')`,
		`INSERT INTO events(id,item_id,revision,event_time,kind,json) VALUES('ev-1','hyp-1','rev-1','2026-12-27T10:00:00Z','item.create','{"id":"ev-1"}')`,
		`INSERT INTO search(id,stream_id,text) VALUES('hyp-1','hypotheses','{"title":"Sleep earlier"}' || char(10) || 'Track bedtime')`,
		`INSERT INTO preferences(key,hlc,json) VALUES('journal','2026-12-27T10:00:00Z-0003-old','{"revision":"p1","value":{"author":"Orest"}}')`,
		`INSERT INTO exports(id,state,json,private_path) VALUES('stale-exp','ready','{}','/old/path.zip')`,
		`INSERT INTO mesh_peers(id,url,name) VALUES('p1','http://127.0.0.1:9999','stale-peer')`,
		`INSERT INTO collector_secrets(collector_id,hlc,ciphertext,updated_at) VALUES('demo','2026-12-27T10:00:00Z-0004-old','v1:encrypted-secret','2026-12-27T10:00:00Z')`,
	}
	for _, s := range stmts {
		if _, err := st.DB.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed %s: %v", s, err)
		}
	}

	// Seed wiki blob + wiki_files + wiki_history.
	noteBody := []byte("# Daily Note\nHello from source node.\n")
	sum := sha256.Sum256(noteBody)
	sha := hex.EncodeToString(sum[:])
	blobPath := filepath.Join(root, "wiki-blobs", sha[:2], sha)
	if err := os.MkdirAll(filepath.Dir(blobPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blobPath, noteBody, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx,
		`INSERT INTO wiki_files(path,sha256,size,mime,mtime,hlc,deleted) VALUES('notes/daily.md',?,?, 'text/markdown', '2026-12-27T10:00:00Z', '2026-12-27T10:00:00Z-0005-old', 0)`,
		sha, len(noteBody),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx,
		`INSERT INTO wiki_history(path,sha256,size,mime,recorded_at,hlc,deleted) VALUES('notes/daily.md',?,?, 'text/markdown', '2026-12-27T10:00:00Z', '2026-12-27T10:00:00Z-0005-old', 0)`,
		sha, len(noteBody),
	); err != nil {
		t.Fatal(err)
	}

	// Seed collector archive Records.sqlite.
	archiveDir := filepath.Join(root, "archive", "Data")
	if err := os.MkdirAll(archiveDir, 0700); err != nil {
		t.Fatal(err)
	}
	rdb, err := openSQLite(filepath.Join(archiveDir, "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()
	for _, s := range []string{
		`CREATE TABLE records(key TEXT PRIMARY KEY, record TEXT NOT NULL, source TEXT NOT NULL, group_path TEXT NOT NULL, rid TEXT NOT NULL, month TEXT NOT NULL, fingerprint TEXT NOT NULL)`,
		`CREATE TABLE versions(key TEXT NOT NULL, fingerprint TEXT NOT NULL, record TEXT NOT NULL, PRIMARY KEY(key, fingerprint))`,
		`CREATE TABLE timeline_index(key TEXT PRIMARY KEY, fingerprint TEXT NOT NULL, version INTEGER NOT NULL, start REAL, end REAL, entity TEXT, revision TEXT, observed TEXT, kind TEXT, canonical_id TEXT, data TEXT)`,
		`CREATE TABLE metadata(key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE migrations(path TEXT PRIMARY KEY, checksum TEXT NOT NULL, records INTEGER NOT NULL)`,
		`CREATE TABLE ingestion_receipts(source_id TEXT NOT NULL, batch_id TEXT NOT NULL, digest TEXT NOT NULL, receipt TEXT NOT NULL, PRIMARY KEY(source_id, batch_id))`,
		`CREATE TABLE ingestion_observations(key TEXT PRIMARY KEY, checked_at TEXT NOT NULL)`,
		`INSERT INTO metadata VALUES('revision','3')`,
		`INSERT INTO records VALUES('k1','{"id":"r1","source":"demo"}','demo','g','r1','2026-12','fp1')`,
		`INSERT INTO versions VALUES('k1','fp0','{"id":"r1","source":"demo","v":0}')`,
		`INSERT INTO timeline_index VALUES('k1','fp1',1,1700000000000,1700000000000,'e','r','o','k','c','{"source":"demo"}')`,
	} {
		if _, err := rdb.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed archive: %v", err)
		}
	}

	// Seed drop-in collector script (executable) + ignored pycache file.
	colDir := filepath.Join(root, "collectors", "demo")
	if err := os.MkdirAll(filepath.Join(colDir, "__pycache__"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(colDir, "collect.py"), []byte("#!/usr/bin/env python3\nprint('ok')\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(colDir, "__pycache__", "ignored.pyc"), []byte("junk"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestExportAndOfflineImport(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	seedSourceNode(t, ctx, srcDir)

	bundlePath := filepath.Join(t.TempDir(), "node-bundle.zip")
	manifest, err := Export(ctx, ExportOptions{
		ExportID:   "exp-test-1",
		DataDir:    srcDir,
		OutputPath: bundlePath,
	})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if manifest.Format != Format || !manifest.OwnerOnly {
		t.Fatalf("unexpected manifest header: %+v", manifest)
	}
	if manifest.Counts["items"] != 1 || manifest.Counts["archive_records"] != 1 || manifest.Counts["wiki_blobs"] != 1 || manifest.Counts["collectors"] != 1 {
		t.Fatalf("unexpected counts: %+v", manifest.Counts)
	}
	for name := range manifest.Files {
		if strings.Contains(name, "__pycache__") || strings.Contains(name, "private/") {
			t.Fatalf("disallowed file exported: %s", name)
		}
	}

	// Fast offline import into brand-new node dir.
	dstDir := t.TempDir()
	res, err := Import(ctx, ImportOptions{
		BundlePath: bundlePath,
		DataDir:    dstDir,
		ClusterKey: "osl_mesh_imported_key_1234567890",
	})
	if err != nil {
		t.Fatalf("Import offline: %v", err)
	}
	if res.Mode != "offline" || !res.ArchiveLoaded || res.WikiRestored != 1 || res.BlobsImported != 1 || res.Collectors != 1 {
		t.Fatalf("unexpected import result: %+v", res)
	}

	// Verify node-local state was scrubbed and domain data survived.
	st, err := storage.Open(ctx, dstDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var nodeID string
	if err := st.DB.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='node_id'").Scan(&nodeID); err == nil {
		t.Fatalf("expected old node_id to be scrubbed, got %q", nodeID)
	}
	var expCount, peerCount, itemCount int
	_ = st.DB.QueryRowContext(ctx, "SELECT count(*) FROM exports").Scan(&expCount)
	_ = st.DB.QueryRowContext(ctx, "SELECT count(*) FROM mesh_peers").Scan(&peerCount)
	_ = st.DB.QueryRowContext(ctx, "SELECT count(*) FROM items WHERE id='hyp-1'").Scan(&itemCount)
	if expCount != 0 || peerCount != 0 || itemCount != 1 {
		t.Fatalf("unexpected imported tables: exports=%d peers=%d items=%d", expCount, peerCount, itemCount)
	}

	// Verify materialized live wiki file + collector script mode + cluster key.
	gotWiki, err := os.ReadFile(filepath.Join(dstDir, "wiki", "notes", "daily.md"))
	if err != nil || !strings.Contains(string(gotWiki), "Hello from source node.") {
		t.Fatalf("wiki file not materialized: %q err=%v", string(gotWiki), err)
	}
	colInfo, err := os.Stat(filepath.Join(dstDir, "collectors", "demo", "collect.py"))
	if err != nil || colInfo.Mode()&0111 == 0 {
		t.Fatalf("collector script missing or lost executable bit: err=%v mode=%v", err, colInfo)
	}
	gotKey, err := os.ReadFile(filepath.Join(dstDir, "private", "cluster-key"))
	if err != nil || strings.TrimSpace(string(gotKey)) != "osl_mesh_imported_key_1234567890" {
		t.Fatalf("cluster key not written: %q err=%v", string(gotKey), err)
	}

	// Second import into non-empty dir must refuse without Force, succeed with Force.
	if _, err := Import(ctx, ImportOptions{BundlePath: bundlePath, DataDir: dstDir}); err == nil {
		t.Fatal("expected offline import into non-empty dir without Force to fail")
	}
	if _, err := Import(ctx, ImportOptions{BundlePath: bundlePath, DataDir: dstDir, Force: true}); err != nil {
		t.Fatalf("expected offline import with Force to succeed: %v", err)
	}
}

func TestImportRejectsTamperedChecksum(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	seedSourceNode(t, ctx, srcDir)

	origZip := filepath.Join(t.TempDir(), "orig.zip")
	if _, err := Export(ctx, ExportOptions{DataDir: srcDir, OutputPath: origZip}); err != nil {
		t.Fatal(err)
	}

	// Copy zip while tampering collector script bytes without updating manifest.json.
	tampered := filepath.Join(t.TempDir(), "tampered.zip")
	zr, err := zip.OpenReader(origZip)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f.Name, "collect.py") {
			raw = []byte("TAMPERED")
		}
		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	zr.Close()
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tampered, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	_, err = Import(ctx, ImportOptions{BundlePath: tampered, DataDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got: %v", err)
	}
}

func TestLiveMergePreservesNewerLocalEditsAndImportsAll(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	seedSourceNode(t, ctx, srcDir)

	bundlePath := filepath.Join(t.TempDir(), "bundle.zip")
	if _, err := Export(ctx, ExportOptions{DataDir: srcDir, OutputPath: bundlePath}); err != nil {
		t.Fatal(err)
	}

	liveDir := t.TempDir()
	liveStore, err := storage.Open(ctx, liveDir)
	if err != nil {
		t.Fatal(err)
	}
	defer liveStore.Close()

	// Seed a NEWER local version of hyp-1 and a local-only item hyp-local on the live node.
	if _, err := liveStore.DB.ExecContext(ctx,
		`INSERT INTO items(id,stream_id,revision,hlc,json,updated_at,deleted) VALUES
		 ('hyp-1','hypotheses','rev-newer','2026-12-28T10:00:00Z-0001-live','{"id":"hyp-1","stream_id":"hypotheses","revision":"rev-newer","fields":{"title":"Newer local title"},"body":"Keep me"}','2026-12-28T10:00:00Z',0),
		 ('hyp-local','hypotheses','rev-local','2026-12-27T11:00:00Z-0001-live','{"id":"hyp-local","stream_id":"hypotheses","revision":"rev-local","fields":{"title":"Local only"},"body":"Local body"}','2026-12-27T11:00:00Z',0)`,
	); err != nil {
		t.Fatal(err)
	}

	afterCalled := false
	res, err := Import(ctx, ImportOptions{
		BundlePath: bundlePath,
		DataDir:    liveDir,
		DB:         liveStore.DB,
		AfterImport: func(context.Context) error {
			afterCalled = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("live import failed: %v", err)
	}
	if res.Mode != "live" || !afterCalled || !res.ArchiveLoaded || res.WikiRestored != 1 || res.Collectors != 1 {
		t.Fatalf("unexpected live import result: %+v afterCalled=%v", res, afterCalled)
	}

	// Verify HLC precedence: newer local hyp-1 won, older revision rev-1 preserved in revisions, hyp-local preserved, search rebuilt.
	var rev string
	if err := liveStore.DB.QueryRowContext(ctx, "SELECT revision FROM items WHERE id='hyp-1'").Scan(&rev); err != nil || rev != "rev-newer" {
		t.Fatalf("expected newer local revision to win, got %q err=%v", rev, err)
	}
	var revCount, searchCount int
	_ = liveStore.DB.QueryRowContext(ctx, "SELECT count(*) FROM revisions WHERE item_id='hyp-1' AND revision='rev-1'").Scan(&revCount)
	_ = liveStore.DB.QueryRowContext(ctx, "SELECT count(*) FROM search WHERE search MATCH 'Newer'").Scan(&searchCount)
	if revCount != 1 || searchCount != 1 {
		t.Fatalf("expected historical revision and rebuilt FTS5 index, revCount=%d searchCount=%d", revCount, searchCount)
	}

	// Verify archive record merged into Records.sqlite.
	rdb, err := openSQLite(filepath.Join(liveDir, "archive", "Data", "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()
	var recCount int
	if err := rdb.QueryRowContext(ctx, "SELECT count(*) FROM records WHERE key='k1'").Scan(&recCount); err != nil || recCount != 1 {
		t.Fatalf("expected archive record k1 after live import, got %d err=%v", recCount, err)
	}
	var secretCipher string
	if err := liveStore.DB.QueryRowContext(ctx, "SELECT ciphertext FROM collector_secrets WHERE collector_id='demo'").Scan(&secretCipher); err != nil || secretCipher != "v1:encrypted-secret" {
		t.Fatalf("expected collector secret merged, got %q err=%v", secretCipher, err)
	}
	_ = sql.ErrNoRows
}
