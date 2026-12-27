package processing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/open-source-life/open-source-life/internal/model"
	"log"
	"regexp"
	"time"
)

// Source configuration is private operational state, independent of Timeline definitions.
type Source struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Source     string `json:"source"`
	Kind       string `json:"kind"`
	Schema     string `json:"schema"`
	Interval   int    `json:"interval"`
	MaxAge     int    `json:"max_age"`
	Enabled    bool   `json:"enabled"`
	Username   string `json:"username,omitempty"`
	CheckedAt  string `json:"checked_at,omitempty"`
	ChangedAt  string `json:"changed_at,omitempty"`
	ReceivedAt string `json:"received_at,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Freshness  string `json:"freshness,omitempty"`
}
type Sources struct {
	DB            *sql.DB
	Process       *Process
	CollectorsDir string
}

var sourceID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,79}$`)

func sourceError(code, message string) error { return &model.Error{Code: code, Message: message} }
func (s *Sources) Register(ctx context.Context, source Source) error {
	if !sourceID.MatchString(source.ID) || source.Name == "" || source.Source == "" || len(source.Name) > 200 || len(source.Source) > 200 {
		return sourceError("invalid_request", "Source needs a stable lowercase ID, name, and source label")
	}
	if source.Schema != "osl.raw.v2" {
		return sourceError("invalid_request", "Unsupported ingestion schema")
	}
	if source.Kind != "agent" && source.Kind != "collector" && source.Kind != "external" {
		return sourceError("invalid_request", "Unknown source mode")
	}
	if source.Interval < 15 || source.Interval > 3600 || source.MaxAge != 3600 {
		return sourceError("invalid_request", "Interval must be 15–3600 seconds and freshness deadline 3600 seconds")
	}
	source.CheckedAt, source.ChangedAt, source.ReceivedAt, source.Detail, source.Freshness = "", "", "", "", ""
	raw, _ := json.Marshal(source)
	_, err := s.DB.ExecContext(ctx, "INSERT INTO collector_sources(id,config) VALUES(?,?) ON CONFLICT(id) DO NOTHING", source.ID, string(raw))
	return err
}

const sourceQuery = "SELECT config,checked_at,changed_at,received_at,detail FROM collector_sources"

