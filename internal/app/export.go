package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/model"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Export struct {
	ID          string       `json:"id"`
	State       string       `json:"status"`
	CreatedAt   string       `json:"created_at"`
	Manifest    model.Object `json:"manifest"`
	DownloadURL string       `json:"download_url"`
}

// IsOwnerOnly reports whether this export contains private node state (e.g. a full node bundle)
// and must never be listed or downloaded by anonymous visitors.
func (e Export) IsOwnerOnly() bool {
	if e.Manifest == nil {
		return false
	}
	v, _ := e.Manifest["owner_only"].(bool)
	return v
}

// Export freezes the owned store in one read transaction and only exposes a finished zip.
// A source adapter may add a separate captured checkpoint; it must never claim global simultaneity.
func (a *App) CreateExport(ctx context.Context, selection model.Object) (Export, error) {
	if !a.exportMu.TryLock() {
		return Export{}, fault("busy", "An export is running")
	}
	defer a.exportMu.Unlock()
	id := ID()
	created := Now()
	out := Export{ID: id, State: "ready", CreatedAt: created, DownloadURL: "/api/v1/exports/" + id + "/download"}
	dir := filepath.Join(a.Store.Dir, "exports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return out, err
	}
	if stringValue(selection, "kind") == "node" {
		if a.NodeExport == nil {
			return out, fault("unavailable", "Full node export is unavailable")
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
	tmp, err := os.CreateTemp(dir, ".export-*.zip")
	if err != nil {
		return out, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	defer tmp.Close()
	z := zip.NewWriter(tmp)
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	checks := model.Object{}
	counts := model.Object{}
	writeFile := func(name string, body []byte) error {
		entry, err := z.Create(name)
		if err != nil {
			return err
		}
		if _, err = entry.Write(body); err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		checks[name] = hex.EncodeToString(sum[:])
		return nil
	}
	var seq int64
	tx.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM events").Scan(&seq)
	for _, table := range []string{"items", "revisions", "events", "definitions"} {
		if include, ok := selection["include_history"].(bool); ok && !include && slices.Contains([]string{"revisions", "events"}, table) {
			continue
		}
		where, args := exportFilter(table, selection)
		rows, err := tx.QueryContext(ctx, "SELECT json FROM "+table+where, args...)
		if err != nil {
			return out, err
		}
		var body strings.Builder
		count := 0
		for rows.Next() {
			var raw string
			if err = rows.Scan(&raw); err != nil {
				rows.Close()
				return out, err
			}
			if body.Len() > 64<<20 {
				rows.Close()
				return out, fault("export_too_large", "Select a smaller export (64 MiB per dataset limit)")
			}
			body.WriteString(raw)
			body.WriteByte('\n')
			count++
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		if err = writeFile(table+".jsonl", []byte(body.String())); err != nil {
			return out, err
		}
		counts[table] = count
	}
	itemWhere, itemArgs := exportFilter("items", selection)
	rows, err := tx.QueryContext(ctx, "SELECT json FROM items"+itemWhere+" ORDER BY id", itemArgs...)
	if err != nil {
		return out, err
	}
	var csvBody strings.Builder
	csvOut := csv.NewWriter(&csvBody)
	csvOut.Write([]string{"id", "stream_id", "revision", "title", "updated_at", "deleted"})
	for rows.Next() {
		var raw string
		rows.Scan(&raw)
		var item model.Item
		json.Unmarshal([]byte(raw), &item)
		updated := item.UpdatedAt
		if updated == "" {
			updated = "\\N"
		}
		csvOut.Write([]string{item.ID, item.StreamID, item.Revision, stringValue(item.Fields, "title"), updated, fmt.Sprint(item.Deleted)})

	}
	rows.Close()
	csvOut.Flush()
	if err = csvOut.Error(); err != nil {
		return out, err
	}
	if err = writeFile("items.csv", []byte(csvBody.String())); err != nil {
		return out, err
	}
	schemas, err := contracts.Schemas()
	if err != nil {
		return out, err
	}
	for name, raw := range schemas {
		if err = writeFile("schemas/"+name+".json", raw); err != nil {
			return out, err
		}
	}
	dictionary := `UTF-8. JSONL is authoritative; one JSON object per row. items=current items including tombstones; revisions=immutable item versions; events=immutable change events; definitions=all interpretation versions. CSV IDs/timestamps/text are STRING, deleted is BOOLEAN. Empty CSV title is empty text; absent fields in JSONL are missing, never zero. Timestamps are UTC RFC3339 with preserved precision. archive.jsonl uses an explicit grain (record or revision) and data containing the original envelope. No credentials or operations are included. External archive coverage is declared in the manifest, not implied by owned-store completeness.`
	if err = writeFile("dictionary.txt", []byte(dictionary)); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	external := model.Object{"included": false}
	if a.SourceExport != nil {
		entry, err := z.Create("archive.jsonl")
		if err != nil {
			return out, err
		}
		hash := sha256.New()
		stream := io.MultiWriter(entry, hash)
		external, err = a.SourceExport(ctx, selection, grainWriter{stream, "record"}, grainWriter{stream, "revision"})
		if err != nil {
			return out, err
		}
		checks["archive.jsonl"] = hex.EncodeToString(hash.Sum(nil))
	}

	out.Manifest = model.Object{"export_id": id, "created_at": created, "release": model.Version, "schema_version": 1, "selection": selection, "source_checkpoints": []model.Object{{"source_id": "owned", "sequence": fmt.Sprint(seq)}}, "row_counts": counts, "files": checks, "pending_local_changes": 0, "coverage": model.Object{"owned_store_complete": true, "external_archive_included": a.SourceExport != nil, "external": external, "media_included": false}, "time_encoding": "UTC RFC3339; source precision retained", "csv_missing_value": "\\N", "csv_types": model.Object{"id": "VARCHAR", "stream_id": "VARCHAR", "revision": "VARCHAR", "title": "VARCHAR", "updated_at": "VARCHAR", "deleted": "BOOLEAN"}, "units": "See exact immutable stream definitions", "missingness": "Missing/null differs from zero and false"}
	manifest, _ := json.MarshalIndent(out.Manifest, "", "  ")
	entry, err := z.Create("manifest.json")
	if err != nil {
		return out, err
	}
	if _, err = entry.Write(manifest); err != nil {
		return out, err
	}
	if err = z.Close(); err != nil {
		return out, err
	}
	if err = tmp.Sync(); err != nil {
		return out, err
	}
	if err = tmp.Close(); err != nil {
		return out, err
	}
	path := filepath.Join(dir, id+".zip")
	if err = os.Rename(tmpPath, path); err != nil {
		return out, err
	}
	_, err = a.Store.DB.ExecContext(ctx, "INSERT INTO exports VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET state=excluded.state,json=excluded.json,private_path=excluded.private_path", id, "ready", JSON(out), path)
	return out, err
}
func (a *App) Exports(ctx context.Context, owner bool) (model.List[Export], error) {
	out := model.List[Export]{Items: []Export{}}
	q := "SELECT json FROM exports ORDER BY rowid DESC LIMIT 50"
	if !owner {
		q = "SELECT json FROM exports WHERE state='ready' ORDER BY rowid DESC LIMIT 50"
	}
	rows, err := a.Store.DB.QueryContext(ctx, q)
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
	err := a.Store.DB.QueryRowContext(ctx, "SELECT json,coalesce(private_path,'') FROM exports WHERE id=?", id).Scan(&raw, &path)
	if err != nil {
		return e, "", fault("not_found", "Export unavailable")
	}
	err = json.Unmarshal([]byte(raw), &e)
	return e, path, err
}

type grainWriter struct {
	Writer io.Writer
	Grain  string
}

func (w grainWriter) Write(p []byte) (int, error) {
	line := bytes.TrimSpace(p)
	if len(line) == 0 {
		return len(p), nil
	}
	wrapped := append([]byte(`{"grain":"`+w.Grain+`","data":`), line...)
	wrapped = append(wrapped, []byte("}\n")...)
	if _, err := w.Writer.Write(wrapped); err != nil {
		return 0, err
	}
	return len(p), nil
}

func exportFilter(table string, selection model.Object) (string, []any) {
	where := " WHERE 1=1"
	if table == "events" {
		where += " AND kind NOT IN ('draft.save','preferences.update','source.changed')"
	}
	args := []any{}
	streams := []string{}
	if v, ok := selection["streams"]; ok {
		json.Unmarshal([]byte(JSON(v)), &streams)
	}
	streamExpr := "json_extract(json,'$.stream_id')"
	timeExpr := "json_extract(json,'$.updated_at')"
	switch table {
	case "definitions":
		streamExpr = "stream_id"
	case "events":
		timeExpr = "event_time"
	}
	if len(streams) > 0 {
		marks := []string{}
		for _, s := range streams {
			marks = append(marks, "?")
			args = append(args, s)
		}
		where += " AND " + streamExpr + " IN (" + strings.Join(marks, ",") + ")"
	}
	if table != "definitions" {
		for _, bound := range []struct{ key, operator string }{{"start", ">="}, {"end", "<"}} {
			if v, ok := selection[bound.key].(string); ok && v != "" {
				where += " AND " + timeExpr + bound.operator + "?"
				args = append(args, v)
			}
		}
		if selection["scope"] == "undated" {
			where += " AND (" + timeExpr + " IS NULL OR " + timeExpr + "='')"
		}
		if selection["scope"] == "dated" {
			where += " AND " + timeExpr + " IS NOT NULL AND " + timeExpr + "!=''"
		}
	}
	return where, args
}
