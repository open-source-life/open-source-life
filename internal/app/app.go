package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/embeddings"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

type App struct {
	Store        *storage.Store
	Mode         string
	Mesh         *mesh.Node
	Embeddings   *embeddings.Engine
	public       atomic.Bool
	mu           sync.Mutex
	exportMu     sync.Mutex
	notifyMu     sync.Mutex
	watchers     map[chan struct{}]struct{}
	closedOnce   sync.Once
	closed       chan struct{}
	SourceExport func(context.Context, model.Object, io.Writer, io.Writer) (model.Object, error)
	NodeExport   func(ctx context.Context, id, created, outputPath string) (model.Object, error)
}

func ID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func Now() string                  { return time.Now().UTC().Format(time.RFC3339Nano) }
func JSON(v any) string            { b, _ := json.Marshal(v); return string(b) }
func fault(code, msg string) error { return &model.Error{Code: code, Message: msg} }

func New(ctx context.Context, s *storage.Store, mode string) (*App, error) {
	if mode == "" {
		mode = "local"
	}
	a := &App{Store: s, Mode: mode}
	defs, err := contracts.Defaults()
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	placeholders := make([]string, 0, len(defs))
	defaultIDs := make([]any, 0, len(defs))
	for _, d := range defs {
		var existingRev string
		err = tx.QueryRowContext(ctx, "SELECT revision FROM definition_heads WHERE stream_id=?", d.ID).Scan(&existingRev)
		isNew := errors.Is(err, sql.ErrNoRows)
		if _, err = storeDefinitionTx(ctx, tx, d, isNew); err != nil {
			return nil, err
		}
		placeholders = append(placeholders, "?")
		defaultIDs = append(defaultIDs, d.ID)
	}
	if len(defaultIDs) > 0 {
		pruneQuery := "DELETE FROM definition_heads WHERE hlc='' AND stream_id NOT IN (" + strings.Join(placeholders, ",") + ") AND EXISTS (SELECT 1 FROM definitions d WHERE d.stream_id=definition_heads.stream_id AND d.revision=definition_heads.revision AND json_extract(d.json,'$.origin')='authored')"
		if _, err = tx.ExecContext(ctx, pruneQuery, defaultIDs...); err != nil {
			return nil, err
		}
	}
	for _, key := range []string{"device_id", "node_id"} {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO meta VALUES(?,?)", key, ID()); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	switch a.Meta(ctx, "node_public") {
	case "true":
		a.public.Store(true)
	case "false":
		a.public.Store(false)
	default:
		a.public.Store(mode == "local")
	}
	return a, nil
}

// IsPublic reports whether this node allows anonymous read-only access.
// Each node owns this setting locally; it is never synchronized across mesh peers.
func (a *App) IsPublic() bool {
	return a.public.Load()
}

// SetPublic updates and persists this node's local visibility setting.
func (a *App) SetPublic(ctx context.Context, public bool) error {
	val := "false"
	if public {
		val = "true"
	}
	if err := a.SetMeta(ctx, "node_public", val); err != nil {
		return err
	}
	a.public.Store(public)
	a.Notify()
	return nil
}

func (a *App) Meta(ctx context.Context, key string) string {
	var s string
	a.Store.DB.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", key).Scan(&s)
	return s
}

func (a *App) SetMeta(ctx context.Context, key, value string) error {
	_, err := a.Store.DB.ExecContext(ctx, "INSERT OR REPLACE INTO meta VALUES(?,?)", key, value)
	return err
}

func (a *App) Generation(ctx context.Context) string {
	var seq int64
	a.Store.DB.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM events").Scan(&seq)
	return strconv.FormatInt(seq, 10)
}

// Archive invalidations do not change authored pages; their cursor is bound separately.
func (a *App) ReadGeneration(ctx context.Context) string {
	var seq int64
	a.Store.DB.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM events WHERE kind!='source.changed'").Scan(&seq)
	return strconv.FormatInt(seq, 10)
}

