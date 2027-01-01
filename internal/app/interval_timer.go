package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
)

const (
	IntervalTimerPrefKey    = "interval_timer"
	IntervalTimerSkipOption = "Skip"
	IntervalTimerStopOption = "Stop timer"

	IntervalActionAudio = "audio"
	IntervalActionVideo = "video"
	IntervalActionNote  = "note"
	IntervalActionMood  = "mood"

	MinIntervalMinutes = 1
	MaxIntervalMinutes = 1440
)

var intervalActionOrder = []string{
	IntervalActionAudio,
	IntervalActionVideo,
	IntervalActionNote,
	IntervalActionMood,
}

// Capture order runs modal/recording steps before opening the note editor last.
var intervalCaptureOrder = []string{
	IntervalActionAudio,
	IntervalActionVideo,
	IntervalActionMood,
	IntervalActionNote,
}

// IntervalTimer is an owner-only, mesh-synced infinite interval timer that calls
// the user's devices every N minutes using the universal DevicePing system.
type IntervalTimer struct {
	ID              string   `json:"id,omitempty"`
	Enabled         bool     `json:"enabled"`
	IntervalMinutes int      `json:"interval_minutes"`
	Actions         []string `json:"actions"`
	StartedAt       string   `json:"started_at,omitempty"`
}

