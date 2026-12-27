package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/model"
)

func TestSearchIndexNotReadyIsRetryable(t *testing.T) {
	w := httptest.NewRecorder()
	write(w, nil, ingest.ErrSearchNotReady)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "search_not_ready") {
		t.Fatalf("unexpected search response: %d %s", w.Code, w.Body)
	}
}

func TestGeneratedContractValidatesOperationsWithoutConsumingBody(t *testing.T) {
	called := false
	handler, err := ValidateRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		var op model.Operation
		if err := json.NewDecoder(r.Body).Decode(&op); err != nil {
			t.Errorf("validated body was consumed: %v", err)
		}
		if op.Kind == "item.create" && op.Payload["body"] != "[[link]]" {
			t.Error("validated payload changed")
		}
		w.WriteHeader(204)
	}))
	if err != nil {
		t.Fatal(err)
	}
	good := `{"id":"op-1","device_id":"mac","kind":"item.create","item_id":"item-1","base_revision":"","schema_version":1,"edited_at":"2026-11-24T09:00:00Z","dependencies":[],"payload":{"stream_id":"hypotheses","body":"[[link]]","fields":{"title":"Test","status":"Draft"}}}`
	request := httptest.NewRequest("POST", "http://localhost/api/v1/operations", strings.NewReader(good))
	request.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, request)
	if out.Code != 204 || !called {
		t.Fatalf("valid request rejected: %d %s", out.Code, out.Body.String())
	}
	for _, body := range []string{`{}`, strings.Replace(good, `"schema_version":1`, `"schema_version":99`, 1), strings.Replace(good, `"kind":"item.create"`, `"kind":"execute.script"`, 1), strings.Replace(good, `2026-11-24T09:00:00Z`, `unknown`, 1)} {
		called = false
		request = httptest.NewRequest("POST", "http://localhost/api/v1/operations", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		out = httptest.NewRecorder()
		handler.ServeHTTP(out, request)
		if out.Code != 400 || called {
			t.Fatalf("invalid operation reached handler: %d %s", out.Code, out.Body.String())
		}
	}
}

func TestGeneratedContractBoundsQueriesAndBody(t *testing.T) {
	handler, err := ValidateRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body); w.WriteHeader(204) }))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/timeline?limit=500", "/api/v1/search?limit=500"} {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest("GET", "http://localhost"+path, nil))
		if out.Code != 204 {
			t.Fatalf("valid bounded query rejected: %s (%d %s)", path, out.Code, out.Body.String())
		}
	}
	for _, path := range []string{"/api/v1/timeline?start=not-a-time", "/api/v1/timeline?limit=501", "/api/v1/search?limit=100000", "/api/v1/timeline?resolution=execute", "/api/v1/search?scope=invalid"} {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest("GET", "http://localhost"+path, nil))
		if out.Code != 400 {
			t.Fatalf("unbounded/invalid query accepted: %s (%d)", path, out.Code)
		}
	}
	oversized := `{"payload":"` + strings.Repeat("x", (2<<20)+1) + `"}`
	r := httptest.NewRequest("POST", "http://localhost/api/v1/operations", strings.NewReader(oversized))
	r.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, r)
	if out.Code < 400 {
		t.Fatal("oversized operation accepted")
	}
}

func TestGeneratedContractAllowsStreamingAndStaticRoutes(t *testing.T) {
	handler, err := ValidateRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/_app/immutable/app.js", "/auth/login", "/api/v1/events?cursor=12", "/api/v1/media/file-id"} {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest("GET", "http://localhost"+path, nil))
		if out.Code != 204 {
			t.Fatalf("valid route rejected: %s (%d %s)", path, out.Code, out.Body.String())
		}
	}
}
