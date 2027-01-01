package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/open-source-life/open-source-life/internal/model"
)

type Export struct {
	ID          string       `json:"id"`
	State       string       `json:"status"`
	CreatedAt   string       `json:"created_at"`
	Manifest    model.Object `json:"manifest"`
	DownloadURL string       `json:"download_url"`
}

// IsOwnerOnly reports whether this export contains private node state (full node bundle)
// and must never be listed or downloaded by anonymous visitors.
func (e Export) IsOwnerOnly() bool {
	if e.Manifest == nil {
		return false
	}
	v, _ := e.Manifest["owner_only"].(bool)
	return v
}

// CreateExport creates a checksum-verified full-node bundle ZIP synchronously.
func (a *App) CreateExport(ctx context.Context, _ model.Object) (Export, error) {
	if !a.exportMu.TryLock() {
		return Export{}, fault("busy", "An export is running")
	}
	defer a.exportMu.Unlock()
	if a.NodeExport == nil {
		return Export{}, fault("unavailable", "Full node export is unavailable")
	}
	id := ID()
	created := Now()
	out := Export{ID: id, State: "ready", CreatedAt: created, DownloadURL: "/api/v1/exports/" + id + "/download"}
	dir := filepath.Join(a.Store.Dir, "exports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return out, err
	}
	path := filepath.Join(dir, id+".zip")
	manifest, err := a.NodeExport(ctx, id, created, path)
	if err != nil {
		return out, err
	}
	if manifest == nil {
		manifest = model.Object{}
	}
	manifest["owner_only"] = true
	out.Manifest = manifest
	_, err = a.Store.DB.ExecContext(ctx, "INSERT INTO exports VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET state=excluded.state,json=excluded.json,private_path=excluded.private_path", id, "ready", JSON(out), path)
	return out, err
}

func (a *App) Exports(ctx context.Context, owner bool) (model.List[Export], error) {
	out := model.List[Export]{Items: []Export{}}
	q := "SELECT json FROM exports ORDER BY rowid DESC LIMIT 50"
	if !owner {
		q = "SELECT json FROM exports WHERE state='ready' ORDER BY rowid DESC LIMIT 50"
	}
	rows, err := a.Store.Read().QueryContext(ctx, q)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var e Export
		if err = rows.Scan(&raw); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(raw), &e); err != nil {
			return out, err
		}
		if !owner && e.IsOwnerOnly() {
			continue
		}
		out.Items = append(out.Items, e)
	}
	return out, rows.Err()
}

func (a *App) Export(ctx context.Context, id string) (Export, string, error) {
	var raw, path string
	var e Export
	err := a.Store.Read().QueryRowContext(ctx, "SELECT json,coalesce(private_path,'') FROM exports WHERE id=?", id).Scan(&raw, &path)
	if err != nil {
		return e, "", fault("not_found", "Export unavailable")
	}
	err = json.Unmarshal([]byte(raw), &e)
	return e, path, err
}
