package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"strconv"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/journal"
	"github.com/open-source-life/open-source-life/internal/model"
)

type WidgetSnapshot struct {
	UpdatedAt   string            `json:"updated_at"`
	ServiceURL  string            `json:"service_url"`
	WidgetToken string            `json:"widget_token,omitempty"`
	DeviceID    string            `json:"device_id,omitempty"`
	Stopwatch   WidgetStopwatch   `json:"stopwatch"`
	Hypothesis  *WidgetHypothesis `json:"hypothesis,omitempty"`
}

type WidgetStopwatch = app.WidgetStopwatch
type WidgetTimerEntry = app.TimerEntry

type WidgetHypothesis struct {
	Label           string        `json:"label"`
	WeekID          string        `json:"week_id"`
	DateRange       string        `json:"date_range"`
	Title           string        `json:"title"`
	Hypothesis      string        `json:"hypothesis"`
	Status          string        `json:"status"`
	Days            []string      `json:"days"`
	TodayIndex      int           `json:"today_index"`
	PrimaryMetric   *WidgetMetric `json:"primary_metric,omitempty"`
	SecondaryMetric *WidgetMetric `json:"secondary_metric,omitempty"`
}

type WidgetMetric struct {
	Key             string     `json:"key"`
	Name            string     `json:"name"`
	Unit            string     `json:"unit"`
	Summary         string     `json:"summary"`
	SummaryLabel    string     `json:"summary_label"`
	Value           *float64   `json:"value,omitempty"`
	FormattedValue  string     `json:"formatted_value"`
	DaysMet         *int       `json:"days_met,omitempty"`
	GoalDays        int        `json:"goal_days"`
	Goal            *float64   `json:"goal,omitempty"`
	FormattedGoal   string     `json:"formatted_goal,omitempty"`
	Target          *float64   `json:"target,omitempty"`
	FormattedTarget string     `json:"formatted_target,omitempty"`
	DailyTarget     []float64  `json:"daily_target,omitempty"`
	Values          []*float64 `json:"values"`
	DayStates       []string   `json:"day_states"`
}

// BuildWidgetSnapshot computes the current stopwatch and weekly hypothesis snapshot
// from canonical SQLite storage and live archive streams.
func BuildWidgetSnapshot(ctx context.Context, a *app.App, archive *ingest.Archive, serviceURL, widgetToken, publicURL string, now time.Time) (WidgetSnapshot, error) {
	snap := WidgetSnapshot{
		UpdatedAt:   now.UTC().Format(time.RFC3339Nano),
		ServiceURL:  serviceURL,
		WidgetToken: widgetToken,
		DeviceID:    a.Meta(ctx, "device_id"),
	}

	sw, err := a.TimerState(ctx, now)
	if err == nil {
		snap.Stopwatch = sw
	}

	hyp, err := buildWidgetHypothesis(ctx, a, archive, publicURL, now)
	if err == nil && hyp != nil {
		snap.Hypothesis = hyp
	}

	return snap, nil
}