func (a *App) Registry(ctx context.Context) (model.Registry, error) {
	rows, err := a.Store.DB.QueryContext(ctx, "SELECT d.json FROM definition_heads h JOIN definitions d ON d.stream_id=h.stream_id AND d.revision=h.revision ORDER BY h.stream_id")
	if err != nil {
		return model.Registry{}, err
	}
	defer rows.Close()
	out := model.Registry{Streams: []model.Definition{}}
	for rows.Next() {
		var raw string
		var d model.Definition
		if err = rows.Scan(&raw); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(raw), &d); err != nil {
			return out, err
		}
		out.Streams = append(out.Streams, d)
	}
	sum := sha256.Sum256([]byte(JSON(out.Streams)))
	out.RegistryVersion = hex.EncodeToString(sum[:8])
	return out, rows.Err()
}

func getItem(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id, rev string) (model.Item, error) {
	var i model.Item
	var raw string
	var err error
	if rev == "" {
		err = q.QueryRowContext(ctx, "SELECT json FROM items WHERE id=?", id).Scan(&raw)
	} else {
		err = q.QueryRowContext(ctx, "SELECT json FROM revisions WHERE item_id=? AND revision=?", id, rev).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return i, fault("not_found", "Requested item or historical revision is unavailable")
	}
	if err != nil {
		return i, err
	}
	err = json.Unmarshal([]byte(raw), &i)
	return i, err
}

func (a *App) Item(ctx context.Context, id, rev string) (model.Item, error) {
	return getItem(ctx, a.Store.DB, id, rev)
}

