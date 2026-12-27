package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func newCollectorMeshTestNode(t *testing.T, id, clusterKey string) (*app.App, *CollectorBridge, *httptest.Server, string, *atomic.Int32) {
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
	collectorsDir := filepath.Join(root, "collectors")
	var reloads atomic.Int32
	bridge := newCollectorBridge(a, collectorsDir, func(ctx context.Context) error {
		reloads.Add(1)
		return nil
	})
	node, err := mesh.New(mesh.Config{
		DB:         store.DB,
		KeyDir:     filepath.Join(root, "private"),
		NodeID:     id,
		ClusterKey: clusterKey,
		ApplyOp: func(ctx context.Context, op mesh.Op) error {
			switch op.Kind {
			case mesh.KindCollectorFile:
				return bridge.ApplyFileOp(ctx, op)
			case mesh.KindCollectorSecret:
				return bridge.ApplySecretOp(ctx, op)
			default:
				return a.ApplyMeshOp(ctx, op)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Mesh = node
	mux := http.NewServeMux()
	node.RegisterHTTP(mux, func(r *http.Request) bool { return true })
	srv := httptest.NewServer(mux)
	return a, bridge, srv, collectorsDir, &reloads
}

func TestCollectorFilesAndEncryptedSecretsMeshSync(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	key := mesh.GenerateKey()

	appA, bridgeA, srvA, dirA, _ := newCollectorMeshTestNode(t, "node-a", key)
	appB, bridgeB, srvB, dirB, reloadsB := newCollectorMeshTestNode(t, "node-b", key)
	t.Cleanup(func() {
		cancel()
		srvA.Close()
		srvB.Close()
	})

	appA.Mesh.Start(ctx)
	appB.Mesh.Start(ctx, srvA.URL)

	// Write a collector manifest + script on Node A and publish.
	if err := os.MkdirAll(filepath.Join(dirA, "helpers"), 0700); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"weather","name":"Weather","script":"weather.py","interval":300,"secrets":["WEATHER_API_KEY"]}`
	script := "def collect(state):\n    return {'records': 1, 'changed': 1}\n"
	if err := os.WriteFile(filepath.Join(dirA, "weather.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "weather.py"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "helpers", "util.py"), []byte("X = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}

	n, err := bridgeA.PublishFiles(ctx)
	if err != nil || n != 3 {
		t.Fatalf("expected 3 collector files published, got %d err=%v", n, err)
	}

	// Wait for Node B to receive all 3 collector files in real time.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b1, e1 := os.ReadFile(filepath.Join(dirB, "weather.json"))
		b2, e2 := os.ReadFile(filepath.Join(dirB, "weather.py"))
		b3, e3 := os.ReadFile(filepath.Join(dirB, "helpers", "util.py"))
		if e1 == nil && e2 == nil && e3 == nil && string(b1) == manifest && string(b2) == script && string(b3) == "X = 1\n" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got, err := os.ReadFile(filepath.Join(dirB, "weather.py")); err != nil || string(got) != script {
		t.Fatalf("Node B did not receive weather.py: err=%v got=%q", err, string(got))
	}
	if reloadsB.Load() == 0 {
		t.Fatalf("expected Node B to trigger collector reload after receiving files")
	}
	// Node B must not re-emit files it received from Node A.
	if reemit, err := bridgeB.PublishFiles(ctx); err != nil || reemit != 0 {
		t.Fatalf("expected 0 re-emitted files on Node B, got %d err=%v", reemit, err)
	}

	// Save encrypted secrets on Node A and verify they sync encrypted over mesh_ops and decrypt on Node B.
	keys, err := bridgeA.SaveSecrets(ctx, "weather", map[string]string{
		"WEATHER_API_KEY": "super-secret-xyz",
		"EXTRA_TOKEN":     "tok-123",
	}, nil)
	if err != nil || len(keys) != 2 {
		t.Fatalf("SaveSecrets: keys=%v err=%v", keys, err)
	}

	// Confirm plaintext secret is NOT stored in mesh_ops!
	var rawPayload string
	if err := appA.Store.DB.QueryRowContext(ctx, "SELECT payload FROM mesh_ops WHERE kind=? ORDER BY seq DESC LIMIT 1", mesh.KindCollectorSecret).Scan(&rawPayload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rawPayload, "super-secret-xyz") || strings.Contains(rawPayload, "tok-123") {
		t.Fatalf("secret plaintext leaked into mesh_ops payload: %s", rawPayload)
	}

	// Wait for Node B to receive and decrypt the secrets.
	deadline = time.Now().Add(5 * time.Second)
	var gotSecrets map[string]string
	for time.Now().Before(deadline) {
		gotSecrets, _ = bridgeB.LoadSecrets(ctx, "weather")
		if gotSecrets["WEATHER_API_KEY"] == "super-secret-xyz" && gotSecrets["EXTRA_TOKEN"] == "tok-123" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if gotSecrets["WEATHER_API_KEY"] != "super-secret-xyz" || gotSecrets["EXTRA_TOKEN"] != "tok-123" {
		t.Fatalf("Node B did not decrypt synced secrets: %+v", gotSecrets)
	}

	// Delete a secret on Node A and a file on Node A -> both propagate to Node B.
	if _, err := bridgeA.SaveSecrets(ctx, "weather", nil, []string{"EXTRA_TOKEN"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dirA, "helpers", "util.py")); err != nil {
		t.Fatal(err)
	}
	if n, err := bridgeA.PublishFiles(ctx); err != nil || n != 1 {
		t.Fatalf("expected 1 delete op published, got %d err=%v", n, err)
	}

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, statErr := os.Stat(filepath.Join(dirB, "helpers", "util.py"))
		secKeys, _ := bridgeB.SecretKeys(ctx, "weather")
		if os.IsNotExist(statErr) && len(secKeys) == 1 && secKeys[0] == "WEATHER_API_KEY" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected file deletion and secret removal to converge on Node B")
}
