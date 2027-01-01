package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func newArchiveMeshTestNode(t *testing.T, id, name, clusterKey string) (*app.App, *ArchiveBridge, *httptest.Server, string) {
	t.Helper()
	root := t.TempDir()
	store, err := storage.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	a, err := app.New(context.Background(), store, "local")
	if err != nil {
		t.Fatal(err)
	}

	archiveDir := filepath.Join(root, "archive")
	dbPath, err := ensureRecordsDB(archiveDir)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := ingest.Open(archiveDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { archive.Close() })

	bridge := newArchiveBridge(a, archive, dbPath)
	t.Cleanup(bridge.Close)
	node, err := mesh.New(mesh.Config{
		DB:         store.DB,
		KeyDir:     filepath.Join(root, "private"),
		NodeID:     id,
		NodeName:   name,
		ClusterKey: clusterKey,
		ApplyOp: func(ctx context.Context, op mesh.Op) error {
			if op.Kind == mesh.KindArchivePut {
				return bridge.ApplyOp(ctx, op)
			}
			return a.ApplyMeshOp(ctx, op)
		},
		ApplyOpsBatch: func(ctx context.Context, ops []mesh.Op) error {
			var archiveBatch []mesh.Op
			for _, op := range ops {
				if op.Kind == mesh.KindArchivePut {
					archiveBatch = append(archiveBatch, op)
					continue
				}
				if len(archiveBatch) > 0 {
					if err := bridge.ApplyOps(ctx, archiveBatch); err != nil {
						return err
					}
					archiveBatch = archiveBatch[:0]
				}
				if err := a.ApplyMeshOp(ctx, op); err != nil {
					return err
				}
			}
			if len(archiveBatch) > 0 {
				return bridge.ApplyOps(ctx, archiveBatch)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Mesh = node

	mux := http.NewServeMux()
	node.RegisterHTTP(mux, func(r *http.Request) bool { return true })
	srv := httptest.NewServer(mux)
	return a, bridge, srv, dbPath
}

func TestArchiveRecordsMeshRealTimeSyncAndBackupConvergence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	key := mesh.GenerateKey()

	appA, bridgeA, srvA, dbPathA := newArchiveMeshTestNode(t, "collector-mac", "MacBook", key)
	appB, bridgeB, srvB, dbPathB := newArchiveMeshTestNode(t, "backup-vps", "BackupVPS", key)
	t.Cleanup(func() {
		cancel()
		srvA.Close()
		srvB.Close()
	})

	appA.Mesh.Start(ctx)
	appB.Mesh.Start(ctx, srvA.URL)

	// Simulate a Python collector writing a record + timeline_index row directly to Node A's Records.sqlite.
	rdbA, err := openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rdbA.ExecContext(ctx, `
		INSERT INTO records(key,record,source,group_path,rid,month,fingerprint)
		VALUES('k1','{"id":"r1","title":"Morning Walk"}','health','workouts','r1','2026-12','fp-v1');
		INSERT INTO timeline_index(key,fingerprint,version,start,end,entity,revision,observed,kind,canonical_id,data)
		VALUES('k1','fp-v1',1,1798350000,1798353600,'workout:r1','fp-v1','2026-12-27T08:00:00Z','event','health:r1','{"source":"health","title":"Morning Walk"}');
	`)
	rdbA.Close()
	if err != nil {
		t.Fatal(err)
	}

	published, err := bridgeA.PublishChanges(ctx)
	if err != nil || published != 1 {
		t.Fatalf("expected 1 archive op published on A, got %d err=%v", published, err)
	}

	// Re-running PublishChanges immediately must emit 0 ops (no loop).
	if again, err := bridgeA.PublishChanges(ctx); err != nil || again != 0 {
		t.Fatalf("expected 0 ops on repeat publish, got %d err=%v", again, err)
	}

	// Wait for passive backup Node B to receive the record + timeline_index in real time!
	deadline := time.Now().Add(5 * time.Second)
	var gotRec, gotFP, gotIdxData string
	for time.Now().Before(deadline) {
		rdbB, err := openRecordsSQLite(dbPathB, true)
		if err == nil {
			_ = rdbB.QueryRowContext(ctx, "SELECT record, fingerprint FROM records WHERE key='k1'").Scan(&gotRec, &gotFP)
			_ = rdbB.QueryRowContext(ctx, "SELECT data FROM timeline_index WHERE key='k1'").Scan(&gotIdxData)
			rdbB.Close()
		}
		if gotFP == "fp-v1" && gotIdxData != "" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if gotFP != "fp-v1" || gotRec != `{"id":"r1","title":"Morning Walk"}` {
		t.Fatalf("backup Node B did not receive archive record: fp=%q rec=%q", gotFP, gotRec)
	}
	if gotIdxData == "" {
		t.Fatalf("backup Node B did not receive timeline_index data")
	}

	// Passive backup Node B must NOT re-emit the record it received from Node A.
	if reemit, err := bridgeB.PublishChanges(ctx); err != nil || reemit != 0 {
		t.Fatalf("expected 0 re-emitted ops on B, got %d err=%v", reemit, err)
	}

	// Updating the record on Node A must preserve fp-v1 in Node B's versions table and update current row to fp-v2.
	rdbA, err = openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rdbA.ExecContext(ctx, `
		UPDATE records SET record='{"id":"r1","title":"Morning Run"}', fingerprint='fp-v2' WHERE key='k1';
		UPDATE timeline_index SET fingerprint='fp-v2', data='{"source":"health","title":"Morning Run"}' WHERE key='k1';
	`)
	rdbA.Close()
	if err != nil {
		t.Fatal(err)
	}
	if published, err = bridgeA.PublishChanges(ctx); err != nil || published != 1 {
		t.Fatalf("expected 1 updated archive op, got %d err=%v", published, err)
	}

	deadline = time.Now().Add(5 * time.Second)
	var versionCount int
	for time.Now().Before(deadline) {
		rdbB, err := openRecordsSQLite(dbPathB, true)
		if err == nil {
			_ = rdbB.QueryRowContext(ctx, "SELECT fingerprint FROM records WHERE key='k1'").Scan(&gotFP)
			_ = rdbB.QueryRowContext(ctx, "SELECT COUNT(*) FROM versions WHERE key='k1' AND fingerprint='fp-v1'").Scan(&versionCount)
			rdbB.Close()
		}
		if gotFP == "fp-v2" && versionCount == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if gotFP != "fp-v2" || versionCount != 1 {
		t.Fatalf("expected backup Node B to update to fp-v2 and preserve fp-v1 in versions, got fp=%q versions=%d", gotFP, versionCount)
	}
}

func TestArchiveBridgeSkipsStaleIndexAndWaitsForProjection(t *testing.T) {
	ctx := context.Background()
	key := mesh.GenerateKey()
	appA, bridgeA, srvA, dbPathA := newArchiveMeshTestNode(t, "collector-mac", "MacBook", key)
	defer srvA.Close()
	bridgeA.waitForProjection = true

	// Insert raw record WITHOUT timeline_index yet (simulating collector before `project` runs).
	rdbA, err := openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rdbA.ExecContext(ctx, `
		INSERT INTO records(key,record,source,group_path,rid,month,fingerprint)
		VALUES('k1','{"id":"r1","title":"Walk"}','health','workouts','r1','2026-12','fp-v1');
	`)
	rdbA.Close()
	if err != nil {
		t.Fatal(err)
	}

	// Must NOT publish yet while waiting for projection (prevents 2x double-publish).
	if n, err := bridgeA.PublishChanges(ctx); err != nil || n != 0 {
		t.Fatalf("expected 0 ops before timeline_index exists, got %d err=%v", n, err)
	}

	// Insert a STALE timeline_index with mismatched fingerprint; must still skip.
	rdbA, err = openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rdbA.ExecContext(ctx, `
		INSERT INTO timeline_index(key,fingerprint,version,data)
		VALUES('k1','fp-STALE',1,'{"stale":true}');
	`)
	rdbA.Close()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := bridgeA.PublishChanges(ctx); err != nil || n != 0 {
		t.Fatalf("expected 0 ops for stale timeline_index, got %d err=%v", n, err)
	}

	// Once projection updates timeline_index to match fp-v1, PublishChanges emits ONCE.
	rdbA, err = openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rdbA.ExecContext(ctx, `
		UPDATE timeline_index SET fingerprint='fp-v1', data='{"fresh":true}' WHERE key='k1';
	`)
	rdbA.Close()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := bridgeA.PublishChanges(ctx); err != nil || n != 1 {
		t.Fatalf("expected exactly 1 op once projection matches, got %d err=%v", n, err)
	}

	// Confirm total archive.put count in mesh_ops is 1 (not 2 or 3).
	var archiveOpCount int
	if err := appA.Store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM mesh_ops WHERE kind='archive.put'").Scan(&archiveOpCount); err != nil || archiveOpCount != 1 {
		t.Fatalf("expected exactly 1 archive.put op, got %d err=%v", archiveOpCount, err)
	}
}

func TestArchiveBridgeSyncPolicyLocalOnlyColumn(t *testing.T) {
	ctx := context.Background()
	key := mesh.GenerateKey()

	if got, want := mesh.ArchiveStreamID("private_screen"), ingest.StreamID("private_screen"); got != want {
		t.Fatalf("ArchiveStreamID mismatch: got %q want %q", got, want)
	}

	appA, bridgeA, srvA, dbPathA := newArchiveMeshTestNode(t, "collector-mac", "MacBook", key)
	defer srvA.Close()
	appB, _, srvB, dbPathB := newArchiveMeshTestNode(t, "backup-server", "Server", key)
	defer srvB.Close()

	// Exclude private_screen column on Node A so it stays local-only.
	if _, err := appA.Mesh.SetSyncExclude(ctx, []string{ingest.StreamID("private_screen")}); err != nil {
		t.Fatal(err)
	}

	rdbA, err := openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rdbA.ExecContext(ctx, `
		INSERT INTO records(key,record,source,group_path,rid,month,fingerprint)
		VALUES
			('k-health','{"id":"r1","title":"Run"}','health','workouts','r1','2026-12','fp-h1'),
			('k-screen','{"id":"r2","title":"Private Window"}','private_screen','apps','r2','2026-12','fp-s1');
		INSERT INTO timeline_index(key,fingerprint,version,data)
		VALUES
			('k-health','fp-h1',1,'{"source":"health","title":"Run"}'),
			('k-screen','fp-s1',1,'{"source":"private_screen","title":"Private Window"}');
	`)
	rdbA.Close()
	if err != nil {
		t.Fatal(err)
	}

	published, err := bridgeA.PublishChanges(ctx)
	if err != nil || published != 1 {
		t.Fatalf("expected only 1 published op (health), got %d err=%v", published, err)
	}

	peerOnB, err := appB.Mesh.AddPeer(ctx, srvA.URL, "MacBook", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := appB.Mesh.SyncPeerOnce(ctx, peerOnB.ID, srvA.URL); err != nil {
		t.Fatal(err)
	}

	rdbB, err := openRecordsSQLite(dbPathB, true)
	if err != nil {
		t.Fatal(err)
	}
	var healthCount, screenCount int
	_ = rdbB.QueryRowContext(ctx, "SELECT COUNT(*) FROM records WHERE key='k-health'").Scan(&healthCount)
	_ = rdbB.QueryRowContext(ctx, "SELECT COUNT(*) FROM records WHERE key='k-screen'").Scan(&screenCount)
	rdbB.Close()
	if healthCount != 1 || screenCount != 0 {
		t.Fatalf("expected health=1 private_screen=0 on B, got health=%d screen=%d", healthCount, screenCount)
	}

	// Re-enable private_screen on Node A and verify backfill publishes it cleanly to Node B.
	if _, err := appA.Mesh.SetSyncExclude(ctx, nil); err != nil {
		t.Fatal(err)
	}
	bridgeA.ResetSignature()
	published, err = bridgeA.PublishChanges(ctx)
	if err != nil || published != 1 {
		t.Fatalf("expected 1 backfilled op after re-enable, got %d err=%v", published, err)
	}
	if err := appB.Mesh.SyncPeerOnce(ctx, peerOnB.ID, srvA.URL); err != nil {
		t.Fatal(err)
	}

	rdbB, err = openRecordsSQLite(dbPathB, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = rdbB.QueryRowContext(ctx, "SELECT COUNT(*) FROM records WHERE key='k-screen'").Scan(&screenCount)
	rdbB.Close()
	if screenCount != 1 {
		t.Fatalf("expected private_screen=1 on B after re-enable, got %d", screenCount)
	}
}

func TestArchiveBridgeBatchedApplyAndConcurrentReadsPreserveIntegrity(t *testing.T) {
	ctx := context.Background()
	key := mesh.GenerateKey()
	appA, bridgeA, _, dbPathA := newArchiveMeshTestNode(t, "node-a", "NodeA", key)
	appB, _, srvB, dbPathB := newArchiveMeshTestNode(t, "node-b", "NodeB", key)
	t.Cleanup(func() { srvB.Close() })

	rdbA, err := openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		k := "k-" + string(rune('a'+(i%26))) + "-" + time.Now().Format("150405") + "-" + string(rune('0'+(i/10))) + string(rune('0'+(i%10)))
		if _, err := rdbA.ExecContext(ctx,
			`INSERT INTO records(key,record,source,group_path,rid,month,fingerprint) VALUES(?,?,?,?,?,?,?)`,
			k, `{"id":"`+k+`","title":"Entry"}`, "health", "workouts", k, "2027-01", "fp-"+k,
		); err != nil {
			rdbA.Close()
			t.Fatal(err)
		}
		if _, err := rdbA.ExecContext(ctx,
			`INSERT INTO timeline_index(key,fingerprint,version,data) VALUES(?,?,1,?)`,
			k, "fp-"+k, `{"source":"health","title":"Entry"}`,
		); err != nil {
			rdbA.Close()
			t.Fatal(err)
		}
	}
	rdbA.Close()

	published, err := bridgeA.PublishChanges(ctx)
	if err != nil || published != 60 {
		t.Fatalf("expected 60 ops published, got %d err=%v", published, err)
	}

	peerOnA, err := appA.Mesh.AddPeer(ctx, srvB.URL, "NodeB", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := appA.Mesh.SyncPeerOnce(ctx, peerOnA.ID, srvB.URL); err != nil {
		t.Fatalf("SyncPeerOnce failed: %v", err)
	}

	// Verify Records.sqlite on B passed integrity check and received all 60 rows.
	rdbB, err := openRecordsSQLite(dbPathB, true)
	if err != nil {
		t.Fatal(err)
	}
	defer rdbB.Close()
	var qc string
	if err := rdbB.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&qc); err != nil || qc != "ok" {
		t.Fatalf("expected Records.sqlite quick_check=ok, got %q err=%v", qc, err)
	}
	var count int
	if err := rdbB.QueryRowContext(ctx, "SELECT COUNT(*) FROM records").Scan(&count); err != nil || count != 60 {
		t.Fatalf("expected 60 records on B, got %d err=%v", count, err)
	}
	_ = appB
}

func TestArchiveBridgePersistedSignatureSkipsColdScanOnRestart(t *testing.T) {
	ctx := context.Background()
	key := mesh.GenerateKey()
	appA, bridgeA, srvA, dbPathA := newArchiveMeshTestNode(t, "node-sig", "NodeSig", key)
	t.Cleanup(func() { srvA.Close() })

	rdb, err := openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rdb.ExecContext(ctx,
		`INSERT INTO records(key,record,source,group_path,rid,month,fingerprint) VALUES(?,?,?,?,?,?,?)`,
		"k1", `{"id":"k1"}`, "health", "daily", "1", "2027-01", "fp1",
	); err != nil {
		rdb.Close()
		t.Fatal(err)
	}
	rdb.Close()

	n, err := bridgeA.PublishChanges(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 published op, got %d err=%v", n, err)
	}

	// Simulate node restart with a fresh ArchiveBridge on the same app/db:
	// PublishChanges must skip loading archive_published and scanning Records.sqlite.
	restarted := newArchiveBridge(appA, nil, dbPathA)
	defer restarted.Close()
	n, err = restarted.PublishChanges(ctx)
	if err != nil || n != 0 {
		t.Fatalf("expected 0 published ops on unchanged restart, got %d err=%v", n, err)
	}
	if restarted.publishedLoaded {
		t.Fatalf("expected restarted ArchiveBridge to skip loading archive_published cache when file signature matches meta")
	}

	// Writing a new record mutates the SQLite file signature so the bridge detects and publishes it.
	rdb2, err := openRecordsSQLite(dbPathA, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rdb2.ExecContext(ctx,
		`INSERT INTO records(key,record,source,group_path,rid,month,fingerprint) VALUES(?,?,?,?,?,?,?)`,
		"k2", `{"id":"k2"}`, "health", "daily", "2", "2027-01", "fp2",
	); err != nil {
		rdb2.Close()
		t.Fatal(err)
	}
	rdb2.Close()

	n, err = restarted.PublishChanges(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 new op published after Records.sqlite mutation, got %d err=%v", n, err)
	}
}
