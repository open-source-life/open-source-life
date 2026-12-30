package wiki

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/open-source-life/open-source-life/internal/embeddings"
)

type dbExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

const maxFTSIndexBytes = 512 << 10 // Index up to 512 KiB of text per file

func IsTextMIME(mimeType, relPath string) bool {
	low := strings.ToLower(mimeType)
	if strings.HasPrefix(low, "text/") || low == "application/json" || low == "application/xml" || low == "application/yaml" || low == "image/svg+xml" {
		return true
	}
	switch strings.ToLower(path.Ext(relPath)) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mdx", ".txt", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".csv", ".tsv", ".xml", ".html", ".htm", ".css", ".js", ".ts", ".py", ".go", ".sh", ".sql", ".base", ".canvas":
		return true
	}
	return false
}

func (s *Store) indexBlobExec(ctx context.Context, exec dbExecer, relPath, shaHex, mimeType string) {
	if exec == nil {
		return
	}
	_, _ = exec.ExecContext(ctx, "DELETE FROM wiki_search WHERE path=?", relPath)

	title := strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
	var aliases, tags, docType, body, status string
	tagJSON := "[]"
	if shaHex != "" && IsTextMIME(mimeType, relPath) {
		if f, err := os.Open(s.blobPath(shaHex)); err == nil {
			raw, _ := io.ReadAll(io.LimitReader(f, maxFTSIndexBytes))
			_ = f.Close()
			if utf8.Valid(raw) {
				props, _, content, _ := ParseMarkdownDoc(string(raw))
				body = content
				title = DisplayWikiTitle(relPath, props, body)
				aliases = strings.Join(append(PropStringSlice(props, "aliases"), PropStringSlice(props, "alias")...), " ")
				docType = PropString(props, "type")
				status = strings.ToLower(PropString(props, "status"))
				var normalized []string
				for _, tag := range append(PropStringSlice(props, "tags"), PropStringSlice(props, "tag")...) {
					if tag = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(tag), "#")); tag != "" {
						normalized = append(normalized, tag)
					}
				}
				tags = strings.Join(normalized, " ")
				encoded, _ := json.Marshal(normalized)
				tagJSON = string(encoded)
			}
		}
	} else if shaHex != "" && IsXMindFile(mimeType, relPath) {
		if f, err := os.Open(s.blobPath(shaHex)); err == nil {
			if info, serr := f.Stat(); serr == nil {
				if wb, perr := ParseXMind(f, info.Size()); perr == nil {
					title = wb.Title(title)
					body = wb.PlainText()
					if len(body) > maxFTSIndexBytes {
						body = body[:maxFTSIndexBytes]
						for len(body) > 0 && !utf8.ValidString(body) {
							body = body[:len(body)-1]
						}
					}
					docType = "xmind"
					var normalized []string
					for _, tag := range wb.Labels() {
						if tag = strings.ToLower(strings.TrimSpace(tag)); tag != "" {
							normalized = append(normalized, tag)
						}
					}
					tags = strings.Join(normalized, " ")
					encoded, _ := json.Marshal(normalized)
					tagJSON = string(encoded)
				}
			}
			_ = f.Close()
		}
	} else if shaHex != "" && IsConceptsFile(mimeType, relPath) {
		docType = "concepts"
		if f, err := os.Open(s.blobPath(shaHex)); err == nil {
			if info, serr := f.Stat(); serr == nil {
				if drawing, perr := ParseConcepts(f, info.Size()); perr == nil {
					body = drawing.PlainText()
					if len(body) > maxFTSIndexBytes {
						body = body[:maxFTSIndexBytes]
						for len(body) > 0 && !utf8.ValidString(body) {
							body = body[:len(body)-1]
						}
					}
				}
			}
			_ = f.Close()
		}
	}
	// Append folder/path words into aliases column so path-based FTS queries hit cleanly.
	pathWords := strings.NewReplacer("/", " ", "_", " ", "-", " ", ".", " ").Replace(strings.TrimSuffix(relPath, path.Ext(relPath)))
	if aliases != "" {
		aliases = aliases + " " + pathWords
	} else {
		aliases = pathWords
	}
	_, _ = exec.ExecContext(ctx,
		`INSERT INTO wiki_search(path, title, aliases, tags, doc_type, body,status,tag_json) VALUES(?,?,?,?,?,?,?,?)`,
		relPath, title, aliases, tags, docType, body, status, tagJSON,
	)
}

func deleteFromIndexExec(ctx context.Context, exec dbExecer, relPath string) {
	if exec == nil {
		return
	}
	_, _ = exec.ExecContext(ctx, "DELETE FROM wiki_search WHERE path=?", relPath)
}

