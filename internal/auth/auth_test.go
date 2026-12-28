package auth

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestLocalOwnershipBoundaries(t *testing.T) {
	m, err := New(Config{Mode: "local", DataDir: t.TempDir(), PublicURL: "http://127.0.0.1:8123"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	mux.HandleFunc("/api/v1/operations", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := m.Middleware(mux)
	do := func(method, path string, c *http.Cookie, origin, csrf, host string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:8123"+path, nil)
		if host != "" {
			r.Host = host
		}
		if c != nil {
			r.AddCookie(c)
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("POST", "/api/v1/operations", nil, "", "", ""); w.Code != 401 {
		t.Fatalf("anonymous write %d", w.Code)
	}
	bootstrap, _ := url.Parse(m.BootstrapURL("http://127.0.0.1:8123"))
	w := do("GET", bootstrap.RequestURI(), nil, "", "", "")
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	r := httptest.NewRequest("GET", "http://127.0.0.1:8123/", nil)
	r.AddCookie(cookie)
	csrf := m.CSRFToken(r)
	if csrf == "" {
		t.Fatal("missing CSRF")
	}
	for _, tc := range []struct {
		origin, csrf, host string
		want               int
	}{{"", "", "", 403}, {"http://evil.test", csrf, "", 403}, {"null", csrf, "", 403}, {"", csrf, "evil.test", 421}, {"http://127.0.0.1:8123", csrf, "", 204}} {
		if got := do("POST", "/api/v1/operations", cookie, tc.origin, tc.csrf, tc.host).Code; got != tc.want {
			t.Fatalf("got %d want %d", got, tc.want)
		}
	}
	m2, err := New(m.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !m2.IsOwner(r) {
		t.Fatal("session did not survive restart")
	}
}
func TestHostedConfigurationAndBearer(t *testing.T) {
	if _, err := New(Config{Mode: "hosted", DataDir: t.TempDir(), PublicURL: "http://example.com"}); err == nil {
		t.Fatal("insecure hosted origin accepted")
	}
	m, err := New(Config{Mode: "hosted", DataDir: t.TempDir(), PublicURL: "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	m.SetOwnerKeyCheck(func(k string) bool { return k == "secret" })
	h := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	r := httptest.NewRequest("POST", "https://example.com/api/v1/operations", nil)
	r.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	r.Header.Set("Origin", "https://example.com")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("browser bearer bypassed CSRF", w.Code)
	}
	if m.LocalWidgetToken() != "" {
		t.Fatal("hosted mode must not issue a local widget token")
	}
}

func TestLocalWidgetBearerToken(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Config{Mode: "local", DataDir: dir, PublicURL: "http://127.0.0.1:8124"})
	if err != nil {
		t.Fatal(err)
	}
	tok := m.LocalWidgetToken()
	if tok == "" {
		t.Fatal("expected local widget token")
	}
	h := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.IsOwner(r) {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(204)
	}))
	r := httptest.NewRequest("POST", "http://127.0.0.1:8124/api/v1/operations", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("local widget bearer POST got %d want 204", w.Code)
	}
	// Browser requests with Origin must still be rejected for bearer tokens.
	r.Header.Set("Origin", "http://127.0.0.1:8124")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("local widget bearer with Origin got %d want 401", w.Code)
	}
	// Token persists across restarts.
	m2, err := New(Config{Mode: "local", DataDir: dir, PublicURL: "http://127.0.0.1:8124"})
	if err != nil {
		t.Fatal(err)
	}
	if m2.LocalWidgetToken() != tok {
		t.Fatal("local widget token did not persist across restart")
	}
}

func TestHostedKeyLoginAndRateLimit(t *testing.T) {
	m, err := New(Config{Mode: "hosted", DataDir: t.TempDir(), PublicURL: "https://node.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	m.SetOwnerKeyCheck(func(k string) bool { return k == "osl_mesh_valid_secret_key" })
	mux := http.NewServeMux()
	m.Register(mux)
	h := m.Middleware(mux)

	postKey := func(ct, origin, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "https://node.example.com/auth/key", bytes.NewBufferString(body))
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := postKey("text/plain", "https://node.example.com", `{"key":"osl_mesh_valid_secret_key"}`); w.Code != 415 {
		t.Fatalf("non-JSON content-type got %d want 415", w.Code)
	}
	if w := postKey("application/json", "https://evil.example", `{"key":"osl_mesh_valid_secret_key"}`); w.Code != 403 {
		t.Fatalf("cross-origin got %d want 403", w.Code)
	}
	w := postKey("application/json", "https://node.example.com", `{"key":"osl_mesh_valid_secret_key"}`)
	if w.Code != 200 || len(w.Result().Cookies()) == 0 {
		t.Fatalf("valid key got %d %s", w.Code, w.Body.String())
	}
	checkReq := httptest.NewRequest(http.MethodGet, "https://node.example.com/", nil)
	checkReq.AddCookie(w.Result().Cookies()[0])
	if !m.IsOwner(checkReq) {
		t.Fatal("session cookie from /auth/key did not grant owner access")
	}
	for i := 0; i < 10; i++ {
		if res := postKey("application/json", "https://node.example.com", `{"key":"wrong"}`); res.Code != 401 {
			t.Fatalf("attempt %d got %d want 401", i, res.Code)
		}
	}
	if res := postKey("application/json", "https://node.example.com", `{"key":"osl_mesh_valid_secret_key"}`); res.Code != 429 {
		t.Fatalf("expected 429 rate limit after 10 failures, got %d", res.Code)
	}
}
