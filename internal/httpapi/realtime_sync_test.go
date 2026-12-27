package httpapi

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

// Verifies real-time bidirectional timer sync between two mesh nodes over the
// real HTTP API, auth middleware, and SSE streams in well under 2 seconds.
func TestRealtimeBidirectionalMeshTimerSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	clusterKey := mesh.GenerateKey()
	makeNode := func(mode string) (*app.App, *httptest.Server) {
		store, err := storage.Open(ctx, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		a, err := app.New(ctx, store, mode)
		if err != nil {
			t.Fatal(err)
		}
		m, err := mesh.New(mesh.Config{
			DB:         store.DB,
			KeyDir:     t.TempDir(),
			NodeID:     a.Meta(ctx, "node_id"),
			ClusterKey: clusterKey,
			ApplyOp:    a.ApplyMeshOp,
		})
		if err != nil {
			t.Fatal(err)
		}
		a.Mesh = m
		manager, err := auth.New(auth.Config{Mode: "local", DataDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		manager.SetOwnerKeyCheck(m.CheckClusterKey)
		srv := httptest.NewServer((&API{App: a, Auth: manager}).Handler())
		t.Cleanup(func() {
			cancel()
			srv.Close()
		})
		if err = manager.SetOrigin(srv.URL); err != nil {
			t.Fatal(err)
		}
		return a, srv
	}

	nodeA, srvA := makeNode("local")
	nodeB, _ := makeNode("local")
	nodeA.Mesh.Start(ctx)
	nodeB.Mesh.Start(ctx, srvA.URL)

	// Wait for initial connection.
	deadline := time.Now().Add(2 * time.Second)
	for nodeB.SyncStatus(ctx).ConnectedPeers < 1 {
		if time.Now().After(deadline) {
			t.Fatalf("node B did not connect to node A: %+v", nodeB.SyncStatus(ctx))
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 1. Node A starts a timer -> Node B receives it in real time via SSE.
	startedAt := time.Now()
	created, err := nodeA.Apply(ctx, model.Operation{
		ID: "phone-start-1", DeviceID: "node-a", Kind: "item.create", ItemID: "rt-timer-1",
		SchemaVersion: 1, EditedAt: "2026-12-27T10:00:00Z", Dependencies: []string{},
		Payload: model.Object{
			"stream_id":          "time_entries",
			"definition_version": 1,
			"fields": model.Object{
				"title":      "Write spec",
				"start_time": "2026-12-27T10:00:00Z",
				"end_time":   nil,
				"project":    "open-source-life",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		item, e := nodeB.Item(ctx, "rt-timer-1", "")
		if e == nil && item.Fields["title"] == "Write spec" {
			break
		}
		if time.Since(startedAt) > 2*time.Second {
			t.Fatalf("node B did not receive timer in real time (elapsed %v)", time.Since(startedAt))
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Watch Node A's client SSE endpoint for the stop event pushed back from Node B.
	sseCtx, cancelSSE := context.WithCancel(ctx)
	defer cancelSSE()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, srvA.URL+"/api/v1/events?cursor="+nodeA.Generation(ctx), nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set("Authorization", "Bearer "+clusterKey)
	sseRes, err := srvA.Client().Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseRes.Body.Close()
	sawStop := make(chan string, 4)
	go func() {
		scanner := bufio.NewScanner(sseRes.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data:") && strings.Contains(line, `"rt-timer-1"`) {
				sawStop <- line
				return
			}
		}
	}()
	time.Sleep(40 * time.Millisecond)

	// 2. Node B stops the timer -> pushes to Node A & wakes SSE clients in <2s.
	stoppedAt := time.Now()
	_, err = nodeB.Apply(ctx, model.Operation{
		ID: "node-b-stop-1", DeviceID: "node-b", Kind: "item.update", ItemID: "rt-timer-1",
		BaseRevision: created.Revision, SchemaVersion: 1, EditedAt: "2026-12-27T10:45:00Z", Dependencies: []string{},
		Payload: model.Object{
			"fields": model.Object{"end_time": "2026-12-27T10:45:00Z"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-sawStop:
	case <-time.After(2 * time.Second):
		t.Fatalf("node A SSE clients did not receive timer stop in real time (elapsed %v)", time.Since(stoppedAt))
	}
	gotA, err := nodeA.Item(ctx, "rt-timer-1", "")
	if err != nil || gotA.Fields["end_time"] != "2026-12-27T10:45:00Z" {
		t.Fatalf("node A timer not stopped: %+v %v", gotA, err)
	}
}
