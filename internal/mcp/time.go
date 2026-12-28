package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
)

func timeTools(p Principal) []Tool {
	if normalizedProfile(p.Profile) == "wiki" {
		return nil
	}
	tools := []Tool{
		{
			Name:        "get_timer",
			Description: "Read active running timer, latest & recent time entries, today's tracked seconds, and saved time-tracking projects.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: roAnnot("Read Timer State"),
		},
		{
			Name:        "list_time_entries",
			Description: "List and summarize time-tracking entries filtered by date/time range (RFC3339 or YYYY-MM-DD), project, text query, or running state, including per-project totals and saved projects.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"start":           map[string]any{"type": "string", "description": "Optional start bound (RFC3339 or YYYY-MM-DD, inclusive)."},
					"end":             map[string]any{"type": "string", "description": "Optional end bound (RFC3339 exclusive, or YYYY-MM-DD inclusive)."},
					"project":         map[string]any{"type": "string", "description": "Optional case-insensitive project name filter."},
					"query":           map[string]any{"type": "string", "description": "Optional text filter matching title, project, or notes body."},
					"running_only":    map[string]any{"type": "boolean", "description": "Only return currently running time entries."},
					"include_deleted": map[string]any{"type": "boolean", "description": "Include soft-deleted time entries."},
					"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "description": "Max entries to return (default 50)."},
				},
			},
			Annotations: roAnnot("List & Summarize Time Entries"),
		},
	}

	canCreate := p.IsOwner() || p.AllowsContent("time_entries", "item.create")
	canUpdate := p.IsOwner() || p.AllowsContent("time_entries", "item.update")
	canDelete := p.IsOwner() || p.AllowsContent("time_entries", "item.delete")

	if canCreate && canUpdate {
		tools = append(tools, Tool{
			Name:        "start_timer",
			Description: "Stop any running timer(s) and start a new timer atomically. Optional start_time uses RFC3339; project_color auto-resolves from saved projects when omitted.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":         map[string]any{"type": "string", "description": "Task description."},
					"project":       map[string]any{"type": "string", "description": "Optional project name."},
					"project_color": map[string]any{"type": "string", "description": "Optional #RRGGBB hex color."},
					"body":          map[string]any{"type": "string", "description": "Optional Markdown notes."},
					"start_time":    map[string]any{"type": "string", "description": "Optional RFC3339 start timestamp (defaults to now)."},
				},
				"additionalProperties": false,
			},
			Annotations: writeAnnot("Start Timer"),
		})
	}
	if canUpdate {
		tools = append(tools,
			Tool{
				Name:        "stop_timer",
				Description: "Stop the currently running timer. Supply id and revision for a conditional stop, optional end_time (RFC3339), and optional title/project/body updates.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":            map[string]any{"type": "string", "description": "Optional running timer entry ID."},
						"revision":      map[string]any{"type": "string", "description": "Optional expected revision for conditional stop."},
						"end_time":      map[string]any{"type": "string", "description": "Optional RFC3339 stop timestamp (defaults to now)."},
						"title":         map[string]any{"type": "string", "description": "Optional updated description."},
						"project":       map[string]any{"type": "string", "description": "Optional updated project name."},
						"project_color": map[string]any{"type": "string", "description": "Optional #RRGGBB hex color."},
						"body":          map[string]any{"type": "string", "description": "Optional updated Markdown notes."},
					},
					"additionalProperties": false,
				},
				Annotations: writeAnnot("Stop Timer"),
			},
			Tool{
				Name:        "update_time_entry",
				Description: "Edit any time entry — or the currently running active timer when id is omitted. Change title, project, project_color, start_time, end_time (set null or '' to resume running), duration_seconds, or Markdown notes body. Pass base_revision for strict optimistic concurrency.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":               map[string]any{"type": "string", "description": "Time entry ID (bare ID or 'item:' prefix). Omit to edit the currently running active timer."},
						"base_revision":    map[string]any{"type": "string", "description": "Optional expected revision for optimistic concurrency."},
						"title":            map[string]any{"type": "string", "description": "Updated description."},
						"project":          map[string]any{"type": "string", "description": "Updated project name (empty string clears project)."},
						"project_color":    map[string]any{"type": "string", "description": "Updated #RRGGBB hex color (auto-resolved when project changes)."},
						"start_time":       map[string]any{"type": "string", "description": "Updated RFC3339 start timestamp."},
						"end_time":         map[string]any{"type": []string{"string", "null"}, "description": "Updated RFC3339 end timestamp, or null/'' to make the entry running."},
						"duration_seconds": map[string]any{"type": "number", "minimum": 0, "description": "Alternative to end_time: sets end_time = start_time + duration_seconds."},
						"body":             map[string]any{"type": "string", "description": "Updated Markdown notes."},
					},
					"additionalProperties": false,
				},
				Annotations: writeAnnot("Update Time Entry"),
			},
			Tool{
				Name:        "update_time_projects",
				Description: "Manage saved time-tracking projects (upsert, rename, archive, unarchive, or delete) in the time_projects preference. Rename can optionally update existing time entries too.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":         map[string]any{"type": "string", "enum": []string{"upsert", "rename", "archive", "unarchive", "delete"}, "description": "Project management action."},
						"name":           map[string]any{"type": "string", "description": "Target project name."},
						"new_name":       map[string]any{"type": "string", "description": "New name when action='rename'."},
						"color":          map[string]any{"type": "string", "description": "Optional #RRGGBB hex color."},
						"update_entries": map[string]any{"type": "boolean", "description": "When renaming or recoloring, also update matching active time entries."},
					},
					"required":             []string{"action", "name"},
					"additionalProperties": false,
				},
				Annotations: idempAnnot("Manage Time Projects"),
			},
		)
	}
	if canCreate {
		tools = append(tools, Tool{
			Name:        "create_time_entry",
			Description: "Log a manual completed or running time entry. Provide start_time (RFC3339) and optional end_time or duration_seconds; project_color auto-resolves from saved projects.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":            map[string]any{"type": "string", "description": "Task description."},
					"start_time":       map[string]any{"type": "string", "description": "RFC3339 start timestamp (required)."},
					"end_time":         map[string]any{"type": []string{"string", "null"}, "description": "Optional RFC3339 end timestamp (omit or null for running)."},
					"duration_seconds": map[string]any{"type": "number", "minimum": 0, "description": "Optional duration in seconds (computes end_time from start_time when end_time is omitted)."},
					"project":          map[string]any{"type": "string", "description": "Optional project name."},
					"project_color":    map[string]any{"type": "string", "description": "Optional #RRGGBB hex color."},
					"body":             map[string]any{"type": "string", "description": "Optional Markdown notes."},
					"item_id":          map[string]any{"type": "string", "description": "Optional stable entry ID."},
				},
				"required":             []string{"start_time"},
				"additionalProperties": false,
			},
			Annotations: writeAnnot("Create Time Entry"),
		})
	}
	if canDelete {
		tools = append(tools, Tool{
			Name:        "delete_time_entry",
			Description: "Soft-delete a time entry by ID. Requires confirmed=true; pass base_revision for strict optimistic concurrency.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":            map[string]any{"type": "string", "description": "Time entry ID (bare ID or 'item:' prefix)."},
					"base_revision": map[string]any{"type": "string", "description": "Optional expected revision for optimistic concurrency."},
					"confirmed":     map[string]any{"type": "boolean", "description": "Must be true to confirm deletion."},
				},
				"required":             []string{"id", "confirmed"},
				"additionalProperties": false,
			},
			Annotations: destructAnnot("Delete Time Entry"),
		})
	}
	return tools
}

