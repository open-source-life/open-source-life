package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenAndBackupCleanSchema(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for _, table := range []string{
		"meta", "definitions", "definition_heads", "items", "revisions",
		"events", "operations", "search",
		"preferences", "exports", "processing_jobs",
		"processing_results", "collector_sources", "mesh_ops", "mesh_peers", "mesh_witnesses",
		"wiki_files", "wiki_history", "wiki_search", "embeddings",
	} {
		var name string
		if err := s.DB.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name); err != nil {
			t.Fatalf("expected table %s: %v", table, err)
		}
	}

	var storedHash string
	if err := s.DB.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", schemaChecksumMetaKey).Scan(&storedHash); err != nil || storedHash == "" {
		t.Fatalf("expected schema_sha256 in meta: got %q err=%v", storedHash, err)
	}

	backupPath := filepath.Join(t.TempDir(), "backup.sqlite")
	if err := s.Backup(ctx, backupPath); err != nil {
		t.Fatalf("backup failed: %v", err)
	}
	if err := s.Backup(ctx, backupPath); err == nil {
		t.Fatal("expected second backup to same path to fail")
	}
}

func TestOpenReconcilesMissingTablesColumnsAndIndexes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an older DB created before author/prev, mesh_witnesses, and wiki_* existed,
	// with live data already stored in mesh_ops and items.
	if _, err := s.DB.ExecContext(ctx, `
		DELETE FROM meta WHERE key = ?;
		DROP TABLE wiki_history;
		DROP TABLE wiki_files;
		DROP TABLE mesh_witnesses;
		DROP TABLE mesh_ops;
		CREATE TABLE mesh_ops(
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			id TEXT NOT NULL UNIQUE,
			hlc TEXT NOT NULL,
			node_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			entity_id TEXT NOT NULL,
			payload TEXT NOT NULL,
			sig TEXT NOT NULL,
			received_at TEXT NOT NULL
		);
		CREATE INDEX mesh_ops_hlc ON mesh_ops(hlc, id);
		INSERT INTO mesh_ops(id, hlc, node_id, kind, entity_id, payload, sig, received_at)
		VALUES ('op-1', 'hlc-1', 'node-a', 'item.put', 'item-1', '{}', 'sig-1', '2026-01-01T00:00:00Z');
	`, schemaChecksumMetaKey); err != nil {
		s.Close()
		t.Fatal(err)
	}
	s.Close()

	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("expected Open to auto-reconcile drifted schema: %v", err)
	}
	defer reopened.Close()

	// Verify missing tables and indexes were recreated.
	for _, table := range []string{"wiki_files", "wiki_history", "mesh_witnesses"} {
		var name string
		if err := reopened.DB.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name); err != nil {
			t.Fatalf("expected reconciled table %s: %v", table, err)
		}
	}
	for _, idx := range []string{"mesh_ops_prev", "mesh_ops_identity_seq", "mesh_ops_hlc", "wiki_history_path", "wiki_history_time"} {
		var name string
		if err := reopened.DB.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type='index' AND name=?", idx).Scan(&name); err != nil {
			t.Fatalf("expected reconciled index %s: %v", idx, err)
		}
	}

	// Verify existing row survived with default values on newly added columns.
	var id, author, prev string
	if err := reopened.DB.QueryRowContext(ctx, "SELECT id, author, prev FROM mesh_ops WHERE id='op-1'").Scan(&id, &author, &prev); err != nil {
		t.Fatalf("expected existing mesh_ops row to be preserved: %v", err)
	}
	if id != "op-1" || author != "" || prev != "" {
		t.Fatalf("unexpected row after reconcile: id=%q author=%q prev=%q", id, author, prev)
	}

	// Verify schema checksum was stamped.
	var gotHash string
	if err := reopened.DB.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", schemaChecksumMetaKey).Scan(&gotHash); err != nil || gotHash == "" {
		t.Fatalf("expected schema_sha256 to be stamped: got %q err=%v", gotHash, err)
	}
}

