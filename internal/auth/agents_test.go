package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAgentCredentialNeverBecomesOwner(t *testing.T) {
	m, e := New(Config{Mode: "local", DataDir: t.TempDir(), PublicURL: "http://127.0.0.1:8080"})
	if e != nil {
		t.Fatal(e)
	}
	a, token, e := m.CreateAgent(Agent{Name: "Fixture", Sources: []string{"fixture-source"}, Actions: []string{"sources:write"}})
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/sources/fixture-source/batches", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	if m.IsOwner(r) {
		t.Fatal("agent became owner")
	}
	grant, ok := m.Agent(r)
	if !ok || !grant.Allows("fixture-source", "sources:write") || grant.Allows("calendar", "sources:write") {
		t.Fatal("invalid grants")
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	w := httptest.NewRecorder()
	m.Middleware(next).ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	r.URL.Path = "/api/v1/mesh/sync"
	w = httptest.NewRecorder()
	m.Middleware(next).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("agent admitted to sync", w.Code)
	}
	r.URL.Path = "/api/v1/sources/fixture-source/batches"
	r.Header.Set("Origin", "http://127.0.0.1:8080")
	if _, ok = m.Agent(r); ok {
		t.Fatal("browser bearer accepted")
	}
	r.Header.Del("Origin")
	m.RevokeAgent(a.ID)
	if _, ok = m.Agent(r); ok {
		t.Fatal("revoked token accepted")
	}
}