func (s *Server) authorizeTime(p Principal, actions ...string) error {
	if p.IsOwner() {
		return nil
	}
	if p.Agent == nil {
		return &model.Error{Code: "owner_required", Message: "Authentication required for time write operations"}
	}
	for _, action := range actions {
		if !p.AllowsContent("time_entries", action) {
			return &model.Error{Code: "source_owned", Message: fmt.Sprintf("Agent does not have '%s' permission on stream 'time_entries'", action)}
		}
	}
	return nil
}

func parseTimeBound(raw string, isEnd bool) (time.Time, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return t, true, nil
	}
	if d, err := time.Parse("2006-01-02", trimmed); err == nil {
		if isEnd {
			return d.AddDate(0, 0, 1).UTC(), true, nil
		}
		return d.UTC(), true, nil
	}
	return time.Time{}, false, &model.Error{Code: "invalid_time", Message: fmt.Sprintf("Invalid timestamp %q; use RFC3339 or YYYY-MM-DD", raw)}
}

func formatTimeEntryObject(item model.Item, now time.Time) (model.Object, time.Time, *time.Time, float64) {
	title, _ := item.Fields["title"].(string)
	project, _ := item.Fields["project"].(string)
	projectColor, _ := item.Fields["project_color"].(string)
	startRaw, _ := item.Fields["start_time"].(string)
	endRaw, _ := item.Fields["end_time"].(string)

	startAt, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(startRaw))
	var endAt *time.Time
	isRunning := true
	var dur float64
	if strings.TrimSpace(endRaw) != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(endRaw)); err == nil {
			if parsed.Before(startAt) {
				parsed = startAt
			}
			endAt = &parsed
			isRunning = false
			dur = parsed.Sub(startAt).Seconds()
		}
	}
	if isRunning && !startAt.IsZero() {
		if now.After(startAt) {
			dur = now.Sub(startAt).Seconds()
		}
	}
	dur = math.Round(dur*1000) / 1000

	obj := model.Object{
		"id":               item.ID,
		"revision":         item.Revision,
		"title":            strings.TrimSpace(title),
		"project":          strings.TrimSpace(project),
		"project_color":    strings.TrimSpace(projectColor),
		"start_time":       strings.TrimSpace(startRaw),
		"end_time":         nil,
		"is_running":       isRunning,
		"duration_seconds": dur,
		"updated_at":       item.UpdatedAt,
	}
	if endAt != nil {
		obj["end_time"] = endAt.UTC().Format(time.RFC3339Nano)
	}
	if item.Body != "" {
		obj["body"] = item.Body
	}
	if item.Deleted {
		obj["deleted"] = true
	}
	return obj, startAt, endAt, dur
}

