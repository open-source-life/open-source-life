package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/processing"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func TestCollectorManagementEndpoints(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := storage.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	application, err := app.New(ctx, store, "local")
	if err != nil {
		t.Fatal(err)
	}
	selfID := application.Meta(ctx, "node_id")
	meshNode, err := mesh.New(mesh.Config{
		DB:       store.DB,
		KeyDir:   filepath.Join(root, "private"),
		NodeID:   selfID,
		NodeName: "MacBook",
	})
	if err != nil {
		t.Fatal(err)
	}
	application.Mesh = meshNode
	if _, err := meshNode.AddPeer(ctx, "https://vps.example.com", "BackupVPS", ""); err != nil {
		t.Fatal(err)
	}
	_, _ = store.DB.ExecContext(ctx, "UPDATE mesh_peers SET remote_node_id='node-vps', status='connected' WHERE url='https://vps.example.com'")
	manager, err := auth.New(auth.Config{Mode: "local", DataDir: filepath.Join(root, "private"), PublicURL: "http://127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	manager.SetOwnerKeyCheck(meshNode.CheckClusterKey)
	collectorsDir := filepath.Join(root, "collectors")
	sources := &processing.Sources{DB: store.DB, CollectorsDir: collectorsDir}
	reloads := 0
	storedSecrets := map[string]map[string]string{}
	api := API{
		App:           application,
		Auth:          manager,
		Sources:       sources,
		CollectorsDir: collectorsDir,
		ReloadCollectors: func(ctx context.Context) ([]processing.CollectorConfig, error) {
			reloads++
			configs, err := processing.LoadCollectors(collectorsDir)
			if err != nil {
				return nil, err
			}
			return configs, sources.Sync(ctx, configs)
		},
		CollectorSecretKeys: func(ctx context.Context, id string) ([]string, error) {
			var keys []string
			for k := range storedSecrets[id] {
				keys = append(keys, k)
			}
			return keys, nil
		},
		SaveCollectorSecrets: func(ctx context.Context, id string, set map[string]string, remove []string) ([]string, error) {
			if storedSecrets[id] == nil {
				storedSecrets[id] = map[string]string{}
			}
			for _, k := range remove {
				delete(storedSecrets[id], k)
			}
			for k, v := range set {
				storedSecrets[id][k] = v
			}
			var keys []string
			for k := range storedSecrets[id] {
				keys = append(keys, k)
			}
			return keys, nil
		},
	}
	handler := api.Handler()

	send := func(method, path string, body any, token string) (int, []byte) {
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, bytes.NewReader(raw))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes()
	}

	// Anonymous and agent tokens must be rejected from owner-only collector management endpoints
	if code, _ := send("GET", "/api/v1/collectors", nil, ""); code != 401 {
		t.Fatalf("expected 401 for anonymous request, got %d", code)
	}
	_, agentToken, err := manager.CreateAgent(auth.Agent{Name: "Bot", Sources: []string{}, Streams: []string{}, Actions: []string{"sources:read"}})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := send("GET", "/api/v1/collectors", nil, agentToken); code != 401 {
		t.Fatalf("expected 401 for agent token, got %d", code)
	}

	ownerToken := meshNode.ClusterKey()

	// Empty list initially
	code, body := send("GET", "/api/v1/collectors", nil, ownerToken)
	if code != 200 {
		t.Fatalf("GET /api/v1/collectors: %d %s", code, body)
	}
	var listResp struct {
		Directory string           `json:"directory"`
		NodeID    string           `json:"node_id"`
		Nodes     []meshNodeOption `json:"nodes"`
		Items     []collectorView  `json:"items"`
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Directory != collectorsDir || len(listResp.Items) != 0 {
		t.Fatalf("unexpected initial list: %+v", listResp)
	}
	if listResp.NodeID != selfID || len(listResp.Nodes) != 2 {
		t.Fatalf("expected %s and 2 cluster nodes, got id=%q nodes=%+v", selfID, listResp.NodeID, listResp.Nodes)
	}

	// Install a new collector script pinned to selfID
	code, body = send("POST", "/api/v1/collectors", map[string]any{
		"id":             "weather",
		"name":           "Weather",
		"interval":       600,
		"node":           selfID,
		"script_content": "def collect(state):\n    return {'records': 0, 'changed': 0}\n",
	}, ownerToken)
	if code != 200 {
		t.Fatalf("POST /api/v1/collectors: %d %s", code, body)
	}
	if reloads != 1 {
		t.Fatalf("expected 1 reload after create, got %d", reloads)
	}
	if got := application.ProcessingSettings(ctx, "collect:weather").Host; got != selfID {
		t.Fatalf("expected synced processing host %s, got %q", selfID, got)
	}

	// Update collector (pause + interval + reassign to node-vps)
	code, body = send("PATCH", "/api/v1/collectors/weather", map[string]any{
		"enabled":  false,
		"interval": 900,
		"node":     "node-vps",
	}, ownerToken)
	if code != 200 {
		t.Fatalf("PATCH /api/v1/collectors/weather: %d %s", code, body)
	}
	var updated collectorView
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatal(err)
	}
	if !updated.Paused || updated.Interval != 900 || updated.Node != "node-vps" {
		t.Fatalf("expected paused interval=900 node=node-vps, got %+v", updated)
	}
	if got := application.ProcessingSettings(ctx, "collect:weather").Host; got != "node-vps" {
		t.Fatalf("expected synced processing host node-vps, got %q", got)
	}

	// Clear node assignment back to any node
	code, body = send("PATCH", "/api/v1/collectors/weather", map[string]any{
		"node": "",
	}, ownerToken)
	if code != 200 {
		t.Fatalf("PATCH clear node: %d %s", code, body)
	}
	if got := application.ProcessingSettings(ctx, "collect:weather").Host; got != "" {
		t.Fatalf("expected cleared processing host, got %q", got)
	}

	// Save and verify collector secrets (key names exposed, values never returned)
	code, body = send("PUT", "/api/v1/collectors/weather/secrets", map[string]any{
		"set": map[string]string{"API_KEY": "secret-val-123"},
	}, ownerToken)
	if code != 200 {
		t.Fatalf("PUT /api/v1/collectors/weather/secrets: %d %s", code, body)
	}
	if bytes.Contains(body, []byte("secret-val-123")) {
		t.Fatalf("secret value leaked in PUT response: %s", body)
	}
	code, body = send("GET", "/api/v1/collectors", nil, ownerToken)
	if code != 200 {
		t.Fatalf("GET after secrets: %d %s", code, body)
	}
	if bytes.Contains(body, []byte("secret-val-123")) {
		t.Fatalf("secret value leaked in GET /api/v1/collectors: %s", body)
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 1 || len(listResp.Items[0].SecretKeys) != 1 || listResp.Items[0].SecretKeys[0] != "API_KEY" {
		t.Fatalf("expected API_KEY in secret_keys, got %+v", listResp.Items)
	}

	// Reload endpoint
	code, body = send("POST", "/api/v1/collectors/reload", nil, ownerToken)
	if code != 200 {
		t.Fatalf("POST /api/v1/collectors/reload: %d %s", code, body)
	}

	// Delete collector
	code, body = send("DELETE", "/api/v1/collectors/weather", nil, ownerToken)
	if code != 200 {
		t.Fatalf("DELETE /api/v1/collectors/weather: %d %s", code, body)
	}
	code, body = send("GET", "/api/v1/collectors", nil, ownerToken)
	if code != 200 {
		t.Fatalf("GET after delete: %d %s", code, body)
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 0 {
		t.Fatalf("expected 0 collectors after delete, got %+v", listResp.Items)
	}
}
