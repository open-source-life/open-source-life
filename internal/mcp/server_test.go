package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/journal"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func seedTestWeek(t *testing.T, ctx context.Context, a *app.App) {
	t.Helper()
	cfg := journal.SiteConfig{
		Site:     "https://open-source-life.com/",
		Author:   "Researcher",
		Days:     []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		TimeZone: "UTC",
		Measures: map[string]journal.Measure{
			"focus_time": {Name: "Focus time", Unit: "s", Summary: "sum", Chart: "bar"},
		},
	}
	if _, err := a.Store.DB.ExecContext(ctx, "INSERT INTO preferences(key,json) VALUES(?,?)",
		"journal", app.JSON(model.Object{"revision": "pref-1", "value": cfg})); err != nil {
		t.Fatal(err)
	}
	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	v := 4200.0
	week := journal.Week{
		Title:      "Weekly Focus Protocol",
		Hypothesis: "Single-tasking raises daily focus time.",
		Method:     "Work in uninterrupted blocks.",
		Metrics: []journal.Metric{{
			Key:    "focus_time",
			Values: []*float64{&v, nil, nil, nil, nil, nil, nil},
		}},
	}
	item, err := journal.WeekToItem("2026-w51", week, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}
}

func newTestServer(t *testing.T) (*Server, *app.App) {
	t.Helper()
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	application, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}
	seedTestWeek(t, ctx, application)
	return New(Config{App: application}), application
}

func rpcCall(t *testing.T, s *Server, p Principal, id int, method string, params any) rpcResponse {
	t.Helper()
	reqObj := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		reqObj["params"] = params
	}
	raw, _ := json.Marshal(reqObj)
	out, err := s.HandleRaw(context.Background(), p, raw)
	if err != nil {
		t.Fatalf("HandleRaw(%s): %v", method, err)
	}
	var resp rpcResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("unmarshal response for %s: %v (%s)", method, err, out)
	}
	return resp
}

func decodeToolResult(t *testing.T, resp rpcResponse) (CallToolResult, map[string]any) {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", resp.Error)
	}
	b, _ := json.Marshal(resp.Result)
	var res CallToolResult
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("unmarshal tool result: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("empty tool content")
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(res.Content[0].Text), &body)
	return res, body
}

