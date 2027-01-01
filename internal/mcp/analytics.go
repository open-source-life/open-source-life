package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
)

const (
	defaultSQLRowLimit = 100
	maxSQLRowLimit     = 500
	maxSQLQueryBytes   = 8192
	sqlQueryTimeout    = 5 * time.Second
)

var (
	reSQLBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reSQLLineComment  = regexp.MustCompile(`(?m)--[^\n]*`)
	reSQLStringLit    = regexp.MustCompile(`'(?:''|[^'])*'`)
	reSQLIdent        = regexp.MustCompile(`\b[a-zA-Z_][a-zA-Z0-9_]*\b`)
)

// Forbidden SQLite keywords and private/internal tables that must never be
// referenced by analytical queries (defense in depth on top of mode=ro +
// PRAGMA query_only=ON).
var forbiddenSQLTokens = map[string]bool{
	// DDL/DML/Pragmas/Extensions
	"attach": true, "detach": true, "pragma": true, "vacuum": true, "reindex": true,
	"insert": true, "update": true, "delete": true, "replace": true, "create": true,
	"drop": true, "alter": true, "begin": true, "commit": true, "rollback": true,
	"savepoint": true, "release": true, "analyze": true, "load_extension": true,
	// Private/internal/operational tables
	"collector_secrets": true, "collector_files": true, "collector_sources": true,
	"mesh_ops": true, "mesh_peers": true, "mesh_witnesses": true,
	"preferences": true, "meta": true, "exports": true,
	"processing_jobs": true, "processing_results": true, "operations": true,
	"archive_published": true, "revisions": true, "search": true, "wiki_search": true,
	"embeddings":   true,
	"wiki_history": true, "sqlite_master": true, "sqlite_schema": true,
	"sqlite_temp_master": true, "sqlite_temp_schema": true,
	// Raw base tables (use curated v_* views so deleted=0 and safe projections always apply)
	"items": true, "events": true, "definitions": true, "definition_heads": true, "wiki_files": true,
}

func validateReadOnlySQL(raw string, allowWiki bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", &model.Error{Code: "invalid_request", Message: "sql query is required"}
	}
	if len(trimmed) > maxSQLQueryBytes {
		return "", &model.Error{Code: "invalid_request", Message: "sql query exceeds 8 KiB limit"}
	}
	// Allow a single optional trailing semicolon only.
	cleaned := strings.TrimRight(trimmed, " \t\r\n")
	cleaned = strings.TrimSuffix(cleaned, ";")
	cleaned = strings.TrimSpace(cleaned)

	// Strip comments and string literals before inspecting tokens & semicolons.
	noComments := reSQLBlockComment.ReplaceAllString(cleaned, " ")
	noComments = reSQLLineComment.ReplaceAllString(noComments, " ")
	noLiterals := reSQLStringLit.ReplaceAllString(noComments, "''")
	if strings.Contains(noLiterals, ";") {
		return "", &model.Error{Code: "invalid_request", Message: "Only a single SELECT or WITH query is allowed"}
	}

	upper := strings.ToUpper(strings.TrimSpace(noComments))
	if !strings.HasPrefix(upper, "SELECT ") && !strings.HasPrefix(upper, "SELECT\n") && !strings.HasPrefix(upper, "SELECT\t") &&
		!strings.HasPrefix(upper, "WITH ") && !strings.HasPrefix(upper, "WITH\n") && !strings.HasPrefix(upper, "WITH\t") {
		return "", &model.Error{Code: "invalid_request", Message: "Query must start with SELECT or WITH"}
	}

	for _, tok := range reSQLIdent.FindAllString(noLiterals, -1) {
		low := strings.ToLower(tok)
		if forbiddenSQLTokens[low] {
			return "", &model.Error{Code: "forbidden_sql", Message: fmt.Sprintf("SQL token or table %q is not permitted; query the curated v_* views (see osl://docs/query-views)", tok)}
		}
		if !allowWiki && low == "v_wiki_files" {
			return "", &model.Error{Code: "source_owned", Message: "Agent does not have 'wiki:read' permission to query v_wiki_files"}
		}
	}
	return cleaned, nil
}

