package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
)

func (a *App) nextHLC() string {
	if a.Mesh != nil {
		return a.Mesh.NextHLC()
	}
	return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") + "-0000-local"
}

func (a *App) commitEdit(ctx context.Context, edit func(*sql.Tx) ([]mesh.LocalOp, error)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Mesh != nil {
		_, err := a.Mesh.CommitLocal(ctx, edit)
		return err
	}
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = edit(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ApplyMeshOp deterministically merges a signed operation received from a peer node.
// Every immutable revision is preserved; head state converges via total HLC ordering.
func (a *App) ApplyMeshOp(ctx context.Context, op mesh.Op) error {
	a.mu.Lock()
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		a.mu.Unlock()
		return err
	}
	defer tx.Rollback()

	switch op.Kind {
	case mesh.KindItemPut:
		var item model.Item
		if err := json.Unmarshal(op.Payload, &item); err != nil {
			a.mu.Unlock()
			return err
		}
		item.SyncStatus = "synced"
		raw := JSON(item)
		// Always preserve immutable revision history even on concurrent edits.
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO revisions(item_id,revision,json) VALUES(?,?,?)", item.ID, item.Revision, raw); err != nil {
			a.mu.Unlock()
			return err
		}
		var currentHLC string
		_ = tx.QueryRowContext(ctx, "SELECT hlc FROM items WHERE id=?", item.ID).Scan(&currentHLC)
		if currentHLC == "" || op.HLC >= currentHLC {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO items(id,stream_id,revision,hlc,json,updated_at,deleted) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET stream_id=excluded.stream_id,revision=excluded.revision,hlc=excluded.hlc,json=excluded.json,updated_at=excluded.updated_at,deleted=excluded.deleted",
				item.ID, item.StreamID, item.Revision, op.HLC, raw, item.UpdatedAt, item.Deleted,
			); err != nil {
				a.mu.Unlock()
				return err
			}
			if err := indexItem(ctx, tx, item); err != nil {
				a.mu.Unlock()
				return err
			}
		}
		now := Now()
		kind := "item.update"
		if item.Deleted {
			kind = "item.delete"
		}
		if err := saveEvent(ctx, tx, model.Event{
			ID:          op.ID,
			ItemID:      item.ID,
			StreamID:    item.StreamID,
			Revision:    item.Revision,
			Kind:        kind,
			EventTime:   item.UpdatedAt,
			AcceptedAt:  &now,
			OperationID: op.ID,
			Snapshot:    json.RawMessage(raw),
		}); err != nil {
			a.mu.Unlock()
			return err
		}

	case mesh.KindDefinitionPut:
		var d model.Definition
		if err := json.Unmarshal(op.Payload, &d); err != nil {
			a.mu.Unlock()
			return err
		}
		var currentHLC string
		_ = tx.QueryRowContext(ctx, "SELECT hlc FROM definition_heads WHERE stream_id=?", d.ID).Scan(&currentHLC)
		promote := currentHLC == "" || op.HLC >= currentHLC
		if _, err := storeDefinitionTx(ctx, tx, d, promote, op.HLC); err != nil {
			a.mu.Unlock()
			return err
		}

	case mesh.KindPrefPut:
		var currentHLC string
		_ = tx.QueryRowContext(ctx, "SELECT hlc FROM preferences WHERE key=?", op.EntityID).Scan(&currentHLC)
		if currentHLC == "" || op.HLC >= currentHLC {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO preferences(key,hlc,json) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET hlc=excluded.hlc,json=excluded.json",
				op.EntityID, op.HLC, string(op.Payload),
			); err != nil {
				a.mu.Unlock()
				return err
			}
			_ = saveEvent(ctx, tx, model.Event{
				ID:        op.ID,
				ItemID:    op.EntityID,
				Revision:  op.ID,
				Kind:      "preferences.update",
				EventTime: Now(),
				Snapshot:  op.Payload,
			})
		}
	}

	// A crash after commit must not replay side effects for a completed projection.
	if _, err := tx.ExecContext(ctx, "UPDATE mesh_ops SET pending=0 WHERE id=? AND pending=1", op.ID); err != nil {
		a.mu.Unlock()
		return err
	}
	if err := tx.Commit(); err != nil {
		a.mu.Unlock()
		return err
	}
	a.mu.Unlock()
	a.Notify()
	return nil
}
