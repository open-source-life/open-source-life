package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
)

const (
	DevicePingStatusRinging      = "ringing"
	DevicePingStatusAcknowledged = "acknowledged"
	DevicePingStatusDismissed    = "dismissed"
	DevicePingStatusCancelled    = "cancelled"

	DevicePingModeRing = "ring"
	DevicePingModePing = "ping"

	DevicePingSoundAlarm        = "alarm"
	DevicePingSoundRingtone     = "ringtone"
	DevicePingSoundNotification = "notification"
)

// DevicePing represents a cluster-private real-time alert/call sent to the owner's
// devices (especially Android phones/tablets) with loud sound and vibration.
type DevicePing struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Message         string   `json:"message,omitempty"`
	Options         []string `json:"options,omitempty"`
	SelectedOption  string   `json:"selected_option,omitempty"`
	Caller          string   `json:"caller,omitempty"`
	Mode            string   `json:"mode"`
	Sound           string   `json:"sound"`
	Loud            bool     `json:"loud"`
	DurationSeconds int      `json:"duration_seconds"`
	TargetDevices   []string `json:"target_devices,omitempty"`
	ActionPath      string   `json:"action_path,omitempty"`
	TimerID         string   `json:"timer_id,omitempty"`
	Status          string   `json:"status"`
	Active          bool     `json:"active"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
	ExpiresAt       string   `json:"expires_at"`
	HandledBy       string   `json:"handled_by,omitempty"`
	HandledAt       string   `json:"handled_at,omitempty"`
	Note            string   `json:"note,omitempty"`
	OriginNodeID    string   `json:"origin_node_id,omitempty"`
	OriginNodeName  string   `json:"origin_node_name,omitempty"`
}

// CreateDevicePingInput configures a new device call/ping.
type CreateDevicePingInput struct {
	ID              string   `json:"id,omitempty"`
	Title           string   `json:"title,omitempty"`
	Message         string   `json:"message"`
	Options         []string `json:"options"`
	Caller          string   `json:"caller,omitempty"`
	Mode            string   `json:"mode,omitempty"`
	Sound           string   `json:"sound,omitempty"`
	Loud            *bool    `json:"loud,omitempty"`
	DurationSeconds int      `json:"duration_seconds,omitempty"`
	TTLSeconds      int      `json:"-"`
	TargetDevices   []string `json:"target_devices,omitempty"`
	ActionPath      string   `json:"action_path,omitempty"`
	TimerID         string   `json:"timer_id,omitempty"`
}

func (p DevicePing) IsActiveAt(now time.Time) bool {
	if p.Status != DevicePingStatusRinging {
		return false
	}
	if p.ExpiresAt == "" {
		return true
	}
	exp, err := time.Parse(time.RFC3339Nano, p.ExpiresAt)
	if err != nil {
		return false
	}
	return now.Before(exp)
}

func normalizeTargetDevices(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || len(trimmed) > 120 {
			continue
		}
		key := strings.ToLower(trimmed)
		if !seen[key] {
			seen[key] = true
			out = append(out, trimmed)
		}
		if len(out) >= 20 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizePingOptions(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if len([]rune(trimmed)) > 60 {
			trimmed = string([]rune(trimmed)[:60])
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, trimmed)
	}
	if len(out) < 2 || len(out) > 6 {
		return nil, fault("invalid_request", "options must contain between 2 and 6 distinct answer choices")
	}
	return out, nil
}

func derivePingTitle(message string) string {
	line := strings.TrimSpace(strings.Split(message, "\n")[0])
	runes := []rune(line)
	if len(runes) > 80 {
		return string(runes[:79]) + "…"
	}
	return line
}

func sanitizePingActionPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 200 || !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") || strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", fault("invalid_request", "action_path must be a relative path starting with '/'")
	}
	return trimmed, nil
}

func (a *App) CreateDevicePing(ctx context.Context, in CreateDevicePingInput, now time.Time) (DevicePing, error) {
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()

	message := strings.TrimSpace(in.Message)
	title := strings.TrimSpace(in.Title)
	if message == "" && title != "" {
		message = title
	}
	if message == "" {
		return DevicePing{}, fault("invalid_request", "message is required")
	}
	if len([]rune(message)) > 500 {
		message = string([]rune(message)[:500])
	}
	if title == "" {
		title = derivePingTitle(message)
	}
	if len([]rune(title)) > 120 {
		title = string([]rune(title)[:120])
	}
	options, err := normalizePingOptions(in.Options)
	if err != nil {
		return DevicePing{}, err
	}
	caller := strings.TrimSpace(in.Caller)
	if caller == "" {
		caller = "AI Agent"
	}
	if len([]rune(caller)) > 80 {
		caller = string([]rune(caller)[:80])
	}

	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	switch mode {
	case "", DevicePingModeRing:
		mode = DevicePingModeRing
	case DevicePingModePing:
	default:
		return DevicePing{}, fault("invalid_request", "mode must be 'ring' or 'ping'")
	}

	sound := strings.ToLower(strings.TrimSpace(in.Sound))
	switch sound {
	case "", DevicePingSoundAlarm:
		sound = DevicePingSoundAlarm
	case DevicePingSoundRingtone, DevicePingSoundNotification:
	default:
		return DevicePing{}, fault("invalid_request", "sound must be 'alarm', 'ringtone', or 'notification'")
	}

	loud := true
	if in.Loud != nil {
		loud = *in.Loud
	}

	duration := in.DurationSeconds
	if duration <= 0 {
		if mode == DevicePingModePing {
			duration = 30
		} else {
			duration = 120
		}
	}
	if mode == DevicePingModePing {
		if duration < 3 {
			duration = 3
		}
		if duration > 60 {
			duration = 60
		}
	} else {
		if duration < 5 {
			duration = 5
		}
		if duration > 300 {
			duration = 300
		}
	}

	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = "ping_" + ID()
	} else if len(id) > 120 || strings.ContainsAny(id, "/\\ \t\r\n") {
		return DevicePing{}, fault("invalid_request", "invalid ping id")
	}

	actionPath, err := sanitizePingActionPath(in.ActionPath)
	if err != nil {
		return DevicePing{}, err
	}
	timerID := strings.TrimSpace(in.TimerID)
	if len(timerID) > 120 {
		timerID = timerID[:120]
	}

	ttlSeconds := in.TTLSeconds
	if ttlSeconds > 0 {
		if ttlSeconds < 5 {
			ttlSeconds = 5
		}
		if ttlSeconds > 900 {
			ttlSeconds = 900
		}
	} else {
		ttlSeconds = duration + 120
		if ttlSeconds < 300 {
			ttlSeconds = 300
		}
		if ttlSeconds > 900 {
			ttlSeconds = 900
		}
	}

	created := nowUTC.Format(time.RFC3339Nano)
	expires := nowUTC.Add(time.Duration(ttlSeconds) * time.Second).Format(time.RFC3339Nano)

	originNodeID := a.Meta(ctx, "node_id")
	originNodeName := a.Meta(ctx, "node_name")
	if a.Mesh != nil {
		if name := a.Mesh.NodeName(); name != "" {
			originNodeName = name
		}
	}

	ping := DevicePing{
		ID:              id,
		Title:           title,
		Message:         message,
		Options:         options,
		Caller:          caller,
		Mode:            mode,
		Sound:           sound,
		Loud:            loud,
		DurationSeconds: duration,
		TargetDevices:   normalizeTargetDevices(in.TargetDevices),
		ActionPath:      actionPath,
		TimerID:         timerID,
		Status:          DevicePingStatusRinging,
		Active:          true,
		CreatedAt:       created,
		UpdatedAt:       created,
		ExpiresAt:       expires,
		OriginNodeID:    originNodeID,
		OriginNodeName:  originNodeName,
	}

	err = a.commitEdit(ctx, func(tx *sql.Tx) ([]mesh.LocalOp, error) {
		hlc := a.nextHLC()
		stored := ping
		stored.Active = false // Computed dynamically on read.
		raw := JSON(stored)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO device_pings(id, hlc, status, created_at, updated_at, expires_at, json)
			 VALUES(?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET
			   hlc=excluded.hlc, status=excluded.status, updated_at=excluded.updated_at,
			   expires_at=excluded.expires_at, json=excluded.json`,
			ping.ID, hlc, ping.Status, ping.CreatedAt, ping.UpdatedAt, ping.ExpiresAt, raw,
		); err != nil {
			return nil, err
		}
		if err := saveEvent(ctx, tx, model.Event{
			ID:        "ping:" + ping.ID + ":" + hlc,
			ItemID:    ping.ID,
			Revision:  hlc,
			Kind:      "device.ping",
			EventTime: ping.UpdatedAt,
			Snapshot:  json.RawMessage(raw),
		}); err != nil {
			return nil, err
		}
		return []mesh.LocalOp{{
			HLC:      hlc,
			Kind:     mesh.KindAlertPut,
			EntityID: ping.ID,
			Payload:  stored,
		}}, nil
	})
	if err != nil {
		return DevicePing{}, err
	}
	a.Notify()
	ping.Active = ping.IsActiveAt(nowUTC)
	return ping, nil
}

