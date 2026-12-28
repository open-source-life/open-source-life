package main

import (
	"bufio"
	"bytes"
	"context"
	"github.com/open-source-life/open-source-life/internal/app"

	"encoding/json"

	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
	run "github.com/open-source-life/open-source-life/internal/runtime"
)

const (
	timeStreamID        = "time_entries"
	defaultDotHex       = "#22c55e"
	maxTopbarLabelRunes = 22
	maxMenuLabelRunes   = 32
	timerPanelPath      = "/?view=collection&stream=time_entries&focus=title"
)

type timerEntry struct {
	ID           string
	Revision     string
	Title        string
	Project      string
	ProjectColor string
	StartAt      time.Time
	EndAt        *time.Time
}

func (e timerEntry) displayLabel() string {
	switch {
	case e.Title != "" && e.Project != "":
		return e.Title + " · " + e.Project
	case e.Title != "":
		return e.Title
	case e.Project != "":
		return e.Project
	default:
		return ""
	}
}

func (e timerEntry) primaryLabel() string {
	if e.Title != "" {
		return e.Title
	}
	return e.Project
}

type timerState struct {
	Running               *timerEntry
	Latest                *timerEntry
	TodayCompletedSeconds int64
	DayKey                string
}

func (s timerState) todayTotalSeconds(now time.Time) int64 {
	base := s.TodayCompletedSeconds
	if s.DayKey != "" && s.DayKey != localDayKey(now) {
		base = 0
	}
	if s.Running == nil {
		return base
	}
	localNow := now.In(time.Local)
	dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, localNow.Location())
	effectiveStart := s.Running.StartAt
	if effectiveStart.Before(dayStart) {
		effectiveStart = dayStart
	}
	if now.After(effectiveStart) {
		base += int64(now.Sub(effectiveStart).Seconds())
	}
	return base
}

// statusBarView is the platform-neutral display snapshot rendered by the macOS
// NSStatusItem and its dropdown NSMenu.
type statusBarView struct {
	Running       bool
	ButtonTitle   string
	Tooltip       string
	DotColor      string
	StatusText    string
	DetailText    string
	TodayText     string
	CanEdit       bool
	ContinueTitle string
}

func localDayKey(now time.Time) string {
	return now.In(time.Local).Format("2006-01-02")
}

func formatTimerClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSec := int64(d / time.Second)
	hours := totalSec / 3600
	minutes := (totalSec % 3600) / 60
	seconds := totalSec % 60
	return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
}

func formatCompactDuration(seconds int64) string {
	if seconds <= 0 {
		return "0m"
	}
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	totalMin := seconds / 60
	hours := totalMin / 60
	minutes := totalMin % 60
	if hours == 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	if minutes == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh %dm", hours, minutes)
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func isValidHexColor(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func buildStatusBarView(state timerState, now time.Time, canEdit bool) statusBarView {
	todaySec := state.todayTotalSeconds(now)
	todayText := ""
	if todaySec > 0 {
		todayText = "Today: " + formatCompactDuration(todaySec)
	}

	if state.Running != nil {
		elapsed := now.Sub(state.Running.StartAt)
		if elapsed < 0 {
			elapsed = 0
		}
		clock := formatTimerClock(elapsed)
		primary := truncateRunes(state.Running.primaryLabel(), maxTopbarLabelRunes)
		if primary == "" {
			primary = "Untitled timer"
		}
		buttonTitle := clock + " · " + primary
		detail := state.Running.displayLabel()
		if detail == "" {
			detail = "Untitled timer"
		}
		dotColor := defaultDotHex
		if isValidHexColor(state.Running.ProjectColor) {
			dotColor = strings.ToLower(strings.TrimSpace(state.Running.ProjectColor))
		}
		tooltip := detail + " — " + clock
		if todayText != "" {
			tooltip += " (" + todayText + ")"
		}
		return statusBarView{
			Running:     true,
			ButtonTitle: buttonTitle,
			Tooltip:     tooltip,
			DotColor:    dotColor,
			StatusText:  "Running · " + clock,
			DetailText:  truncateRunes(detail, maxMenuLabelRunes),
			TodayText:   todayText,
			CanEdit:     canEdit,
		}
	}

	tooltip := "Stopwatch idle"
	if todayText != "" {
		tooltip += " · " + todayText
	}
	continueTitle := ""
	detail := ""
	if state.Latest != nil && state.Latest.displayLabel() != "" {
		label := state.Latest.displayLabel()
		detail = "Last: " + truncateRunes(label, maxMenuLabelRunes)
		continueTitle = "Continue “" + truncateRunes(label, maxMenuLabelRunes) + "”"
		tooltip += " · Last: " + label
	}

	idleButtonTitle := "No timer running"
	if todaySec > 0 {
		idleButtonTitle = "No timer · Today " + formatCompactDuration(todaySec)
	}

	return statusBarView{
		Running:       false,
		ButtonTitle:   idleButtonTitle,
		Tooltip:       tooltip,
		DotColor:      "",
		StatusText:    "Stopwatch · Idle",
		DetailText:    detail,
		TodayText:     todayText,
		CanEdit:       canEdit,
		ContinueTitle: continueTitle,
	}
}

func timerStateFromWidget(sw run.WidgetStopwatch, now time.Time) timerState {
	return timerState{
		Running:               parseWidgetEntry(sw.Running),
		Latest:                parseWidgetEntry(sw.Latest),
		TodayCompletedSeconds: sw.TodayCompletedSeconds,
		DayKey:                localDayKey(now),
	}
}

func summarizeTimeEntries(items []model.Item, now time.Time) timerState {
	return timerStateFromWidget(app.SummarizeTimeEntries(items, now), now)
}

func parseWidgetEntry(e *run.WidgetTimerEntry) *timerEntry {
	if e == nil || strings.TrimSpace(e.StartTime) == "" {
		return nil
	}
	startAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(e.StartTime))
	if err != nil {
		return nil
	}
	var endAt *time.Time
	if e.EndTime != nil && strings.TrimSpace(*e.EndTime) != "" {
		if parsedEnd, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*e.EndTime)); err == nil {
			t := parsedEnd
			endAt = &t
		}
	}
	return &timerEntry{
		ID:           e.ID,
		Revision:     e.Revision,
		Title:        strings.TrimSpace(e.Title),
		Project:      strings.TrimSpace(e.Project),
		ProjectColor: strings.TrimSpace(e.ProjectColor),
		StartAt:      startAt,
		EndAt:        endAt,
	}
}

