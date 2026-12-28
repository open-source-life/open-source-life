package webui

import (
	"embed"
	"html"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var assets embed.FS

func Handler() http.Handler {
	root, _ := fs.Sub(assets, "dist")
	return handler(root)
}

// ReadAsset reads a file from the embedded web dist filesystem.
func ReadAsset(rel string) ([]byte, error) {
	cleaned := strings.TrimPrefix(path.Clean("/"+rel), "/")
	root, err := fs.Sub(assets, "dist")
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(root, cleaned)
}

// ServeIndex serves dist/index.html with optional server-injected title and <head> tags.
func ServeIndex(w http.ResponseWriter, r *http.Request, title, headInject string) {
	root, _ := fs.Sub(assets, "dist")
	serveIndex(root, w, r, title, headInject)
}

func serveIndex(root fs.FS, w http.ResponseWriter, r *http.Request, title, headInject string) {
	raw, err := fs.ReadFile(root, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	body := string(raw)
	if title != "" {
		body = strings.Replace(body, "<title>Open Source Life</title>", "<title>"+html.EscapeString(title)+"</title>", 1)
	}
	if headInject != "" {
		body = strings.Replace(body, "</head>", headInject+"\n\t</head>", 1)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(body))
}

func handler(root fs.FS) http.Handler {
	files := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, "/_app/immutable/") {
			w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if _, err := fs.Stat(root, strings.TrimPrefix(r.URL.Path, "/")); err != nil && r.URL.Path != "/" {
			clone := r.Clone(r.Context())
			clone.URL.Path = "/"
			files.ServeHTTP(w, clone)
			return
		}
		// Go's OS-dependent MIME database does not always recognize web manifests.
		if strings.HasSuffix(r.URL.Path, ".webmanifest") {
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		files.ServeHTTP(w, r)
	})
}