// EnsureSearchIndex backfills wiki_search if any active wiki_files are missing from it.
func (s *Store) EnsureSearchIndex(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	var activeCount, indexedCount int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM wiki_files WHERE deleted=0").Scan(&activeCount); err != nil {
		return err
	}
	if activeCount == 0 {
		return nil
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM wiki_search").Scan(&indexedCount); err != nil {
		return err
	}
	if indexedCount >= activeCount {
		return nil
	}

	rows, err := s.db.QueryContext(ctx, "SELECT path, sha256, mime FROM wiki_files WHERE deleted=0")
	if err != nil {
		return err
	}
	type rowItem struct{ path, sha, mime string }
	var items []rowItem
	for rows.Next() {
		var it rowItem
		if err := rows.Scan(&it.path, &it.sha, &it.mime); err == nil {
			items = append(items, it)
		}
	}
	rows.Close()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM wiki_search"); err != nil {
		return err
	}
	for _, it := range items {
		s.indexBlobExec(ctx, tx, it.path, it.sha, it.mime)
	}
	return tx.Commit()
}

// SearchQuery describes a BM25-ranked FTS5 search over the Wiki store.
type SearchQuery struct {
	Status       string
	Tags         []string
	Query        string
	Folder       string
	Type         string
	TitleOnly    bool
	Sort         string // "relevance" (default) | "modified_desc"
	EditedAfter  string
	EditedBefore string
	Limit        int
}

// SearchHit is a ranked file returned by Store.Search.
type SearchHit struct {
	Entry FileEntry
	Rank  float64
}

// SearchDocument is a flattened text document ready for vector embedding.
type SearchDocument struct {
	Path string
	Text string
}

// SearchableDocuments returns all active text documents from wiki_search for embedding.
func (s *Store) SearchableDocuments(ctx context.Context) ([]SearchDocument, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if err := s.EnsureSearchIndex(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ws.path, ws.title, ws.aliases, ws.tags, ws.doc_type, ws.body
		FROM wiki_search ws
		JOIN wiki_files f ON f.path = ws.path
		WHERE f.deleted = 0
		ORDER BY ws.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var docs []SearchDocument
	for rows.Next() {
		var relPath, title, aliases, tags, docType, body string
		if err := rows.Scan(&relPath, &title, &aliases, &tags, &docType, &body); err != nil {
			continue
		}
		var b strings.Builder
		if title != "" {
			b.WriteString(title)
			b.WriteByte('\n')
		}
		if docType != "" {
			b.WriteString("type: ")
			b.WriteString(docType)
			b.WriteByte('\n')
		}
		if tags != "" {
			b.WriteString("tags: ")
			b.WriteString(tags)
			b.WriteByte('\n')
		}
		if aliases != "" {
			b.WriteString("aliases: ")
			b.WriteString(aliases)
			b.WriteByte('\n')
		}
		if body != "" {
			b.WriteString(body)
		}
		text := strings.TrimSpace(b.String())
		if text == "" {
			continue
		}
		docs = append(docs, SearchDocument{Path: relPath, Text: text})
	}
	return docs, rows.Err()
}

func buildFTSMatchExpr(raw string, titleOnly bool) string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	flush()
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		escaped := strings.ReplaceAll(tok, `"`, `""`)
		if titleOnly {
			parts = append(parts, `{title aliases}: "`+escaped+`"*`)
		} else {
			parts = append(parts, `"`+escaped+`"*`)
		}
	}
	return strings.Join(parts, " AND ")
}

func buildSearchFilters(q SearchQuery) ([]string, []any) {
	where := []string{"f.deleted = 0"}
	var args []any

	if status := strings.ToLower(strings.TrimSpace(q.Status)); status != "" {
		where = append(where, "ws.status=?")
		args = append(args, status)
	}
	for _, tag := range q.Tags {
		if tag = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(tag), "#")); tag != "" {
			where = append(where, "EXISTS (SELECT 1 FROM json_each(ws.tag_json) WHERE value=?)")
			args = append(args, tag)
		}
	}
	folder := strings.Trim(strings.TrimSpace(q.Folder), "/")
	if folder != "" {
		where = append(where, "(lower(f.path) = lower(?) OR lower(f.path) LIKE lower(?) || '/%')")
		args = append(args, folder, folder)
	}
	if t := strings.TrimSpace(q.Type); t != "" {
		where = append(where, "lower(ws.doc_type) = lower(?)")
		args = append(args, t)
	}
	if after := strings.TrimSpace(q.EditedAfter); after != "" {
		if parsed, err := parseSearchTime(after, false); err == nil {
			where = append(where, "f.mtime >= ?")
			args = append(args, parsed.UTC().Format(time.RFC3339Nano))
		}
	}
	if before := strings.TrimSpace(q.EditedBefore); before != "" {
		if parsed, err := parseSearchTime(before, true); err == nil {
			where = append(where, "f.mtime < ?")
			args = append(args, parsed.UTC().Format(time.RFC3339Nano))
		}
	}
	return where, args
}