func TestOpenBackfillsChecksumOnValidExistingDB(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, "DELETE FROM meta WHERE key = ?", schemaChecksumMetaKey); err != nil {
		s.Close()
		t.Fatal(err)
	}
	s.Close()

	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("expected valid existing DB to reopen cleanly: %v", err)
	}
	defer reopened.Close()
	var got string
	if err := reopened.DB.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", schemaChecksumMetaKey).Scan(&got); err != nil || got == "" {
		t.Fatalf("expected schema_sha256 to be stamped on reopen: got %q err=%v", got, err)
	}
}

func TestReconcileStructuralTableRebuildPreservesRowsAndSequence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Seed a custom DB table in a fresh SQLite store to test structural table rebuilds directly.
	initialSQL := `
		CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE records(
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			code TEXT NOT NULL,
			score INTEGER
		);
		CREATE INDEX records_old ON records(code);
		CREATE INDEX records_partial ON records(code) WHERE score > 0;
	`
	evolvedSQL := `
		CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE records(
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			code TEXT NOT NULL UNIQUE,
			score INTEGER NOT NULL DEFAULT 0 CHECK(score >= 0),
			note TEXT NOT NULL DEFAULT 'none'
		);
		CREATE INDEX records_partial ON records(code, score) WHERE score >= 0;
		CREATE INDEX records_note ON records(note);
	`
	testStore := openRawTestDB(t, ctx, initialSQL)
	defer testStore.Close()

	if _, err := testStore.ExecContext(ctx, `
		INSERT INTO records(code, score) VALUES ('a', 10), ('b', 20), ('c', 30);
		DELETE FROM records WHERE code = 'c';
	`); err != nil {
		t.Fatal(err)
	}

	exp, err := expectedSchemaSpecFromSQL(ctx, evolvedSQL)
	if err != nil {
		t.Fatal(err)
	}
	if err := reconcileSchemaWithSpec(ctx, testStore, "test.sqlite", exp, "hash-v2"); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}

	// Verify existing rows preserved and default applied.
	var count int
	if err := testStore.QueryRowContext(ctx, "SELECT COUNT(*) FROM records").Scan(&count); err != nil || count != 2 {
		t.Fatalf("expected 2 preserved rows, got count=%d err=%v", count, err)
	}
	var note string
	if err := testStore.QueryRowContext(ctx, "SELECT note FROM records WHERE code='a'").Scan(&note); err != nil || note != "none" {
		t.Fatalf("expected default note='none', got %q err=%v", note, err)
	}

	// Verify AUTOINCREMENT high-water mark was preserved (next seq must be 4, not 3).
	res, err := testStore.ExecContext(ctx, "INSERT INTO records(code, score) VALUES ('d', 40)")
	if err != nil {
		t.Fatalf("insert after rebuild failed: %v", err)
	}
	nextID, _ := res.LastInsertId()
	if nextID != 4 {
		t.Fatalf("expected AUTOINCREMENT next seq=4 (preserved sqlite_sequence), got %d", nextID)
	}

	// Verify UNIQUE and CHECK constraints took effect.
	if _, err := testStore.ExecContext(ctx, "INSERT INTO records(code, score) VALUES ('a', 5)"); err == nil {
		t.Fatal("expected UNIQUE constraint on code after rebuild")
	}
	if _, err := testStore.ExecContext(ctx, "INSERT INTO records(code, score) VALUES ('neg', -1)"); err == nil {
		t.Fatal("expected CHECK(score >= 0) constraint after rebuild")
	}

	// Verify stale index was dropped and updated/new indexes exist.
	var staleCount int
	if err := testStore.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='records_old'").Scan(&staleCount); err != nil || staleCount != 0 {
		t.Fatalf("expected stale index records_old to be dropped, count=%d err=%v", staleCount, err)
	}
	var partialSQL string
	if err := testStore.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='index' AND name='records_partial'").Scan(&partialSQL); err != nil || !strings.Contains(partialSQL, "score >= 0") {
		t.Fatalf("expected updated records_partial index, got %q err=%v", partialSQL, err)
	}
}

