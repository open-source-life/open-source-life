package mcp

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/open-source-life/open-source-life/internal/embeddings"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

type wikiSearchOptions = wiki.SearchQuery

type wikiSearchHit struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	Path        string         `json:"path"`
	Title       string         `json:"title"`
	URL         string         `json:"url"`
	Type        string         `json:"type,omitempty"`
	Status      string         `json:"status,omitempty"`
	Confidence  string         `json:"confidence,omitempty"`
	Stale       bool           `json:"stale,omitempty"`
	StaleReason string         `json:"stale_reason,omitempty"`
	Aliases     []string       `json:"aliases,omitempty"`
	Snippet     string         `json:"snippet,omitempty"`
	ModifiedAt  string         `json:"modified_at,omitempty"`
	ConfirmedAt string         `json:"confirmed_at,omitempty"`
	Source      string         `json:"source,omitempty"`
	Tags        []string       `json:"tags,omitempty"`
	Properties  map[string]any `json:"properties,omitempty"`
	rank        float64
}

func (s *Server) searchWiki(ctx context.Context, opts wikiSearchOptions) ([]wikiSearchHit, error) {
	if s.wiki == nil {
		return []wikiSearchHit{}, nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	fetchCap := limit * 3
	if fetchCap < 60 {
		fetchCap = 60
	}
	if fetchCap > 500 {
		fetchCap = 500
	}

	var emb *embeddings.Engine
	if s.app != nil {
		emb = s.app.Embeddings
	}
	ftsHits, _, err := s.wiki.SearchWithEmbeddings(ctx, wiki.SearchQuery{
		Query:  opts.Query,
		Folder: opts.Folder,
		Type:   opts.Type,
		Status: opts.Status, Tags: opts.Tags,
		TitleOnly:    opts.TitleOnly,
		Sort:         opts.Sort,
		EditedAfter:  opts.EditedAfter,
		EditedBefore: opts.EditedBefore,
		Limit:        fetchCap,
	}, emb)
	if err != nil {
		return nil, err
	}

	terms := strings.Fields(strings.ToLower(strings.TrimSpace(opts.Query)))
	now := time.Now().UTC()

	hits := make([]wikiSearchHit, 0, limit)
	for _, fh := range ftsHits {
		entry := fh.Entry
		if !wiki.IsTextMIME(entry.MIME, entry.Path) && !wiki.IsXMindFile(entry.MIME, entry.Path) && !wiki.IsConceptsFile(entry.MIME, entry.Path) {
			hits = append(hits, wikiSearchHit{
				ID:         "wiki:" + entry.Path,
				Kind:       "wiki",
				Path:       entry.Path,
				Title:      entry.Name,
				URL:        s.wikiURL(entry.Path),
				ModifiedAt: entry.ModifiedAt,
				rank:       fh.Rank,
			})
			continue
		}

		text, _, rerr := s.readWikiText(ctx, entry.Path, "")
		if rerr != nil {
			continue
		}
		props, _, body, _ := wiki.ParseMarkdownDoc(text)
		title := wiki.DisplayWikiTitle(entry.Path, props, body)
		memType := wiki.PropString(props, "type")
		pageStatus := strings.ToLower(wiki.PropString(props, "status"))
		pageTags := wiki.PropStringSlice(props, "tags")
		stale, staleReason := memoryStaleness(props, now)
		rank := fh.Rank
		if stale {
			// Slightly demote stale/expired memories in BM25 (less negative = lower relevance).
			rank += 1.5
		}

		hit := wikiSearchHit{
			ID:          "wiki:" + entry.Path,
			Kind:        "wiki",
			Path:        entry.Path,
			Title:       title,
			URL:         s.wikiURL(entry.Path),
			Type:        memType,
			Status:      pageStatus,
			Confidence:  wiki.PropString(props, "confidence"),
			Stale:       stale,
			StaleReason: staleReason,
			Aliases:     wiki.PropStringSlice(props, "aliases"),
			Snippet:     buildSnippet(body, terms, 240),
			ModifiedAt:  entry.ModifiedAt,
			ConfirmedAt: wiki.PropString(props, "confirmed_at"),
			Source:      wiki.PropString(props, "source"),
			Tags:        pageTags,
			rank:        rank,
		}
		if len(props) > 0 {
			hit.Properties = props
		}
		hits = append(hits, hit)
	}

	sortMode := strings.ToLower(strings.TrimSpace(opts.Sort))
	sort.Slice(hits, func(i, j int) bool {
		if sortMode == "modified_desc" {
			if hits[i].ModifiedAt != hits[j].ModifiedAt {
				return hits[i].ModifiedAt > hits[j].ModifiedAt
			}
			return hits[i].Path < hits[j].Path
		}
		if hits[i].rank != hits[j].rank {
			return hits[i].rank < hits[j].rank // SQLite bm25() returns more negative for better matches
		}
		if hits[i].ModifiedAt != hits[j].ModifiedAt {
			return hits[i].ModifiedAt > hits[j].ModifiedAt
		}
		return hits[i].Path < hits[j].Path
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func buildSnippet(body string, terms []string, maxLen int) string {
	clean := strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	if clean == "" {
		return ""
	}
	low := strings.ToLower(clean)
	start := 0
	for _, t := range terms {
		if idx := strings.Index(low, t); idx >= 0 {
			start = idx - 60
			if start < 0 {
				start = 0
			}
			break
		}
	}
	// Avoid splitting UTF-8 rune boundaries.
	for start > 0 && start < len(clean) && !utf8.RuneStart(clean[start]) {
		start++
	}
	end := start + maxLen
	if end > len(clean) {
		end = len(clean)
	}
	for end < len(clean) && !utf8.RuneStart(clean[end]) {
		end--
	}
	snippet := strings.Join(strings.Fields(clean[start:end]), " ")
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(clean) {
		snippet += "…"
	}
	return snippet
}
