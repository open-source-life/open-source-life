package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\bosl_agent_[A-Za-z0-9_-]{12,}\b`),
	regexp.MustCompile(`\bosl_refresh_[A-Za-z0-9_-]{12,}\b`),
	regexp.MustCompile(`\bsk-(?:proj-|ant-)[A-Za-z0-9_-]{16,}\b`),
	regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
}

func isInvisibleControlRune(r rune) bool {
	switch {
	case r >= 0x200B && r <= 0x200F: // zero-width space/joiners, LRM/RLM
		return true
	case r >= 0x202A && r <= 0x202E: // BiDi embeddings/overrides
		return true
	case r >= 0x2066 && r <= 0x2069: // BiDi isolates
		return true
	case r == 0xFEFF: // BOM / ZWNBSP inside text
		return true
	}
	return false
}

func isMemoryOrSkillPath(relPath string) bool {
	low := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(relPath), "/"))
	return strings.EqualFold(low, CanonicalGuidePath) ||
		strings.HasPrefix(low, strings.ToLower(CanonicalMemoriesDir)+"/") ||
		strings.HasPrefix(low, strings.ToLower(CanonicalSkillsDir)+"/")
}

func isProtectedSystemPath(relPath string, props map[string]any) bool {
	low := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(relPath), "/"))
	if strings.EqualFold(low, CanonicalGuidePath) {
		return true
	}
	if strings.HasPrefix(low, strings.ToLower(CanonicalSkillsDir)+"/") && strings.EqualFold(path.Base(low), "skill.md") {
		return true
	}
	if props != nil && wiki.PropBool(props, "is_skill", false) {
		return true
	}
	return false
}

// checkMemoryOrSkillSafety blocks accidental secret leaks and invisible Unicode
// prompt-injection smuggling in persistent agent context files.
func checkMemoryOrSkillSafety(relPath, content string, isSkill bool) error {
	if !isSkill && !isMemoryOrSkillPath(relPath) {
		return nil
	}
	for _, rx := range secretPatterns {
		if rx.MatchString(content) {
			return &model.Error{
				Code:    "secret_detected",
				Message: fmt.Sprintf("Refused to write %q: content matches a credential/private-key pattern. Never store secrets in Wiki memories or skills.", relPath),
			}
		}
	}
	// Trim a single leading BOM if present, then reject any invisible control/BiDi runes inside content.
	trimmed := strings.TrimPrefix(content, "\ufeff")
	for _, r := range trimmed {
		if isInvisibleControlRune(r) {
			return &model.Error{
				Code:    "hidden_characters_detected",
				Message: fmt.Sprintf("Refused to write %q: content contains invisible zero-width or BiDi control characters (U+%04X).", relPath, r),
			}
		}
	}
	return nil
}

func parseDateLike(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.Add(24 * time.Hour), true
	}
	return time.Time{}, false
}

func memoryStaleness(props map[string]any, now time.Time) (stale bool, reason string) {
	if exp, ok := parseDateLike(wiki.PropString(props, "expires_at")); ok && now.After(exp) {
		return true, "expired (" + wiki.PropString(props, "expires_at") + ")"
	}
	if rev, ok := parseDateLike(wiki.PropString(props, "review_after")); ok && now.After(rev) {
		return true, "review_due (" + wiki.PropString(props, "review_after") + ")"
	}
	if strings.EqualFold(wiki.PropString(props, "status"), "needs_review") {
		return true, "status=needs_review"
	}
	return false, ""
}

// AssembleContextOptions configures single-call session context assembly.
type AssembleContextOptions struct {
	Query          string `json:"query"`
	MaxChars       int    `json:"max_chars"`
	IncludeGuide   *bool  `json:"include_guide"`
	IncludeAbout   *bool  `json:"include_about"`
	IncludeSkills  *bool  `json:"include_skills"`
	IncludeJournal *bool  `json:"include_journal"`
	Format         string `json:"format"`
}

func optBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// AssembleContext builds a single token-budgeted context bundle for session boot
// (used by both the assemble_context MCP tool and `open-source-life mcp context`).
func (s *Server) AssembleContext(ctx context.Context, principal Principal, opts AssembleContextOptions) (model.Object, string, error) {
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = 12000
	}
	if maxChars > 60000 {
		maxChars = 60000
	}
	remaining := maxChars
	takeText := func(raw string, capChars int) (string, bool) {
		if remaining <= 0 || strings.TrimSpace(raw) == "" {
			return "", false
		}
		budget := remaining
		if capChars > 0 && capChars < budget {
			budget = capChars
		}
		chunk, trunc, _ := sliceUTF8Content(strings.TrimSpace(raw), 0, budget)
		remaining -= len(chunk)
		return chunk, trunc
	}

	canWiki := s.wiki != nil && principal.AllowsWiki("wiki:read")
	bundle := model.Object{
		"setup_version": SetupGuideVersion,
		"max_chars":     maxChars,
	}
	var md strings.Builder
	md.WriteString("# Open Source Life Session Context\n")

	if canWiki && optBool(opts.IncludeGuide, true) {
		if text, entry, err := s.readWikiText(ctx, CanonicalGuidePath, ""); err == nil {
			_, _, body, _ := wiki.ParseMarkdownDoc(text)
			chunk, trunc := takeText(body, maxChars/3)
			bundle["guide"] = model.Object{
				"path":      entry.Path,
				"url":       s.wikiURL(entry.Path),
				"content":   chunk,
				"truncated": trunc,
			}
			md.WriteString("\n## Agent Operating Guide\n\n" + chunk + "\n")
		}
	}

	if canWiki && optBool(opts.IncludeAbout, true) {
		if text, entry, err := s.readWikiText(ctx, CanonicalAboutPath, ""); err == nil {
			_, _, body, _ := wiki.ParseMarkdownDoc(text)
			chunk, trunc := takeText(body, maxChars/4)
			bundle["about"] = model.Object{
				"path":      entry.Path,
				"url":       s.wikiURL(entry.Path),
				"content":   chunk,
				"truncated": trunc,
			}
			md.WriteString("\n## About\n\n" + chunk + "\n")
		}
	}

	if canWiki && optBool(opts.IncludeSkills, true) {
		if skills, err := s.discoverSkills(ctx, true); err == nil && len(skills) > 0 {
			compactSkills := make([]model.Object, 0, len(skills))
			md.WriteString("\n## Enabled Skills\n\n")
			for _, sk := range skills {
				compactSkills = append(compactSkills, model.Object{
					"name":        sk.Name,
					"description": sk.Description,
					"path":        sk.Path,
					"url":         sk.URL,
				})
				line := fmt.Sprintf("- **%s** (`%s`): %s\n", sk.Name, sk.Path, sk.Description)
				if remaining >= len(line) {
					md.WriteString(line)
					remaining -= len(line)
				}
			}
			bundle["enabled_skills"] = compactSkills
		}
	}

	if canWiki && remaining > 400 {
		query := strings.TrimSpace(opts.Query)
		memHits, _ := s.searchWiki(ctx, wikiSearchOptions{
			Query:  query,
			Folder: CanonicalMemoriesDir,
			Limit:  8,
		})
		memories := make([]model.Object, 0, len(memHits))
		if len(memHits) > 0 {
			md.WriteString("\n## Relevant Memories\n\n")
		}
		for _, h := range memHits {
			if strings.EqualFold(h.Path, CanonicalAboutPath) {
				continue
			}
			snip, _ := takeText(h.Snippet, 260)
			if snip == "" {
				break
			}
			item := model.Object{
				"id":          h.ID,
				"path":        h.Path,
				"title":       h.Title,
				"type":        h.Type,
				"snippet":     snip,
				"modified_at": h.ModifiedAt,
			}
			if h.Stale {
				item["stale"] = true
				item["stale_reason"] = h.StaleReason
			}
			if h.Status != "" {
				item["status"] = h.Status
			}
			memories = append(memories, item)
			md.WriteString(fmt.Sprintf("- **%s** (`%s`): %s\n", h.Title, h.Path, snip))
		}
		bundle["memories"] = memories

		if query != "" && remaining > 400 {
			docHits, _ := s.searchWiki(ctx, wikiSearchOptions{
				Query:  query,
				Folder: CanonicalDocumentsDir,
				Limit:  5,
			})
			docs := make([]model.Object, 0, len(docHits))
			if len(docHits) > 0 {
				md.WriteString("\n## Relevant Documents\n\n")
			}
			for _, h := range docHits {
				snip, _ := takeText(h.Snippet, 260)
				if snip == "" {
					break
				}
				docs = append(docs, model.Object{
					"id":          h.ID,
					"path":        h.Path,
					"title":       h.Title,
					"snippet":     snip,
					"modified_at": h.ModifiedAt,
				})
				md.WriteString(fmt.Sprintf("- **%s** (`%s`): %s\n", h.Title, h.Path, snip))
			}
			bundle["documents"] = docs
		}
	}

	if optBool(opts.IncludeJournal, true) && remaining > 200 {
		if data, _, j, err := s.loadJournal(ctx, principal); err == nil && j != nil && j.Latest.ID != "" {
			if week, ok := data.Weeks[j.Latest.ID]; ok {
				summaries := summarizeParsedMetrics(j.Latest.Metrics)
				lw := model.Object{
					"week_id":          j.Latest.ID,
					"title":            week.Title,
					"hypothesis":       week.Hypothesis,
					"method":           week.Method,
					"metric_summaries": summaries,
				}
				if week.Limitations != "" {
					lw["limitations"] = week.Limitations
				}
				if week.Discussion != nil && strings.TrimSpace(*week.Discussion) != "" {
					lw["discussion"] = *week.Discussion
				}
				if meta, ok := s.weekItemMeta(ctx, j.Latest.ID); ok {
					for k, v := range meta {
						lw[k] = v
					}
				}
				bundle["latest_week"] = lw
				statusStr, _ := lw["status"].(string)
				if statusStr != "" {
					md.WriteString(fmt.Sprintf("\n## Active Weekly Experiment (%s · %s)\n\n**%s** — %s\n", j.Latest.ID, statusStr, week.Title, week.Hypothesis))
				} else {
					md.WriteString(fmt.Sprintf("\n## Active Weekly Experiment (%s)\n\n**%s** — %s\n", j.Latest.ID, week.Title, week.Hypothesis))
				}
				for _, ms := range summaries {
					if val, ok := ms["value"]; ok {
						line := fmt.Sprintf("- **%s**: %v %s", ms["name"], val, ms["unit"])
						if tgt, hasT := ms["target"]; hasT {
							line += fmt.Sprintf(" (target %s%v)", ms["target_op"], tgt)
						}
						md.WriteString(line + "\n")
					}
				}
			}
		}
	}

	bundle["chars_used"] = maxChars - remaining
	return bundle, md.String(), nil
}

func (s *Server) toolAssembleContext(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in AssembleContextOptions
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	bundle, md, err := s.AssembleContext(ctx, principal, in)
	if err != nil {
		return errorResult(err)
	}
	if strings.EqualFold(strings.TrimSpace(in.Format), "markdown") {
		return CallToolResult{
			Content:           []Content{{Type: "text", Text: md}},
			StructuredContent: bundle,
		}
	}
	return jsonResult(bundle)
}

func (s *Server) toolScanWikiHealth(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:read"); err != nil {
		return errorResult(err)
	}
	tree, err := s.wiki.ListTree(ctx, "")
	if err != nil {
		return errorResult(err)
	}

	now := time.Now().UTC()
	var allFiles []string
	var mdFiles []string
	for _, entry := range tree.Items {
		if entry.IsDir {
			continue
		}
		allFiles = append(allFiles, entry.Path)
		if strings.EqualFold(path.Ext(entry.Path), ".md") {
			mdFiles = append(mdFiles, entry.Path)
		}
	}

	entityHandles := map[string][]string{} // normalized handle -> paths in Memories/
	staleMemories := []model.Object{}
	unverifiedMemories := []model.Object{}
	brokenLinks := []model.Object{}
	incomingCounts := map[string]int{}

	for _, relPath := range mdFiles {
		text, _, rerr := s.readWikiText(ctx, relPath, "")
		if rerr != nil {
			continue
		}
		props, _, body, _ := wiki.ParseMarkdownDoc(text)
		title := wiki.DisplayWikiTitle(relPath, props, body)

		isMem := strings.HasPrefix(strings.ToLower(relPath), strings.ToLower(CanonicalMemoriesDir)+"/") &&
			!strings.EqualFold(relPath, CanonicalAboutPath)
		if isMem {
			handles := append([]string{title}, wiki.PropStringSlice(props, "aliases")...)
			seenInFile := map[string]bool{}
			for _, h := range handles {
				norm := strings.ToLower(strings.TrimSpace(h))
				if norm == "" || seenInFile[norm] {
					continue
				}
				seenInFile[norm] = true
				entityHandles[norm] = append(entityHandles[norm], relPath)
			}
			if stale, reason := memoryStaleness(props, now); stale {
				staleMemories = append(staleMemories, model.Object{
					"path":   relPath,
					"title":  title,
					"reason": reason,
				})
			}
			st := strings.ToLower(wiki.PropString(props, "status"))
			if st == "draft" || st == "needs_review" {
				unverifiedMemories = append(unverifiedMemories, model.Object{
					"path":       relPath,
					"title":      title,
					"status":     st,
					"confidence": wiki.PropString(props, "confidence"),
				})
			}
		}

		for _, ref := range wiki.ExtractWikiLinks(body) {
			matched := false
			for _, candidate := range allFiles {
				if wiki.LinkMatchesTarget(ref.Target, relPath, candidate) {
					matched = true
					if !strings.EqualFold(candidate, relPath) {
						incomingCounts[candidate]++
					}
					break
				}
			}
			if !matched && len(brokenLinks) < 100 {
				brokenLinks = append(brokenLinks, model.Object{
					"source": relPath,
					"target": ref.Target,
					"kind":   ref.Kind,
				})
			}
		}
	}

	duplicateEntities := []model.Object{}
	for handle, paths := range entityHandles {
		if len(paths) > 1 {
			sort.Strings(paths)
			duplicateEntities = append(duplicateEntities, model.Object{
				"handle": handle,
				"paths":  paths,
			})
		}
	}
	sort.Slice(duplicateEntities, func(i, j int) bool {
		return duplicateEntities[i]["handle"].(string) < duplicateEntities[j]["handle"].(string)
	})

	orphanPages := []string{}
	for _, relPath := range mdFiles {
		if strings.EqualFold(relPath, CanonicalGuidePath) || strings.EqualFold(relPath, CanonicalAboutPath) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(relPath), strings.ToLower(CanonicalSkillsDir)+"/") {
			continue
		}
		if incomingCounts[relPath] == 0 && len(orphanPages) < 50 {
			orphanPages = append(orphanPages, relPath)
		}
	}

	return jsonResult(model.Object{
		"summary": model.Object{
			"total_markdown_files": len(mdFiles),
			"duplicate_entities":   len(duplicateEntities),
			"stale_memories":       len(staleMemories),
			"unverified_memories":  len(unverifiedMemories),
			"broken_links":         len(brokenLinks),
			"orphan_pages":         len(orphanPages),
		},
		"duplicate_entities":  duplicateEntities,
		"stale_memories":      staleMemories,
		"unverified_memories": unverifiedMemories,
		"broken_links":        brokenLinks,
		"orphan_pages":        orphanPages,
	})
}
