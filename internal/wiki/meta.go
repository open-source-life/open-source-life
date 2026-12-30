package wiki

import (
	"context"
	"io"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

const maxMetaReadBytes = 64 * 1024

var (
	inlineTagRe = regexp.MustCompile(`(?:^|[\s(])#([\p{L}\p{N}_][\p{L}\p{N}_/-]*)`)
	wikiLinkRe  = regexp.MustCompile(`!?\[\[([^\]|#\n]+)`)
	hexColorRe  = regexp.MustCompile(`^(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	digitsRe    = regexp.MustCompile(`^\d+$`)
)

// PopulateMetadata enriches Markdown entries in res with parsed YAML frontmatter
// properties, tags, and outgoing wikilinks (for Obsidian Bases views).
func (s *Store) PopulateMetadata(ctx context.Context, res *TreeResponse, at string) {
	if res == nil {
		return
	}
	for i := range res.Items {
		item := &res.Items[i]
		if item.IsDir {
			continue
		}
		if isMarkdownName(item.Name) {
			rc, _, err := s.OpenFile(ctx, item.Path, at)
			if err != nil {
				continue
			}
			raw, _ := io.ReadAll(io.LimitReader(rc, maxMetaReadBytes))
			rc.Close()
			props, tags, links := extractMarkdownMeta(string(raw))
			if len(props) > 0 {
				item.Properties = props
			}
			if len(tags) > 0 {
				item.Tags = tags
			}
			if len(links) > 0 {
				item.Links = links
			}
			continue
		}
		if IsXMindPath(item.Name) {
			rc, _, err := s.OpenFile(ctx, item.Path, at)
			if err != nil {
				continue
			}
			raw, _ := io.ReadAll(io.LimitReader(rc, MaxXMindFileBytes))
			rc.Close()
			if wb, err := ParseXMindBytes(raw); err == nil {
				item.Properties = map[string]any{
					"type":   "xmind",
					"sheets": len(wb.Sheets),
					"topics": wb.TopicCount(),
				}
				if labels := wb.Labels(); len(labels) > 0 {
					item.Tags = labels
				}
			}
			continue
		}
		if IsConceptsPath(item.Name) {
			rc, _, err := s.OpenFile(ctx, item.Path, at)
			if err != nil {
				continue
			}
			raw, _ := io.ReadAll(io.LimitReader(rc, MaxConceptsFileBytes))
			rc.Close()
			if drawing, err := ParseConceptsBytes(raw); err == nil {
				item.Properties = map[string]any{
					"type":    "concepts",
					"format":  drawing.Format,
					"strokes": len(drawing.Strokes),
					"layers":  drawing.LayerCount,
					"images":  len(drawing.Images),
				}
			}
		}
	}
}

func isMarkdownName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown") || strings.HasSuffix(lower, ".mdx")
}

func extractMarkdownMeta(raw string) (map[string]any, []string, []string) {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	var props map[string]any
	body := text

	if strings.HasPrefix(text, "---\n") {
		rest := text[4:]
		if idx := findFrontmatterEnd(rest); idx >= 0 {
			fmRaw := rest[:idx]
			var parsed map[string]any
			if err := yaml.Unmarshal([]byte(fmRaw), &parsed); err == nil && len(parsed) > 0 {
				props = make(map[string]any, len(parsed))
				for k, v := range parsed {
					props[k] = normalizeYAMLValue(v)
				}
			}
			// Advance past closing delimiter line.
			after := rest[idx:]
			if nl := strings.IndexByte(after, '\n'); nl >= 0 {
				body = after[nl+1:]
			} else {
				body = ""
			}
		}
	}

	tagSet := map[string]bool{}
	var tags []string
	addTag := func(t string) {
		t = strings.Trim(strings.TrimPrefix(strings.TrimSpace(t), "#"), "/")
		if t == "" || hexColorRe.MatchString(t) || digitsRe.MatchString(t) {
			return
		}
		key := strings.ToLower(t)
		if !tagSet[key] {
			tagSet[key] = true
			tags = append(tags, t)
		}
	}

	// Tags from frontmatter (`tags` / `tag`)
	for k, v := range props {
		lk := strings.ToLower(k)
		if lk != "tags" && lk != "tag" {
			continue
		}
		switch tv := v.(type) {
		case string:
			for _, part := range strings.FieldsFunc(tv, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
				addTag(part)
			}
		case []any:
			for _, item := range tv {
				if s, ok := item.(string); ok {
					addTag(s)
				}
			}
		}
	}

	// Inline #tags and [[wikilinks]] outside fenced code blocks.
	linkSet := map[string]bool{}
	var links []string
	inFence := false
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if !strings.HasPrefix(trimmed, "#") {
			for _, m := range inlineTagRe.FindAllStringSubmatch(line, -1) {
				addTag(m[1])
			}
		}
		for _, m := range wikiLinkRe.FindAllStringSubmatch(line, -1) {
			target := strings.TrimSpace(m[1])
			if target != "" && !linkSet[target] {
				linkSet[target] = true
				links = append(links, target)
			}
		}
	}
	return props, tags, links
}

func findFrontmatterEnd(rest string) int {
	pos := 0
	for pos <= len(rest) {
		nl := strings.IndexByte(rest[pos:], '\n')
		var line string
		if nl < 0 {
			line = rest[pos:]
		} else {
			line = rest[pos : pos+nl]
		}
		t := strings.TrimSpace(line)
		if t == "---" || t == "..." {
			return pos
		}
		if nl < 0 {
			break
		}
		pos += nl + 1
	}
	return -1
}

func normalizeYAMLValue(v any) any {
	switch x := v.(type) {
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 && x.Nanosecond() == 0 {
			return x.Format("2006-01-02")
		}
		return x.UTC().Format(time.RFC3339)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeYAMLValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = normalizeYAMLValue(item)
		}
		return out
	default:
		return v
	}
}