func NormalizeIntervalActions(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	present := make(map[string]bool, len(in))
	for _, raw := range in {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case IntervalActionAudio:
			present[IntervalActionAudio] = true
		case IntervalActionVideo:
			present[IntervalActionVideo] = true
		case IntervalActionNote:
			present[IntervalActionNote] = true
		case IntervalActionMood:
			present[IntervalActionMood] = true
		}
	}
	out := make([]string, 0, len(present))
	for _, action := range intervalActionOrder {
		if present[action] {
			out = append(out, action)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (t IntervalTimer) Normalized() IntervalTimer {
	out := IntervalTimer{
		ID:              strings.TrimSpace(t.ID),
		Enabled:         t.Enabled,
		IntervalMinutes: t.IntervalMinutes,
		Actions:         NormalizeIntervalActions(t.Actions),
		StartedAt:       strings.TrimSpace(t.StartedAt),
	}
	if out.IntervalMinutes < MinIntervalMinutes {
		out.IntervalMinutes = 0
	} else if out.IntervalMinutes > MaxIntervalMinutes {
		out.IntervalMinutes = MaxIntervalMinutes
	}
	if len(out.ID) > 120 {
		out.ID = out.ID[:120]
	}
	return out
}

func (t IntervalTimer) IsRunning() bool {
	n := t.Normalized()
	if !n.Enabled || n.ID == "" || n.IntervalMinutes < MinIntervalMinutes || len(n.Actions) == 0 {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, n.StartedAt)
	return err == nil
}

// Evaluate computes the active cycle index, cycle timestamp, next scheduled fire time,
// and whether the current cycle is inside its fresh firing window.
func (t IntervalTimer) Evaluate(now time.Time) (cycle int64, cycleAt time.Time, nextFireAt time.Time, shouldFire bool) {
	n := t.Normalized()
	if !n.Enabled || n.ID == "" || n.IntervalMinutes < MinIntervalMinutes || len(n.Actions) == 0 {
		return 0, time.Time{}, time.Time{}, false
	}
	startedAt, err := time.Parse(time.RFC3339Nano, n.StartedAt)
	if err != nil {
		return 0, time.Time{}, time.Time{}, false
	}
	nowUTC := now.UTC()
	startedUTC := startedAt.UTC()
	interval := time.Duration(n.IntervalMinutes) * time.Minute
	elapsed := nowUTC.Sub(startedUTC)
	if elapsed < interval {
		return 0, time.Time{}, startedUTC.Add(interval), false
	}
	cycle = int64(elapsed / interval)
	cycleAt = startedUTC.Add(time.Duration(cycle) * interval)
	nextFireAt = startedUTC.Add(time.Duration(cycle+1) * interval)

	grace := interval / 2
	if grace > 60*time.Second {
		grace = 60 * time.Second
	}
	if grace < 25*time.Second {
		grace = 25 * time.Second
	}
	shouldFire = nowUTC.Sub(cycleAt) <= grace
	return cycle, cycleAt, nextFireAt, shouldFire
}

func intervalPingID(timerID string, cycle int64) string {
	return "interval_" + timerID + "_" + strconv.FormatInt(cycle, 10)
}

func IntervalCapturePath(actions []string) string {
	norm := NormalizeIntervalActions(actions)
	if len(norm) == 0 {
		return ""
	}
	present := make(map[string]bool, len(norm))
	for _, a := range norm {
		present[a] = true
	}
	ordered := make([]string, 0, len(norm))
	for _, a := range intervalCaptureOrder {
		if present[a] {
			ordered = append(ordered, a)
		}
	}
	return "/?capture=" + strings.Join(ordered, ",")
}

func intervalActionShortLabel(action string) string {
	switch action {
	case IntervalActionAudio:
		return "Audio"
	case IntervalActionVideo:
		return "Video"
	case IntervalActionNote:
		return "Note"
	case IntervalActionMood:
		return "Mood"
	default:
		return action
	}
}

func intervalActionSingleHeadline(action string) string {
	switch action {
	case IntervalActionAudio:
		return "Audio note"
	case IntervalActionVideo:
		return "Video note"
	case IntervalActionNote:
		return "Text note"
	case IntervalActionMood:
		return "Set mood"
	default:
		return action
	}
}

func intervalActionPrimaryButton(action string) string {
	switch action {
	case IntervalActionAudio:
		return "Record audio"
	case IntervalActionVideo:
		return "Record video"
	case IntervalActionNote:
		return "Write note"
	case IntervalActionMood:
		return "Set mood"
	default:
		return "Start"
	}
}

func IntervalPingSpec(t IntervalTimer, cycle int64) CreateDevicePingInput {
	n := t.Normalized()
	loud := true
	intervalSec := n.IntervalMinutes * 60
	duration := min(90, max(15, intervalSec-5))
	ttl := min(95, max(20, intervalSec-3))

	var headline string
	var primaryBtn string
	if len(n.Actions) == 1 {
		headline = intervalActionSingleHeadline(n.Actions[0])
		primaryBtn = intervalActionPrimaryButton(n.Actions[0])
	} else {
		labels := make([]string, 0, len(n.Actions))
		for _, a := range n.Actions {
			labels = append(labels, intervalActionShortLabel(a))
		}
		headline = strings.Join(labels, " · ")
		primaryBtn = "Start"
	}

	return CreateDevicePingInput{
		ID:              intervalPingID(n.ID, cycle),
		Title:           headline,
		Message:         headline,
		Options:         []string{primaryBtn, IntervalTimerSkipOption, IntervalTimerStopOption},
		Caller:          fmt.Sprintf("Every %d min", n.IntervalMinutes),
		Mode:            DevicePingModeRing,
		Sound:           DevicePingSoundAlarm,
		Loud:            &loud,
		DurationSeconds: duration,
		TTLSeconds:      ttl,
		ActionPath:      IntervalCapturePath(n.Actions),
		TimerID:         n.ID,
	}
}

func (a *App) ReadIntervalTimer(ctx context.Context) IntervalTimer {
	if a == nil || a.Store == nil {
		return IntervalTimer{}
	}
	var raw string
	if err := a.Store.Read().QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", IntervalTimerPrefKey).Scan(&raw); err != nil {
		return IntervalTimer{}
	}
	var wrapper struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal([]byte(raw), &wrapper); err == nil && len(wrapper.Value) > 0 && string(wrapper.Value) != "null" {
		var t IntervalTimer
		if err := json.Unmarshal(wrapper.Value, &t); err == nil {
			return t.Normalized()
		}
	}
	var direct IntervalTimer
	if err := json.Unmarshal([]byte(raw), &direct); err == nil {
		return direct.Normalized()
	}
	return IntervalTimer{}
}

func (a *App) StopIntervalTimer(ctx context.Context, expectedID string, now time.Time) error {
	if a == nil || a.Store == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	current := a.ReadIntervalTimer(ctx)
	if !current.Enabled {
		return nil
	}
	if expectedID != "" && current.ID != expectedID {
		return nil
	}

	stopped := current
	stopped.Enabled = false
	opID := "interval-stop-" + ID()
	ts := nowUTC.Format(time.RFC3339Nano)
	pref := model.Object{"revision": opID, "value": stopped}
	raw := JSON(pref)

	err := a.commitEdit(ctx, func(tx *sql.Tx) ([]mesh.LocalOp, error) {
		hlc := a.nextHLC()
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO preferences(key,hlc,json) VALUES(?,?,?)", IntervalTimerPrefKey, hlc, raw); err != nil {
			return nil, err
		}
		if err := saveEvent(ctx, tx, model.Event{
			ID:          opID,
			ItemID:      IntervalTimerPrefKey,
			Revision:    opID,
			Kind:        "preferences.update",
			EventTime:   ts,
			OperationID: opID,
			Snapshot:    json.RawMessage(raw),
		}); err != nil {
			return nil, err
		}
		return []mesh.LocalOp{{
			HLC:      hlc,
			Kind:     mesh.KindPrefPut,
			EntityID: IntervalTimerPrefKey,
			Payload:  pref,
		}}, nil
	})
	if err != nil {
		return err
	}
	a.Notify()
	if current.ID != "" {
		a.cancelActiveTimerPings(ctx, current.ID, "", nowUTC)
	}
	return nil
}