func scanSource(row interface{ Scan(...any) error }, now time.Time) (Source, error) {
	var source Source
	var raw string
	err := row.Scan(&raw, &source.CheckedAt, &source.ChangedAt, &source.ReceivedAt, &source.Detail)
	if err == sql.ErrNoRows {
		return source, sourceError("not_found", "Source unavailable")
	}
	if err != nil {
		return source, err
	}
	if err = json.Unmarshal([]byte(raw), &source); err != nil {
		return source, err
	}
	source.Freshness = source.Health(now)
	return source, nil
}
func (s *Sources) Get(ctx context.Context, id string) (Source, error) {
	return scanSource(s.DB.QueryRowContext(ctx, sourceQuery+" WHERE id=?", id), time.Now())
}
func (s Source) Health(now time.Time) string {
	if !s.Enabled {
		return "paused"
	}
	checked, err := time.Parse(time.RFC3339Nano, s.CheckedAt)
	if err != nil {
		return "awaiting-data"
	}
	if now.Sub(checked) > time.Duration(s.MaxAge)*time.Second {
		return "overdue"
	}
	return "fresh"
}
func (s *Sources) List(ctx context.Context) ([]Source, error) {
	rows, err := s.DB.QueryContext(ctx, sourceQuery+" ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now()
	result := []Source{}
	for rows.Next() {
		source, err := scanSource(rows, now)
		if err != nil {
			return nil, err
		}
		result = append(result, source)
	}
	return result, rows.Err()
}
func (s *Sources) Configure(ctx context.Context, id string, interval *int, enabled *bool) (Source, error) {
	source, err := s.Get(ctx, id)
	if err != nil {
		return source, err
	}
	if interval != nil {
		if *interval < 15 || *interval > 3600 {
			return source, sourceError("invalid_request", "Interval must be 15–3600 seconds")
		}
		source.Interval = *interval
	}
	if enabled != nil {
		source.Enabled = *enabled
	}
	source.CheckedAt = ""
	source.ChangedAt = ""
	source.ReceivedAt = ""
	source.Detail = ""
	source.Freshness = ""
	raw, _ := json.Marshal(source)
	_, err = s.DB.ExecContext(ctx, "UPDATE collector_sources SET config=? WHERE id=?", string(raw), id)
	if err != nil {
		return source, err
	}
	return s.Get(ctx, id)
}
func (s *Sources) Complete(ctx context.Context, id string, result Result) error {
	if result.CheckedAt == "" && result.Changed == 0 {
		return nil
	}
	if result.CheckedAt != "" {
		checked, err := time.Parse(time.RFC3339Nano, result.CheckedAt)
		if err != nil {
			return err
		}
		result.CheckedAt = checked.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	_, err := s.DB.ExecContext(ctx, `UPDATE collector_sources SET checked_at=CASE WHEN checked_at<? THEN ? ELSE checked_at END,changed_at=CASE WHEN ?>0 THEN ? ELSE changed_at END,received_at=?,detail=? WHERE id=?`, result.CheckedAt, result.CheckedAt, result.Changed, now, now, result.Detail, id)
	return err
}

type Batch struct {
	BatchID   string          `json:"batch_id"`
	CheckedAt string          `json:"checked_at"`
	Complete  bool            `json:"complete"`
	Payload   json.RawMessage `json:"payload"`
}

func (s *Sources) Ingest(ctx context.Context, id, agent string, batch Batch) (json.RawMessage, error) {
	source, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !source.Enabled {
		return nil, sourceError("conflict", "Source is paused")
	}
	if source.Kind == "external" {
		return nil, sourceError("source_owned", "External source is read-only")
	}
	if batch.BatchID == "" || len(batch.BatchID) > 128 {
		return nil, sourceError("invalid_request", "A batch_id of at most 128 characters is required")
	}
	checked, err := time.Parse(time.RFC3339Nano, batch.CheckedAt)
	if err != nil || checked.After(time.Now().Add(time.Minute)) {
		return nil, sourceError("invalid_request", "checked_at must be a source check time, not a future timestamp")
	}
	batch.CheckedAt = checked.UTC().Format(time.RFC3339Nano)
	work, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	result, err := s.Process.Call(work, "ingest", nil, map[string]any{"source": source, "agent": agent, "batch": batch})
	if err != nil {
		return nil, err
	}
	if result.Status == "error" {
		code := result.ErrorCode
		if code == "" {
			code = "invalid_request"
		}
		return nil, sourceError(code, result.Detail)
	}
	if err = s.Complete(ctx, id, result); err != nil {
		return nil, err
	}
	return result.Receipt, nil
}
func (s *Sources) collectorsDir() string {
	if s.CollectorsDir != "" {
		return s.CollectorsDir
	}
	if s.Process != nil {
		if s.Process.CollectorsDir != "" {
			return s.Process.CollectorsDir
		}
		return CollectorDir(s.Process.DataDir)
	}
	return CollectorDir("")
}

func (s *Sources) Sync(ctx context.Context, configs []CollectorConfig) error {
	existing, err := s.List(ctx)
	if err != nil {
		return err
	}
	byID := make(map[string]Source, len(existing))
	for _, src := range existing {
		byID[src.ID] = src
	}
	managed := map[string]bool{}
	for _, c := range configs {
		if !c.IsMonitored() {
			if _, err := s.DB.ExecContext(ctx, "DELETE FROM collector_sources WHERE id=?", c.ID); err != nil {
				return err
			}
			continue
		}
		v := Source{
			ID:       c.ID,
			Name:     c.Name,
			Source:   c.Source,
			Kind:     c.SourceKind(),
			Schema:   c.Schema,
			Interval: c.Interval,
			MaxAge:   3600,
			Enabled:  c.IsEnabled(),
			Username: c.Username,
		}
		if err := s.Register(ctx, v); err != nil {
			var modelErr *model.Error
			if errors.As(err, &modelErr) {
				log.Printf("skipping collector source %s: %s", v.ID, modelErr.Message)
				continue
			}
			return fmt.Errorf("source %s: %w", v.ID, err)
		}
		if cur, ok := byID[v.ID]; ok && (cur.Name != v.Name || cur.Source != v.Source || cur.Kind != v.Kind || cur.Schema != v.Schema || cur.Username != v.Username) {
			updated := Source{
				ID:       v.ID,
				Name:     v.Name,
				Source:   v.Source,
				Kind:     v.Kind,
				Schema:   v.Schema,
				Interval: cur.Interval,
				MaxAge:   v.MaxAge,
				Enabled:  cur.Enabled,
				Username: v.Username,
			}
			if updated.Interval < 15 || updated.Interval > 3600 {
				updated.Interval = v.Interval
			}
			raw, _ := json.Marshal(updated)
			if _, err := s.DB.ExecContext(ctx, "UPDATE collector_sources SET config=? WHERE id=?", string(raw), v.ID); err != nil {
				return err
			}
		}
		managed[v.ID] = true
	}
	for _, source := range existing {
		if source.Kind == "agent" {
			continue
		}
		if !managed[source.ID] {
			if _, err := s.DB.ExecContext(ctx, "DELETE FROM collector_sources WHERE id=?", source.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Sources) Seed(ctx context.Context) error {
	configs, err := LoadCollectors(s.collectorsDir())
	if err != nil {
		return err
	}
	return s.Sync(ctx, configs)
}
