package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/open-source-life/open-source-life/contracts"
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
		if d.Revision == "" {
			d.Revision = contracts.DefinitionRevision(d)
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO definitions(stream_id,revision,json) VALUES(?,?,?)", d.ID, d.Revision, JSON(d)); err != nil {
			a.mu.Unlock()
			return err
		}
		var currentHLC string
		_ = tx.QueryRowContext(ctx, "SELECT hlc FROM definition_heads WHERE stream_id=?", d.ID).Scan(&currentHLC)
		if currentHLC == "" || op.HLC >= currentHLC {
			if _, err := tx.ExecContext(ctx, "INSERT INTO definition_heads(stream_id,revision,hlc) VALUES(?,?,?) ON CONFLICT(stream_id) DO UPDATE SET revision=excluded.revision,hlc=CASE WHEN excluded.hlc!='' THEN excluded.hlc ELSE definition_heads.hlc END", d.ID, d.Revision, op.HLC); err != nil {
				a.mu.Unlock()
				return err
			}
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

	case mesh.KindAlertPut:
		var ping DevicePing
		if err := json.Unmarshal(op.Payload, &ping); err != nil {
			a.mu.Unlock()
			return err
		}
		if ping.ID == "" {
			ping.ID = op.EntityID
		}
		ping.Active = false
		var currentHLC string
		_ = tx.QueryRowContext(ctx, "SELECT hlc FROM device_pings WHERE id=?", ping.ID).Scan(&currentHLC)
		if currentHLC == "" || op.HLC >= currentHLC {
			raw := JSON(ping)
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO device_pings(id, hlc, status, created_at, updated_at, expires_at, json)
				 VALUES(?, ?, ?, ?, ?, ?, ?)
				 ON CONFLICT(id) DO UPDATE SET
				   hlc=excluded.hlc, status=excluded.status, updated_at=excluded.updated_at,
				   expires_at=excluded.expires_at, json=excluded.json`,
				ping.ID, op.HLC, ping.Status, ping.CreatedAt, ping.UpdatedAt, ping.ExpiresAt, raw,
			); err != nil {
				a.mu.Unlock()
				return err
			}
			_ = saveEvent(ctx, tx, model.Event{
				ID:        op.ID,
				ItemID:    ping.ID,
				Revision:  op.HLC,
				Kind:      "device.ping",
				EventTime: ping.UpdatedAt,
				Snapshot:  json.RawMessage(raw),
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

// PublishUnpublished emits mesh ops for locally authored items, definitions,
// and preferences belonging to scopes that were created while sync was excluded.
func (a *App) PublishUnpublished(ctx context.Context, scopes []string) (int, error) {
	if a == nil || a.Mesh == nil || len(scopes) == 0 {
		return 0, nil
	}
	a.mu.Lock()
	var ops []mesh.LocalOp
	for _, scope := range scopes {
		switch scope {
		case "", mesh.ScopeWiki, mesh.ScopeCollectors:
			continue
		case mesh.ScopePreferences:
			rows, err := a.Store.DB.QueryContext(ctx,
				`SELECT key, hlc, json FROM preferences
				 WHERE hlc != '' AND NOT EXISTS (
					SELECT 1 FROM mesh_ops WHERE kind = ? AND entity_id = preferences.key AND hlc = preferences.hlc
				 ) ORDER BY hlc ASC`,
				mesh.KindPrefPut,
			)
			if err != nil {
				a.mu.Unlock()
				return 0, err
			}
			for rows.Next() {
				var key, hlc, raw string
				if err := rows.Scan(&key, &hlc, &raw); err != nil {
					rows.Close()
					a.mu.Unlock()
					return 0, err
				}
				ops = append(ops, mesh.LocalOp{
					HLC:      hlc,
					Kind:     mesh.KindPrefPut,
					EntityID: key,
					Payload:  json.RawMessage(raw),
				})
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				a.mu.Unlock()
				return 0, err
			}
		default:
			rows, err := a.Store.DB.QueryContext(ctx,
				`SELECT id, hlc, json FROM items
				 WHERE stream_id = ? AND hlc != '' AND NOT EXISTS (
					SELECT 1 FROM mesh_ops WHERE kind = ? AND entity_id = items.id AND hlc = items.hlc
				 ) ORDER BY hlc ASC`,
				scope, mesh.KindItemPut,
			)
			if err != nil {
				a.mu.Unlock()
				return 0, err
			}
			for rows.Next() {
				var id, hlc, raw string
				if err := rows.Scan(&id, &hlc, &raw); err != nil {
					rows.Close()
					a.mu.Unlock()
					return 0, err
				}
				var item model.Item
				if json.Unmarshal([]byte(raw), &item) != nil {
					continue
				}
				ops = append(ops, mesh.LocalOp{
					HLC:      hlc,
					Kind:     mesh.KindItemPut,
					EntityID: id,
					Payload:  item,
				})
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				a.mu.Unlock()
				return 0, err
			}

			var defHLC, defRaw string
			err = a.Store.DB.QueryRowContext(ctx,
				`SELECT h.hlc, d.json FROM definition_heads h
				 JOIN definitions d ON d.stream_id = h.stream_id AND d.revision = h.revision
				 WHERE h.stream_id = ? AND h.hlc != '' AND NOT EXISTS (
					SELECT 1 FROM mesh_ops WHERE kind = ? AND entity_id = h.stream_id AND hlc = h.hlc
				 )`,
				scope, mesh.KindDefinitionPut,
			).Scan(&defHLC, &defRaw)
			if err == nil {
				var def model.Definition
				if json.Unmarshal([]byte(defRaw), &def) == nil {
					ops = append(ops, mesh.LocalOp{
						HLC:      defHLC,
						Kind:     mesh.KindDefinitionPut,
						EntityID: scope,
						Payload:  def,
					})
				}
			}
		}
	}
	a.mu.Unlock()
	if len(ops) == 0 {
		return 0, nil
	}
	return a.Mesh.RecordLocalBatch(ctx, ops)
}
