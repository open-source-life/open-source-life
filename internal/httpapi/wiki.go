package httpapi

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/media"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

func (a *API) registerWiki(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/wiki/tree", a.wikiTree)
	m.HandleFunc("GET /api/v1/wiki/search", a.wikiSearch)
	m.HandleFunc("GET /api/v1/wiki/file", a.wikiGetFile)
	m.HandleFunc("PUT /api/v1/wiki/file", a.wikiPutFile)
	m.HandleFunc("DELETE /api/v1/wiki/file", a.wikiDeleteFile)
	m.HandleFunc("POST /api/v1/wiki/mkdir", a.wikiMkdir)
	m.HandleFunc("POST /api/v1/wiki/rename", a.wikiRename)
	m.HandleFunc("GET /api/v1/wiki/snapshots", a.wikiSnapshots)
	m.HandleFunc("POST /api/v1/wiki/restore", a.wikiRestore)
	m.HandleFunc("GET /api/v1/wiki/snapshot.zip", a.wikiSnapshotZip)
	m.HandleFunc("GET /api/v1/wiki/config", a.wikiGetConfig)
	m.HandleFunc("PUT /api/v1/wiki/config", a.wikiPutConfig)
}

func wikiErr(err error) error {
	if err == nil {
		return nil
	}
	var me *model.Error
	if errors.As(err, &me) {
		return err
	}
	if errors.Is(err, os.ErrNotExist) {
		return &model.Error{Code: "not_found", Message: "File not found"}
	}
	if errors.Is(err, os.ErrExist) {
		return &model.Error{Code: "conflict", Message: "Destination already exists"}
	}
	return &model.Error{Code: "invalid_request", Message: err.Error()}
}

func (a *API) wikiTree(w http.ResponseWriter, r *http.Request) {
	at := strings.TrimSpace(r.URL.Query().Get("at"))
	res, err := a.Wiki.ListTree(r.Context(), at)
	if err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	if r.URL.Query().Get("meta") == "1" || r.URL.Query().Get("meta") == "true" {
		a.Wiki.PopulateMetadata(r.Context(), &res, at)
	}
	if a.Auth.IsOwner(r) {
		res.Directory = a.Wiki.RootDir()
	}
	write(w, res, nil)
}

func (a *API) wikiSearch(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	limit, _ := strconv.Atoi(v.Get("limit"))
	if limit <= 0 {
		limit = 25
	}
	hits, hybrid, err := a.Wiki.SearchWithEmbeddings(r.Context(), wiki.SearchQuery{
		Query:  v.Get("q"),
		Folder: v.Get("folder"),
		Type:   v.Get("type"),
		Status: v.Get("status"), Tags: v["tag"],
		TitleOnly:    v.Get("title_only") == "1" || v.Get("title_only") == "true",
		Sort:         v.Get("sort"),
		EditedAfter:  v.Get("edited_after"),
		EditedBefore: v.Get("edited_before"),
		Limit:        limit,
	}, a.App.Embeddings)
	if err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	items := make([]wiki.FileEntry, len(hits))
	for i, h := range hits {
		items[i] = h.Entry
	}
	mode := "fts"
	if hybrid {
		mode = "hybrid"
	}
	write(w, model.Object{"items": items, "search_mode": mode}, nil)
}

func (a *API) wikiGetFile(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	at := r.URL.Query().Get("at")
	f, entry, err := a.Wiki.OpenFile(r.Context(), relPath, at)
	if err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	defer f.Close()
	if wiki.IsXMindFile(entry.MIME, entry.Path) || wiki.IsConceptsFile(entry.MIME, entry.Path) {
		format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
		resource := strings.TrimSpace(r.URL.Query().Get("resource"))
		if format == "json" || resource != "" {
			isConcepts := wiki.IsConceptsFile(entry.MIME, entry.Path)
			maxBytes := int64(wiki.MaxXMindFileBytes)
			if isConcepts {
				maxBytes = int64(wiki.MaxConceptsFileBytes)
			}
			raw, rerr := io.ReadAll(io.LimitReader(f, maxBytes+1))
			if rerr != nil {
				write(w, nil, wikiErr(rerr))
				return
			}
			if int64(len(raw)) > maxBytes {
				write(w, nil, &model.Error{Code: "payload_too_large", Message: "Archive exceeds maximum parse size"})
				return
			}
			if resource != "" {
				var (
					resData []byte
					resMIME string
					oerr    error
				)
				if isConcepts {
					resData, resMIME, oerr = wiki.OpenConceptsResource(raw, resource)
				} else {
					resData, resMIME, oerr = wiki.OpenXMindResource(raw, resource)
				}
				if oerr != nil {
					write(w, nil, &model.Error{Code: "not_found", Message: oerr.Error()})
					return
				}
				mod, _ := time.Parse(time.RFC3339Nano, entry.ModifiedAt)
				media.ServeContent(w, r, bytes.NewReader(resData), media.Metadata{
					Name:     path.Base(resource),
					MIME:     resMIME,
					Size:     int64(len(resData)),
					Modified: mod,
				})
				return
			}
			if isConcepts {
				drawing, perr := wiki.ParseConceptsBytes(raw)
				if perr != nil {
					write(w, nil, &model.Error{Code: "invalid_request", Message: perr.Error()})
					return
				}
				write(w, drawing, nil)
				return
			}
			wb, perr := wiki.ParseXMindBytes(raw)
			if perr != nil {
				write(w, nil, &model.Error{Code: "invalid_request", Message: perr.Error()})
				return
			}
			write(w, wb, nil)
			return
		}
	}
	mod, _ := time.Parse(time.RFC3339Nano, entry.ModifiedAt)
	media.ServeContent(w, r, f, media.Metadata{
		Name:     entry.Name,
		MIME:     entry.MIME,
		Size:     entry.Size,
		SHA256:   entry.SHA256,
		Modified: mod,
	})
}