func (a *App) Apply(ctx context.Context, op model.Operation) (model.OperationResult, error) {
	result := model.OperationResult{OperationID: op.ID, Status: "rejected"}
	if op.ID == "" || op.DeviceID == "" || op.ItemID == "" || len(op.ID) > 200 || len(op.ItemID) > 300 {
		return result, fault("invalid_operation", "Operation, device and item IDs are required")
	}
	if op.SchemaVersion != 1 {
		return result, fault("unsupported_schema", "This runtime supports operation schema 1")
	}
	if _, err := time.Parse(time.RFC3339Nano, op.EditedAt); err != nil {
		return result, fault("invalid_time", "edited_at must be RFC3339 with timezone")
	}
	raw := JSON(op)
	sum := sha256.Sum256([]byte(raw))
	hash := hex.EncodeToString(sum[:])
	changed := false
	err := a.commitEdit(ctx, func(tx *sql.Tx) ([]mesh.LocalOp, error) {
		var oldHash, oldResult string
		err := tx.QueryRowContext(ctx, "SELECT hash,result FROM operations WHERE id=?", op.ID).Scan(&oldHash, &oldResult)
		if err == nil {
			if oldHash != hash {
				return nil, fault("operation_reused", "Operation ID already used with different content")
			}
			err = json.Unmarshal([]byte(oldResult), &result)
			return nil, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		for _, dep := range op.Dependencies {
			var state string
			if err := tx.QueryRowContext(ctx, "SELECT state FROM operations WHERE id=?", dep).Scan(&state); err != nil || state != "accepted" {
				return nil, fault("dependency_pending", "Required operation has not been accepted")
			}
		}
		result.Status = "accepted"
		hlc := a.nextHLC()
		var meshEvent *mesh.LocalOp
		result, meshEvent, err = a.execute(ctx, tx, op, result, hlc)
		if err != nil {
			return nil, err
		}
		if err = storeOperation(ctx, tx, op, result); err != nil {
			return nil, err
		}
		changed = true
		if meshEvent != nil {
			return []mesh.LocalOp{*meshEvent}, nil
		}
		return nil, nil
	})
	if err == nil && changed {
		a.Notify()
	}
	return result, err
}

func (a *App) execute(ctx context.Context, tx *sql.Tx, op model.Operation, r model.OperationResult, hlc string) (model.OperationResult, *mesh.LocalOp, error) {
	switch op.Kind {
	case "processing.result":
		res, err := a.processingResult(ctx, tx, op, r)
		return res, nil, err
	case "definition.update":
		return a.updateDefinition(ctx, tx, op, r, hlc)
	case "preferences.update", "draft.save":
		return a.settings(ctx, tx, op, r, hlc)
	case "item.create", "item.update", "item.delete", "status.change":
	default:
		return r, nil, fault("unsupported_operation", "Unknown operation kind")
	}
	current, err := getItem(ctx, tx, op.ItemID, "")
	exists := err == nil
	if err != nil {
		var e *model.Error
		if !errors.As(err, &e) || e.Code != "not_found" {
			return r, nil, err
		}
	}
	if (exists && op.BaseRevision != current.Revision) || (!exists && op.BaseRevision != "") || (op.Kind == "item.create" && exists) {
		return r, nil, fault("conflict", "Item was modified; reload the latest revision before editing")
	}
	if op.Kind != "item.create" && !exists {
		return r, nil, fault("not_found", "Item does not exist")
	}
	if current.SourceOwned {
		return r, nil, fault("source_owned", "Imported content is owned by its source")
	}
	var item model.Item
	if exists {
		if err = json.Unmarshal([]byte(JSON(current)), &item); err != nil {
			return r, nil, err
		}
	}
	if !exists {
		item = model.Item{
			ID:                 op.ItemID,
			StreamID:           stringValue(op.Payload, "stream_id"),
			DefinitionVersion:  intValue(op.Payload, "definition_version"),
			DefinitionRevision: stringValue(op.Payload, "definition_revision"),
			Fields:             model.Object{},
			CreatedAt:          Now(),
		}
	}
	d, err := lookupDefinition(ctx, tx, item.StreamID, item.DefinitionVersion, item.DefinitionRevision)
	if err != nil {
		return r, nil, err
	}
	if d.Origin != "authored" {
		return r, nil, fault("source_owned", "This stream is not authored")
	}
	item.DefinitionVersion = d.DefinitionVersion
	item.DefinitionRevision = d.Revision
	if current.Deleted {
		return r, nil, fault("deleted", "Item has been deleted")
	}
	for _, key := range []string{"protected", "source_owned", "stream_id", "definition_version", "definition_revision"} {
		if _, ok := op.Payload[key]; ok && exists {
			if key != "stream_id" || stringValue(op.Payload, key) != current.StreamID {
				return r, nil, fault("protected_field", "Identity and protection metadata cannot be edited")
			}
		}
	}
	if op.Kind == "item.delete" {
		if confirmed, ok := op.Payload["confirmed"].(bool); !ok || !confirmed {
			return r, nil, fault("review_required", "Confirm deletion after reviewing the current revision")
		}
		item.Deleted = true
	} else {
		if err = mergeDocument(&item, op.Payload); err != nil {
			return r, nil, err
		}
		if status, ok := op.Payload["status"]; ok {
			field := ""
			for _, behavior := range d.Behaviors {
				if behavior.Kind == "status" {
					field = behavior.Field
				}
			}
			if field == "" {
				return r, nil, fault("unsupported_operation", "Definition does not support status changes")
			}
			item.Fields[field] = status
		}
		if err = validateItem(d, current, item, exists); err != nil {
			return r, nil, err
		}
	}
	item.Revision = op.ID
	parsedEdited, _ := time.Parse(time.RFC3339Nano, op.EditedAt)
	item.UpdatedAt = parsedEdited.UTC().Format(time.RFC3339Nano)
	item.SyncStatus = "synced"
	if err = saveItem(ctx, tx, item, hlc); err != nil {
		return r, nil, err
	}
	now := Now()
	event := model.Event{
		ID:           op.ID,
		ItemID:       item.ID,
		StreamID:     item.StreamID,
		Revision:     item.Revision,
		Kind:         op.Kind,
		EventTime:    item.UpdatedAt,
		OriginalTime: op.EditedAt,
		AcceptedAt:   &now,
		OperationID:  op.ID,
		Snapshot:     json.RawMessage(JSON(item)),
	}
	r.AcceptedAt = now
	if err = saveEvent(ctx, tx, event); err != nil {
		return r, nil, err
	}
	r.Item = &item
	r.Revision = item.Revision
	return r, &mesh.LocalOp{HLC: hlc, Kind: mesh.KindItemPut, EntityID: item.ID, Payload: item}, nil
}

func saveItem(ctx context.Context, tx *sql.Tx, item model.Item, hlc string) error {
	raw := JSON(item)
	_, err := tx.ExecContext(ctx,
		"INSERT INTO items(id,stream_id,revision,hlc,json,updated_at,deleted) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,hlc=excluded.hlc,json=excluded.json,updated_at=excluded.updated_at,deleted=excluded.deleted",
		item.ID, item.StreamID, item.Revision, hlc, raw, item.UpdatedAt, item.Deleted,
	)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO revisions(item_id,revision,json) VALUES(?,?,?)", item.ID, item.Revision, raw); err != nil {
		return err
	}
	return indexItem(ctx, tx, item)
}