func (a *App) UpdateDevicePingStatus(ctx context.Context, id, status, handledBy, selectedOption, note string, now time.Time) (DevicePing, error) {
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	id = strings.TrimSpace(id)
	if id == "" {
		return DevicePing{}, fault("invalid_request", "ping id is required")
	}
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case DevicePingStatusAcknowledged, DevicePingStatusDismissed, DevicePingStatusCancelled:
	default:
		return DevicePing{}, fault("invalid_request", "status must be 'acknowledged', 'dismissed', or 'cancelled'")
	}
	handledBy = strings.TrimSpace(handledBy)
	if len([]rune(handledBy)) > 120 {
		handledBy = string([]rune(handledBy)[:120])
	}
	selectedOption = strings.TrimSpace(selectedOption)
	if len([]rune(selectedOption)) > 120 {
		selectedOption = string([]rune(selectedOption)[:120])
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 300 {
		note = string([]rune(note)[:300])
	}

	var updated DevicePing
	err := a.commitEdit(ctx, func(tx *sql.Tx) ([]mesh.LocalOp, error) {
		var raw string
		err := tx.QueryRowContext(ctx, "SELECT json FROM device_pings WHERE id=?", id).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fault("not_found", "Device ping not found")
		}
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &updated); err != nil {
			return nil, err
		}
		ts := nowUTC.Format(time.RFC3339Nano)
		updated.Status = status
		updated.UpdatedAt = ts
		updated.HandledAt = ts
		if handledBy != "" {
			updated.HandledBy = handledBy
		}
		if selectedOption != "" {
			updated.SelectedOption = selectedOption
		}
		if note != "" {
			updated.Note = note
		}
		updated.Active = false
		hlc := a.nextHLC()
		nextRaw := JSON(updated)
		if _, err := tx.ExecContext(ctx,
			"UPDATE device_pings SET hlc=?, status=?, updated_at=?, json=? WHERE id=?",
			hlc, updated.Status, updated.UpdatedAt, nextRaw, updated.ID,
		); err != nil {
			return nil, err
		}
		if err := saveEvent(ctx, tx, model.Event{
			ID:        "ping:" + updated.ID + ":" + hlc,
			ItemID:    updated.ID,
			Revision:  hlc,
			Kind:      "device.ping",
			EventTime: updated.UpdatedAt,
			Snapshot:  json.RawMessage(nextRaw),
		}); err != nil {
			return nil, err
		}
		return []mesh.LocalOp{{
			HLC:      hlc,
			Kind:     mesh.KindAlertPut,
			EntityID: updated.ID,
			Payload:  updated,
		}}, nil
	})
	if err != nil {
		return DevicePing{}, err
	}
	a.Notify()
	if updated.TimerID != "" && status == DevicePingStatusAcknowledged && strings.EqualFold(selectedOption, IntervalTimerStopOption) {
		_ = a.StopIntervalTimer(ctx, updated.TimerID, nowUTC)
	}
	updated.Active = updated.IsActiveAt(nowUTC)
	return updated, nil
}