func (s *Server) toolGetTimer(ctx context.Context) CallToolResult {
	now := time.Now()
	sw, err := s.app.TimerState(ctx, now)
	if err != nil {
		return errorResult(err)
	}
	projects, _ := s.app.SavedTimeProjects(ctx)
	var runningElapsed int64
	var runningToday int64
	if sw.Running != nil {
		if startAt, parseErr := time.Parse(time.RFC3339Nano, sw.Running.StartTime); parseErr == nil && now.After(startAt) {
			runningElapsed = int64(now.Sub(startAt).Seconds())
			localNow := now.In(time.Local)
			dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, localNow.Location())
			todayStart := startAt
			if todayStart.Before(dayStart) {
				todayStart = dayStart
			}
			if now.After(todayStart) {
				runningToday = int64(now.Sub(todayStart).Seconds())
			}
		}
	}
	return jsonResult(model.Object{
		"running":                 sw.Running,
		"latest":                  sw.Latest,
		"recent":                  sw.Recent,
		"today_completed_seconds": sw.TodayCompletedSeconds,
		"running_elapsed_seconds": runningElapsed,
		"today_total_seconds":     sw.TodayCompletedSeconds + runningToday,
		"projects":                projects,
	})
}

func (s *Server) toolStartTimer(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeTime(principal, "item.create", "item.update"); err != nil {
		return errorResult(err)
	}
	var cmd app.TimerCommand
	if err := decodeArgs(rawArgs, &cmd); err != nil {
		return errorResult(err)
	}
	res, err := s.app.ChangeTimer(ctx, true, cmd, time.Now())
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}

func (s *Server) toolStopTimer(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeTime(principal, "item.update"); err != nil {
		return errorResult(err)
	}
	var cmd app.TimerCommand
	if err := decodeArgs(rawArgs, &cmd); err != nil {
		return errorResult(err)
	}
	res, err := s.app.ChangeTimer(ctx, false, cmd, time.Now())
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}

