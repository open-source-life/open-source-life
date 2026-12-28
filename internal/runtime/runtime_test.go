package runtime_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/httpapi"
	"github.com/open-source-life/open-source-life/internal/model"
	runtime "github.com/open-source-life/open-source-life/internal/runtime"
)

type fixture struct {
	service   *runtime.Service
	owner     *http.Client
	csrf, dir string
}

func start(t *testing.T, dir string) *fixture {
	t.Helper()
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "data")
	}
	s, err := runtime.Start(context.Background(), runtime.Config{Mode: "local", DataDir: dir, Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.Close(ctx)
	})
	jar, _ := cookiejar.New(nil)
	return &fixture{service: s, owner: &http.Client{Jar: jar, Timeout: 10 * time.Second}, dir: dir}
}
func request(t *testing.T, client *http.Client, method, url string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		switch value := body.(type) {
		case []byte:
			reader = bytes.NewReader(value)
		default:
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		}
	}
	r, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		t.Fatal(err)
	}
	return response, raw
}
func status(t *testing.T, response *http.Response, raw []byte, want int) {
	t.Helper()
	if response.StatusCode != want {
		t.Fatalf("%s %s: want %d got %d: %s", response.Request.Method, response.Request.URL.Path, want, response.StatusCode, raw)
	}
}
func contract(t *testing.T, response *http.Response, raw []byte) {
	t.Helper()
	spec, err := httpapi.LoadSwaggerSpec()
	if err != nil {
		t.Fatal(err)
	}
	spec.Servers = nil
	router, err := gorillamux.NewRouter(spec)
	if err != nil {
		t.Fatal(err)
	}
	route, params, err := router.FindRoute(response.Request)
	if err != nil {
		t.Fatal(err)
	}
	in := &openapi3filter.ResponseValidationInput{RequestValidationInput: &openapi3filter.RequestValidationInput{Request: response.Request, Route: route, PathParams: params}, Status: response.StatusCode, Header: response.Header, Options: &openapi3filter.Options{IncludeResponseStatus: true}}
	in.SetBodyBytes(raw)
	if err := openapi3filter.ValidateResponse(context.Background(), in); err != nil {
		t.Errorf("response contract drift %s %s: %v", response.Request.Method, response.Request.URL.Path, err)
	}
}

func TestMeshEndpointsEnforceClusterKeyAndOwnerAuth(t *testing.T) {
	f := start(t, "")
	f.authenticate(t)
	f.apply(t, "item.create", "http-mesh-item", "", model.Object{"stream_id": "hypotheses", "fields": model.Object{"title": "Mesh item", "status": "Draft"}})

	// Peer endpoints reject unauthenticated callers.
	response, raw := request(t, &http.Client{Timeout: 10 * time.Second}, "GET", f.service.URL+"/api/v1/mesh/info", nil, nil)
	status(t, response, raw, 401)

	// Peer endpoints accept the node's cluster key.
	response, raw = request(t, &http.Client{Timeout: 10 * time.Second}, "GET", f.service.URL+"/api/v1/mesh/ops?after=0&limit=10", nil, map[string]string{
		"Authorization": "Bearer " + f.service.App.Mesh.ClusterKey(),
	})
	status(t, response, raw, 200)
	if !bytes.Contains(raw, []byte("http-mesh-item")) {
		t.Fatalf("expected mesh op in response: %s", raw)
	}

	// Owner status endpoint rejects public callers and returns cluster details to owner.
	response, raw = request(t, &http.Client{Timeout: 10 * time.Second}, "GET", f.service.URL+"/api/v1/mesh/status", nil, nil)
	status(t, response, raw, 401)
	response, raw = request(t, f.owner, "GET", f.service.URL+"/api/v1/mesh/status", nil, nil)
	status(t, response, raw, 200)
	if !bytes.Contains(raw, []byte(f.service.App.Mesh.NodeID())) {
		t.Fatalf("expected node_id in mesh status: %s", raw)
	}

	// Transparency log endpoints reject anonymous callers and succeed for owner and mesh peers.
	response, raw = request(t, &http.Client{Timeout: 10 * time.Second}, "GET", f.service.URL+"/api/v1/log/verify", nil, nil)
	status(t, response, raw, 401)
	response, raw = request(t, f.owner, "GET", f.service.URL+"/api/v1/log/verify", nil, nil)
	status(t, response, raw, 200)
	if !bytes.Contains(raw, []byte(`"ok":true`)) {
		t.Fatalf("expected verifiable log report ok:true, got %s", raw)
	}
	response, raw = request(t, &http.Client{Timeout: 10 * time.Second}, "GET", f.service.URL+"/api/v1/log/head", nil, map[string]string{
		"Authorization": "Bearer " + f.service.App.Mesh.ClusterKey(),
	})
	status(t, response, raw, 200)
	if !bytes.Contains(raw, []byte(`"ed25519:`)) || !bytes.Contains(raw, []byte(`"sha256:`)) {
		t.Fatalf("expected signed tree head with algorithm tags, got %s", raw)
	}
}
func decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	return value
}
func (f *fixture) authenticate(t *testing.T) {
	t.Helper()
	response, raw := request(t, f.owner, "GET", f.service.BootstrapURL, nil, nil)
	status(t, response, raw, 200)
	response, raw = request(t, f.owner, "GET", f.service.URL+"/api/v1/bootstrap", nil, nil)
	status(t, response, raw, 200)
	contract(t, response, raw)
	b := decode[model.Bootstrap](t, raw)
	if !b.Owner || b.CSRFToken == "" {
		t.Fatal("local capability did not establish owner session")
	}
	f.csrf = b.CSRFToken
}
func (f *fixture) apply(t *testing.T, kind, id, base string, payload model.Object) model.OperationResult {
	t.Helper()
	op := model.Operation{ID: app.ID(), DeviceID: "runtime-test", Kind: kind, ItemID: id, BaseRevision: base, SchemaVersion: 1, EditedAt: time.Now().UTC().Format(time.RFC3339Nano), Dependencies: []string{}, Payload: payload}
	response, raw := request(t, f.owner, "POST", f.service.URL+"/api/v1/operations", op, map[string]string{"X-CSRF-Token": f.csrf, "Origin": f.service.URL})
	status(t, response, raw, 200)
	contract(t, response, raw)
	result := decode[model.OperationResult](t, raw)
	if result.Status != "accepted" {
		t.Fatalf("unexpected result: %s", raw)
	}
	return result
}

