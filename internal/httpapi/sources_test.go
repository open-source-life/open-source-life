package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/processing"
	"github.com/open-source-life/open-source-life/internal/storage"
	"testing"
	"time"
)

func TestScopedAgentHTTPWrites(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, e := storage.Open(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	application, e := app.New(ctx, store, "local")
	if e != nil {
		t.Fatal(e)
	}
	manager, e := auth.New(auth.Config{Mode: "local", DataDir: root + "/private", PublicURL: "http://127.0.0.1:8080"})
	if e != nil {
		t.Fatal(e)
	}
	process, e := processing.NewProcess(root, root+"/archive")
	if e != nil {
		t.Fatal(e)
	}
	sources := &processing.Sources{DB: store.DB, Process: process}
	for _, id := range []string{"fixture", "other"} {
		if e = sources.Register(ctx, processing.Source{ID: id, Name: id, Source: id, Kind: "agent", Schema: "osl.raw.v2", Interval: 1800, MaxAge: 3600, Enabled: true}); e != nil {
			t.Fatal(e)
		}
	}
	agent, token, e := manager.CreateAgent(auth.Agent{Name: "Fixture", Sources: []string{"fixture"}, Streams: []string{"time_entries"}, Actions: []string{"sources:read", "sources:write", "sources:configure", "item.create", "item.update"}})
	if e != nil {
		t.Fatal(e)
	}
	api := API{App: application, Auth: manager, Sources: sources}
	handler := api.Handler()
	send := func(method, path string, body any) (int, []byte) {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, bytes.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes()
	}
	batch := map[string]any{"batch_id": "one", "checked_at": time.Now().UTC().Format(time.RFC3339Nano), "complete": true, "payload": map[string]any{"records": []any{}}}
	if code, body := send("POST", "/api/v1/sources/fixture/batches", batch); code != 200 {
		t.Fatalf("ingest %d %s", code, body)
	}
	if code, _ := send("POST", "/api/v1/sources/other/batches", batch); code != 403 {
		t.Fatal("cross-source write", code)
	}
	if code, _ := send("POST", "/api/v1/agents", map[string]any{"name": "Escalation", "sources": []string{}, "streams": []string{}, "actions": []string{"sources:write"}}); code != 401 {
		t.Fatal("agent credential escalation", code)
	}
	op := map[string]any{"id": "test-op", "device_id": "agent", "kind": "item.create", "item_id": "test-item", "schema_version": 1, "edited_at": "2026-11-25T08:00:00Z", "base_revision": "", "dependencies": []string{}, "payload": map[string]any{"stream_id": "time_entries", "definition_version": 1, "fields": map[string]any{"title": "Agent entry", "start_time": "2026-11-25T08:00:00Z"}, "body": "Fixture"}}
	if code, body := send("POST", "/api/v1/operations", op); code != 200 {
		t.Fatalf("content %d %s", code, body)
	}
	op["id"] = "denied"
	op["item_id"] = "hypothesis"
	op["payload"].(map[string]any)["stream_id"] = "hypotheses"
	if code, body := send("POST", "/api/v1/operations", op); code != 403 {
		t.Fatalf("cross-stream %d %s", code, body)
	}
	manager.RevokeAgent(agent.ID)
	if code, _ := send("POST", "/api/v1/sources/fixture/batches", batch); code != 401 {
		t.Fatal("revoked credential accepted", code)
	}
}