func (s *Server) toolListTimeEntries(ctx context.Context, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		Start          string `json:"start"`
		End            string `json:"end"`
		Project        string `json:"project"`
		Query          string `json:"query"`
		RunningOnly    bool   `json:"running_only"`
		IncludeDeleted bool   `json:"include_deleted"`
		Limit          int    `json:"limit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	startBound, hasStart, err := parseTimeBound(in.Start, false)
	if err != nil {
		return errorResult(err)
	}
	endBound, hasEnd, err := parseTimeBound(in.End, true)
	if err != nil {
		return errorResult(err)
	}
	if hasStart && hasEnd && !startBound.Before(endBound) {
		return errorResult(&model.Error{Code: "invalid_range", Message: "end must follow start"})
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}

	var allItems []model.Item
	cursor := ""
	for {
		page, err := s.app.Items(ctx, app.Query{
			StreamID: "time_entries",
			Deleted:  in.IncludeDeleted,
			Limit:    500,
			Cursor:   cursor,
		})
		if err != nil {
			return errorResult(err)
		}
		allItems = append(allItems, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(allItems) >= 5000 {
			break
		}
		cursor = *page.NextCursor
	}

	now := time.Now()
	needle := strings.ToLower(strings.TrimSpace(in.Query))
	projectFilter := strings.ToLower(strings.TrimSpace(in.Project))

	type projAgg struct {
		Name       string  `json:"name"`
		Color      string  `json:"color"`
		Seconds    float64 `json:"duration_seconds"`
		EntryCount int     `json:"entry_count"`
	}
	projTotals := map[string]*projAgg{}
	var totalSeconds float64
	matchedCount := 0
	entries := make([]model.Object, 0, limit)

	for _, item := range allItems {
		obj, startAt, endAt, dur := formatTimeEntryObject(item, now)
		if startAt.IsZero() {
			continue
		}
		isRunning := endAt == nil
		if in.RunningOnly && !isRunning {
			continue
		}
		proj, _ := obj["project"].(string)
		if projectFilter != "" && strings.ToLower(proj) != projectFilter {
			continue
		}
		if needle != "" {
			title, _ := obj["title"].(string)
			haystack := strings.ToLower(title + " " + proj + " " + item.Body)
			if !strings.Contains(haystack, needle) {
				continue
			}
		}

		effEnd := now
		if endAt != nil {
			effEnd = *endAt
		} else if effEnd.Before(startAt) {
			effEnd = startAt
		}
		if hasStart && effEnd.Before(startBound) {
			continue
		}
		if hasEnd && !startAt.Before(endBound) {
			continue
		}

		summaryDur := dur
		if hasStart || hasEnd {
			cs := startAt
			if hasStart && cs.Before(startBound) {
				cs = startBound
			}
			ce := effEnd
			if hasEnd && ce.After(endBound) {
				ce = endBound
			}
			if ce.After(cs) {
				summaryDur = math.Round(ce.Sub(cs).Seconds()*1000) / 1000
			} else {
				summaryDur = 0
			}
		}

		matchedCount++
		totalSeconds += summaryDur
		pName := proj
		pColor, _ := obj["project_color"].(string)
		if pName == "" {
			pName = "No project"
			pColor = "#757780"
		}
		pKey := strings.ToLower(pName)
		agg := projTotals[pKey]
		if agg == nil {
			agg = &projAgg{Name: pName, Color: pColor}
			projTotals[pKey] = agg
		}
		agg.Seconds = math.Round((agg.Seconds+summaryDur)*1000) / 1000
		agg.EntryCount++

		if len(entries) < limit {
			entries = append(entries, obj)
		}
	}

	byProject := make([]*projAgg, 0, len(projTotals))
	for _, agg := range projTotals {
		byProject = append(byProject, agg)
	}
	sort.Slice(byProject, func(i, j int) bool {
		if byProject[i].Seconds != byProject[j].Seconds {
			return byProject[i].Seconds > byProject[j].Seconds
		}
		return strings.ToLower(byProject[i].Name) < strings.ToLower(byProject[j].Name)
	})

	projects, _ := s.app.SavedTimeProjects(ctx)
	return jsonResult(model.Object{
		"entries":   entries,
		"count":     len(entries),
		"truncated": matchedCount > len(entries),
		"summary": model.Object{
			"total_seconds": math.Round(totalSeconds*1000) / 1000,
			"entry_count":   matchedCount,
			"by_project":    byProject,
		},
		"projects": projects,
	})
}

func (s *Server) toolCreateTimeEntry(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeTime(principal, "item.create"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Title           string          `json:"title"`
		StartTime       string          `json:"start_time"`
		EndTime         json.RawMessage `json:"end_time"`
		DurationSeconds *float64        `json:"duration_seconds"`
		Project         string          `json:"project"`
		ProjectColor    string          `json:"project_color"`
		Body            string          `json:"body"`
		ItemID          string          `json:"item_id"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	startAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(in.StartTime))
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_time", Message: "start_time must be RFC3339 with timezone"})
	}
	var endVal any = nil
	if len(bytes.TrimSpace(in.EndTime)) > 0 && !bytes.Equal(bytes.TrimSpace(in.EndTime), []byte("null")) {
		var endStr string
		if err := json.Unmarshal(in.EndTime, &endStr); err != nil {
			return errorResult(&model.Error{Code: "invalid_time", Message: "end_time must be RFC3339 string or null"})
		}
		if strings.TrimSpace(endStr) != "" {
			endAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(endStr))
			if parseErr != nil {
				return errorResult(&model.Error{Code: "invalid_time", Message: "end_time must be RFC3339 with timezone"})
			}
			endVal = endAt.UTC().Format(time.RFC3339Nano)
		}
	} else if in.DurationSeconds != nil {
		if *in.DurationSeconds < 0 {
			return errorResult(&model.Error{Code: "invalid_range", Message: "duration_seconds must be >= 0"})
		}
		endAt := startAt.Add(time.Duration(*in.DurationSeconds * float64(time.Second)))
		endVal = endAt.UTC().Format(time.RFC3339Nano)
	}

	project := strings.TrimSpace(in.Project)
	projectColor := s.app.ResolveTimeProjectColor(ctx, project, in.ProjectColor)
	itemID := stripItemPrefix(strings.TrimSpace(in.ItemID))
	if itemID == "" {
		itemID = "time_entries:" + app.ID()
	}
	fields := model.Object{
		"title":         strings.TrimSpace(in.Title),
		"start_time":    startAt.UTC().Format(time.RFC3339Nano),
		"end_time":      endVal,
		"project":       project,
		"project_color": projectColor,
	}
	op := model.Operation{
		ID:            app.ID(),
		DeviceID:      principal.DeviceID(),
		Kind:          "item.create",
		ItemID:        itemID,
		BaseRevision:  "",
		SchemaVersion: 1,
		EditedAt:      app.Now(),
		Dependencies:  []string{},
		Payload: model.Object{
			"stream_id": "time_entries",
			"fields":    fields,
			"body":      in.Body,
		},
	}
	res, err := s.app.Apply(ctx, op)
	if err != nil {
		return errorResult(err)
	}
	out := model.Object{
		"status":   res.Status,
		"revision": res.Revision,
		"item":     res.Item,
	}
	if res.Item != nil {
		entry, _, _, _ := formatTimeEntryObject(*res.Item, time.Now())
		out["entry"] = entry
	}
	return jsonResult(out)
}

