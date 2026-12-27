package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPWAAssets(t *testing.T) {
	serve := handler(fstest.MapFS{
		"index.html":                   {Data: []byte("<!doctype html><title>Open Source Life</title>")},
		"manifest.webmanifest":         {Data: []byte(`{"name":"Open Source Life"}`)},
		"service-worker.js":            {Data: []byte("self.addEventListener('fetch', () => {});")},
		"offline.html":                 {Data: []byte("<!doctype html><title>Offline</title>")},
		"_app/immutable/app.abc123.js": {Data: []byte("console.log('app');")},
	})
	for _, test := range []struct {
		path, contentType, cache string
		status                   int
	}{
		{"/manifest.webmanifest", "application/manifest+json", "no-cache", http.StatusOK},
		{"/service-worker.js", "javascript", "no-cache", http.StatusOK},
		{"/offline.html", "text/html", "no-cache", http.StatusOK},
		{"/_app/immutable/app.abc123.js", "javascript", "public,max-age=31536000,immutable", http.StatusOK},
		{"/?workspace=timeline", "text/html", "no-cache", http.StatusOK},
		{"/missing.webmanifest", "text/html", "no-cache", http.StatusOK},
		{"/api/v1/missing", "text/plain", "", http.StatusNotFound},
	} {
		t.Run(test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			serve.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			if got := response.Header().Get("Content-Type"); !strings.Contains(got, test.contentType) {
				t.Errorf("Content-Type = %q, want %q", got, test.contentType)
			}
			if got := response.Header().Get("Cache-Control"); got != test.cache {
				t.Errorf("Cache-Control = %q, want %q", got, test.cache)
			}
		})
	}
}
