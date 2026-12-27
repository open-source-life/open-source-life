package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
)

func TestNormalizeDomain(t *testing.T) {
	valid := map[string]string{
		"life.example.com":         "life.example.com",
		"LIFE.Example.COM":         "life.example.com",
		"https://life.example.com": "life.example.com",
		"http://sub.a-b.org/":      "sub.a-b.org",
	}
	for in, want := range valid {
		got, err := NormalizeDomain(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeDomain(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	invalid := []string{
		"",
		"localhost",
		"127.0.0.1",
		"1.2.3.4",
		"life.example.com:8443",
		"https://life.example.com/path",
		"user@life.example.com",
		"-bad.example.com",
		"bad..example.com",
		"no-dot",
	}
	for _, in := range invalid {
		if got, err := NormalizeDomain(in); err == nil {
			t.Fatalf("NormalizeDomain(%q) unexpectedly succeeded with %q", in, got)
		}
	}
}

func TestHTTPSRedirectHandler(t *testing.T) {
	h := httpsRedirectHandler("life.example.com")

	r := httptest.NewRequest(http.MethodGet, "http://life.example.com/2026-w51/?view=timeline", nil)
	r.Host = "life.example.com"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != "https://life.example.com/2026-w51/?view=timeline" {
		t.Fatalf("redirect = %d loc=%q", w.Code, w.Header().Get("Location"))
	}

	foreign := httptest.NewRequest(http.MethodGet, "http://evil.invalid/steal", nil)
	foreign.Host = "evil.invalid"
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, foreign)
	if w2.Code != http.StatusMisdirectedRequest {
		t.Fatalf("foreign host got %d want 421", w2.Code)
	}
}

func TestPerNodePublicSettingIndependenceAndPersistence(t *testing.T) {
	ctx := context.Background()
	clusterKey := mesh.GenerateKey()
	dirA := filepath.Join(t.TempDir(), "node-a")
	dirB := filepath.Join(t.TempDir(), "node-b")

	pubTrue := true
	pubFalse := false

	// Node A: public
	svcA, err := Start(ctx, Config{
		Mode:       "local",
		DataDir:    dirA,
		Listen:     "127.0.0.1:0",
		NodeName:   "public-node",
		ClusterKey: clusterKey,
		Public:     &pubTrue,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svcA.Close(context.Background())

	// Node B: private, synced with Node A
	svcB, err := Start(ctx, Config{
		Mode:       "local",
		DataDir:    dirB,
		Listen:     "127.0.0.1:0",
		NodeName:   "private-node",
		ClusterKey: clusterKey,
		Peers:      []string{svcA.URL},
		Public:     &pubFalse,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svcB.Close(context.Background())

	// Write a note on Node A and sync to Node B.
	if _, err := svcA.App.Apply(ctx, model.Operation{
		ID:            app.ID(),
		DeviceID:      "test-a",
		Kind:          "item.create",
		ItemID:        "note-visibility-sync",
		SchemaVersion: 1,
		EditedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		Dependencies:  []string{},
		Payload:       model.Object{"stream_id": "hypotheses", "fields": model.Object{"title": "Synced item", "status": "Draft"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svcB.App.Mesh.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}

	// Data synced cleanly while each node kept its own independent visibility setting.
	if _, err := svcB.App.Item(ctx, "note-visibility-sync", ""); err != nil {
		t.Fatalf("expected item synced to private node B: %v", err)
	}
	if !svcA.App.IsPublic() {
		t.Fatal("node A should remain public")
	}
	if svcB.App.IsPublic() {
		t.Fatal("node B should remain private even after syncing with public node A")
	}

	// Public Node A serves /data.json anonymously while keeping private /api/v1/items owner-only;
	// Private Node B blocks both /data.json and /api/v1/items with 401.
	client := &http.Client{Timeout: 5 * time.Second}
	resDataA, err := client.Get(svcA.URL + "/data.json")
	if err != nil {
		t.Fatal(err)
	}
	resDataA.Body.Close()
	if resDataA.StatusCode != http.StatusOK {
		t.Fatalf("public node A GET /data.json = %d, want 200", resDataA.StatusCode)
	}
	resItemA, err := client.Get(svcA.URL + "/api/v1/items/note-visibility-sync")
	if err != nil {
		t.Fatal(err)
	}
	resItemA.Body.Close()
	if resItemA.StatusCode != http.StatusUnauthorized {
		t.Fatalf("public node A GET item = %d, want 401", resItemA.StatusCode)
	}
	resDataB, err := client.Get(svcB.URL + "/data.json")
	if err != nil {
		t.Fatal(err)
	}
	resDataB.Body.Close()
	if resDataB.StatusCode != http.StatusUnauthorized {
		t.Fatalf("private node B GET /data.json = %d, want 401", resDataB.StatusCode)
	}
	resB, err := client.Get(svcB.URL + "/api/v1/items/note-visibility-sync")
	if err != nil {
		t.Fatal(err)
	}
	resB.Body.Close()
	if resB.StatusCode != http.StatusUnauthorized {
		t.Fatalf("private node B GET item = %d, want 401", resB.StatusCode)
	}

	// Node B's peer status accurately reports Node A's public flag.
	stB, err := svcB.App.Mesh.Status(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if stB.Public {
		t.Fatal("expected Node B status.public=false")
	}
	if len(stB.Peers) != 1 || stB.Peers[0].Public == nil || !*stB.Peers[0].Public {
		t.Fatalf("expected Node B peer A to report public=true, got %+v", stB.Peers)
	}

	// Restart Node B without passing Config.Public: persisted false value survives restart.
	svcB.Close(context.Background())
	svcB2, err := Start(ctx, Config{
		Mode:       "local",
		DataDir:    dirB,
		Listen:     "127.0.0.1:0",
		ClusterKey: clusterKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svcB2.Close(context.Background())
	if svcB2.App.IsPublic() {
		t.Fatal("persisted private setting did not survive restart")
	}
}

func TestHostedDomainInferenceWithoutAutoTLS(t *testing.T) {
	ctx := context.Background()
	svc, err := Start(ctx, Config{
		Domain:  "life.example.com",
		Listen:  "127.0.0.1:0",
		AutoTLS: false,
		DataDir: filepath.Join(t.TempDir(), "hosted"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	if svc.App.Mode != "hosted" {
		t.Fatalf("expected mode=hosted when Domain set, got %q", svc.App.Mode)
	}
	if svc.App.IsPublic() {
		t.Fatal("expected hosted node to default to private")
	}
	st, err := svc.App.Mesh.Status(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.SelfURL != "https://life.example.com" {
		t.Fatalf("expected SelfURL https://life.example.com, got %q", st.SelfURL)
	}
}