func (a *API) wikiPutFile(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	relPath := r.URL.Query().Get("path")
	if strings.TrimSpace(relPath) == "" {
		write(w, nil, &model.Error{Code: "invalid_request", Message: "path query parameter is required"})
		return
	}
	if a.MediaMaxSize > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, a.MediaMaxSize)
	}
	unique := r.URL.Query().Get("unique") == "1" || strings.EqualFold(r.URL.Query().Get("unique"), "true")
	var (
		entry wiki.FileEntry
		err   error
	)
	if unique {
		entry, err = a.Wiki.WriteUniqueFile(r.Context(), relPath, r.Body, r.Header.Get("Content-Type"))
	} else {
		entry, err = a.Wiki.WriteFile(r.Context(), relPath, r.Body, r.Header.Get("Content-Type"))
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = w.Write([]byte(`{"error":{"code":"payload_too_large","message":"File exceeds configured maximum size"}}`))
			return
		}
		write(w, nil, wikiErr(err))
		return
	}
	write(w, model.Object{"file": entry}, nil)
}

func (a *API) wikiDeleteFile(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	relPath := r.URL.Query().Get("path")
	if err := a.Wiki.Delete(r.Context(), relPath); err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	write(w, model.Object{"status": "deleted", "path": relPath}, nil)
}

func (a *API) wikiMkdir(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decode(w, r, &body); err != nil {
		write(w, nil, err)
		return
	}
	if err := a.Wiki.CreateDir(r.Context(), body.Path); err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	clean, _ := wiki.SafeRelPath(body.Path)
	write(w, model.Object{"status": "created", "path": clean}, nil)
}

func (a *API) wikiRename(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := decode(w, r, &body); err != nil {
		write(w, nil, err)
		return
	}
	if err := a.Wiki.Rename(r.Context(), body.From, body.To); err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	cleanTo, _ := wiki.SafeRelPath(body.To)
	write(w, model.Object{"status": "renamed", "path": cleanTo}, nil)
}

func (a *API) wikiSnapshots(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	res, err := a.Wiki.Snapshots(r.Context(), relPath, limit)
	if err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	write(w, res, nil)
}

func (a *API) wikiRestore(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var body struct {
		Path string `json:"path"`
		At   string `json:"at"`
	}
	if err := decode(w, r, &body); err != nil {
		write(w, nil, err)
		return
	}
	entry, err := a.Wiki.RestoreFile(r.Context(), body.Path, body.At)
	if err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	write(w, model.Object{"file": entry}, nil)
}

func (a *API) wikiSnapshotZip(w http.ResponseWriter, r *http.Request) {
	at := strings.TrimSpace(r.URL.Query().Get("at"))
	name := "wiki-live.zip"
	if at != "" {
		safeAt := strings.NewReplacer(":", "-", "/", "-", " ", "_").Replace(at)
		if len(safeAt) > 24 {
			safeAt = safeAt[:24]
		}
		name = "wiki-" + safeAt + ".zip"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_ = a.Wiki.WriteSnapshotZip(r.Context(), at, w)
}

func (a *API) wikiGetConfig(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	write(w, model.Object{"directory": a.Wiki.RootDir()}, nil)
}

func (a *API) wikiPutConfig(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var body struct {
		Directory string `json:"directory"`
	}
	if err := decode(w, r, &body); err != nil {
		write(w, nil, err)
		return
	}
	dir, err := a.Wiki.SetRootDir(r.Context(), body.Directory)
	if err != nil {
		write(w, nil, wikiErr(err))
		return
	}
	write(w, model.Object{"directory": dir}, nil)
}