func loadCachedWidgetState(dataDir string, now time.Time) (timerState, string, bool) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "widget-state.json"))
	if err != nil {
		return timerState{}, "", false
	}
	var snap run.WidgetSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return timerState{}, "", false
	}
	return timerStateFromWidget(snap.Stopwatch, now), strings.TrimSpace(snap.DeviceID), true
}

type timerAPIClient struct {
	origin    string
	dataDir   string
	http      *http.Client
	sseClient *http.Client

	mu       sync.Mutex
	token    string
	deviceID string
}

func newTimerAPIClient(origin, dataDir string) *timerAPIClient {
	c := &timerAPIClient{
		origin:    strings.TrimRight(origin, "/"),
		dataDir:   dataDir,
		http:      &http.Client{Timeout: 5 * time.Second},
		sseClient: &http.Client{},
	}
	c.reloadToken()
	return c
}

func (c *timerAPIClient) reloadToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dataDir != "" {
		if raw, err := os.ReadFile(filepath.Join(c.dataDir, "private", "widget-token")); err == nil {
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				c.token = tok
			}
		}
	}
	return c.token
}

func (c *timerAPIClient) setToken(tok string) {
	c.mu.Lock()
	c.token = strings.TrimSpace(tok)
	c.mu.Unlock()
}

func (c *timerAPIClient) getToken() string {
	c.mu.Lock()
	tok := c.token
	c.mu.Unlock()
	if tok == "" {
		return c.reloadToken()
	}
	return tok
}

func (c *timerAPIClient) setDeviceID(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	c.mu.Lock()
	c.deviceID = id
	c.mu.Unlock()
}

func (c *timerAPIClient) getDeviceID() string {
	c.mu.Lock()
	id := c.deviceID
	c.mu.Unlock()
	if id == "" {
		return "macos-topbar"
	}
	return id
}

func (c *timerAPIClient) canEdit() bool {
	return c.getToken() != ""
}

func (c *timerAPIClient) doRequest(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	send := func(tok string) (*http.Response, error) {
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.origin+path, rdr)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		return c.http.Do(req)
	}
	tok := c.getToken()
	res, err := send(tok)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusUnauthorized {
		fresh := c.reloadToken()
		if fresh != "" && fresh != tok {
			res.Body.Close()
			return send(fresh)
		}
	}
	return res, nil
}

