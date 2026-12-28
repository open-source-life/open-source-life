package app

//go:generate go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 -config ../../contracts/timer.codegen.yaml -o timer.gen.go ../../contracts/openapi.yaml

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
)

const TimeProjectsPrefKey = "time_projects"

var timeProjectColors = []string{
	"#0056d2",
	"#036c4a",
	"#655688",
	"#964904",
	"#ad528d",
	"#006971",
	"#ba514c",
	"#ba1a1a",
	"#3373c2",
	"#757780",
}

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type TimeProject struct {
	Name     string `json:"name"`
	Color    string `json:"color"`
	Archived bool   `json:"archived,omitempty"`
}

func NormalizeProjectColor(color, fallbackName string) string {
	trimmed := strings.TrimSpace(color)
	if hexColorRe.MatchString(trimmed) {
		return strings.ToLower(trimmed)
	}
	name := strings.TrimSpace(fallbackName)
	if name == "" {
		return timeProjectColors[0]
	}
	var h uint32
	for _, r := range name {
		h = h*31 + uint32(r)
	}
	return timeProjectColors[int(h)%len(timeProjectColors)]
}

func savedTimeProjects(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) ([]TimeProject, string) {
	var raw string
	if err := q.QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", TimeProjectsPrefKey).Scan(&raw); err != nil {
		return []TimeProject{}, ""
	}
	var env struct {
		Revision string `json:"revision"`
		Value    struct {
			Projects []TimeProject `json:"projects"`
		} `json:"value"`
		Projects []TimeProject `json:"projects"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return []TimeProject{}, ""
	}
	list := env.Value.Projects
	if len(list) == 0 && len(env.Projects) > 0 {
		list = env.Projects
	}
	seen := map[string]bool{}
	out := make([]TimeProject, 0, len(list))
	for _, p := range list {
		name := strings.TrimSpace(p.Name)
		if len(name) > 120 {
			name = name[:120]
		}
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, TimeProject{
			Name:     name,
			Color:    NormalizeProjectColor(p.Color, name),
			Archived: p.Archived,
		})
	}
	return out, env.Revision
}

func (a *App) SavedTimeProjects(ctx context.Context) ([]TimeProject, string) {
	return savedTimeProjects(ctx, a.Store.DB)
}

func resolveTimeProjectColor(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, project, explicitColor string) string {
	clean := strings.TrimSpace(project)
	if clean == "" {
		return ""
	}
	if hexColorRe.MatchString(strings.TrimSpace(explicitColor)) {
		return strings.ToLower(strings.TrimSpace(explicitColor))
	}
	saved, _ := savedTimeProjects(ctx, q)
	for _, p := range saved {
		if strings.EqualFold(p.Name, clean) {
			return p.Color
		}
	}
	return NormalizeProjectColor("", clean)
}

func (a *App) ResolveTimeProjectColor(ctx context.Context, project, explicitColor string) string {
	return resolveTimeProjectColor(ctx, a.Store.DB, project, explicitColor)
}

func (a *App) SaveTimeProjects(ctx context.Context, deviceID string, projects []TimeProject) ([]TimeProject, string, error) {
	seen := map[string]bool{}
	clean := make([]TimeProject, 0, len(projects))
	for _, p := range projects {
		name := strings.TrimSpace(p.Name)
		if len(name) > 120 {
			name = name[:120]
		}
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, TimeProject{
			Name:     name,
			Color:    NormalizeProjectColor(p.Color, name),
			Archived: p.Archived,
		})
	}
	if deviceID == "" {
		deviceID = "timer"
	}
	_, rev := a.SavedTimeProjects(ctx)
	res, err := a.Apply(ctx, model.Operation{
		ID:            ID(),
		DeviceID:      deviceID,
		Kind:          "preferences.update",
		ItemID:        TimeProjectsPrefKey,
		BaseRevision:  rev,
		SchemaVersion: 1,
		EditedAt:      Now(),
		Dependencies:  []string{},
		Payload:       model.Object{"projects": clean},
	})
	if err != nil {
		return nil, "", err
	}
	return clean, res.Revision, nil
}

type WidgetStopwatch struct {
	Recent                []TimerEntry `json:"recent,omitempty"`
	Running               *TimerEntry  `json:"running,omitempty"`
	Latest                *TimerEntry  `json:"latest,omitempty"`
	TodayCompletedSeconds int64        `json:"today_completed_seconds"`
}

// SummarizeTimeEntries computes the active/latest stopwatch entry and today's
// completed total from canonical time_entries items. Shared by widgets and the desktop status bar.
func SummarizeTimeEntries(items []model.Item, now time.Time) WidgetStopwatch {
	type parsedEntry struct {
		entry   TimerEntry
		startAt time.Time
		endAt   *time.Time
	}

	entries := make([]parsedEntry, 0, len(items))
	for _, item := range items {
		if item.Deleted || item.StreamID != "time_entries" {
			continue
		}
		startRaw, _ := item.Fields["start_time"].(string)
		startRaw = strings.TrimSpace(startRaw)
		if startRaw == "" {
			continue
		}
		startAt, err := time.Parse(time.RFC3339Nano, startRaw)
		if err != nil {
			continue
		}
		var endAt *time.Time
		var endStr *string
		if rawEnd, ok := item.Fields["end_time"].(string); ok && strings.TrimSpace(rawEnd) != "" {
			if parsedEnd, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawEnd)); err == nil {
				if parsedEnd.Before(startAt) {
					parsedEnd = startAt
				}
				t := parsedEnd
				endAt = &t
				s := t.UTC().Format(time.RFC3339Nano)
				endStr = &s
			}
		}
		title, _ := item.Fields["title"].(string)
		project, _ := item.Fields["project"].(string)
		projectColor, _ := item.Fields["project_color"].(string)
		entries = append(entries, parsedEntry{
			entry: TimerEntry{
				ID:           item.ID,
				Revision:     item.Revision,
				Title:        strings.TrimSpace(title),
				Project:      strings.TrimSpace(project),
				ProjectColor: strings.TrimSpace(projectColor),
				StartTime:    startAt.UTC().Format(time.RFC3339Nano),
				EndTime:      endStr,
			},
			startAt: startAt,
			endAt:   endAt,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].startAt.Equal(entries[j].startAt) {
			return entries[i].startAt.After(entries[j].startAt)
		}
		return entries[i].entry.ID < entries[j].entry.ID
	})

	localNow := now.In(time.Local)
	dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, localNow.Location())
	dayEnd := dayStart.AddDate(0, 0, 1)

	var out WidgetStopwatch
	var completedTotal time.Duration
	seen := map[string]bool{}

	for i := range entries {
		e := entries[i]
		if e.endAt == nil {
			if out.Running == nil {
				copyEntry := e.entry
				out.Running = &copyEntry
			}
			continue
		}
		if len(out.Recent) < 6 && (e.entry.Title != "" || e.entry.Project != "") {
			key := strings.ToLower(e.entry.Title + "\x00" + e.entry.Project)
			if !seen[key] {
				seen[key] = true
				out.Recent = append(out.Recent, e.entry)
			}
		}
		if out.Latest == nil && (e.entry.Title != "" || e.entry.Project != "") {
			copyEntry := e.entry
			out.Latest = &copyEntry
		}
		// Accumulate completed time overlapping local today.
		s := e.startAt
		if s.Before(dayStart) {
			s = dayStart
		}
		end := *e.endAt
		if end.After(dayEnd) {
			end = dayEnd
		}
		if end.After(s) {
			completedTotal += end.Sub(s)
		}
	}
	if out.Latest == nil {
		for i := range entries {
			if entries[i].endAt != nil {
				copyEntry := entries[i].entry
				out.Latest = &copyEntry
				break
			}
		}
	}

	out.TodayCompletedSeconds = int64(completedTotal.Seconds())
	return out
}

type TimerResult struct {
	WidgetStopwatch
	Items []model.Item `json:"items"`
}

func timerItems(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, runningOnly bool, now time.Time) ([]model.Item, error) {
	const base = " FROM items WHERE stream_id='time_entries' AND deleted=0"
	const running = " AND coalesce(json_extract(json,'$.fields.end_time'),'')=''"
	query := "SELECT json" + base
	var args []any
	if runningOnly {
		query += running + " ORDER BY id"
	} else {
		// Include every running entry and every interval touching today, even when
		// hundreds of newer entries exist. Only the recent-project picker is bounded.
		local := now.In(time.Local)
		midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
		query += " AND id IN (SELECT id" + base + running +
			" UNION ALL SELECT id" + base + " AND json_extract(json,'$.fields.end_time')>=?" +
			" UNION ALL SELECT id FROM (SELECT id" + base + " ORDER BY json_extract(json,'$.fields.start_time') DESC,id LIMIT 100))"
		args = append(args, midnight.UTC().Format("2006-01-02T15:04:05"))
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []model.Item
	for rows.Next() {
		var raw string
		var item model.Item
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (a *App) TimerState(ctx context.Context, now time.Time) (WidgetStopwatch, error) {
	items, err := timerItems(ctx, a.Store.DB, false, now)
	return SummarizeTimeEntries(items, now), err
}

// HasRunningTimer reports whether any active (non-deleted, null/empty end_time) time entry exists.
func (a *App) HasRunningTimer(ctx context.Context) bool {
	if a == nil || a.Store == nil || a.Store.DB == nil {
		return false
	}
	var exists int
	err := a.Store.DB.QueryRowContext(
		ctx,
		"SELECT EXISTS(SELECT 1 FROM items WHERE stream_id='time_entries' AND deleted=0 AND coalesce(json_extract(json,'$.fields.end_time'),'')='')",
	).Scan(&exists)
	return err == nil && exists == 1
}

// CarryoverTimeEntries returns non-deleted time_entries that started strictly before start
// and either are still running or ended after start (so cross-week / overnight timers are included).
func (a *App) CarryoverTimeEntries(ctx context.Context, start time.Time) ([]model.Item, error) {
	if a == nil || a.Store == nil || a.Store.DB == nil {
		return nil, nil
	}
	// Compare at whole-second granularity first; callers clip with exact RFC3339 timestamps.
	bound := start.UTC().Format("2006-01-02T15:04:05")
	rows, err := a.Store.DB.QueryContext(
		ctx,
		`SELECT json FROM items
		 WHERE stream_id='time_entries' AND deleted=0
		   AND coalesce(json_extract(json,'$.fields.start_time'),'')!=''
		   AND json_extract(json,'$.fields.start_time') < ?
		   AND (coalesce(json_extract(json,'$.fields.end_time'),'')='' OR json_extract(json,'$.fields.end_time') >= ?)
		 ORDER BY id`,
		start.UTC().Add(time.Second).Format("2006-01-02T15:04:05"),
		bound,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []model.Item
	for rows.Next() {
		var raw string
		var item model.Item
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ChangeTimer commits all stops and the optional start as one local edit.
func (a *App) ChangeTimer(ctx context.Context, start bool, cmd TimerCommand, now time.Time) (TimerResult, error) {
	out := TimerResult{Items: []model.Item{}}
	if len(cmd.ID) > 300 {
		return out, fault("invalid_operation", "Invalid timer ID")
	}
	startAt, endAt := now, now
	var err error
	if start && cmd.StartTime != "" {
		startAt, err = time.Parse(time.RFC3339Nano, cmd.StartTime)
		if startAt.After(endAt) {
			endAt = startAt
		}
	}
	if !start && cmd.EndTime != "" {
		endAt, err = time.Parse(time.RFC3339Nano, cmd.EndTime)
	}
	if err != nil {
		return out, fault("invalid_time", "Expected RFC3339 timer time")
	}
	err = a.commitEdit(ctx, func(tx *sql.Tx) ([]mesh.LocalOp, error) {
		running, err := timerItems(ctx, tx, true, now)
		if err != nil {
			return nil, err
		}
		var batch []mesh.LocalOp
		apply := func(kind, id, rev string, payload model.Object) error {
			op := model.Operation{ID: ID(), DeviceID: "timer", Kind: kind, ItemID: id, BaseRevision: rev, SchemaVersion: 1, EditedAt: now.UTC().Format(time.RFC3339Nano), Payload: payload}
			result, event, err := a.execute(ctx, tx, op, model.OperationResult{OperationID: op.ID, Status: "accepted"}, a.nextHLC())
			if err != nil {
				return err
			}
			if err = storeOperation(ctx, tx, op, result); err != nil {
				return err
			}
			out.Items = append(out.Items, *result.Item)
			batch = append(batch, *event)
			return nil
		}
		for _, item := range running {
			if !start && cmd.ID != "" && item.ID != cmd.ID {
				continue
			}
			if !start && cmd.Revision != "" && cmd.Revision != item.Revision {
				return nil, fault("conflict", "Timer changed")
			}
			end := endAt
			if t, e := time.Parse(time.RFC3339Nano, stringValue(item.Fields, "start_time")); e == nil && end.Before(t) {
				end = t
			}
			if err = apply("item.update", item.ID, item.Revision, func() model.Object {
				fields := model.Object{"end_time": end.UTC().Format(time.RFC3339Nano)}
				if !start {
					if title := strings.TrimSpace(cmd.Title); title != "" {
						fields["title"] = title
					}
					if project := strings.TrimSpace(cmd.Project); project != "" {
						fields["project"] = project
						fields["project_color"] = resolveTimeProjectColor(ctx, tx, project, cmd.ProjectColor)
					} else if strings.TrimSpace(cmd.ProjectColor) != "" {
						fields["project_color"] = strings.TrimSpace(cmd.ProjectColor)
					}
				}
				payload := model.Object{"fields": fields}
				if !start && cmd.Body != "" {
					payload["body"] = cmd.Body
				}
				return payload
			}()); err != nil {
				return nil, err
			}
		}
		if !start && cmd.ID != "" && len(out.Items) == 0 {
			return nil, fault("conflict", "Timer is no longer running")
		}
		if start {
			if cmd.ID == "" {
				cmd.ID = "time_entries:" + ID()
			}
			cmd.Project = strings.TrimSpace(cmd.Project)
			cmd.ProjectColor = resolveTimeProjectColor(ctx, tx, cmd.Project, cmd.ProjectColor)
			fields := model.Object{"title": strings.TrimSpace(cmd.Title), "project": cmd.Project, "project_color": cmd.ProjectColor, "start_time": startAt.UTC().Format(time.RFC3339Nano), "end_time": nil}
			if err = apply("item.create", cmd.ID, "", model.Object{"stream_id": "time_entries", "fields": fields, "body": cmd.Body}); err != nil {
				return nil, err
			}
		}
		items, err := timerItems(ctx, tx, false, now)
		if err != nil {
			return nil, err
		}
		out.WidgetStopwatch = SummarizeTimeEntries(items, now)
		return batch, nil
	})
	if err != nil {
		return TimerResult{}, err
	}
	if len(out.Items) > 0 {
		a.Notify()
	}
	return out, nil
}
