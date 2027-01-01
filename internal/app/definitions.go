package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/model"
)

type definitionReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func lookupDefinition(ctx context.Context, q definitionReader, id string, version int, revision string) (model.Definition, error) {
	var d model.Definition
	var raw string
	var err error
	switch {
	case revision != "":
		err = q.QueryRowContext(ctx, "SELECT json FROM definitions WHERE stream_id=? AND revision=?", id, revision).Scan(&raw)
	case version > 0:
		err = q.QueryRowContext(ctx, "SELECT json FROM definitions WHERE stream_id=? AND json_extract(json,'$.definition_version')=? LIMIT 1", id, version).Scan(&raw)
	default:
		err = q.QueryRowContext(ctx, "SELECT d.json FROM definition_heads h JOIN definitions d ON d.stream_id=h.stream_id AND d.revision=h.revision WHERE h.stream_id=?", id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return d, fault("unknown_definition", "Exact stream definition is unavailable")
	}
	if err != nil {
		return d, err
	}
	err = json.Unmarshal([]byte(raw), &d)
	return d, err
}

func (a *App) Definition(ctx context.Context, id string, version int, revision string) (model.Definition, error) {
	return lookupDefinition(ctx, a.Store.Read(), id, version, revision)
}

func storeDefinitionTx(ctx context.Context, tx *sql.Tx, d model.Definition, current bool, hlc ...string) (model.Definition, error) {
	calculated := contracts.DefinitionRevision(d)
	if d.Revision != "" && d.Revision != calculated {
		return d, fault("definition_hash_mismatch", "Definition content does not match its immutable revision")
	}
	d.Revision = calculated
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO definitions(stream_id,revision,json) VALUES(?,?,?)", d.ID, d.Revision, JSON(d)); err != nil {
		return d, err
	}
	if current {
		h := ""
		if len(hlc) > 0 {
			h = hlc[0]
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO definition_heads(stream_id,revision,hlc) VALUES(?,?,?) ON CONFLICT(stream_id) DO UPDATE SET revision=excluded.revision,hlc=CASE WHEN excluded.hlc!='' THEN excluded.hlc ELSE definition_heads.hlc END", d.ID, d.Revision, h); err != nil {
			return d, err
		}
	}
	return d, nil
}

// StoreDefinition registers an ingestion/bundled definition without moving a
// newer authored head backwards.
func (a *App) StoreDefinition(ctx context.Context, d model.Definition) error {
	if err := contracts.ValidateDefinition(d); err != nil {
		return err
	}
	calculated := contracts.DefinitionRevision(d)
	if d.Revision != "" && d.Revision != calculated {
		return fault("definition_hash_mismatch", "Definition content does not match its immutable revision")
	}
	// Fast read-only check avoids opening unnecessary write transactions at boot
	// when the imported/bundled definition revision is already registered.
	if old, err := lookupDefinition(ctx, a.Store.Read(), d.ID, 0, ""); err == nil && old.Revision == calculated {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, e := lookupDefinition(ctx, tx, d.ID, 0, "")
	if e == nil && old.Revision == calculated {
		return nil
	}
	current := e != nil || d.DefinitionVersion > old.DefinitionVersion
	if d.Origin == "imported" && old.Origin == "imported" && d.DefinitionVersion == old.DefinitionVersion {
		current = true
	}
	if _, err = storeDefinitionTx(ctx, tx, d, current); err != nil {
		return err
	}
	return tx.Commit()
}
