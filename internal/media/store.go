// Package media provides safe HTTP content delivery and filename/MIME helpers
// shared by the Wiki directory and read-only external archive media.
package media

import (
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}

type Metadata struct {
	Name     string    `json:"name"`
	MIME     string    `json:"mime"`
	Size     int64     `json:"size"`
	SHA256   string    `json:"sha256,omitempty"`
	Modified time.Time `json:"modified"`
}

// SanitizeName keeps only a filename, regardless of the client's platform.
func SanitizeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name))
	if name == "" || name == "." || name == ".." || name == "/" {
		return "attachment"
	}
	return name
}

// DetectMIME only replaces absent or generic client metadata. Recognized bytes
// take precedence over extensions; extensions refine generic binary/text data.
func DetectMIME(meta Metadata, prefix []byte) string {
	typ, _, _ := mime.ParseMediaType(meta.MIME)
	if typ != "" && typ != "application/octet-stream" {
		return typ
	}
	detected, _, _ := mime.ParseMediaType(http.DetectContentType(prefix))
	if detected == "application/zip" {
		switch strings.ToLower(filepath.Ext(meta.Name)) {
		case ".xmind":
			return "application/vnd.xmind.workbook"
		case ".concepts", ".concept":
			return "application/vnd.tophatch.concepts"
		}
	}
	if detected == "application/octet-stream" || detected == "text/plain" {
		if ext, _, _ := mime.ParseMediaType(mime.TypeByExtension(strings.ToLower(filepath.Ext(meta.Name)))); ext != "" {
			return ext
		}
	}
	return detected
}

// ServeContent serves a file with strict origin isolation (sandbox CSP and
// attachment disposition for active content types).
func ServeContent(w http.ResponseWriter, r *http.Request, f io.ReadSeeker, meta Metadata) {
	meta.Name = SanitizeName(meta.Name)
	contentType, _, err := mime.ParseMediaType(meta.MIME)
	if err != nil || contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	if meta.SHA256 != "" {
		w.Header().Set("ETag", `"sha256-`+meta.SHA256+`"`)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	passive := strings.HasPrefix(contentType, "audio/") || strings.HasPrefix(contentType, "video/") || (strings.HasPrefix(contentType, "image/") && contentType != "image/svg+xml") || contentType == "application/pdf"
	if !passive {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": meta.Name}))
	}
	http.ServeContent(w, r, meta.Name, meta.Modified, f)
}