func TestReconcileVirtualTableViewsAndTriggers(t *testing.T) {
	ctx := context.Background()
	initialSQL := `
		CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE docs(id TEXT PRIMARY KEY, body TEXT NOT NULL);
		CREATE VIRTUAL TABLE docs_fts USING fts5(id UNINDEXED, body);
		CREATE VIEW docs_view AS SELECT id FROM docs;
		CREATE TRIGGER docs_stale AFTER INSERT ON docs BEGIN SELECT 1; END;
	`
	evolvedSQL := `
		CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE docs(id TEXT PRIMARY KEY, body TEXT NOT NULL);
		CREATE VIRTUAL TABLE docs_fts USING fts5(id UNINDEXED, body, tokenize='unicode61');
		CREATE VIEW docs_view AS SELECT id, body FROM docs;
		CREATE TRIGGER docs_sync AFTER INSERT ON docs BEGIN
			INSERT INTO docs_fts(id, body) VALUES (NEW.id, NEW.body);
		END;
	`
	db := openRawTestDB(t, ctx, initialSQL)
	defer db.Close()

	if _, err := db.ExecContext(ctx, `
		INSERT INTO docs(id, body) VALUES ('d1', 'hello world');
		INSERT INTO docs_fts(id, body) VALUES ('d1', 'hello world');
	`); err != nil {
		t.Fatal(err)
	}

	exp, err := expectedSchemaSpecFromSQL(ctx, evolvedSQL)
	if err != nil {
		t.Fatal(err)
	}
	if err := reconcileSchemaWithSpec(ctx, db, "test.sqlite", exp, "hash-v2"); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}

	// Verify existing FTS rows survived virtual table rebuild.
	var matchedID string
	if err := db.QueryRowContext(ctx, "SELECT id FROM docs_fts WHERE docs_fts MATCH 'hello'").Scan(&matchedID); err != nil || matchedID != "d1" {
		t.Fatalf("expected preserved FTS match 'd1', got %q err=%v", matchedID, err)
	}

	// Verify updated view returns body.
	var body string
	if err := db.QueryRowContext(ctx, "SELECT body FROM docs_view WHERE id='d1'").Scan(&body); err != nil || body != "hello world" {
		t.Fatalf("expected updated view to expose body, got %q err=%v", body, err)
	}

	// Verify stale trigger was removed and new trigger works.
	var staleTrig int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name='docs_stale'").Scan(&staleTrig); err != nil || staleTrig != 0 {
		t.Fatalf("expected stale trigger dropped, got %d err=%v", staleTrig, err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO docs(id, body) VALUES ('d2', 'second entry')"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT id FROM docs_fts WHERE docs_fts MATCH 'second'").Scan(&matchedID); err != nil || matchedID != "d2" {
		t.Fatalf("expected new trigger to populate FTS with 'd2', got %q err=%v", matchedID, err)
	}
}