func (a *App) hasDevicePing(ctx context.Context, id string) (bool, error) {
	var found string
	err := a.Store.Read().QueryRowContext(ctx, "SELECT id FROM device_pings WHERE id=?", id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (a *App) cancelActiveTimerPings(ctx context.Context, timerID, exceptPingID string, now time.Time) {
	if timerID == "" {
		return
	}
	active, err := a.ListDevicePings(ctx, true, 50, now)
	if err != nil {
		return
	}
	for _, ping := range active {
		if ping.TimerID == timerID && ping.ID != exceptPingID {
			_, _ = a.UpdateDevicePingStatus(ctx, ping.ID, DevicePingStatusCancelled, "Interval timer", "", "", now)
		}
	}
}

// TickIntervalTimer evaluates the persisted interval timer at now, fires at most one
// deterministic DevicePing for the current cycle, and returns how long to wait until the next cycle.
func (a *App) TickIntervalTimer(ctx context.Context, now time.Time) (nextWait time.Duration, fired bool, err error) {
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	timer := a.ReadIntervalTimer(ctx)
	if !timer.IsRunning() {
		if timer.ID != "" {
			a.cancelActiveTimerPings(ctx, timer.ID, "", nowUTC)
		}
		return 0, false, nil
	}

	cycle, cycleAt, nextFireAt, shouldFire := timer.Evaluate(nowUTC)
	if shouldFire && cycle >= 1 {
		pingID := intervalPingID(timer.ID, cycle)
		exists, herr := a.hasDevicePing(ctx, pingID)
		if herr != nil {
			return 5 * time.Second, false, herr
		}
		if !exists {
			a.cancelActiveTimerPings(ctx, timer.ID, pingID, nowUTC)
			if _, cerr := a.CreateDevicePing(ctx, IntervalPingSpec(timer, cycle), cycleAt); cerr != nil {
				return 5 * time.Second, false, cerr
			}
			fired = true
		}
	}

	wait := nextFireAt.Sub(nowUTC)
	if wait < 100*time.Millisecond {
		wait = 100 * time.Millisecond
	}
	return wait, fired, nil
}

// RunIntervalTimer runs the universal infinite interval timer loop on every node,
// waking instantaneously on local or mesh-synced preference updates.
func (a *App) RunIntervalTimer(ctx context.Context) {
	if a == nil || a.Store == nil {
		return
	}
	updates, unsubscribe := a.Subscribe()
	defer unsubscribe()

	for {
		wait, _, _ := a.TickIntervalTimer(ctx, time.Now().UTC())
		if wait <= 0 {
			select {
			case <-ctx.Done():
				return
			case <-a.Done():
				return
			case <-updates:
			}
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-a.Done():
			timer.Stop()
			return
		case <-updates:
			timer.Stop()
		case <-timer.C:
		}
	}
}