func (c *timerAPIClient) Bootstrap(ctx context.Context) (eventCursor string, err error) {
	res, err := c.doRequest(ctx, http.MethodGet, "/api/v1/bootstrap", nil)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("bootstrap status %d", res.StatusCode)
	}
	var payload struct {
		DeviceID    string `json:"device_id"`
		EventCursor string `json:"event_cursor"`
	}
	if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
		return "", err
	}
	c.setDeviceID(payload.DeviceID)
	return strings.TrimSpace(payload.EventCursor), nil
}

func (c *timerAPIClient) timer(ctx context.Context, action string, cmd app.TimerCommand, now time.Time) (timerState, error) {
	method := http.MethodGet
	var body []byte
	if action != "" {
		method = http.MethodPost
		var err error
		body, err = json.Marshal(cmd)
		if err != nil {
			return timerState{}, err
		}
	}
	res, err := c.doRequest(ctx, method, "/api/v1/timer"+action, body)
	if err != nil {
		return timerState{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return timerState{}, fmt.Errorf("timer%s: %s", action, res.Status)
	}
	var sw app.WidgetStopwatch
	if err = json.NewDecoder(res.Body).Decode(&sw); err != nil {
		return timerState{}, err
	}
	return timerStateFromWidget(sw, now), nil
}
func (c *timerAPIClient) FetchState(ctx context.Context, now time.Time) (timerState, error) {
	return c.timer(ctx, "", app.TimerCommand{}, now)
}
func (c *timerAPIClient) StartTimer(ctx context.Context, seed *timerEntry, now time.Time) (timerState, error) {
	cmd := app.TimerCommand{StartTime: now.Format(time.RFC3339Nano)}
	if seed != nil {
		cmd.Title = seed.Title
		cmd.Project = seed.Project
		cmd.ProjectColor = seed.ProjectColor
	}
	return c.timer(ctx, "/start", cmd, now)
}
func (c *timerAPIClient) StopTimer(ctx context.Context, now time.Time) (timerState, error) {
	return c.timer(ctx, "/stop", app.TimerCommand{EndTime: now.Format(time.RFC3339Nano)}, now)
}
func (c *timerAPIClient) SyncMesh(ctx context.Context) error {
	res, err := c.doRequest(ctx, http.MethodPost, "/api/v1/mesh/sync?reconnect=1", []byte("{}"))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("mesh sync: %s", res.Status)
	}
	return nil
}

const sseIdleTimeout = 45 * time.Second

// WatchEvents connects to /api/v1/events and invokes onTimeChange whenever an
// invalidation for time_entries arrives. Returns the latest seen event cursor.
func (c *timerAPIClient) WatchEvents(ctx context.Context, cursor string, onTimeChange func()) (string, error) {
	endpoint := c.origin + "/api/v1/events"
	if cursor != "" {
		endpoint += "?cursor=" + url.QueryEscape(cursor)
	}
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return cursor, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if cursor != "" {
		req.Header.Set("Last-Event-ID", cursor)
	}
	if tok := c.getToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := c.sseClient.Do(req)
	if err != nil {
		return cursor, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return cursor, fmt.Errorf("events status %d", res.StatusCode)
	}

	watchdog := time.AfterFunc(sseIdleTimeout, func() {
		cancelStream()
		_ = res.Body.Close()
	})
	defer watchdog.Stop()

	return readSSEInvalidationsWithActivity(res.Body, cursor, onTimeChange, func() {
		watchdog.Reset(sseIdleTimeout)
	})
}

func readSSEInvalidations(r io.Reader, cursor string, onTimeChange func()) (string, error) {
	return readSSEInvalidationsWithActivity(r, cursor, onTimeChange, nil)
}

func readSSEInvalidationsWithActivity(r io.Reader, cursor string, onTimeChange func(), onActivity func()) (string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	var eventName string
	var eventID string
	var dataLines []string

	flush := func() {
		if eventName == "reset" {
			cursor = ""
			onTimeChange()
		} else {
			if eventID != "" {
				cursor = eventID
			}
			if len(dataLines) > 0 && (eventName == "" || eventName == "invalidate") {
				raw := strings.Join(dataLines, "\n")
				var ev struct {
					StreamID string `json:"stream_id"`
				}
				if json.Unmarshal([]byte(raw), &ev) == nil && ev.StreamID == timeStreamID {
					onTimeChange()
				}
			}
		}
		eventName = ""
		eventID = ""
		dataLines = dataLines[:0]
	}

	for scanner.Scan() {
		if onActivity != nil {
			onActivity()
		}
		line := scanner.Text()
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			eventName = value
		case "id":
			eventID = value
		case "data":
			dataLines = append(dataLines, value)
		}
	}
	flush()
	return cursor, scanner.Err()
}
