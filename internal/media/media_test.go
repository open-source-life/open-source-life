package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeContentRangesAndSandboxIsolation(t *testing.T) {
	data := []byte("0123456789abcdefghij")
	sum := sha256.Sum256(data)
	meta := Metadata{Name: "recording.mp4", MIME: "video/mp4", Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	req := httptest.NewRequest("GET", "http://example.test/api/v1/wiki/file?path=media/recording.mp4", nil)
	req.Header.Set("Range", "bytes=4-8")
	w := httptest.NewRecorder()
	ServeContent(w, req, bytes.NewReader(data), meta)
	if w.Code != 206 || w.Body.String() != "45678" || w.Header().Get("Content-Range") != "bytes 4-8/20" {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	if w.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("missing sandbox CSP: %v", w.Header())
	}
}

func TestServeContentCannotServeActiveApplicationOrigin(t *testing.T) {
	data := []byte("<html><script>alert(document.cookie)</script></html>")
	for _, contentType := range []string{"", "TEXT/HTML", "image/svg+xml", "application/xhtml+xml", "invalid mime"} {
		t.Run(contentType, func(t *testing.T) {
			w := httptest.NewRecorder()
			ServeContent(w, httptest.NewRequest("GET", "http://example.test/file", nil), bytes.NewReader(data), Metadata{Name: "document", MIME: contentType})
			if w.Header().Get("Content-Security-Policy") != "sandbox" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
				t.Fatal(w.Header())
			}
			if contentType == "" && w.Header().Get("Content-Type") != "application/octet-stream" {
				t.Fatal("content sniffed", w.Header())
			}
		})
	}
}

func TestMIMEDetectionAndSanitizeName(t *testing.T) {
	for _, tc := range []struct{ name, hint, data, want string }{
		{"photo.bin", "", "\x89PNG\r\n\x1a\n", "image/png"},
		{"document.bin", "application/octet-stream", "%PDF-1.7\n", "application/pdf"},
		{"page.txt", "", "<!doctype html><html><script>alert(1)</script>", "text/html"},
		{"vector.svg", "", "<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>", "image/svg+xml"},
		{"script.js", "application/octet-stream", "alert(1)", "text/javascript"},
		{"notes.md", "text/markdown", "hello", "text/markdown"},
		{"opaque.bin", "", "\x00\x01\x02", "application/octet-stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clean := SanitizeName("C:\\secret\\dir/" + tc.name + "\r\n")
			if clean != tc.name {
				t.Fatalf("client path leaked: %q", clean)
			}
			got := DetectMIME(Metadata{Name: clean, MIME: tc.hint}, []byte(tc.data))
			if got != tc.want && !(tc.name == "script.js" && got == "application/javascript") {
				t.Fatalf("MIME got %q want %q", got, tc.want)
			}
		})
	}
}
