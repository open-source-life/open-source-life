package runtime_test

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/model"
	runtime "github.com/open-source-life/open-source-life/internal/runtime"
	_ "modernc.org/sqlite"
)

func TestFullNodeExportAutoImportDeployAndLiveHTTPImport(t *testing.T) {
	ctx := context.Background()
	clusterKey := "osl_mesh_bundle_roundtrip_key_0123456789"

	// 1. Start Node A and populate items, archive records, wiki file, collector script, and encrypted collector secret.
	dirA := t.TempDir()
	svcA, err := runtime.Start(ctx, runtime.Config{
		DataDir:    dirA,
		Listen:     "127.0.0.1:0",
		Mode:       "local",
		ClusterKey: clusterKey,
		NodeName:   "node-a",
	})
	if err != nil {
		t.Fatalf("start node A: %v", err)
	}
	defer svcA.Close(ctx)
	jarA, _ := cookiejar.New(nil)
	fA := &fixture{service: svcA, owner: &http.Client{Jar: jarA}}
	fA.authenticate(t)

	// Author an item.
	fA.apply(t, "item.create", "hyp-export-all", "", model.Object{
		"stream_id": "hypotheses",
		"fields":    model.Object{"title": "Deploy in 1 command", "status": "Draft"},
		"body":      "Full node bundle body",
	})

	// Write a wiki file.
	if _, err := svcA.Wiki.WriteFile(ctx, "notes/deploy.md", strings.NewReader("# Deploy Guide\nReady!"), "text/markdown"); err != nil {
		t.Fatalf("write wiki: %v", err)
	}

	// Write a drop-in collector script and an encrypted secret via API.
	colDir := filepath.Join(dirA, "collectors", "sample")
	if err := os.MkdirAll(colDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(colDir, "collector.json"), []byte(`{"id":"sample","name":"Sample","source":"sample","script":"run.py","interval":600}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(colDir, "run.py"), []byte("#!/usr/bin/env python3\nprint('hi')\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := svcA.ReloadCollectors(ctx); err != nil {
		t.Fatalf("reload collectors: %v", err)
	}
	resp, raw := request(t, fA.owner, "PUT", svcA.URL+"/api/v1/collectors/sample/secrets", model.Object{
		"set": model.Object{"API_TOKEN": "top-secret-42"},
	}, map[string]string{"X-CSRF-Token": fA.csrf, "Origin": svcA.URL})
	status(t, resp, raw, 200)

	// Seed an archive record in Records.sqlite.
	rdb, err := sql.Open("sqlite", filepath.Join(dirA, "archive", "Data", "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rdb.ExecContext(ctx, `INSERT INTO records(key,record,source,group_path,rid,month,fingerprint) VALUES('arc-1','{"id":"r1","source":"sample"}','sample','g','r1','2026-12','fp-arc-1')`); err != nil {
		rdb.Close()
		t.Fatal(err)
	}
	rdb.Close()

	// 2. Owner creates a full-node export via HTTP API.
	resp, raw = request(t, fA.owner, "POST", svcA.URL+"/api/v1/exports", model.Object{"kind": "node"}, map[string]string{"X-CSRF-Token": fA.csrf, "Origin": svcA.URL})
	status(t, resp, raw, 200)
	contract(t, resp, raw)
	exported := decode[model.Object](t, raw)
	exportID := exported["id"].(string)
	downloadURL := exported["download_url"].(string)

	// Verify exports are strictly owner-only: anonymous gets 401 on list, detail, and download.
	for _, path := range []string{"/api/v1/exports", "/api/v1/exports/" + exportID, downloadURL} {
		resp, raw = request(t, http.DefaultClient, "GET", svcA.URL+path, nil, nil)
		status(t, resp, raw, 401)
	}

	// Owner downloads the node bundle ZIP.
	resp, bundleBytes := request(t, fA.owner, "GET", svcA.URL+downloadURL, nil, nil)
	status(t, resp, bundleBytes, 200)
	bundlePath := filepath.Join(t.TempDir(), "node-a.zip")
	if err := os.WriteFile(bundlePath, bundleBytes, 0600); err != nil {
		t.Fatal(err)
	}

	// 3. One-command deploy: start Node B directly with ImportPath + same ClusterKey.
	dirB := t.TempDir()
	svcB, err := runtime.Start(ctx, runtime.Config{
		DataDir:    dirB,
		Listen:     "127.0.0.1:0",
		Mode:       "local",
		ClusterKey: clusterKey,
		NodeName:   "node-b",
		ImportPath: bundlePath,
	})
	if err != nil {
		t.Fatalf("start node B with ImportPath: %v", err)
	}
	defer svcB.Close(ctx)

	// Verify Node B got a fresh NodeID & AuthorID while preserving 100% verifiable log!
	if svcB.App.Mesh.NodeID() == svcA.App.Mesh.NodeID() || svcB.App.Mesh.AuthorID() == svcA.App.Mesh.AuthorID() {
		t.Fatalf("node B must have distinct node/author identity from node A")
	}
	reportB, err := svcB.App.Mesh.Verify(ctx)
	if err != nil || !reportB.OK || reportB.Authors < 2 {
		t.Fatalf("node B log verification failed: ok=%v authors=%d errs=%v err=%v", reportB.OK, reportB.Authors, reportB.Errors, err)
	}

	// Verify item, wiki file, collector script, decrypted collector secret key, and archive record on Node B.
	itemB, err := svcB.App.Item(ctx, "hyp-export-all", "")
	if err != nil || itemB.Body != "Full node bundle body" {
		t.Fatalf("node B missing imported item: %+v err=%v", itemB, err)
	}
	gotWiki, err := os.ReadFile(filepath.Join(dirB, "wiki", "notes", "deploy.md"))
	if err != nil || !strings.Contains(string(gotWiki), "# Deploy Guide") {
		t.Fatalf("node B missing wiki file: %q err=%v", string(gotWiki), err)
	}
	jarB, _ := cookiejar.New(nil)
	fB := &fixture{service: svcB, owner: &http.Client{Jar: jarB}}
	fB.authenticate(t)
	resp, colRaw := request(t, fB.owner, "GET", svcB.URL+"/api/v1/collectors", nil, nil)
	status(t, resp, colRaw, 200)
	if !bytes.Contains(colRaw, []byte(`"API_TOKEN"`)) {
		t.Fatalf("node B missing decrypted collector secret key API_TOKEN: %s", colRaw)
	}

	rdbB, err := sql.Open("sqlite", filepath.Join(dirB, "archive", "Data", "Records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	var arcCount int
	_ = rdbB.QueryRowContext(ctx, "SELECT count(*) FROM records WHERE key='arc-1'").Scan(&arcCount)
	rdbB.Close()
	if arcCount != 1 {
		t.Fatalf("node B missing archive record arc-1")
	}

	// Verify idempotency on restart: add a new item on Node B, restart with same ImportPath, ensure new item survives.
	fB.apply(t, "item.create", "hyp-after-boot", "", model.Object{
		"stream_id": "hypotheses",
		"fields":    model.Object{"title": "After boot", "status": "Draft"},
	})
	_ = svcB.Close(ctx)

	svcB2, err := runtime.Start(ctx, runtime.Config{
		DataDir:    dirB,
		Listen:     "127.0.0.1:0",
		Mode:       "local",
		ClusterKey: clusterKey,
		NodeName:   "node-b",
		ImportPath: bundlePath,
	})
	if err != nil {
		t.Fatalf("restart node B with ImportPath: %v", err)
	}
	defer svcB2.Close(ctx)
	if _, err := svcB2.App.Item(ctx, "hyp-after-boot", ""); err != nil {
		t.Fatalf("restart with ImportPath overwrote post-boot data: %v", err)
	}

	// 4. Live HTTP import into running Node C via POST /api/v1/exports/import.
	dirC := t.TempDir()
	svcC, err := runtime.Start(ctx, runtime.Config{
		DataDir:    dirC,
		Listen:     "127.0.0.1:0",
		Mode:       "local",
		ClusterKey: clusterKey,
		NodeName:   "node-c",
	})
	if err != nil {
		t.Fatalf("start node C: %v", err)
	}
	defer svcC.Close(ctx)

	// Anonymous upload must be rejected (401).
	reqAnon, _ := http.NewRequest("POST", svcC.URL+"/api/v1/exports/import", bytes.NewReader(bundleBytes))
	reqAnon.Header.Set("Content-Type", "application/zip")
	resAnon, err := http.DefaultClient.Do(reqAnon)
	if err != nil {
		t.Fatal(err)
	}
	resAnon.Body.Close()
	if resAnon.StatusCode != 401 {
		t.Fatalf("expected 401 for anonymous bundle import, got %d", resAnon.StatusCode)
	}

	// Owner live upload succeeds and immediately makes all data available without restart.
	jarC, _ := cookiejar.New(nil)
	fC := &fixture{service: svcC, owner: &http.Client{Jar: jarC}}
	fC.authenticate(t)
	reqImp, _ := http.NewRequest("POST", svcC.URL+"/api/v1/exports/import", bytes.NewReader(bundleBytes))
	reqImp.Header.Set("Content-Type", "application/zip")
	reqImp.Header.Set("X-CSRF-Token", fC.csrf)
	reqImp.Header.Set("Origin", svcC.URL)
	resImp, err := fC.owner.Do(reqImp)
	if err != nil {
		t.Fatal(err)
	}
	impBody, _ := io.ReadAll(resImp.Body)
	resImp.Body.Close()
	status(t, resImp, impBody, 200)
	impResult := decode[model.Object](t, impBody)
	if impResult["mode"] != "live" || impResult["archive_loaded"] != true {
		t.Fatalf("unexpected live import response: %s", impBody)
	}

	itemC, err := svcC.App.Item(ctx, "hyp-export-all", "")
	if err != nil || itemC.Body != "Full node bundle body" {
		t.Fatalf("node C missing live-imported item: %+v err=%v", itemC, err)
	}
	reportC, err := svcC.App.Mesh.Verify(ctx)
	if err != nil || !reportC.OK || reportC.Authors < 2 {
		t.Fatalf("node C log verification failed after live import: ok=%v authors=%d errs=%v err=%v", reportC.OK, reportC.Authors, reportC.Errors, err)
	}
	resp, colRawC := request(t, fC.owner, "GET", svcC.URL+"/api/v1/collectors", nil, nil)
	status(t, resp, colRawC, 200)
	if !bytes.Contains(colRawC, []byte(`"API_TOKEN"`)) {
		t.Fatalf("node C missing decrypted collector secret key after live import: %s", colRawC)
	}
}