func buildWidgetHypothesis(ctx context.Context, a *app.App, archive *ingest.Archive, publicURL string, now time.Time) (*WidgetHypothesis, error) {
	data, _, err := journal.Load(ctx, a, archive, publicURL, now)
	if err != nil {
		return nil, err
	}
	j, err := journal.Parse(data, now)
	if err != nil {
		return nil, err
	}

	latest := j.Latest
	status := "Testing"
	if latest.Discussion != nil && strings.TrimSpace(*latest.Discussion) != "" {
		status = "Inference"
	}
	// Check canonical hypothesis item for an explicit status enum (Draft, Action, Testing, Inference, Confirmed, Refuted).
	if item, err := a.Item(ctx, journal.WeekItemID(latest.ID), ""); err == nil && !item.Deleted {
		if rawStatus, ok := item.Fields["status"].(string); ok && strings.TrimSpace(rawStatus) != "" {
			status = strings.TrimSpace(rawStatus)
		}
	} else if list, err := a.Items(ctx, app.Query{StreamID: "hypotheses", Limit: 50}); err == nil {
		for _, item := range list.Items {
			if item.Deleted {
				continue
			}
			if w, _ := item.Fields["week_id"].(string); strings.TrimSpace(w) == latest.ID {
				if rawStatus, ok := item.Fields["status"].(string); ok && strings.TrimSpace(rawStatus) != "" {
					status = strings.TrimSpace(rawStatus)
				}
				break
			}
		}
	}

	todayIdx := -1
	diffDays := int(j.Today.Sub(latest.Start).Hours() / 24)
	if diffDays >= 0 && diffDays < len(data.Days) {
		todayIdx = diffDays
	}

	out := &WidgetHypothesis{
		Label:      j.Label,
		WeekID:     latest.ID,
		DateRange:  formatWeekRange(latest.Start),
		Title:      latest.Title,
		Hypothesis: latest.Hypothesis,
		Status:     status,
		Days:       data.Days,
		TodayIndex: todayIdx,
	}

	if len(latest.Metrics) > 0 {
		out.PrimaryMetric = toWidgetMetric(latest.Metrics[0])
	}
	if len(latest.Metrics) > 1 {
		out.SecondaryMetric = toWidgetMetric(latest.Metrics[1])
	}
	return out, nil
}

func toWidgetMetric(m journal.MeasuredMetric) *WidgetMetric {
	summaryLabel := journal.SummaryLabel(m.Summary, m.Scope)

	var daysMet *int
	if m.DaysMet != nil {
		v := int(math.Round(*m.DaysMet))
		daysMet = &v
	}

	normOp, _ := journal.NormalizeTargetOp(m.TargetOp)
	zeroIsRest := normOp == ">=" || normOp == ">"
	dayStates := make([]string, len(m.Values))
	for i, val := range m.Values {
		if len(m.DailyTarget) > i {
			goal := m.DailyTarget[i]
			if zeroIsRest && goal == 0 {
				if val != nil && *val > 0 {
					dayStates[i] = "recorded"
				} else {
					dayStates[i] = "rest"
				}
				continue
			}
			if val == nil {
				dayStates[i] = "unrecorded"
			} else if journal.CompareTarget(*val, goal, normOp) {
				dayStates[i] = "met"
			} else {
				dayStates[i] = "missed"
			}
		} else {
			if val == nil {
				dayStates[i] = "unrecorded"
			} else {
				dayStates[i] = "recorded"
			}
		}
	}

	wm := &WidgetMetric{
		Key:            m.Key,
		Name:           m.Name,
		Unit:           m.Unit,
		Summary:        m.Summary,
		SummaryLabel:   summaryLabel,
		Value:          m.Value,
		FormattedValue: formatMetricValue(m.Value, m.Unit),
		DaysMet:        daysMet,
		GoalDays:       m.GoalDays,
		Goal:           m.Goal,
		Target:         m.Target,
		DailyTarget:    m.DailyTarget,
		Values:         m.Values,
		DayStates:      dayStates,
	}
	if m.Goal != nil {
		wm.FormattedGoal = formatMetricValue(m.Goal, m.Unit)
	}
	if m.Target != nil {
		wm.FormattedTarget = formatMetricValue(m.Target, m.Unit)
	}
	return wm
}

func formatWeekRange(start time.Time) string {
	end := start.AddDate(0, 0, 6)
	if start.Month() == end.Month() {
		return fmt.Sprintf("%s %d–%d", start.Format("Jan"), start.Day(), end.Day())
	}
	return fmt.Sprintf("%s %d–%s %d", start.Format("Jan"), start.Day(), end.Format("Jan"), end.Day())
}