func TestRuntimeOwnerBoundaryAndOfflineRestart(t *testing.T) {
	f := start(t, "")
	anonymous := &http.Client{Timeout: 5 * time.Second}
	response, raw := request(t, anonymous, "GET", f.service.URL+"/api/v1/bootstrap", nil, nil)
	status(t, response, raw, 200)
	contract(t, response, raw)
	if decode[model.Bootstrap](t, raw).Owner {
		t.Fatal("anonymous localhost was granted ownership")
	}
	response, raw = request(t, anonymous, "POST", f.service.URL+"/api/v1/operations", model.Object{}, nil)
	status(t, response, raw, 401)
	response, raw = request(t, anonymous, "GET", f.service.URL+"/api/v1/drafts", nil, nil)
	status(t, response, raw, 401)
	f.authenticate(t)
	response, raw = request(t, f.owner, "POST", f.service.URL+"/api/v1/operations", model.Object{}, nil)
	status(t, response, raw, 403)
	response, raw = request(t, f.owner, "POST", f.service.URL+"/api/v1/operations", model.Object{}, map[string]string{"Origin": "https://untrusted.invalid", "X-CSRF-Token": f.csrf})
	status(t, response, raw, 403)
	foreign, err := http.NewRequest("GET", f.service.URL+"/api/v1/bootstrap", nil)
	if err != nil {
		t.Fatal(err)
	}
	foreign.Host = "untrusted.invalid"
	blocked, err := anonymous.Do(foreign)
	if err != nil {
		t.Fatal(err)
	}
	blocked.Body.Close()
	if blocked.StatusCode != 421 {
		t.Fatal("unrecognized Host accepted")
	}
	created := f.apply(t, "item.create", "restart-note", "", model.Object{"stream_id": "hypotheses", "definition_version": 1, "fields": model.Object{"title": "Offline item", "status": "Draft"}, "body": "Durable [[link]]"})
	f.apply(t, "preferences.update", "layout", "", model.Object{"streams": []string{"hypotheses", "time_entries"}})
	f.apply(t, "draft.save", "draft-note", "", model.Object{"item_id": "restart-note", "body": "Unsaved working draft"})
	response, raw = request(t, f.owner, "GET", f.service.URL+"/api/v1/drafts", nil, nil)
	status(t, response, raw, 200)
	contract(t, response, raw)
	response, raw = request(t, f.owner, "GET", f.service.URL+"/api/v1/items/restart-note", nil, nil)
	status(t, response, raw, 200)
	contract(t, response, raw)
	other := start(t, "")
	response, raw = request(t, f.owner, "GET", other.service.URL+"/api/v1/items/restart-note", nil, nil)
	status(t, response, raw, 401)
	response, raw = request(t, f.owner, "GET", other.service.URL+"/api/v1/bootstrap", nil, nil)
	if decode[model.Bootstrap](t, raw).Owner {
		t.Fatal("another data directory trusted first replica session")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err = f.service.Close(ctx); err != nil {
		t.Fatal(err)
	}
	restarted := start(t, f.dir)
	restarted.owner = f.owner
	restarted.authenticate(t)
	response, raw = request(t, restarted.owner, "GET", restarted.service.URL+"/api/v1/items/restart-note", nil, nil)
	status(t, response, raw, 200)
	item := decode[model.Item](t, raw)
	if item.Revision != created.Revision || item.Body != "Durable [[link]]" {
		t.Fatal("offline restart lost saved revision")
	}
	response, raw = request(t, restarted.owner, "GET", restarted.service.URL+"/api/v1/drafts/draft-note", nil, nil)
	status(t, response, raw, 200)
	if !bytes.Contains(raw, []byte("Unsaved working draft")) {
		t.Fatal("changed port lost draft")
	}
	response, raw = request(t, restarted.owner, "GET", restarted.service.URL+"/api/v1/preferences", nil, nil)
	status(t, response, raw, 200)
	if !bytes.Contains(raw, []byte("layout")) {
		t.Fatal("changed port lost preferences")
	}
}

func TestRuntimeSSEAndMediaResumeRange(t *testing.T) {
	f := start(t, "")
	f.authenticate(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", f.service.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := f.owner.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatal("SSE transport unavailable")
	}
	lines := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "data: ") {
				lines <- scanner.Text()
				return
			}
		}
		lines <- ""
	}()
	item := f.apply(t, "item.create", "sse-note", "", model.Object{"stream_id": "hypotheses", "fields": model.Object{"title": "Event test", "status": "Draft"}})
	select {
	case line := <-lines:
		if !strings.Contains(line, item.Revision) || strings.Contains(line, "fields") {
			t.Fatalf("SSE should carry revision invalidation: %s", line)
		}
	case <-ctx.Done():
		t.Fatal("SSE invalidation did not arrive")
	}
	response.Body.Close()
	data := []byte("0123456789-original-media")
	headers := map[string]string{"X-CSRF-Token": f.csrf, "Origin": f.service.URL, "Content-Type": "text/plain"}
	wikiURL := f.service.URL + "/api/v1/wiki/file?path=media/sample.txt"
	response, raw := request(t, f.owner, "PUT", wikiURL, data, headers)
	status(t, response, raw, 200)
	response, raw = request(t, f.owner, "HEAD", wikiURL, nil, nil)
	status(t, response, raw, 200)
	if len(raw) != 0 || response.ContentLength != int64(len(data)) {
		t.Fatal("HEAD wiki file response is not seekable")
	}
	response, raw = request(t, f.owner, "GET", wikiURL, nil, map[string]string{"Range": "bytes=3-7"})
	status(t, response, raw, 206)
	if string(raw) != "34567" || response.Header.Get("Content-Range") != fmt.Sprintf("bytes 3-7/%d", len(data)) {
		t.Fatalf("wiki file seeking returned wrong bytes: %s %s", response.Header.Get("Content-Range"), raw)
	}
}

