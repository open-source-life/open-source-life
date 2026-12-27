package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
)

func (s *Server) toolMemorySearch(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:read"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Query  string `json:"query"`
		Type   string `json:"type"`
		Status string `json:"status"`
		Limit  int    `json:"limit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	hits, err := s.searchWiki(ctx, wikiSearchOptions{
		Query:  in.Query,
		Folder: CanonicalMemoriesDir,
		Type:   in.Type,
		Status: in.Status,
		Limit:  limit,
	})
	if err != nil {
		return errorResult(err)
	}
	mode := "fts"
	if strings.TrimSpace(in.Query) != "" && s.app != nil && s.app.Embeddings != nil && s.app.Embeddings.Enabled(ctx) {
		mode = "hybrid"
	}
	return jsonResult(model.Object{
		"folder":      CanonicalMemoriesDir,
		"docs_uri":    "osl://docs/memory",
		"search_mode": mode,
		"results":     hits,
	})
}