func (s *Server) toolUpdateTimeEntry(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeTime(principal, "item.update"); err != nil {
		return errorResult(err)
	}
	var in struct {
		ID              string          `json:"id"`
		BaseRevision    string          `json:"base_revision"`
		Title           *string         `json:"title"`
		Project         *string         `json:"project"`
		ProjectColor    *string         `json:"project_color"`
		StartTime       *string         `json:"start_time"`
		EndTime         json.RawMessage `json:"end_time"`
		DurationSeconds *float64        `json:"duration_seconds"`
		Body            *string         `json:"body"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	itemID := stripItemPrefix(strings.TrimSpace(in.ID))
	if itemID == "" {
		sw, swErr := s.app.TimerState(ctx, time.Now())
		if swErr != nil {
			return errorResult(swErr)
		}
		if sw.Running == nil {
			return errorResult(&model.Error{Code: "not_found", Message: "No active timer is running; supply id to edit a specific time entry"})
		}
		itemID = sw.Running.ID
	}
	current, err := s.app.Item(ctx, itemID, "")
	if err != nil {
		return errorResult(err)
	}
	if current.StreamID != "time_entries" {
		return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("Item %q belongs to stream %q, not 'time_entries'", itemID, current.StreamID)})
	}
	baseRev := strings.TrimSpace(in.BaseRevision)
	if baseRev == "" {
		baseRev = current.Revision
	}

	fields := model.Object{}
	if in.Title != nil {
		fields["title"] = strings.TrimSpace(*in.Title)
	}
	if in.Project != nil {
		proj := strings.TrimSpace(*in.Project)
		fields["project"] = proj
		explicitColor := ""
		if in.ProjectColor != nil {
			explicitColor = *in.ProjectColor
		}
		fields["project_color"] = s.app.ResolveTimeProjectColor(ctx, proj, explicitColor)
	} else if in.ProjectColor != nil {
		existingProj, _ := current.Fields["project"].(string)
		if strings.TrimSpace(existingProj) == "" {
			fields["project_color"] = ""
		} else {
			fields["project_color"] = s.app.ResolveTimeProjectColor(ctx, existingProj, *in.ProjectColor)
		}
	}

	effectiveStartRaw, _ := current.Fields["start_time"].(string)
	if in.StartTime != nil {
		parsedStart, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(*in.StartTime))
		if parseErr != nil {
			return errorResult(&model.Error{Code: "invalid_time", Message: "start_time must be RFC3339 with timezone"})
		}
		effectiveStartRaw = parsedStart.UTC().Format(time.RFC3339Nano)
		fields["start_time"] = effectiveStartRaw
	}

	hasEndArg := len(bytes.TrimSpace(in.EndTime)) > 0
	if hasEndArg {
		if bytes.Equal(bytes.TrimSpace(in.EndTime), []byte("null")) {
			fields["end_time"] = nil
		} else {
			var endStr string
			if err := json.Unmarshal(in.EndTime, &endStr); err != nil {
				return errorResult(&model.Error{Code: "invalid_time", Message: "end_time must be RFC3339 string or null"})
			}
			if strings.TrimSpace(endStr) == "" {
				fields["end_time"] = nil
			} else {
				parsedEnd, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(endStr))
				if parseErr != nil {
					return errorResult(&model.Error{Code: "invalid_time", Message: "end_time must be RFC3339 with timezone"})
				}
				fields["end_time"] = parsedEnd.UTC().Format(time.RFC3339Nano)
			}
		}
	} else if in.DurationSeconds != nil {
		if *in.DurationSeconds < 0 {
			return errorResult(&model.Error{Code: "invalid_range", Message: "duration_seconds must be >= 0"})
		}
		startAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(effectiveStartRaw))
		if parseErr != nil {
			return errorResult(&model.Error{Code: "invalid_time", Message: "Current entry has invalid start_time"})
		}
		fields["end_time"] = startAt.Add(time.Duration(*in.DurationSeconds * float64(time.Second))).UTC().Format(time.RFC3339Nano)
	}

	payload := model.Object{}
	if len(fields) > 0 {
		payload["fields"] = fields
	}
	if in.Body != nil {
		payload["body"] = *in.Body
	}
	if len(payload) == 0 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "Provide at least one field to update"})
	}

	res, err := s.app.Apply(ctx, model.Operation{
		ID:            app.ID(),
		DeviceID:      principal.DeviceID(),
		Kind:          "item.update",
		ItemID:        itemID,
		BaseRevision:  baseRev,
		SchemaVersion: 1,
		EditedAt:      app.Now(),
		Dependencies:  []string{},
		Payload:       payload,
	})
	if err != nil {
		return errorResult(err)
	}
	out := model.Object{
		"status":   res.Status,
		"revision": res.Revision,
		"item":     res.Item,
	}
	if res.Item != nil {
		entry, _, _, _ := formatTimeEntryObject(*res.Item, time.Now())
		out["entry"] = entry
	}
	return jsonResult(out)
}

func (s *Server) toolDeleteTimeEntry(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeTime(principal, "item.delete"); err != nil {
		return errorResult(err)
	}
	var in struct {
		ID           string `json:"id"`
		BaseRevision string `json:"base_revision"`
		Confirmed    bool   `json:"confirmed"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	itemID := stripItemPrefix(strings.TrimSpace(in.ID))
	if itemID == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "id is required"})
	}
	current, err := s.app.Item(ctx, itemID, "")
	if err != nil {
		return errorResult(err)
	}
	if current.StreamID != "time_entries" {
		return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("Item %q belongs to stream %q, not 'time_entries'", itemID, current.StreamID)})
	}
	baseRev := strings.TrimSpace(in.BaseRevision)
	if baseRev == "" {
		baseRev = current.Revision
	}
	res, err := s.app.Apply(ctx, model.Operation{
		ID:            app.ID(),
		DeviceID:      principal.DeviceID(),
		Kind:          "item.delete",
		ItemID:        itemID,
		BaseRevision:  baseRev,
		SchemaVersion: 1,
		EditedAt:      app.Now(),
		Dependencies:  []string{},
		Payload:       model.Object{"confirmed": in.Confirmed},
	})
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}

