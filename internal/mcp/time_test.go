package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/auth"
)

func TestTimeTrackingToolsAndProjects(t *testing.T) {
	s, _ := newTestServer(t)
	owner := Principal{Owner: true}
	readOnly := Principal{}
	timeEditor := Principal{
		Agent: &auth.Agent{
			ID:      "time-agent",
			Name:    "Time Bot",
			Streams: []string{"time_entries"},
			Actions: []string{"item.create", "item.update"},
		},
	}
	timeFullAgent := Principal{
		Agent: &auth.Agent{
			ID:      "time-full-agent",
			Name:    "Full Time Bot",
			Streams: []string{"time_entries"},
			Actions: []string{"item.create", "item.update", "item.delete"},
		},
	}

	// 1. Read-only caller can read get_timer, list_time_entries, and osl://timer, but cannot mutate.
	res, timerBody := decodeToolResult(t, rpcCall(t, s, readOnly, 1, "tools/call", map[string]any{
		"name":      "get_timer",
		"arguments": map[string]any{},
	}))
	if res.IsError || timerBody["today_completed_seconds"] == nil {
		t.Fatalf("read-only get_timer failed: %+v", res)
	}
	if resp := rpcCall(t, s, readOnly, 2, "resources/read", map[string]any{"uri": "osl://timer"}); resp.Error != nil {
		t.Fatalf("resources/read osl://timer failed: %+v", resp.Error)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, readOnly, 3, "tools/call", map[string]any{
		"name":      "create_time_entry",
		"arguments": map[string]any{"start_time": "2026-12-28T09:00:00Z"},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "owner_required") {
		t.Fatalf("expected owner_required for unauthenticated create_time_entry, got %+v", res)
	}

	// 2. Scoped time agent can create/upsert saved projects (stored in time_projects preference).
	res, projBody := decodeToolResult(t, rpcCall(t, s, timeEditor, 4, "tools/call", map[string]any{
		"name": "update_time_projects",
		"arguments": map[string]any{
			"action": "upsert",
			"name":   "Open Source Life",
			"color":  "#036c4a",
		},
	}))
	if res.IsError || projBody["status"] != "saved" {
		t.Fatalf("update_time_projects upsert failed: %+v", res)
	}

	// 3. start_timer auto-resolves saved project_color, and stop_timer can refine title/body atomically.
	res, started := decodeToolResult(t, rpcCall(t, s, timeEditor, 5, "tools/call", map[string]any{
		"name": "start_timer",
		"arguments": map[string]any{
			"title":      "MCP upgrade",
			"project":    "Open Source Life",
			"start_time": "2026-12-28T10:00:00Z",
		},
	}))
	if res.IsError {
		t.Fatalf("start_timer failed: %+v", res)
	}
	runningObj := started["running"].(map[string]any)
	if runningObj["project_color"] != "#036c4a" {
		t.Fatalf("expected saved project color #036c4a, got %+v", runningObj)
	}
	startedID := runningObj["id"].(string)

	// 3b. update_time_entry with no id edits the currently running active timer directly (start_time, title, project, body).
	res, editedActive := decodeToolResult(t, rpcCall(t, s, timeEditor, 55, "tools/call", map[string]any{
		"name": "update_time_entry",
		"arguments": map[string]any{
			"title":      "MCP upgrade (edited live)",
			"start_time": "2026-12-28T09:45:00Z",
			"body":       "Adjusted start 15m earlier while running.",
		},
	}))
	if res.IsError {
		t.Fatalf("update_time_entry on active timer failed: %+v", res)
	}
	activeEntry := editedActive["entry"].(map[string]any)
	if activeEntry["id"] != startedID || activeEntry["is_running"] != true || activeEntry["start_time"] != "2026-12-28T09:45:00Z" || activeEntry["title"] != "MCP upgrade (edited live)" {
		t.Fatalf("unexpected edited active timer: %+v", activeEntry)
	}

	res, stopped := decodeToolResult(t, rpcCall(t, s, timeEditor, 6, "tools/call", map[string]any{
		"name": "stop_timer",
		"arguments": map[string]any{
			"id":       startedID,
			"end_time": "2026-12-28T11:30:00Z",
			"title":    "MCP time tools",
			"body":     "Implemented CRUD + projects.",
		},
	}))
	if res.IsError {
		t.Fatalf("stop_timer failed: %+v", res)
	}
	if stopped["running"] != nil {
		t.Fatalf("expected no running timer after stop: %+v", stopped)
	}

	// 4. create_time_entry supports duration_seconds convenience and auto-resolves color.
	res, manual := decodeToolResult(t, rpcCall(t, s, timeEditor, 7, "tools/call", map[string]any{
		"name": "create_time_entry",
		"arguments": map[string]any{
			"title":            "Code review",
			"project":          "Open Source Life",
			"start_time":       "2026-12-28T12:00:00Z",
			"duration_seconds": 1800,
		},
	}))
	if res.IsError {
		t.Fatalf("create_time_entry failed: %+v", res)
	}
	manualEntry := manual["entry"].(map[string]any)
	manualID := manualEntry["id"].(string)
	if manualEntry["end_time"] != "2026-12-28T12:30:00Z" || manualEntry["duration_seconds"].(float64) != 1800 || manualEntry["project_color"] != "#036c4a" {
		t.Fatalf("unexpected manual entry: %+v", manualEntry)
	}

	// 5. update_time_entry edits fields without requiring base_revision, supports duration_seconds, and supports clearing end_time to resume.
	res, updated := decodeToolResult(t, rpcCall(t, s, timeEditor, 8, "tools/call", map[string]any{
		"name": "update_time_entry",
		"arguments": map[string]any{
			"id":               manualID,
			"title":            "Deep code review",
			"duration_seconds": 2700,
			"body":             "Checked edge cases.",
		},
	}))
	if res.IsError {
		t.Fatalf("update_time_entry failed: %+v", res)
	}
	updEntry := updated["entry"].(map[string]any)
	if updEntry["title"] != "Deep code review" || updEntry["end_time"] != "2026-12-28T12:45:00Z" || updEntry["duration_seconds"].(float64) != 2700 {
		t.Fatalf("unexpected updated entry: %+v", updEntry)
	}

	// Clear end_time (null) to resume running, then restore end_time.
	res, resumed := decodeToolResult(t, rpcCall(t, s, timeEditor, 9, "tools/call", map[string]any{
		"name": "update_time_entry",
		"arguments": map[string]any{
			"id":       manualID,
			"end_time": nil,
		},
	}))
	if res.IsError || resumed["entry"].(map[string]any)["is_running"] != true {
		t.Fatalf("expected entry to resume running on end_time=null: %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, timeEditor, 10, "tools/call", map[string]any{
		"name": "update_time_entry",
		"arguments": map[string]any{
			"id":       manualID,
			"end_time": "2026-12-28T12:45:00Z",
		},
	}))
	if res.IsError {
		t.Fatalf("restoring end_time failed: %+v", res)
	}

	// 6. Rename project with update_entries=true updates both saved projects and matching time entries.
	res, renamed := decodeToolResult(t, rpcCall(t, s, timeEditor, 11, "tools/call", map[string]any{
		"name": "update_time_projects",
		"arguments": map[string]any{
			"action":         "rename",
			"name":           "Open Source Life",
			"new_name":       "OSL Core",
			"color":          "#0056d2",
			"update_entries": true,
		},
	}))
	if res.IsError || renamed["updated_entries"].(float64) != 2 {
		t.Fatalf("expected 2 entries updated on project rename, got %+v", renamed)
	}

	// 7. list_time_entries filters by date range & project and summarizes duration_seconds accurately.
	res, listed := decodeToolResult(t, rpcCall(t, s, readOnly, 12, "tools/call", map[string]any{
		"name": "list_time_entries",
		"arguments": map[string]any{
			"start":   "2026-12-28",
			"end":     "2026-12-28",
			"project": "OSL Core",
		},
	}))
	if res.IsError {
		t.Fatalf("list_time_entries failed: %+v", res)
	}
	summary := listed["summary"].(map[string]any)
	// 1.75h (6300s) + 0.75h (2700s) = 9000s
	if summary["entry_count"].(float64) != 2 || summary["total_seconds"].(float64) != 9000 {
		t.Fatalf("unexpected time summary: %+v", summary)
	}

	// 8. v_time_entries SQL view exposes project, project_color, is_running, computed duration_seconds, revision, body.
	res, sqlBody := decodeToolResult(t, rpcCall(t, s, readOnly, 13, "tools/call", map[string]any{
		"name": "query_streams",
		"arguments": map[string]any{
			"sql":    "SELECT project, project_color, COUNT(*) AS n, SUM(duration_seconds) AS secs FROM v_time_entries WHERE is_running = 0 GROUP BY project, project_color",
			"params": []any{},
		},
	}))
	if res.IsError || sqlBody["row_count"].(float64) != 1 {
		t.Fatalf("v_time_entries SQL failed: %+v", res)
	}
	row := sqlBody["rows"].([]any)[0].(map[string]any)
	if row["project"] != "OSL Core" || row["project_color"] != "#0056d2" || row["secs"].(float64) != 9000 {
		t.Fatalf("unexpected v_time_entries row: %+v", row)
	}

	// 9. delete_time_entry enforces item.delete grant and confirmed=true.
	res, _ = decodeToolResult(t, rpcCall(t, s, timeEditor, 14, "tools/call", map[string]any{
		"name":      "delete_time_entry",
		"arguments": map[string]any{"id": manualID, "confirmed": true},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "source_owned") {
		t.Fatalf("expected source_owned for agent without item.delete, got %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, timeFullAgent, 15, "tools/call", map[string]any{
		"name":      "delete_time_entry",
		"arguments": map[string]any{"id": manualID, "confirmed": false},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "review_required") {
		t.Fatalf("expected review_required when confirmed=false, got %+v", res)
	}
	res, delBody := decodeToolResult(t, rpcCall(t, s, timeFullAgent, 16, "tools/call", map[string]any{
		"name":      "delete_time_entry",
		"arguments": map[string]any{"id": manualID, "confirmed": true},
	}))
	if res.IsError || delBody["status"] != "accepted" {
		t.Fatalf("delete_time_entry failed: %+v", res)
	}

	// 10. Owner preference tools (get_preferences / update_preference) work in direct mode and are blocked for non-owners.
	res, _ = decodeToolResult(t, rpcCall(t, s, timeFullAgent, 17, "tools/call", map[string]any{
		"name":      "update_preference",
		"arguments": map[string]any{"key": "timeline", "value": map[string]any{"density": "compact"}},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "owner_required") {
		t.Fatalf("expected owner_required for agent update_preference, got %+v", res)
	}
	res, prefUpd := decodeToolResult(t, rpcCall(t, s, owner, 18, "tools/call", map[string]any{
		"name":      "update_preference",
		"arguments": map[string]any{"key": "timeline", "value": map[string]any{"density": "compact"}},
	}))
	if res.IsError || prefUpd["status"] != "accepted" {
		t.Fatalf("owner update_preference failed: %+v", res)
	}
	res, prefGet := decodeToolResult(t, rpcCall(t, s, owner, 19, "tools/call", map[string]any{
		"name":      "get_preferences",
		"arguments": map[string]any{"key": "timeline"},
	}))
	if res.IsError {
		t.Fatalf("owner get_preferences failed: %+v", res)
	}
	rawPref, _ := json.Marshal(prefGet)
	if !strings.Contains(string(rawPref), "compact") {
		t.Fatalf("expected saved preference value, got %s", rawPref)
	}
}
