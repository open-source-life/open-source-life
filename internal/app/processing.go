package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"

	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
)

func (a *App) ProcessingSettings(ctx context.Context, id string) processing.Settings {
	var raw string
	value := struct {
		Value processing.Settings `json:"value"`
	}{Value: processing.Settings{DailyLimit: 12}}
	if a.Store.DB.QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", "processing:"+id).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &value)
	}
	return value.Value
}

func (a *App) ConfigureProcessing(ctx context.Context, id string, settings processing.Settings) error {
	if settings.DailyLimit < 0 || settings.DailyLimit > 10000 {
		return fault("invalid_request", "Invalid daily allowance")
	}
	var raw string
	var old struct {
		Revision string `json:"revision"`
	}
	a.Store.DB.QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", "processing:"+id).Scan(&raw)
	json.Unmarshal([]byte(raw), &old)
	payload := model.Object{}
	json.Unmarshal([]byte(JSON(settings)), &payload)
	result, err := a.Apply(ctx, model.Operation{ID: ID(), DeviceID: a.Meta(ctx, "device_id"), Kind: "preferences.update", ItemID: "processing:" + id, BaseRevision: old.Revision, SchemaVersion: 1, EditedAt: Now(), Payload: payload})
	if err == nil && result.Status == "conflict" {
		return fault("conflict", "Worker settings changed; reload before saving")
	}
	return err
}

func (a *App) PublishProcessingResult(ctx context.Context, artifact processing.Artifact) error {
	var n int
	if err := a.Store.DB.QueryRowContext(ctx, "SELECT count(*) FROM processing_results WHERE id=?", artifact.ID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	payload := model.Object{}
	if err := json.Unmarshal([]byte(JSON(artifact)), &payload); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(artifact.ID))
	_, err := a.Apply(ctx, model.Operation{ID: "processing-" + hex.EncodeToString(sum[:]), DeviceID: a.Meta(ctx, "device_id"), Kind: "processing.result", ItemID: artifact.ID, SchemaVersion: 1, EditedAt: Now(), Payload: payload})
	return err
}

func (a *App) processingResult(ctx context.Context, tx *sql.Tx, op model.Operation, r model.OperationResult) (model.OperationResult, error) {
	var artifact processing.Artifact
	if err := json.Unmarshal([]byte(JSON(op.Payload)), &artifact); err != nil {
		return r, err
	}
	if artifact.ID == "" || artifact.Processor == "" || artifact.Fingerprint == "" || !json.Valid(artifact.Value) || artifact.ID != op.ItemID {
		return r, fault("invalid_request", "Invalid processing result")
	}
	var prior string
	err := tx.QueryRowContext(ctx, "SELECT json FROM processing_results WHERE id=?", artifact.ID).Scan(&prior)
	if err == nil {
		if prior != JSON(artifact) {
			return r, fault("conflict", "Processing result identity already exists")
		}
		r.Revision = artifact.ID
		return r, nil
	}
	if err != sql.ErrNoRows {
		return r, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO processing_results VALUES(?,?,?,?)", artifact.ID, artifact.Processor, artifact.Fingerprint, JSON(artifact)); err != nil {
		return r, err
	}
	r.Revision = artifact.ID
	err = saveEvent(ctx, tx, model.Event{ID: op.ID, ItemID: op.ItemID, Revision: artifact.ID, Kind: op.Kind, OperationID: op.ID, Snapshot: json.RawMessage(JSON(artifact))})
	return r, err
}

// Reusable results are addressed by the verified bytes, independent of host paths.
func (a *App) CachedProcessingTranscript(ctx context.Context, mediaID, digest string) (model.Object, error) {
	if digest == "" {
		a.Store.DB.QueryRowContext(ctx, "SELECT json_extract(json,'$.sha256') FROM media WHERE id=?", mediaID).Scan(&digest)
	}
	var raw string
	if err := a.Store.DB.QueryRowContext(ctx, "SELECT json_extract(json,'$.value') FROM processing_results WHERE id=?", "transcript:"+digest).Scan(&raw); err != nil {
		return nil, err
	}
	var value model.Object
	err := json.Unmarshal([]byte(raw), &value)
	if err != nil {
		return nil, err
	}
	var summary string
	if a.Store.DB.QueryRowContext(ctx, "SELECT json_extract(json,'$.value.text') FROM processing_results WHERE id=?", "transcript-summary:"+digest).Scan(&summary) == nil {
		value["summary"] = summary
	}
	return value, nil
}