func (s *Server) toolUpdateTimeProjects(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeTime(principal, "item.update"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Action        string `json:"action"`
		Name          string `json:"name"`
		NewName       string `json:"new_name"`
		Color         string `json:"color"`
		UpdateEntries bool   `json:"update_entries"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	name := strings.TrimSpace(in.Name)
	if len(name) > 120 {
		name = name[:120]
	}
	if name == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "name is required"})
	}

	projects, _ := s.app.SavedTimeProjects(ctx)
	idx := -1
	for i, p := range projects {
		if strings.EqualFold(p.Name, name) {
			idx = i
			break
		}
	}

	targetName := name
	var targetColor string

	switch action {
	case "upsert":
		color := app.NormalizeProjectColor(in.Color, name)
		if idx >= 0 {
			if strings.TrimSpace(in.Color) != "" {
				projects[idx].Color = color
			}
			projects[idx].Name = name
			projects[idx].Archived = false
			targetColor = projects[idx].Color
		} else {
			projects = append([]app.TimeProject{{Name: name, Color: color}}, projects...)
			targetColor = color
		}

	case "rename":
		newName := strings.TrimSpace(in.NewName)
		if len(newName) > 120 {
			newName = newName[:120]
		}
		if newName == "" {
			return errorResult(&model.Error{Code: "invalid_request", Message: "new_name is required for action='rename'"})
		}
		targetName = newName
		color := ""
		if idx >= 0 {
			color = projects[idx].Color
			projects = append(projects[:idx], projects[idx+1:]...)
		}
		if strings.TrimSpace(in.Color) != "" {
			color = app.NormalizeProjectColor(in.Color, newName)
		} else if color == "" {
			color = app.NormalizeProjectColor("", newName)
		}
		targetColor = color
		// Remove any existing destination collision before inserting renamed project.
		filtered := make([]app.TimeProject, 0, len(projects)+1)
		filtered = append(filtered, app.TimeProject{Name: newName, Color: color})
		for _, p := range projects {
			if !strings.EqualFold(p.Name, newName) {
				filtered = append(filtered, p)
			}
		}
		projects = filtered

	case "archive", "unarchive":
		archived := action == "archive"
		if idx >= 0 {
			projects[idx].Archived = archived
			targetColor = projects[idx].Color
		} else {
			color := app.NormalizeProjectColor(in.Color, name)
			projects = append(projects, app.TimeProject{Name: name, Color: color, Archived: archived})
			targetColor = color
		}

	case "delete":
		if idx >= 0 {
			projects = append(projects[:idx], projects[idx+1:]...)
		}

	default:
		return errorResult(&model.Error{Code: "invalid_request", Message: "action must be one of: upsert, rename, archive, unarchive, delete"})
	}

	saved, rev, err := s.app.SaveTimeProjects(ctx, principal.DeviceID(), projects)
	if err != nil {
		return errorResult(err)
	}

	updatedEntries := 0
	if in.UpdateEntries && (action == "rename" || action == "upsert") {
		cursor := ""
		for {
			page, err := s.app.Items(ctx, app.Query{StreamID: "time_entries", Limit: 500, Cursor: cursor})
			if err != nil {
				return errorResult(err)
			}
			for _, item := range page.Items {
				proj, _ := item.Fields["project"].(string)
				if !strings.EqualFold(strings.TrimSpace(proj), name) {
					continue
				}
				oldColor, _ := item.Fields["project_color"].(string)
				if proj == targetName && strings.EqualFold(oldColor, targetColor) {
					continue
				}
				_, err := s.app.Apply(ctx, model.Operation{
					ID:            app.ID(),
					DeviceID:      principal.DeviceID(),
					Kind:          "item.update",
					ItemID:        item.ID,
					BaseRevision:  item.Revision,
					SchemaVersion: 1,
					EditedAt:      app.Now(),
					Dependencies:  []string{},
					Payload: model.Object{
						"fields": model.Object{
							"project":       targetName,
							"project_color": targetColor,
						},
					},
				})
				if err != nil {
					return errorResult(err)
				}
				updatedEntries++
			}
			if page.NextCursor == nil || *page.NextCursor == "" {
				break
			}
			cursor = *page.NextCursor
		}
	}

	return jsonResult(model.Object{
		"status":          "saved",
		"action":          action,
		"revision":        rev,
		"projects":        saved,
		"updated_entries": updatedEntries,
	})
}