func TestLifecycleAndDiscovery(t *testing.T) {
	s, _ := newTestServer(t)

	// Initialize negotiates supported protocol version (and defaults to 2025-11-25 for unsupported versions).
	resp := rpcCall(t, s, Principal{}, 1, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if resp.Error != nil {
		t.Fatalf("initialize error: %+v", resp.Error)
	}
	raw, _ := json.Marshal(resp.Result)
	if !strings.Contains(string(raw), `"protocolVersion":"2025-06-18"`) || !strings.Contains(string(raw), `"open-source-life"`) {
		t.Fatalf("unexpected initialize result: %s", raw)
	}
	respDefault := rpcCall(t, s, Principal{}, 101, "initialize", map[string]any{"protocolVersion": "2024-11-05"})
	rawDefault, _ := json.Marshal(respDefault.Result)
	if !strings.Contains(string(rawDefault), `"protocolVersion":"2025-11-25"`) {
		t.Fatalf("expected fallback to 2025-11-25, got: %s", rawDefault)
	}

	// Notification produces no output.
	notifOut, err := s.HandleRaw(context.Background(), Principal{}, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if err != nil || len(notifOut) != 0 {
		t.Fatalf("expected empty response for notification, got %q (%v)", notifOut, err)
	}

	// Ping succeeds.
	if resp := rpcCall(t, s, Principal{}, 2, "ping", nil); resp.Error != nil {
		t.Fatalf("ping failed: %+v", resp.Error)
	}

	// Tools list is principal-scoped: public sees read tools (with Title & outputSchema) and NOT write/owner tools.
	publicToolsResp := rpcCall(t, s, Principal{}, 3, "tools/list", nil)
	if publicToolsResp.Error != nil {
		t.Fatalf("tools/list failed: %+v", publicToolsResp.Error)
	}
	ptb, _ := json.Marshal(publicToolsResp.Result)
	for _, want := range []string{"list_streams", "search", "fetch", "query_streams", "get_timeline", "get_journal", `"title":"Search Wiki \u0026 Life Archive"`, `"outputSchema"`} {
		if !strings.Contains(string(ptb), want) {
			t.Fatalf("public tools/list missing %s", want)
		}
	}
	for _, forbidden := range []string{`"create_item"`, `"delete_item"`, `"get_mesh_status"`, `"push_source_batch"`} {
		if strings.Contains(string(ptb), forbidden) {
			t.Fatalf("public tools/list should not expose %s", forbidden)
		}
	}

	// Owner sees write & owner tools.
	ownerToolsResp := rpcCall(t, s, Principal{Owner: true}, 30, "tools/list", nil)
	otb, _ := json.Marshal(ownerToolsResp.Result)
	for _, want := range []string{`"create_item"`, `"update_item"`, `"delete_item"`, `"get_mesh_status"`, `"query_streams"`} {
		if !strings.Contains(string(otb), want) {
			t.Fatalf("owner tools/list missing %s", want)
		}
	}

	// Unknown method returns -32601.
	badMethod := rpcCall(t, s, Principal{}, 4, "no/such_method", nil)
	if badMethod.Error == nil || badMethod.Error.Code != ErrCodeMethodNotFound {
		t.Fatalf("expected method not found, got %+v", badMethod)
	}

	// Batch request returns array of responses (skipping notifications).
	batch := `[{"jsonrpc":"2.0","id":10,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":11,"method":"ping"}]`
	batchOut, err := s.HandleRaw(context.Background(), Principal{}, []byte(batch))
	if err != nil {
		t.Fatal(err)
	}
	var batchResps []rpcResponse
	if err := json.Unmarshal(batchOut, &batchResps); err != nil || len(batchResps) != 2 {
		t.Fatalf("unexpected batch output: %s (%v)", batchOut, err)
	}
}

func TestReadWriteAndAuthorization(t *testing.T) {
	s, _ := newTestServer(t)
	owner := Principal{Owner: true}
	public := Principal{}
	noteAgent := Principal{
		Agent: &auth.Agent{
			ID:      "agent-1",
			Name:    "Timer Bot",
			Streams: []string{"time_entries"},
			Actions: []string{"item.create", "item.update"},
		},
	}

	// Public caller can read streams, schemas, journal.
	res, body := decodeToolResult(t, rpcCall(t, s, public, 1, "tools/call", map[string]any{
		"name":      "list_streams",
		"arguments": map[string]any{"origin": "authored"},
	}))
	if res.IsError || body["registry_version"] == "" {
		t.Fatalf("list_streams failed: %+v", res)
	}

	res, _ = decodeToolResult(t, rpcCall(t, s, public, 2, "tools/call", map[string]any{
		"name":      "get_schema",
		"arguments": map[string]any{"ref": "document.v1.json"},
	}))
	if res.IsError || !strings.Contains(res.Content[0].Text, `"title"`) {
		t.Fatalf("get_schema failed: %+v", res)
	}

	res, _ = decodeToolResult(t, rpcCall(t, s, public, 3, "tools/call", map[string]any{
		"name":      "get_journal",
		"arguments": map[string]any{"format": "llms"},
	}))
	if res.IsError || !strings.Contains(res.Content[0].Text, "Hypotheses") {
		t.Fatalf("get_journal llms failed: %+v", res)
	}

	// Public caller is blocked from creating items and owner-only tools.
	res, _ = decodeToolResult(t, rpcCall(t, s, public, 4, "tools/call", map[string]any{
		"name": "create_item",
		"arguments": map[string]any{
			"stream_id": "time_entries",
			"fields":    map[string]any{"title": "Blocked", "start_time": "2026-12-27T08:00:00Z"},
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "owner_required") {
		t.Fatalf("expected owner_required for public create_item, got %+v", res)
	}

	res, _ = decodeToolResult(t, rpcCall(t, s, noteAgent, 5, "tools/call", map[string]any{
		"name":      "get_mesh_status",
		"arguments": map[string]any{},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "owner_required") {
		t.Fatalf("expected owner_required for agent get_mesh_status, got %+v", res)
	}

	// Agent can create a time entry in its granted stream.
	res, created := decodeToolResult(t, rpcCall(t, s, noteAgent, 6, "tools/call", map[string]any{
		"name": "create_item",
		"arguments": map[string]any{
			"stream_id": "time_entries",
			"item_id":   "mcp-note-1",
			"fields":    map[string]any{"title": "MCP Field Note", "start_time": "2026-12-27T08:00:00Z"},
			"body":      "Recorded via MCP tool.",
			"edited_at": "2026-12-27T08:00:00Z",
		},
	}))
	if res.IsError {
		t.Fatalf("agent create_item failed: %+v", res)
	}
	rev1, _ := created["revision"].(string)
	if rev1 == "" {
		t.Fatalf("expected revision in create_item result: %+v", created)
	}

	// Agent cannot create a hypothesis outside its granted streams.
	res, _ = decodeToolResult(t, rpcCall(t, s, noteAgent, 7, "tools/call", map[string]any{
		"name": "create_item",
		"arguments": map[string]any{
			"stream_id": "hypotheses",
			"fields":    map[string]any{"title": "Denied hypothesis", "status": "Draft"},
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "source_owned") {
		t.Fatalf("expected source_owned for cross-stream create, got %+v", res)
	}

	// Agent can update its note with current base_revision.
	res, updated := decodeToolResult(t, rpcCall(t, s, noteAgent, 8, "tools/call", map[string]any{
		"name": "update_item",
		"arguments": map[string]any{
			"item_id":       "mcp-note-1",
			"base_revision": rev1,
			"body":          "Updated via MCP.",
			"edited_at":     "2026-12-27T08:05:00Z",
		},
	}))
	if res.IsError {
		t.Fatalf("agent update_item failed: %+v", res)
	}
	rev2, _ := updated["revision"].(string)

	// Public caller can search (clean unified results + graceful notices, no duplicate items/wiki_results), read timeline, list collection, and get record with history.
	res, searchBody := decodeToolResult(t, rpcCall(t, s, public, 9, "tools/call", map[string]any{
		"name":      "search",
		"arguments": map[string]any{"query": "MCP Field Note"},
	}))
	if res.IsError {
		t.Fatalf("search failed: %+v", res)
	}
	if res.StructuredContent == nil {
		t.Fatalf("expected structuredContent on search result")
	}
	if _, dup := searchBody["items"]; dup {
		t.Fatalf("search should not return legacy duplicate items field: %+v", searchBody)
	}
	if results, _ := searchBody["results"].([]any); len(results) == 0 {
		t.Fatalf("expected unified search hit for MCP Field Note, got %+v", searchBody)
	}
	if notices, _ := searchBody["notices"].([]any); len(notices) == 0 {
		t.Fatalf("expected wiki_unavailable notice when wiki is unmounted, got %+v", searchBody)
	}

	// Read-only SQL analytics query over v_time_entries & v_hypotheses (including live duration_seconds).
	res, sqlBody := decodeToolResult(t, rpcCall(t, s, public, 90, "tools/call", map[string]any{
		"name": "query_streams",
		"arguments": map[string]any{
			"sql":    "SELECT id, title, duration_seconds FROM v_time_entries WHERE id = ?",
			"params": []any{"mcp-note-1"},
		},
	}))
	if res.IsError || sqlBody["row_count"].(float64) != 1 {
		t.Fatalf("query_streams failed: %+v", res)
	}
	if rows, _ := sqlBody["rows"].([]any); len(rows) == 1 {
		if row, _ := rows[0].(map[string]any); row != nil {
			if dur, _ := row["duration_seconds"].(float64); dur <= 0 {
				t.Fatalf("expected live duration_seconds > 0 for running time entry in v_time_entries, got %+v", row)
			}
		}
	}
	// SQL security: block writes, pragmas, multi-statement, and private/raw tables.
	for _, badSQL := range []string{
		"DELETE FROM v_time_entries",
		"SELECT * FROM collector_secrets",
		"SELECT * FROM mesh_ops",
		"SELECT * FROM items",
		"SELECT 1; DROP TABLE items",
		"PRAGMA table_info(items)",
	} {
		res, _ = decodeToolResult(t, rpcCall(t, s, owner, 91, "tools/call", map[string]any{
			"name":      "query_streams",
			"arguments": map[string]any{"sql": badSQL},
		}))
		if !res.IsError {
			t.Fatalf("expected query_streams to reject %q, got %+v", badSQL, res)
		}
	}

	res, tlBody := decodeToolResult(t, rpcCall(t, s, public, 10, "tools/call", map[string]any{
		"name": "get_timeline",
		"arguments": map[string]any{
			"start":   "2026-12-27T00:00:00Z",
			"end":     "2026-12-28T00:00:00Z",
			"streams": []string{"time_entries"},
		},
	}))
	if res.IsError {
		t.Fatalf("get_timeline failed: %+v", res)
	}
	if items, _ := tlBody["items"].([]any); len(items) == 0 {
		t.Fatalf("expected timeline record, got %+v", tlBody)
	}

	res, recBody := decodeToolResult(t, rpcCall(t, s, public, 11, "tools/call", map[string]any{
		"name":      "get_record",
		"arguments": map[string]any{"id": "mcp-note-1", "include_history": true},
	}))
	if res.IsError || recBody["history"] == nil {
		t.Fatalf("get_record with history failed: %+v", res)
	}

	// Agent cannot delete without item.delete permission; owner can delete with confirmed=true.
	res, _ = decodeToolResult(t, rpcCall(t, s, noteAgent, 12, "tools/call", map[string]any{
		"name": "delete_item",
		"arguments": map[string]any{
			"item_id":       "mcp-note-1",
			"base_revision": rev2,
			"confirmed":     true,
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "source_owned") {
		t.Fatalf("expected source_owned for agent delete_item, got %+v", res)
	}

	res, delBody := decodeToolResult(t, rpcCall(t, s, owner, 13, "tools/call", map[string]any{
		"name": "delete_item",
		"arguments": map[string]any{
			"item_id":       "mcp-note-1",
			"base_revision": rev2,
			"confirmed":     true,
		},
	}))
	if res.IsError || delBody["status"] == "" {
		t.Fatalf("owner delete_item failed: %+v", res)
	}
}

func TestResourcesAndPrompts(t *testing.T) {
	s, _ := newTestServer(t)
	public := Principal{}

	for _, uri := range []string{"osl://streams", "osl://journal/data", "osl://journal/llms", "osl://schemas/document.v1.json", "osl://streams/hypotheses/items"} {
		resp := rpcCall(t, s, public, 1, "resources/read", map[string]any{"uri": uri})
		if resp.Error != nil {
			t.Fatalf("resources/read %s failed: %+v", uri, resp.Error)
		}
	}

	// Sources resource requires authentication.
	if resp := rpcCall(t, s, public, 2, "resources/read", map[string]any{"uri": "osl://sources"}); resp.Error == nil {
		t.Fatalf("expected error reading osl://sources unauthenticated")
	}

	// Prompts list & get.
	if resp := rpcCall(t, s, public, 3, "prompts/list", nil); resp.Error != nil {
		t.Fatalf("prompts/list failed: %+v", resp.Error)
	}
	if resp := rpcCall(t, s, public, 4, "prompts/get", map[string]any{"name": "weekly_review", "arguments": map[string]string{"week_id": "2026-w51"}}); resp.Error != nil {
		t.Fatalf("prompts/get weekly_review failed: %+v", resp.Error)
	}
	if resp := rpcCall(t, s, public, 5, "prompts/get", map[string]any{"name": "search_archive", "arguments": map[string]string{"topic": "sleep"}}); resp.Error != nil {
		t.Fatalf("prompts/get search_archive failed: %+v", resp.Error)
	}
}

func TestStdioAndHTTPBridge(t *testing.T) {
	s, _ := newTestServer(t)

	// Direct ServeStdio
	in := strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}` + "\n" +
			`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n",
	)
	var out bytes.Buffer
	if err := s.ServeStdio(context.Background(), in, &out, Principal{}); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC response lines, got %d: %s", len(lines), out.String())
	}

	// BridgeStdioToHTTP against HTTPHandler
	var gotAuth string
	ts := httptest.NewServer(s.HTTPHandler(func(r *http.Request) (Principal, int, string) {
		gotAuth = r.Header.Get("Authorization")
		return Principal{Owner: true}, 0, ""
	}))
	defer ts.Close()

	in2 := strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}` + "\n" +
			`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n",
	)
	var out2 bytes.Buffer
	if err := BridgeStdioToHTTP(context.Background(), in2, &out2, ts.URL, "osl_agent_secret", ts.Client()); err != nil {
		t.Fatalf("BridgeStdioToHTTP: %v", err)
	}
	if gotAuth != "Bearer osl_agent_secret" {
		t.Fatalf("expected Bearer token forwarded, got %q", gotAuth)
	}
	lines2 := strings.Split(strings.TrimSpace(out2.String()), "\n")
	if len(lines2) != 2 || !strings.Contains(lines2[1], "list_streams") {
		t.Fatalf("unexpected bridge output: %s", out2.String())
	}
}

func TestRateLimitingStructuredError(t *testing.T) {
	_, application := newTestServer(t)
	s := New(Config{App: application, RateLimitPerMin: 2})
	p := Principal{Owner: true}

	for i := 1; i <= 2; i++ {
		res, _ := decodeToolResult(t, rpcCall(t, s, p, i, "tools/call", map[string]any{"name": "list_streams", "arguments": map[string]any{}}))
		if res.IsError {
			t.Fatalf("call %d unexpectedly failed: %+v", i, res)
		}
	}
	res, errBody := decodeToolResult(t, rpcCall(t, s, p, 3, "tools/call", map[string]any{"name": "list_streams", "arguments": map[string]any{}}))
	if !res.IsError {
		t.Fatalf("expected 3rd call to hit rate limit")
	}
	errObj, _ := errBody["error"].(map[string]any)
	if errObj["code"] != "rate_limited" || errObj["retry_after_seconds"].(float64) < 1 || errObj["rate_limit_reason"] == "" {
		t.Fatalf("unexpected rate limit payload: %+v", errBody)
	}
}

func TestToolProfilesArchiveScopeAndBridgeReconnect(t *testing.T) {
	s, _ := newTestServer(t)

	// wiki profile omits metrics/SQL/mesh tools; metrics profile includes query_streams and omits get_setup_guide.
	wikiResp := rpcCall(t, s, Principal{Owner: true, Profile: "wiki"}, 1, "tools/list", nil)
	wikib, _ := json.Marshal(wikiResp.Result)
	if !strings.Contains(string(wikib), `"assemble_context"`) || strings.Contains(string(wikib), `"query_streams"`) || strings.Contains(string(wikib), `"get_mesh_status"`) {
		t.Fatalf("unexpected wiki profile tools: %s", wikib)
	}
	metResp := rpcCall(t, s, Principal{Owner: true, Profile: "metrics"}, 2, "tools/list", nil)
	metb, _ := json.Marshal(metResp.Result)
	if !strings.Contains(string(metb), `"query_streams"`) || strings.Contains(string(metb), `"assemble_context"`) {
		t.Fatalf("unexpected metrics profile tools: %s", metb)
	}

	// get_self with include_tool_access returns current_tool_access and archive_read.
	res, selfBody := decodeToolResult(t, rpcCall(t, s, Principal{Owner: true, Profile: "wiki"}, 3, "tools/call", map[string]any{
		"name":      "get_self",
		"arguments": map[string]any{"include_tool_access": true},
	}))
	if res.IsError || selfBody["current_tool_access"] == nil {
		t.Fatalf("get_self(include_tool_access=true) failed: %+v", selfBody)
	}

	// Agent without archive:read is rejected on direct record: fetch.
	noArchiveAgent := Principal{Agent: &auth.Agent{ID: "a1", Name: "Wiki Only", Actions: []string{"wiki:read"}}}
	res, _ = decodeToolResult(t, rpcCall(t, s, noArchiveAgent, 4, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": "record:external-1"},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "archive:read") {
		t.Fatalf("expected archive:read denial for external record fetch, got %+v", res)
	}

	// BridgeStdioToHTTPWithRediscover reconnects seamlessly after initial server closes.
	ts1 := httptest.NewServer(s.HTTPHandler(func(r *http.Request) (Principal, int, string) {
		return Principal{Owner: true}, 0, ""
	}))
	url1 := ts1.URL
	ts1.Close() // Simulate restarted local desktop app on dead port

	ts2 := httptest.NewServer(s.HTTPHandler(func(r *http.Request) (Principal, int, string) {
		return Principal{Owner: true}, 0, ""
	}))
	defer ts2.Close()

	var out bytes.Buffer
	err := BridgeStdioToHTTPWithRediscover(
		context.Background(),
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"),
		&out,
		url1,
		"",
		ts2.Client(),
		func(ctx context.Context) (string, string, bool) {
			return ts2.URL, "", true
		},
	)
	if err != nil || !strings.Contains(out.String(), `"result":{}`) {
		t.Fatalf("expected seamless bridge reconnect, got err=%v out=%s", err, out.String())
	}
}

func TestWeeklyHypothesesCompleteExposure(t *testing.T) {
	s, _ := newTestServer(t)
	owner := Principal{Owner: true}

	// Add a draft hypothesis without metrics to verify full get_journal exposes drafts too.
	res, _ := decodeToolResult(t, rpcCall(t, s, owner, 1, "tools/call", map[string]any{
		"name": "create_item",
		"arguments": map[string]any{
			"stream_id": "hypotheses",
			"item_id":   "draft-hyp-1",
			"fields":    map[string]any{"title": "Draft Sleep Idea", "status": "Draft", "hypothesis": "Earlier lights out improves deep sleep."},
		},
	}))
	if res.IsError {
		t.Fatalf("create draft hypothesis failed: %+v", res)
	}

	// 1. SQL v_hypotheses exposes week_id, start_date, end_date, status, hypothesis, method, metrics_json.
	res, sqlBody := decodeToolResult(t, rpcCall(t, s, owner, 2, "tools/call", map[string]any{
		"name": "query_streams",
		"arguments": map[string]any{
			"sql":    "SELECT id, week_id, start_date, end_date, status, hypothesis, metrics_json FROM v_hypotheses WHERE week_id = ?",
			"params": []any{"2026-w51"},
		},
	}))
	if res.IsError || sqlBody["row_count"].(float64) != 1 {
		t.Fatalf("v_hypotheses week_id query failed: %+v", res)
	}
	row := sqlBody["rows"].([]any)[0].(map[string]any)
	if row["week_id"] != "2026-w51" || row["start_date"] == "" || row["end_date"] == "" || row["status"] != "Testing" {
		t.Fatalf("unexpected v_hypotheses row: %+v", row)
	}

	// 2. get_journal(week_id="2026-w51") includes item_id, revision, status, start_date, end_date, and computed metric_summaries.
	res, wkBody := decodeToolResult(t, rpcCall(t, s, owner, 3, "tools/call", map[string]any{
		"name":      "get_journal",
		"arguments": map[string]any{"week_id": "2026-w51"},
	}))
	if res.IsError {
		t.Fatalf("get_journal(week_id) failed: %+v", res)
	}
	if wkBody["item_id"] != "week-2026-w51" || wkBody["revision"] == "" || wkBody["status"] != "Testing" || wkBody["start_date"] == "" {
		t.Fatalf("missing item metadata in get_journal(week_id): %+v", wkBody)
	}
	summaries, _ := wkBody["metric_summaries"].([]any)
	if len(summaries) != 1 || summaries[0].(map[string]any)["value"].(float64) != 4200 {
		t.Fatalf("unexpected metric_summaries in get_journal(week_id): %+v", wkBody["metric_summaries"])
	}

	// 3. Full get_journal() includes item_meta, metric_summaries, AND drafts (hypotheses without metrics/week_id).
	res, fullJ := decodeToolResult(t, rpcCall(t, s, owner, 4, "tools/call", map[string]any{
		"name":      "get_journal",
		"arguments": map[string]any{},
	}))
	if res.IsError {
		t.Fatalf("get_journal() failed: %+v", res)
	}
	if drafts, _ := fullJ["drafts"].([]any); len(drafts) != 1 {
		t.Fatalf("expected 1 draft hypothesis in full get_journal(), got %+v", fullJ["drafts"])
	}
	if meta, _ := fullJ["item_meta"].(map[string]any); meta["2026-w51"] == nil {
		t.Fatalf("expected item_meta for 2026-w51, got %+v", fullJ["item_meta"])
	}

	// 4. assemble_context exposes latest_week status, item_id, revision, and metric_summaries.
	res, ctxBody := decodeToolResult(t, rpcCall(t, s, owner, 5, "tools/call", map[string]any{
		"name":      "assemble_context",
		"arguments": map[string]any{},
	}))
	if res.IsError {
		t.Fatalf("assemble_context failed: %+v", res)
	}
	lw, _ := ctxBody["latest_week"].(map[string]any)
	if lw["item_id"] != "week-2026-w51" || lw["status"] != "Testing" || len(lw["metric_summaries"].([]any)) != 1 {
		t.Fatalf("unexpected latest_week in assemble_context: %+v", lw)
	}
}