func formatMetricValue(v *float64, unit string) string {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return "—"
	}
	val := *v
	if unit == "s" && val >= 0 {
		totalSec := int64(math.Round(val))
		if totalSec == 0 {
			return "0s"
		}
		h := totalSec / 3600
		m := (totalSec % 3600) / 60
		s := totalSec % 60
		parts := make([]string, 0, 3)
		if h > 0 {
			parts = append(parts, fmt.Sprintf("%dh", h))
		}
		if m > 0 {
			parts = append(parts, fmt.Sprintf("%dm", m))
		}
		if h == 0 && s > 0 {
			parts = append(parts, fmt.Sprintf("%ds", s))
		}
		if len(parts) == 0 {
			return "0s"
		}
		return strings.Join(parts, " ")
	}
	num := strconv.FormatFloat(val, 'f', -1, 64)
	trimmed := strings.TrimSpace(unit)
	if trimmed == "" {
		return num
	}
	if len(trimmed) > 1 {
		return num + " " + trimmed
	}
	return num + trimmed
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".widget-state-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func isWidgetRelevantEvent(ev model.Event) bool {
	return ev.Kind == "source.changed" || ev.StreamID != "" || (ev.Kind == "preferences.update" && ev.ItemID == "journal")
}

var widgetLiveTickInterval = 15 * time.Second

// startWidgetSync keeps widget-state.json updated in real time on local hosts,
// including periodic live refreshes of hypothesis metrics while a timer is running.
func startWidgetSync(ctx context.Context, cfg Config, a *app.App, archive *ingest.Archive, manager *auth.Manager, serviceURL string) func() {
	if cfg.Mode != "local" {
		return nil
	}
	token := manager.LocalWidgetToken()

	publish := func(reload bool) bool {
		if ctx.Err() != nil {
			return false
		}
		snap, err := BuildWidgetSnapshot(ctx, a, archive, serviceURL, token, cfg.PublicURL, time.Now())
		if err != nil || ctx.Err() != nil {
			return false
		}
		_ = writeJSONAtomic(filepath.Join(cfg.DataDir, "widget-state.json"), snap)
		syncPlatformWidgetSnapshot(cfg.DataDir, snap, reload)
		return snap.Stopwatch.Running != nil
	}

	// Write initial snapshot synchronously before launching watcher so widgets
	// immediately find the active port, token, and data after service boot.
	initialRunning := publish(true)

	updates, unsubscribe := a.Subscribe()
	cursor, _ := strconv.ParseInt(a.Generation(ctx), 10, 64)

	go func() {
		defer unsubscribe()
		var debounce *time.Timer
		var debounceCh <-chan time.Time
		var liveTicker *time.Ticker
		var liveTickCh <-chan time.Time
		syncLiveTicker := func(running bool) {
			if running {
				if liveTicker == nil && widgetLiveTickInterval > 0 {
					liveTicker = time.NewTicker(widgetLiveTickInterval)
					liveTickCh = liveTicker.C
				}
			} else if liveTicker != nil {
				liveTicker.Stop()
				liveTicker = nil
				liveTickCh = nil
			}
		}
		syncLiveTicker(initialRunning)
		defer func() {
			if debounce != nil {
				debounce.Stop()
			}
			if liveTicker != nil {
				liveTicker.Stop()
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-updates:
				changed := false
				immediate := false
				for {
					page, err := a.Events(ctx, cursor, 100)
					if err != nil {
						break
					}
					for _, ev := range page.Items {
						if ev.Sequence > cursor {
							cursor = ev.Sequence
						}
						if isWidgetRelevantEvent(ev) {
							changed = true
							if ev.StreamID == "time_entries" {
								immediate = true
							}
						}
					}
					if page.NextCursor == nil || len(page.Items) == 0 {
						break
					}
				}
				if immediate {
					if debounce != nil {
						if !debounce.Stop() {
							select {
							case <-debounce.C:
							default:
							}
						}
						debounce = nil
						debounceCh = nil
					}
					syncLiveTicker(publish(true))
				} else if changed {
					if debounce == nil {
						debounce = time.NewTimer(time.Second)
						debounceCh = debounce.C
					} else {
						if !debounce.Stop() {
							select {
							case <-debounce.C:
							default:
							}
						}
						debounce.Reset(time.Second)
					}
				}
			case <-debounceCh:
				debounceCh = nil
				debounce = nil
				syncLiveTicker(publish(true))
			case <-liveTickCh:
				syncLiveTicker(publish(true))
			}
		}
	}()
	return func() { publish(true) }
}