func (s *Server) toolQueryStreams(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		SQL    string `json:"sql"`
		Params []any  `json:"params"`
		Limit  int    `json:"limit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	allowWiki := s.wiki != nil && principal.AllowsWiki("wiki:read")
	queryText, err := validateReadOnlySQL(in.SQL, allowWiki)
	if err != nil {
		return errorResult(err)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultSQLRowLimit
	}
	if limit > maxSQLRowLimit {
		limit = maxSQLRowLimit
	}
	if s.app == nil || s.app.Store == nil || s.app.Store.Dir == "" {
		return errorResult(&model.Error{Code: "unavailable", Message: "SQLite store directory unavailable"})
	}

	dbPath := filepath.Join(s.app.Store.Dir, "open-source-life.sqlite")
	u := url.URL{Scheme: "file", Path: dbPath}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "temp_store(MEMORY)")
	u.RawQuery = q.Encode()

	roDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		return errorResult(&model.Error{Code: "internal_error", Message: "Failed opening read-only database: " + err.Error()})
	}
	defer roDB.Close()
	roDB.SetMaxOpenConns(1)

	qCtx, cancel := context.WithTimeout(ctx, sqlQueryTimeout)
	defer cancel()

	conn, err := roDB.Conn(qCtx)
	if err != nil {
		return errorResult(&model.Error{Code: "internal_error", Message: err.Error()})
	}
	defer conn.Close()

	viewStmts := []string{
		`CREATE TEMP VIEW v_items AS
		 SELECT id, stream_id, revision, updated_at,
		        coalesce(json_extract(json, '$.fields.title'), '') AS title,
		        coalesce(json_extract(json, '$.fields.status'), '') AS status,
		        coalesce(json_extract(json, '$.body'), '') AS body,
		        coalesce(json_extract(json, '$.fields'), '{}') AS fields_json
		 FROM main.items WHERE deleted = 0`,
		`CREATE TEMP VIEW v_hypotheses AS
		 SELECT id, revision, updated_at,
		        coalesce(json_extract(json, '$.fields.week_id'), '') AS week_id,
		        coalesce(json_extract(json, '$.fields.start_date'), '') AS start_date,
		        coalesce(json_extract(json, '$.fields.end_date'), '') AS end_date,
		        coalesce(json_extract(json, '$.fields.title'), '') AS title,
		        coalesce(json_extract(json, '$.fields.status'), '') AS status,
		        coalesce(json_extract(json, '$.fields.action'), '') AS action,
		        coalesce(json_extract(json, '$.fields.metric'), '') AS metric,
		        coalesce(json_extract(json, '$.fields.hypothesis'), '') AS hypothesis,
		        coalesce(json_extract(json, '$.fields.background'), '') AS background,
		        coalesce(json_extract(json, '$.fields.method'), '') AS method,
		        coalesce(json_extract(json, '$.fields.measurement'), '') AS measurement,
		        coalesce(json_extract(json, '$.fields.review_plan'), '') AS review_plan,
		        coalesce(json_extract(json, '$.fields.limitations'), '') AS limitations,
		        coalesce(json_extract(json, '$.fields.discussion'), '') AS discussion,
		        coalesce(json_extract(json, '$.fields.inference'), '') AS inference,
		        coalesce(json_extract(json, '$.fields.metrics'), '[]') AS metrics_json,
		        coalesce(json_extract(json, '$.fields.observations'), '{}') AS observations_json,
		        coalesce(json_extract(json, '$.body'), '') AS body,
		        coalesce(json_extract(json, '$.fields'), '{}') AS fields_json
		 FROM main.items WHERE deleted = 0 AND stream_id = 'hypotheses'`,
		`CREATE TEMP VIEW v_time_entries AS
		 SELECT id, revision, updated_at,
		        coalesce(json_extract(json, '$.fields.title'), '') AS title,
		        coalesce(json_extract(json, '$.fields.project'), '') AS project,
		        coalesce(json_extract(json, '$.fields.project_color'), '') AS project_color,
		        coalesce(json_extract(json, '$.fields.start_time'), '') AS start_time,
		        coalesce(json_extract(json, '$.fields.end_time'), '') AS end_time,
		        CASE WHEN coalesce(json_extract(json, '$.fields.end_time'), '') = '' THEN 1 ELSE 0 END AS is_running,
		        CASE
		          WHEN coalesce(json_extract(json, '$.fields.start_time'), '') != ''
		          THEN MAX(0.0, ROUND((julianday(CASE WHEN coalesce(json_extract(json, '$.fields.end_time'), '') != '' THEN json_extract(json, '$.fields.end_time') ELSE strftime('%Y-%m-%dT%H:%M:%fZ', 'now') END) - julianday(json_extract(json, '$.fields.start_time'))) * 86400.0, 3))
		          ELSE 0.0
		        END AS duration_seconds,
		        coalesce(json_extract(json, '$.body'), '') AS body,
		        coalesce(json_extract(json, '$.fields'), '{}') AS fields_json
		 FROM main.items WHERE deleted = 0 AND stream_id = 'time_entries'`,
		`CREATE TEMP VIEW v_mood AS
		 SELECT id, revision, updated_at,
		        coalesce(nullif(json_extract(json, '$.fields.recorded_at'), ''), updated_at) AS recorded_at,
		        coalesce(json_extract(json, '$.fields.emotion'), '') AS emotion,
		        coalesce(json_extract(json, '$.fields.core'), '') AS core,
		        coalesce(json_extract(json, '$.fields.secondary'), '') AS secondary,
		        json_extract(json, '$.fields.ring') AS ring,
		        json_extract(json, '$.fields.valence') AS valence,
		        json_extract(json, '$.fields.arousal') AS arousal,
		        coalesce(json_extract(json, '$.fields.title'), '') AS title,
		        coalesce(json_extract(json, '$.body'), '') AS body,
		        coalesce(json_extract(json, '$.fields'), '{}') AS fields_json
		 FROM main.items WHERE deleted = 0 AND stream_id = 'mood'`,
		`CREATE TEMP VIEW v_definitions AS
		 SELECT d.stream_id, d.revision, d.json
		 FROM main.definitions d
		 JOIN main.definition_heads h ON h.stream_id = d.stream_id AND h.revision = d.revision`,
	}
	if allowWiki {
		viewStmts = append(viewStmts, `CREATE TEMP VIEW v_wiki_files AS
		 SELECT path, size, mime, mtime FROM main.wiki_files WHERE deleted = 0`)
	}
	for _, stmt := range viewStmts {
		if _, err := conn.ExecContext(qCtx, stmt); err != nil {
			return errorResult(&model.Error{Code: "internal_error", Message: "Failed preparing analytical views: " + err.Error()})
		}
	}
	// Lock the connection strictly read-only before executing user SQL.
	if _, err := conn.ExecContext(qCtx, "PRAGMA query_only = ON"); err != nil {
		return errorResult(&model.Error{Code: "internal_error", Message: err.Error()})
	}

	args := make([]any, 0, len(in.Params))
	for _, p := range in.Params {
		if num, ok := p.(json.Number); ok {
			if iv, err := num.Int64(); err == nil {
				args = append(args, iv)
			} else if fv, err := num.Float64(); err == nil {
				args = append(args, fv)
			} else {
				args = append(args, num.String())
			}
			continue
		}
		args = append(args, p)
	}

	rows, err := conn.QueryContext(qCtx, queryText, args...)
	if err != nil {
		return errorResult(&model.Error{Code: "sql_error", Message: err.Error()})
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return errorResult(&model.Error{Code: "sql_error", Message: err.Error()})
	}
	results := make([]model.Object, 0, 32)
	truncated := false
	for rows.Next() {
		if len(results) >= limit {
			truncated = true
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return errorResult(&model.Error{Code: "sql_error", Message: err.Error()})
		}
		rowObj := make(model.Object, len(cols))
		for i, col := range cols {
			if b, ok := vals[i].([]byte); ok {
				rowObj[col] = string(b)
			} else {
				rowObj[col] = vals[i]
			}
		}
		results = append(results, rowObj)
	}
	if err := rows.Err(); err != nil {
		return errorResult(&model.Error{Code: "sql_error", Message: err.Error()})
	}

	out := model.Object{
		"columns":   cols,
		"rows":      results,
		"row_count": len(results),
		"truncated": truncated,
		"docs_uri":  "osl://docs/query-views",
	}
	return jsonResult(out)
}

// QueryViewsGuideMarkdown returns documentation for the read-only SQLite views
// available through query_streams (osl://docs/query-views).
func QueryViewsGuideMarkdown() string {
	return `# Open Source Life Read-Only SQL Views (osl://docs/query-views)

Use ` + "`query_streams`" + ` to run parameterized read-only SQLite ` + "`SELECT`" + ` / ` + "`WITH`" + ` queries over your structured life streams and Wiki file metadata in a single tool call (aggregations, averages, streaks, joins, ` + "`json_extract`" + `).

## Available Views

- **` + "`v_items`" + `** (` + "`id, stream_id, revision, updated_at, title, status, body, fields_json`" + `) — All active non-deleted authored items.
- **` + "`v_hypotheses`" + `** (` + "`id, revision, updated_at, week_id, start_date, end_date, title, status, action, metric, hypothesis, background, method, measurement, review_plan, limitations, discussion, inference, metrics_json, observations_json, body, fields_json`" + `) — Active weekly HADI experiments.
- **` + "`v_time_entries`" + `** (` + "`id, revision, updated_at, title, project, project_color, start_time, end_time, is_running, duration_seconds, body, fields_json`" + `) — Active time-tracking entries (` + "`duration_seconds`" + ` includes live elapsed seconds up to ` + "`now`" + ` when ` + "`is_running = 1`" + `).
- **` + "`v_mood`" + `** (` + "`id, revision, updated_at, recorded_at, emotion, core, secondary, ring, valence, arousal, title, body, fields_json`" + `) — Active Gloria Willcox (1982) Feeling Wheel snapshots with valence/arousal coordinates and optional text notes.
- **` + "`v_definitions`" + `** (` + "`stream_id, revision, json`" + `) — Latest active stream definitions.
- **` + "`v_wiki_files`" + `** (` + "`path, size, mime, mtime`" + `) — Active Wiki files (requires ` + "`wiki:read`" + `).

## Rules & Limits

- Strictly read-only (` + "`mode=ro`" + ` + ` + "`PRAGMA query_only = ON`" + `): single ` + "`SELECT`" + ` or ` + "`WITH`" + ` statement only.
- Pass user values via ` + "`params`" + ` (` + "`?`" + ` placeholders).
- Queries time out after 5 seconds and return up to 500 rows (` + "`limit`" + `, default 100).
- Private operational tables (` + "`collector_secrets`" + `, ` + "`mesh_ops`" + `, ` + "`preferences`" + `, etc.) are never accessible.

## Example Queries

` + "```sql" + `
-- Total tracked hours by project in December 2026 (including any running timer)
SELECT COALESCE(NULLIF(project, ''), 'No project') AS project,
       COUNT(*) AS entries,
       ROUND(SUM(duration_seconds) / 3600.0, 2) AS hours
FROM v_time_entries
WHERE start_time >= ? AND start_time < ?
GROUP BY project
ORDER BY hours DESC
` + "```" + `
`
}
