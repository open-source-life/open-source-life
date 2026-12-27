package httpapi

import (
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
)

const maxBundleImportBytes int64 = 4 << 30 // 4 GiB streaming cap

func (a *API) createExport(w http.ResponseWriter, r *http.Request) {
	var selection model.Object
	if err := decode(w, r, &selection); err != nil {
		write(w, nil, err)
		return
	}
	v, e := a.App.CreateExport(r.Context(), selection)
	write(w, v, e)
}
func (a *API) importExport(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	if a.ImportBundle == nil {
		write(w, nil, &model.Error{Code: "unavailable", Message: "Bundle import is unavailable"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBundleImportBytes)

	var src io.Reader = r.Body
	if ct := r.Header.Get("Content-Type"); strings.HasPrefix(strings.ToLower(ct), "multipart/form-data") {
		mr, err := r.MultipartReader()
		if err != nil {
			write(w, nil, &model.Error{Code: "invalid_request", Message: "Invalid multipart upload: " + err.Error()})
			return
		}
		found := false
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				write(w, nil, &model.Error{Code: "invalid_request", Message: "Invalid multipart upload: " + err.Error()})
				return
			}
			if part.FormName() == "file" {
				src = part
				found = true
				break
			}
			part.Close()
		}
		if !found {
			write(w, nil, &model.Error{Code: "invalid_request", Message: "Missing file field in multipart upload"})
			return
		}
	}

	tmp, err := os.CreateTemp("", "osl-upload-bundle-*.zip")
	if err != nil {
		write(w, nil, err)
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	n, copyErr := io.Copy(tmp, src)
	closeErr := tmp.Close()
	if copyErr != nil {
		write(w, nil, &model.Error{Code: "invalid_request", Message: "Failed reading bundle upload: " + copyErr.Error()})
		return
	}
	if closeErr != nil {
		write(w, nil, closeErr)
		return
	}
	if n == 0 {
		write(w, nil, &model.Error{Code: "invalid_request", Message: "Empty bundle upload"})
		return
	}

	res, err := a.ImportBundle(r.Context(), tmpPath)
	if err != nil {
		write(w, nil, &model.Error{Code: "invalid_bundle", Message: err.Error()})
		return
	}
	write(w, res, nil)
}
func (a *API) exports(w http.ResponseWriter, r *http.Request) {
	v, e := a.App.Exports(r.Context(), a.Auth.IsOwner(r))
	write(w, v, e)
}
func (a *API) visibleExport(r *http.Request) (app.Export, string, error) {
	v, path, err := a.App.Export(r.Context(), r.PathValue("id"))
	if err == nil && (v.State != "ready" || v.IsOwnerOnly()) && !a.Auth.IsOwner(r) {
		return app.Export{}, "", &model.Error{Code: "not_found", Message: "Export unavailable"}
	}
	return v, path, err
}
func (a *API) export(w http.ResponseWriter, r *http.Request) {
	v, _, e := a.visibleExport(r)
	write(w, v, e)
}
func (a *API) downloadExport(w http.ResponseWriter, r *http.Request) {
	v, path, e := a.visibleExport(r)
	if e != nil {
		write(w, nil, e)
		return
	}
	if v.State != "ready" {
		write(w, nil, &model.Error{Code: "not_ready", Message: "Export is still being prepared"})
		return
	}
	f, e := os.Open(path)
	if e != nil {
		write(w, nil, e)
		return
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil {
		write(w, nil, e)
		return
	}
	filename := "open-source-life-" + v.ID + ".zip"
	if v.IsOwnerOnly() {
		w.Header().Set("Cache-Control", "no-store")
		filename = "open-source-life-node-" + v.ID + ".zip"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	http.ServeContent(w, r, s.Name(), s.ModTime(), f)
}
