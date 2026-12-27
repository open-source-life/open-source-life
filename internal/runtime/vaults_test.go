package runtime_test

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
	runtime "github.com/open-source-life/open-source-life/internal/runtime"
)

func TestVaultsCreateSwitchRenameDeleteAndPersist(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	svc, err := runtime.Start(ctx, runtime.Config{
		DataDir: dataDir,
		Listen:  "127.0.0.1:0",
		Mode:    "local",
	})
	if err != nil {
		t.Fatalf("start service: %v", err)
	}
	defer svc.Close(ctx)

	// Anonymous callers cannot list or mutate vaults.
	resp, raw := request(t, http.DefaultClient, "GET", svc.URL+"/api/v1/vaults", nil, nil)
	status(t, resp, raw, 401)
	resp, raw = request(t, http.DefaultClient, "POST", svc.URL+"/api/v1/vaults", model.Object{"name": "Nope"}, nil)
	status(t, resp, raw, 401)

	jar, _ := cookiejar.New(nil)
	f := &fixture{service: svc, owner: &http.Client{Jar: jar}}
	f.authenticate(t)
	headers := map[string]string{"X-CSRF-Token": f.csrf, "Origin": svc.URL}

	// 1. Initially has one default vault ("Main").
	resp, raw = request(t, f.owner, "GET", svc.URL+"/api/v1/vaults", nil, nil)
	status(t, resp, raw, 200)
	contract(t, resp, raw)
	state := decode[model.VaultsState](t, raw)
	if state.ActiveID != "default" || len(state.Vaults) != 1 || state.Vaults[0].Name != "Main" {
		t.Fatalf("unexpected initial vaults: %+v", state)
	}

	// Deleting the only vault must be rejected.
	resp, raw = request(t, f.owner, "DELETE", svc.URL+"/api/v1/vaults/default", nil, headers)
	status(t, resp, raw, 400)

	// Author an item in Main vault.
	f.apply(t, "item.create", "main-only-item", "", model.Object{
		"stream_id": "hypotheses",
		"fields":    model.Object{"title": "In Main", "status": "Draft"},
	})
	mainNodeID := svc.App.Mesh.NodeID()

	// 2. Create a new vault "Work" (auto-switches live without losing session/CSRF).
	resp, raw = request(t, f.owner, "POST", svc.URL+"/api/v1/vaults", model.Object{"name": "Work"}, headers)
	status(t, resp, raw, 200)
	contract(t, resp, raw)
	state = decode[model.VaultsState](t, raw)
	if state.ActiveID != "work" || len(state.Vaults) != 2 {
		t.Fatalf("expected active vault 'work' with 2 total, got: %+v", state)
	}
	if svc.App.Mesh.NodeID() == mainNodeID {
		t.Fatal("new vault must have its own distinct node ID")
	}

	// Main's item must NOT exist in Work vault.
	resp, raw = request(t, f.owner, "GET", svc.URL+"/api/v1/items/main-only-item", nil, nil)
	status(t, resp, raw, 404)
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on API responses, got %q", got)
	}

	// Timeline, search, journal /data.json, and collections must return zero data from Main vault.
	now := time.Now().UTC()
	startISO := now.Add(-24 * time.Hour).Format(time.RFC3339)
	endISO := now.Add(24 * time.Hour).Format(time.RFC3339)
	resp, raw = request(t, f.owner, "GET", svc.URL+"/api/v1/timeline?start="+startISO+"&end="+endISO+"&resolution=records", nil, nil)
	status(t, resp, raw, 200)
	if strings.Contains(string(raw), "In Main") || strings.Contains(string(raw), "main-only-item") {
		t.Fatalf("timeline leaked Main vault item into Work vault: %s", string(raw))
	}
	resp, raw = request(t, f.owner, "GET", svc.URL+"/data.json", nil, nil)
	status(t, resp, raw, 200)
	if strings.Contains(string(raw), "In Main") {
		t.Fatalf("/data.json leaked Main vault item into Work vault: %s", string(raw))
	}
	resp, raw = request(t, f.owner, "GET", svc.URL+"/api/v1/collections/hypotheses/items", nil, nil)
	status(t, resp, raw, 200)
	if strings.Contains(string(raw), "main-only-item") {
		t.Fatalf("hypotheses collection leaked Main vault item into Work vault: %s", string(raw))
	}

	// Author an item in Work vault using the exact same session & CSRF token.
	f.apply(t, "item.create", "work-only-item", "", model.Object{
		"stream_id": "hypotheses",
		"fields":    model.Object{"title": "In Work", "status": "Draft"},
	})
	if _, err := svc.Wiki.WriteFile(ctx, "work.md", strings.NewReader("# Work"), "text/markdown"); err != nil {
		t.Fatalf("write wiki in Work vault: %v", err)
	}

	// 3. Rename "Work" -> "Research".
	resp, raw = request(t, f.owner, "PATCH", svc.URL+"/api/v1/vaults/work", model.Object{"name": "Research"}, headers)
	status(t, resp, raw, 200)
	contract(t, resp, raw)
	state = decode[model.VaultsState](t, raw)
	if state.Vaults[1].Name != "Research" {
		t.Fatalf("expected renamed vault 'Research', got: %+v", state.Vaults)
	}

	// 4. Switch back to Main vault and confirm isolation both ways.
	resp, raw = request(t, f.owner, "POST", svc.URL+"/api/v1/vaults/default/activate", model.Object{}, headers)
	status(t, resp, raw, 200)
	contract(t, resp, raw)
	resp, raw = request(t, f.owner, "GET", svc.URL+"/api/v1/items/main-only-item", nil, nil)
	status(t, resp, raw, 200)
	resp, raw = request(t, f.owner, "GET", svc.URL+"/api/v1/items/work-only-item", nil, nil)
	status(t, resp, raw, 404)

	// 5. Switch to "work" and restart server to confirm active vault persists across restart.
	resp, raw = request(t, f.owner, "POST", svc.URL+"/api/v1/vaults/work/activate", model.Object{}, headers)
	status(t, resp, raw, 200)
	_ = svc.Close(ctx)

	svc2, err := runtime.Start(ctx, runtime.Config{
		DataDir: dataDir,
		Listen:  "127.0.0.1:0",
		Mode:    "local",
	})
	if err != nil {
		t.Fatalf("restart service: %v", err)
	}
	defer svc2.Close(ctx)

	if _, err := svc2.App.Item(ctx, "work-only-item", ""); err != nil {
		t.Fatalf("expected active 'work' vault to persist across restart: %v", err)
	}

	// 6. Delete the currently active vault ("work"): auto-switches back to "default" and deletes disk files.
	jar2, _ := cookiejar.New(nil)
	f2 := &fixture{service: svc2, owner: &http.Client{Jar: jar2}}
	f2.authenticate(t)
	headers2 := map[string]string{"X-CSRF-Token": f2.csrf, "Origin": svc2.URL}

	resp, raw = request(t, f2.owner, "DELETE", svc2.URL+"/api/v1/vaults/work", nil, headers2)
	status(t, resp, raw, 200)
	contract(t, resp, raw)
	state = decode[model.VaultsState](t, raw)
	if state.ActiveID != "default" || len(state.Vaults) != 1 {
		t.Fatalf("expected auto-switch to default with 1 vault remaining, got: %+v", state)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "vaults", "work")); !os.IsNotExist(err) {
		t.Fatalf("expected deleted vault directory to be removed, stat err=%v", err)
	}
	if _, err := svc2.App.Item(ctx, "main-only-item", ""); err != nil {
		t.Fatalf("expected Main vault data to remain intact after deleting Work: %v", err)
	}
}