// Search queries the SQLite FTS5 wiki_search index using Porter stemming and BM25 ranking.
func (s *Store) Search(ctx context.Context, q SearchQuery) ([]SearchHit, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if err := s.EnsureSearchIndex(ctx); err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}

	where, args := buildSearchFilters(q)

	matchExpr := buildFTSMatchExpr(q.Query, q.TitleOnly)
	var sqlStmt string
	if matchExpr != "" {
		where = append(where, "wiki_search MATCH ?")
		args = append(args, matchExpr)
		orderBy := "rank ASC, f.mtime DESC, f.path ASC"
		if strings.EqualFold(strings.TrimSpace(q.Sort), "modified_desc") {
			orderBy = "f.mtime DESC, f.path ASC"
		}
		sqlStmt = `SELECT f.path, f.sha256, f.size, f.mime, f.mtime,
		                  bm25(wiki_search, 10.0, 8.0, 4.0, 2.0, 1.0) AS rank
		           FROM wiki_search ws
		           JOIN wiki_files f ON f.path = ws.path
		           WHERE ` + strings.Join(where, " AND ") + `
		           ORDER BY ` + orderBy + `
		           LIMIT ?`
	} else {
		sqlStmt = `SELECT f.path, f.sha256, f.size, f.mime, f.mtime, 0.0 AS rank
		           FROM wiki_search ws
		           JOIN wiki_files f ON f.path = ws.path
		           WHERE ` + strings.Join(where, " AND ") + `
		           ORDER BY f.mtime DESC, f.path ASC
		           LIMIT ?`
	}
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, sqlStmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []SearchHit
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.Entry.Path, &h.Entry.SHA256, &h.Entry.Size, &h.Entry.MIME, &h.Entry.ModifiedAt, &h.Rank); err != nil {
			return nil, err
		}
		h.Entry.Name = path.Base(h.Entry.Path)
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// SearchWithEmbeddings combines FTS5 BM25 hits with OpenAI semantic vector hits
// using Reciprocal Rank Fusion (RRF), gracefully falling back to pure FTS5 when
// embeddings are disabled or unavailable.
func (s *Store) SearchWithEmbeddings(ctx context.Context, q SearchQuery, emb *embeddings.Engine) ([]SearchHit, bool, error) {
	ftsHits, err := s.Search(ctx, q)
	if err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(q.Query) == "" || emb == nil || !emb.Enabled(ctx) {
		return ftsHits, false, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	vecHits, vecErr := emb.Search(ctx, q.Query, "wiki", nil, max(limit*2, 60))
	if vecErr != nil {
		return ftsHits, false, nil
	}
	if len(vecHits) == 0 {
		return ftsHits, true, nil
	}

	byPath := make(map[string]SearchHit, len(ftsHits)+len(vecHits))
	ftsPaths := make([]string, 0, len(ftsHits))
	for _, h := range ftsHits {
		byPath[h.Entry.Path] = h
		ftsPaths = append(ftsPaths, h.Entry.Path)
	}

	vecPaths := make([]string, 0, len(vecHits))
	var missing []string
	for _, vh := range vecHits {
		vecPaths = append(vecPaths, vh.DocID)
		if _, ok := byPath[vh.DocID]; !ok {
			missing = append(missing, vh.DocID)
		}
	}

	// Load vector-only matches through the exact same filter predicates.
	if len(missing) > 0 {
		where, args := buildSearchFilters(q)
		marks := make([]string, len(missing))
		for i, p := range missing {
			marks[i] = "?"
			args = append(args, p)
		}
		where = append(where, "f.path IN ("+strings.Join(marks, ",")+")")
		rows, qErr := s.db.QueryContext(ctx, `
			SELECT f.path, f.sha256, f.size, f.mime, f.mtime
			FROM wiki_search ws
			JOIN wiki_files f ON f.path = ws.path
			WHERE `+strings.Join(where, " AND "), args...)
		if qErr == nil {
			for rows.Next() {
				var h SearchHit
				if rows.Scan(&h.Entry.Path, &h.Entry.SHA256, &h.Entry.Size, &h.Entry.MIME, &h.Entry.ModifiedAt) == nil {
					h.Entry.Name = path.Base(h.Entry.Path)
					byPath[h.Entry.Path] = h
				}
			}
			rows.Close()
		}
	}

	fused := embeddings.FuseRRF(ftsPaths, vecPaths, 60)
	out := make([]SearchHit, 0, min(len(fused), limit))
	for _, p := range fused {
		h, ok := byPath[p]
		if !ok {
			continue
		}
		// Lower rank = higher relevance (consistent with SQLite bm25() ordering).
		h.Rank = float64(len(out))
		out = append(out, h)
		if len(out) >= limit {
			break
		}
	}
	return out, true, nil
}

func parseSearchTime(raw string, endOfDay bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			return t.Add(24 * time.Hour), nil
		}
		return t, nil
	}
	return time.Time{}, os.ErrInvalid
}