func (a *App) GetDevicePing(ctx context.Context, id string, now time.Time) (DevicePing, error) {
	if now.IsZero() {
		now = time.Now()
	}
	var raw string
	err := a.Store.Read().QueryRowContext(ctx, "SELECT json FROM device_pings WHERE id=?", strings.TrimSpace(id)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DevicePing{}, fault("not_found", "Device ping not found")
	}
	if err != nil {
		return DevicePing{}, err
	}
	var ping DevicePing
	if err := json.Unmarshal([]byte(raw), &ping); err != nil {
		return DevicePing{}, err
	}
	ping.Active = ping.IsActiveAt(now.UTC())
	return ping, nil
}

func (a *App) ListDevicePings(ctx context.Context, activeOnly bool, limit int, now time.Time) ([]DevicePing, error) {
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	query := "SELECT json FROM device_pings ORDER BY updated_at DESC, id DESC LIMIT ?"
	args := []any{limit}
	if activeOnly {
		query = "SELECT json FROM device_pings WHERE status=? ORDER BY updated_at DESC, id DESC LIMIT ?"
		args = []any{DevicePingStatusRinging, limit}
	}
	rows, err := a.Store.Read().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DevicePing, 0)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var ping DevicePing
		if err := json.Unmarshal([]byte(raw), &ping); err != nil {
			continue
		}
		ping.Active = ping.IsActiveAt(nowUTC)
		if activeOnly && !ping.Active {
			continue
		}
		out = append(out, ping)
	}
	return out, rows.Err()
}