func TestReconcilePreservesExtraTablesAndColumnsOnDowngrade(t *testing.T) {
	ctx := context.Background()
	newerSQL := `
		CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE items(id TEXT PRIMARY KEY, title TEXT NOT NULL, extra_v2 TEXT NOT NULL DEFAULT 'keep');
		CREATE TABLE future_table(id TEXT PRIMARY KEY, payload TEXT NOT NULL);
		CREATE INDEX future_idx ON future_table(payload);
	`
	olderSQL := `
		CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE items(id TEXT PRIMARY KEY, title TEXT NOT NULL);
	`
	db := openRawTestDB(t, ctx, newerSQL)
	defer db.Close()

	if _, err := db.ExecContext(ctx, `
		INSERT INTO items(id, title, extra_v2) VALUES ('i1', 't1', 'precious');
		INSERT INTO future_table(id, payload) VALUES ('f1', 'future-data');
	`); err != nil {
		t.Fatal(err)
	}

	olderExp, err := expectedSchemaSpecFromSQL(ctx, olderSQL)
	if err != nil {
		t.Fatal(err)
	}
	if err := reconcileSchemaWithSpec(ctx, db, "test.sqlite", olderExp, "hash-v1"); err != nil {
		t.Fatalf("reconcile against older schema failed: %v", err)
	}

	// Verify neither the future table nor the extra column was lost.
	var extra, futurePayload string
	if err := db.QueryRowContext(ctx, "SELECT extra_v2 FROM items WHERE id='i1'").Scan(&extra); err != nil || extra != "precious" {
		t.Fatalf("expected extra_v2 preserved on downgrade, got %q err=%v", extra, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT payload FROM future_table WHERE id='f1'").Scan(&futurePayload); err != nil || futurePayload != "future-data" {
		t.Fatalf("expected future_table preserved on downgrade, got %q err=%v", futurePayload, err)
	}
}

func TestReconcileRollsBackUnsafeNotNullWithoutDefault(t *testing.T) {
	ctx := context.Background()
	initialSQL := `
		CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE things(id TEXT PRIMARY KEY);
	`
	unsafeEvolvedSQL := `
		CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE things(id TEXT PRIMARY KEY, required_field TEXT NOT NULL);
		CREATE TABLE bonus(id TEXT PRIMARY KEY);
	`

	// On an empty table, adding NOT NULL without DEFAULT succeeds safely.
	emptyDB := openRawTestDB(t, ctx, initialSQL)
	defer emptyDB.Close()
	exp, err := expectedSchemaSpecFromSQL(ctx, unsafeEvolvedSQL)
	if err != nil {
		t.Fatal(err)
	}
	if err := reconcileSchemaWithSpec(ctx, emptyDB, "empty.sqlite", exp, "hash-v2"); err != nil {
		t.Fatalf("expected empty table reconcile to succeed: %v", err)
	}

	// On a non-empty table, reconcile must refuse and roll back atomically (no partial tables created).
	nonEmptyDB := openRawTestDB(t, ctx, initialSQL)
	defer nonEmptyDB.Close()
	if _, err := nonEmptyDB.ExecContext(ctx, "INSERT INTO things(id) VALUES ('t1')"); err != nil {
		t.Fatal(err)
	}
	err = reconcileSchemaWithSpec(ctx, nonEmptyDB, "nonempty.sqlite", exp, "hash-v2")
	if err == nil || !strings.Contains(err.Error(), "without a DEFAULT") {
		t.Fatalf("expected error about NOT NULL column without DEFAULT, got: %v", err)
	}

	// Verify rollback left database untouched (bonus table must not exist, existing row intact).
	var bonusCount int
	if err := nonEmptyDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='bonus'").Scan(&bonusCount); err != nil || bonusCount != 0 {
		t.Fatalf("expected atomic rollback without bonus table, got count=%d err=%v", bonusCount, err)
	}
	var id string
	if err := nonEmptyDB.QueryRowContext(ctx, "SELECT id FROM things").Scan(&id); err != nil || id != "t1" {
		t.Fatalf("expected existing data intact after rollback, got %q err=%v", id, err)
	}
}

func openRawTestDB(t *testing.T, ctx context.Context, ddl string) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.sqlite")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, ddl); err != nil {
		db.Close()
		t.Fatal(err)
	}
	return db
}

func TestReadPoolDoesNotBlockBehindWriteTransaction(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.DB.ExecContext(ctx, "INSERT INTO meta(key,value) VALUES('probe','ok')"); err != nil {
		t.Fatal(err)
	}
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO meta(key,value) VALUES('pending','uncommitted')"); err != nil {
		t.Fatal(err)
	}

	// Read pool must complete immediately while the single writer connection holds an open write tx.
	var got string
	if err := store.Read().QueryRowContext(ctx, "SELECT value FROM meta WHERE key='probe'").Scan(&got); err != nil || got != "ok" {
		t.Fatalf("read pool blocked or failed during open write tx: got=%q err=%v", got, err)
	}
}
