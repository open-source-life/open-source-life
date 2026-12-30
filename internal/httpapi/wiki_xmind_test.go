package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/open-source-life/open-source-life/internal/storage"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

func buildHTTPTestXMind(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	content := `[{"id":"s1","title":"Plan","rootTopic":{"id":"r1","title":"Launch","image":{"src":"xap:resources/logo.png"},"children":{"attached":[{"id":"c1","title":"Ship XMind"}]}}}]`
	w, err := zw.Create("content.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(content))
	img, err := zw.Create("resources/logo.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = img.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0})
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWikiXMindHTTPFileFormatAndResource(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ks, err := wiki.New(wiki.Config{
		DB:       st.DB,
		RootDir:  filepath.Join(dir, "vault"),
		BlobsDir: filepath.Join(dir, "wiki-blobs"),
	})
	if err != nil {
		t.Fatal(err)
	}

	raw := buildHTTPTestXMind(t)
	if _, err := ks.WriteFile(ctx, "Maps/Launch.xmind", bytes.NewReader(raw), ""); err != nil {
		t.Fatal(err)
	}

	a := &API{Wiki: ks}
	mux := http.NewServeMux()
	a.registerWiki(mux)
	h, err := ValidateRequests(mux)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Default download serves raw .xmind workbook bytes with standard MIME.
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://localhost/api/v1/wiki/file?path=Maps/Launch.xmind", nil))
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != wiki.XMindMIME || !bytes.Equal(rr.Body.Bytes(), raw) {
		t.Fatalf("raw xmind response: code=%d ct=%q len=%d", rr.Code, rr.Header().Get("Content-Type"), rr.Body.Len())
	}

	// 2. format=json returns normalized XMindWorkbook JSON and passes OpenAPI validation.
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://localhost/api/v1/wiki/file?path=Maps/Launch.xmind&format=json", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("xmind json code=%d body=%s", rr.Code, rr.Body.String())
	}
	var wb wiki.XMindWorkbook
	if err := json.Unmarshal(rr.Body.Bytes(), &wb); err != nil {
		t.Fatalf("decode workbook: %v", err)
	}
	if len(wb.Sheets) != 1 || wb.Sheets[0].RootTopic.Title != "Launch" || len(wb.Sheets[0].RootTopic.Children) != 1 {
		t.Fatalf("unexpected workbook JSON: %+v", wb)
	}

	// 3. resource=... serves embedded image with sandbox CSP.
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://localhost/api/v1/wiki/file?path=Maps/Launch.xmind&resource=resources/logo.png", nil))
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("xmind resource response: code=%d ct=%q", rr.Code, rr.Header().Get("Content-Type"))
	}

	// 4. Disallowed resource paths return 404.
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://localhost/api/v1/wiki/file?path=Maps/Launch.xmind&resource=content.json", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-resource zip entry, got %d", rr.Code)
	}

	// 5. Concepts (.concepts) raw download, format=json, and thumbnail resource.
	var cbuf bytes.Buffer
	czw := zip.NewWriter(&cbuf)
	cm, _ := czw.Create("metadata.json")
	_, _ = cm.Write([]byte(`{"backgroundSolidColor":"#F9F9F9"}`))
	ct, _ := czw.Create("thumb.jpg")
	_, _ = ct.Write([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01})
	_ = czw.Close()
	if _, err := ks.WriteFile(ctx, "Sketches/Idea.concepts", bytes.NewReader(cbuf.Bytes()), ""); err != nil {
		t.Fatal(err)
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://localhost/api/v1/wiki/file?path=Sketches/Idea.concepts", nil))
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != wiki.ConceptsMIME {
		t.Fatalf("raw concepts response: code=%d ct=%q", rr.Code, rr.Header().Get("Content-Type"))
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://localhost/api/v1/wiki/file?path=Sketches/Idea.concepts&format=json", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("concepts json code=%d body=%s", rr.Code, rr.Body.String())
	}
	var drawing wiki.ConceptsDrawing
	if err := json.Unmarshal(rr.Body.Bytes(), &drawing); err != nil {
		t.Fatalf("decode concepts drawing: %v", err)
	}
	if drawing.Background != "#F9F9F9" || drawing.Thumbnail != "thumb.jpg" {
		t.Fatalf("unexpected concepts JSON: %+v", drawing)
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://localhost/api/v1/wiki/file?path=Sketches/Idea.concepts&resource=thumb.jpg", nil))
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("concepts thumb response: code=%d ct=%q", rr.Code, rr.Header().Get("Content-Type"))
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://localhost/api/v1/wiki/file?path=Sketches/Idea.concepts&resource=metadata.json", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-resource concepts entry, got %d", rr.Code)
	}
}