func indexItem(ctx context.Context, tx *sql.Tx, item model.Item) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM search WHERE id=?", item.ID); err != nil {
		return err
	}
	if item.Deleted {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO search VALUES(?,?,?)", item.ID, item.StreamID, JSON(item.Fields)+"\n"+item.Body)
	return err
}

func saveEvent(ctx context.Context, tx *sql.Tx, e model.Event) error {
	if parsed, err := time.Parse(time.RFC3339Nano, e.EventTime); err == nil {
		canonical := parsed.UTC().Format(time.RFC3339Nano)
		if e.OriginalTime == "" && canonical != e.EventTime {
			e.OriginalTime = e.EventTime
		}
		e.EventTime = canonical
	}
	_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO events(id,item_id,revision,event_time,kind,json) VALUES(?,?,?,?,?,?)", e.ID, e.ItemID, e.Revision, e.EventTime, e.Kind, JSON(e))
	return err
}

func stringValue(o model.Object, key string) string { v, _ := o[key].(string); return v }
func intValue(o model.Object, key string) int {
	switch n := o[key].(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func (a *App) settings(ctx context.Context, tx *sql.Tx, op model.Operation, r model.OperationResult, hlc string) (model.OperationResult, *mesh.LocalOp, error) {
	table := "preferences"
	if op.Kind == "draft.save" {
		table = "drafts"
	}
	var raw string
	keyCol := map[string]string{"preferences": "key", "drafts": "id"}[table]
	err := tx.QueryRowContext(ctx, "SELECT json FROM "+table+" WHERE "+keyCol+"=?", op.ItemID).Scan(&raw)
	old := model.Object{}
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &old); err != nil {
			return r, nil, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return r, nil, err
	}
	if op.Kind == "draft.save" && stringValue(old, "revision") != op.BaseRevision {
		return r, nil, fault("conflict", "Draft revision changed")
	}
	p := model.Object{"revision": op.ID, "value": op.Payload}
	if op.Kind == "draft.save" {
		p = model.Object{}
		for k, v := range op.Payload {
			p[k] = v
		}
		p["id"] = op.ItemID
		p["revision"] = op.ID
		parsed, _ := time.Parse(time.RFC3339Nano, op.EditedAt)
		p["updated_at"] = parsed.UTC().Format(time.RFC3339Nano)
		for k, def := range map[string]any{"item_id": op.ItemID, "base_revision": "", "body": "", "fields": model.Object{}} {
			if _, ok := p[k]; !ok {
				p[k] = def
			}
		}
		_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO drafts(id,json) VALUES(?,?)", op.ItemID, JSON(p))
	} else {
		_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO preferences(key,hlc,json) VALUES(?,?,?)", op.ItemID, hlc, JSON(p))
	}
	r.Revision = op.ID
	if err == nil {
		err = saveEvent(ctx, tx, model.Event{ID: op.ID, ItemID: op.ItemID, Revision: op.ID, Kind: op.Kind, EventTime: op.EditedAt, OperationID: op.ID, Snapshot: json.RawMessage(JSON(p))})
	}
	var meshEvent *mesh.LocalOp
	if err == nil && op.Kind == "preferences.update" {
		meshEvent = &mesh.LocalOp{HLC: hlc, Kind: mesh.KindPrefPut, EntityID: op.ItemID, Payload: p}
	}
	return r, meshEvent, err
}

func (a *App) updateDefinition(ctx context.Context, tx *sql.Tx, op model.Operation, r model.OperationResult, hlc string) (model.OperationResult, *mesh.LocalOp, error) {
	var d model.Definition
	if err := json.Unmarshal([]byte(JSON(op.Payload)), &d); err != nil {
		return r, nil, err
	}
	if d.ID != op.ItemID {
		return r, nil, fault("invalid_definition", "Definition identity mismatch")
	}
	d.Revision = ""
	if err := contracts.ValidateDefinition(d); err != nil {
		return r, nil, err
	}
	old, err := lookupDefinition(ctx, tx, d.ID, 0, "")
	if err == nil {
		if op.BaseRevision != old.Revision || d.DefinitionVersion != old.DefinitionVersion+1 {
			return r, nil, fault("conflict", "Definition changed; reload the latest revision")
		}
		if d.Origin != old.Origin {
			return r, nil, fault("protected_field", "Definition ownership cannot change")
		}
	} else if d.DefinitionVersion != 1 || op.BaseRevision != "" {
		return r, nil, fault("conflict", "Definition does not exist")
	}
	d, err = storeDefinitionTx(ctx, tx, d, true, hlc)
	if err != nil {
		return r, nil, err
	}
	r.Definition = &d
	r.Revision = d.Revision
	err = saveEvent(ctx, tx, model.Event{ID: op.ID, ItemID: d.ID, Revision: d.Revision, Kind: op.Kind, EventTime: op.EditedAt, OperationID: op.ID, Snapshot: json.RawMessage(JSON(d))})
	return r, &mesh.LocalOp{HLC: hlc, Kind: mesh.KindDefinitionPut, EntityID: d.ID, Payload: d}, err
}

func (a *App) SyncStatus(ctx context.Context) model.SyncStatus {
	s := model.SyncStatus{
		State:  "standalone",
		NodeID: a.Meta(ctx, "node_id"),
	}
	_ = a.Store.DB.QueryRowContext(ctx, "SELECT count(*) FROM mesh_ops").Scan(&s.OpCount)
	var lastSeen sql.NullString
	_ = a.Store.DB.QueryRowContext(ctx, `
		SELECT count(*),
		       coalesce(sum(CASE WHEN status='connected' THEN 1 ELSE 0 END), 0),
		       nullif(max(last_seen), '')
		FROM mesh_peers`).Scan(&s.Peers, &s.ConnectedPeers, &lastSeen)
	if lastSeen.Valid {
		s.LastSyncedAt = &lastSeen.String
	}
	switch {
	case s.Peers == 0:
		s.State = "standalone"
	case s.ConnectedPeers == s.Peers:
		s.State = "synced"
	case s.ConnectedPeers > 0:
		s.State = "syncing"
	default:
		s.State = "offline"
	}
	return s
}

func storeOperation(ctx context.Context, tx *sql.Tx, op model.Operation, result model.OperationResult) error {
	raw := JSON(op)
	sum := sha256.Sum256([]byte(raw))
	_, err := tx.ExecContext(ctx, "INSERT INTO operations(id,hash,json,result,state) VALUES(?,?,?,?,?)", op.ID, hex.EncodeToString(sum[:]), raw, JSON(result), result.Status)
	return err
}