func TestUnpublishedExportsAreOwnerOnly(t *testing.T) {
	f := start(t, "")
	f.authenticate(t)
	job := app.Export{ID: "test-unpublished", State: "failed", CreatedAt: app.Now(), Manifest: model.Object{"selection": "private"}}
	if _, err := f.service.App.Store.DB.Exec("INSERT INTO exports(id,state,json) VALUES(?,?,?)", job.ID, job.State, app.JSON(job)); err != nil {
		t.Fatal(err)
	}
	base := f.service.URL + "/api/v1/exports"
	resp, raw := request(t, f.owner, "GET", base, nil, nil)
	status(t, resp, raw, 200)
	if !bytes.Contains(raw, []byte(job.ID)) {
		t.Fatal("job hidden from owner")
	}
	for _, suffix := range []string{"", "/" + job.ID, "/" + job.ID + "/download"} {
		resp, raw = request(t, http.DefaultClient, "GET", base+suffix, nil, nil)
		status(t, resp, raw, 401)
	}
}

func TestRuntimeFrozenExportIsStableAndExcludesOperationalState(t *testing.T) {
	f := start(t, "")
	f.authenticate(t)
	created := f.apply(t, "item.create", "export-note", "", model.Object{"stream_id": "hypotheses", "fields": model.Object{"title": "Frozen title", "status": "Draft"}, "body": "Before freeze"})
	response, raw := request(t, f.owner, "POST", f.service.URL+"/api/v1/exports", model.Object{"streams": []string{"hypotheses"}, "include_history": true, "formats": []string{"jsonl", "csv"}}, map[string]string{"X-CSRF-Token": f.csrf, "Origin": f.service.URL})
	status(t, response, raw, 200)
	contract(t, response, raw)
	exported := decode[model.Object](t, raw)
	if exported["status"] != "ready" {
		t.Fatalf("expected ready export, got: %+v", exported)
	}
	response, raw = request(t, f.owner, "GET", f.service.URL+"/api/v1/exports/"+fmt.Sprint(exported["id"]), nil, nil)
	status(t, response, raw, 200)
	contract(t, response, raw)
	download, ok := exported["download_url"].(string)
	if !ok {
		t.Fatalf("missing export URL: %s", raw)
	}
	response, frozen := request(t, f.owner, "GET", f.service.URL+download, nil, nil)
	status(t, response, frozen, 200)
	f.apply(t, "item.update", created.Item.ID, created.Revision, model.Object{"body": "After freeze"})
	response, again := request(t, f.owner, "GET", f.service.URL+download, nil, nil)
	status(t, response, again, 200)
	if !bytes.Equal(frozen, again) {
		t.Fatal("published export changed after a later edit")
	}
	archive, err := zip.NewReader(bytes.NewReader(frozen), int64(len(frozen)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, entry := range archive.File {
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name] = content
		if strings.HasPrefix(entry.Name, "markdown/") || (strings.HasPrefix(entry.Name, "items/") && strings.HasSuffix(entry.Name, ".md")) {
			t.Fatalf("authored Markdown content file materialized: %s", entry.Name)
		}
		if strings.Contains(entry.Name, "session") || strings.Contains(entry.Name, "operations") || strings.Contains(entry.Name, "outbox") {
			t.Fatalf("operational table leaked: %s", entry.Name)
		}
	}
	manifest := decode[model.Object](t, files["manifest.json"])
	checks, ok := manifest["files"].(map[string]any)
	if !ok {
		t.Fatal("export lacks checksums")
	}
	for name, want := range checks {
		sum := sha256.Sum256(files[name])
		if hex.EncodeToString(sum[:]) != want {
			t.Fatalf("checksum mismatch: %s", name)
		}
	}
	if !bytes.Contains(files["items.jsonl"], []byte("Before freeze")) || bytes.Contains(files["items.jsonl"], []byte("After freeze")) {
		t.Fatal("export did not preserve frozen authored content")
	}
}

// Opt-in read-only check against an already running real-archive service. Normal
// CI uses the isolated temporary stores above and never scans a user's archive.
func TestRealArchiveResponseContract(t *testing.T) {
	base := os.Getenv("OSL_TEST_URL")
	if base == "" {
		t.Skip("set OSL_TEST_URL for read-only real-archive response validation")
	}
	client := &http.Client{Timeout: 20 * time.Second}
	paths := []string{
		"/api/v1/bootstrap", "/api/v1/streams",
		"/api/v1/collections/notes/items?limit=3",
		"/api/v1/timeline?start=2026-11-23T00%3A00%3A00Z&end=2026-11-24T00%3A00%3A00Z&limit=3&resolution=records",
		"/api/v1/search?q=test&limit=3",
	}
	var recordID string
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			response, raw := request(t, client, "GET", base+path, nil, nil)
			status(t, response, raw, 200)
			contract(t, response, raw)
			if strings.HasPrefix(path, "/api/v1/timeline") {
				page := decode[model.List[model.Record]](t, raw)
				if len(page.Items) > 0 {
					recordID = page.Items[0].ID
				}
			}
		})
	}
	if recordID != "" {
		for _, suffix := range []string{"", "/history"} {
			t.Run("record"+suffix, func(t *testing.T) {
				response, raw := request(t, client, "GET", base+"/api/v1/records/"+url.PathEscape(recordID)+suffix, nil, nil)
				status(t, response, raw, 200)
				contract(t, response, raw)
			})
		}
	}
}
