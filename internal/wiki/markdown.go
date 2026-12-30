package wiki

import (
	"fmt"
	"github.com/open-source-life/open-source-life/internal/model"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// ParseMarkdownDoc splits optional leading YAML frontmatter from a Markdown body.
func ParseMarkdownDoc(raw string) (props map[string]any, order []string, body string, hasFM bool) {
	props = map[string]any{}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return props, nil, raw, false
	}
	rest := normalized[4:]
	endIdx := strings.Index(rest, "\n---\n")
	endLen := 5
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - 4
			endLen = 4
		} else if strings.HasPrefix(rest, "---\n") {
			endIdx = 0
			endLen = 4
		} else {
			return props, nil, raw, false
		}
	}
	fmText := rest[:endIdx]
	body = strings.TrimPrefix(rest[endIdx+endLen:], "\n")
	hasFM = true

	lines := strings.Split(fmText, "\n")
	var currentListKey string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if currentListKey != "" && (strings.HasPrefix(trimmed, "- ") || trimmed == "-") {
			item := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
			item = unquoteScalar(item)
			existing, _ := props[currentListKey].([]string)
			props[currentListKey] = append(existing, item)
			continue
		}
		currentListKey = ""
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		if key == "" {
			continue
		}
		valRaw := strings.TrimSpace(line[colon+1:])
		if _, seen := props[key]; !seen {
			order = append(order, key)
		}
		if valRaw == "" {
			props[key] = []string{}
			currentListKey = key
			continue
		}
		if strings.HasPrefix(valRaw, "[") && strings.HasSuffix(valRaw, "]") {
			props[key] = parseInlineList(valRaw)
			continue
		}
		props[key] = parseScalar(valRaw)
	}
	return props, order, body, hasFM
}

func unquoteScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		if s[0] == '"' {
			if u, err := strconv.Unquote(s); err == nil {
				return u
			}
		}
		return s[1 : len(s)-1]
	}
	return s
}

func parseScalar(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "true" {
		return true
	}
	if trimmed == "false" {
		return false
	}
	if len(trimmed) >= 2 && ((trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"') || (trimmed[0] == '\'' && trimmed[len(trimmed)-1] == '\'')) {
		return unquoteScalar(trimmed)
	}
	// Preserve clean integer / float scalars without mangling dates/versions (e.g. 2026-12-27, 1.0.0).
	if i, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return i
	}
	if strings.Contains(trimmed, ".") && strings.Count(trimmed, ".") == 1 {
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return f
		}
	}
	return trimmed
}

func parseInlineList(raw string) []string {
	inner := strings.TrimSpace(raw[1 : len(raw)-1])
	if inner == "" {
		return []string{}
	}
	var out []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if quote != 0 {
			if ch == '\\' && i+1 < len(inner) {
				i++
				cur.WriteByte(inner[i])
			} else if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
		} else if ch == '"' || ch == '\'' {
			quote = ch
		} else if ch == ',' {
			if item := strings.TrimSpace(cur.String()); item != "" {
				out = append(out, item)
			}
			cur.Reset()
		} else {
			cur.WriteByte(ch)
		}
	}
	if item := strings.TrimSpace(cur.String()); item != "" {
		out = append(out, item)
	}
	return out
}

func RenderMarkdownDoc(props map[string]any, order []string, body string) string {
	if len(props) == 0 {
		return body
	}
	keys := make([]string, 0, len(props))
	seen := map[string]bool{}
	for _, k := range order {
		if _, ok := props[k]; ok && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	var extra []string
	for k := range props {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	keys = append(keys, extra...)

	var b strings.Builder
	b.WriteString("---\n")
	for _, k := range keys {
		v := props[k]
		if v == nil {
			continue
		}
		switch val := v.(type) {
		case bool:
			fmt.Fprintf(&b, "%s: %t\n", k, val)
		case []string:
			if len(val) == 0 {
				fmt.Fprintf(&b, "%s: []\n", k)
			} else {
				quoted := make([]string, len(val))
				for i, item := range val {
					quoted[i] = formatYAMLScalar(item)
				}
				fmt.Fprintf(&b, "%s: [%s]\n", k, strings.Join(quoted, ", "))
			}
		case []any:
			items := make([]string, 0, len(val))
			for _, item := range val {
				items = append(items, formatYAMLScalar(fmt.Sprint(item)))
			}
			fmt.Fprintf(&b, "%s: [%s]\n", k, strings.Join(items, ", "))
		default:
			fmt.Fprintf(&b, "%s: %s\n", k, formatYAMLScalar(fmt.Sprint(val)))
		}
	}
	b.WriteString("---\n")
	if strings.TrimSpace(body) != "" {
		b.WriteString("\n")
		b.WriteString(strings.TrimLeft(body, "\n"))
		if !strings.HasSuffix(body, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func formatYAMLScalar(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if s == "" {
		return `""`
	}
	needsQuote := strings.TrimSpace(s) != s ||
		strings.ContainsAny(s, `:#[]{},&*!|>'"%@`+"`") ||
		s == "true" || s == "false" || s == "null" || s == "~" ||
		strings.HasPrefix(s, "-") || strings.HasPrefix(s, "?")
	if needsQuote {
		return strconv.Quote(s)
	}
	return s
}

func PropString(props map[string]any, keys ...string) string {
	for _, k := range keys {
		for pk, pv := range props {
			if strings.EqualFold(pk, k) {
				if s, ok := pv.(string); ok {
					return strings.TrimSpace(s)
				}
			}
		}
	}
	return ""
}

func PropBool(props map[string]any, key string, fallback bool) bool {
	for pk, pv := range props {
		if strings.EqualFold(pk, key) {
			switch v := pv.(type) {
			case bool:
				return v
			case string:
				low := strings.ToLower(strings.TrimSpace(v))
				if low == "true" || low == "yes" || low == "1" {
					return true
				}
				if low == "false" || low == "no" || low == "0" {
					return false
				}
			}
		}
	}
	return fallback
}

func PropStringSlice(props map[string]any, key string) []string {
	for pk, pv := range props {
		if strings.EqualFold(pk, key) {
			switch v := pv.(type) {
			case []string:
				return v
			case []any:
				out := make([]string, 0, len(v))
				for _, item := range v {
					if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
						out = append(out, s)
					}
				}
				return out
			case string:
				if strings.TrimSpace(v) != "" {
					return []string{strings.TrimSpace(v)}
				}
			}
		}
	}
	return nil
}

func DisplayWikiTitle(relPath string, props map[string]any, body string) string {
	if t := PropString(props, "title", "name"); t != "" {
		return t
	}
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			if heading := strings.TrimSpace(strings.TrimPrefix(trimmed, "# ")); heading != "" {
				return heading
			}
		}
		if trimmed != "" {
			break
		}
	}
	base := path.Base(relPath)
	ext := path.Ext(base)
	if strings.EqualFold(ext, ".md") || strings.EqualFold(ext, ".markdown") || strings.EqualFold(ext, ".xmind") || strings.EqualFold(ext, ".concepts") || strings.EqualFold(ext, ".concept") {
		base = strings.TrimSuffix(base, ext)
	}
	if strings.EqualFold(base, "SKILL") && strings.Contains(relPath, "/") {
		return path.Base(path.Dir(relPath))
	}
	return base
}

func SafePageFilename(title string) string {
	title = strings.TrimSpace(title)
	var b strings.Builder
	prevSpace := false
	for _, r := range title {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|#[]`, r) {
			if !prevSpace && b.Len() > 0 {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		if unicode.IsSpace(r) {
			if !prevSpace && b.Len() > 0 {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	out := strings.Trim(strings.TrimSpace(b.String()), ".")
	if out == "" {
		return "Untitled"
	}
	if len(out) > 120 {
		out = strings.TrimSpace(out[:120])
	}
	return out
}

func SafeSkillSlug(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteRune('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "skill"
	}
	if len(out) > 64 {
		out = strings.Trim(out[:64], "-")
	}
	return out
}

type WikiLinkRef struct {
	Target string
	Kind   string // "wikilink", "embed", "markdown_link"
}

var (
	reWikiLink = regexp.MustCompile(`(!)?\[\[([^\]\n]+)\]\]`)
	reMDLink   = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
)

func ExtractWikiLinks(content string) []WikiLinkRef {
	var out []WikiLinkRef
	for _, m := range reWikiLink.FindAllStringSubmatch(content, -1) {
		target := strings.TrimSpace(m[2])
		if i := strings.IndexByte(target, '|'); i >= 0 {
			target = strings.TrimSpace(target[:i])
		}
		if i := strings.IndexByte(target, '#'); i >= 0 {
			target = strings.TrimSpace(target[:i])
		}
		if target == "" {
			continue
		}
		kind := "wikilink"
		if m[1] == "!" {
			kind = "embed"
		}
		out = append(out, WikiLinkRef{Target: target, Kind: kind})
	}
	for _, m := range reMDLink.FindAllStringSubmatch(content, -1) {
		target := strings.TrimSpace(m[1])
		low := strings.ToLower(target)
		if target == "" || strings.HasPrefix(target, "#") ||
			strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") ||
			strings.HasPrefix(low, "mailto:") {
			continue
		}
		if i := strings.IndexByte(target, '#'); i >= 0 {
			target = strings.TrimSpace(target[:i])
		}
		target = strings.TrimPrefix(target, "./")
		if target != "" {
			out = append(out, WikiLinkRef{Target: target, Kind: "markdown_link"})
		}
	}
	return out
}

func LinkMatchesTarget(linkTarget, sourcePath, targetPath string) bool {
	linkTarget = strings.TrimSpace(strings.ReplaceAll(linkTarget, "\\", "/"))
	if linkTarget == "" {
		return false
	}
	targetClean := strings.TrimPrefix(path.Clean(targetPath), "./")
	targetNoExt := strings.TrimSuffix(targetClean, path.Ext(targetClean))
	targetBase := path.Base(targetClean)
	targetStem := strings.TrimSuffix(targetBase, path.Ext(targetBase))

	candidates := []string{linkTarget}
	if !strings.HasSuffix(strings.ToLower(linkTarget), ".md") {
		candidates = append(candidates, linkTarget+".md")
	}
	if sourceDir := path.Dir(sourcePath); sourceDir != "." && sourceDir != "" {
		joined := path.Clean(path.Join(sourceDir, linkTarget))
		candidates = append(candidates, joined)
		if !strings.HasSuffix(strings.ToLower(joined), ".md") {
			candidates = append(candidates, joined+".md")
		}
	}
	for _, cand := range candidates {
		c := strings.TrimPrefix(path.Clean(cand), "./")
		if strings.EqualFold(c, targetClean) || strings.EqualFold(c, targetNoExt) ||
			strings.EqualFold(c, targetBase) || strings.EqualFold(c, targetStem) {
			return true
		}
	}
	return false
}

type MarkdownHeading struct {
	Level  int    `json:"level"`
	Title  string `json:"title"`
	Offset int    `json:"offset"`
	End    int    `json:"-"`
}

// ExtractMarkdownHeadings parses ATX headings (# .. ######) outside fenced code
// blocks and computes each section's character [Offset, End) span in body.
func ExtractMarkdownHeadings(body string) []MarkdownHeading {
	lines := strings.Split(body, "\n")
	var headings []MarkdownHeading
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	pos := 0
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			ch := trimmed[0]
			n := 0
			for n < len(trimmed) && trimmed[n] == ch {
				n++
			}
			if !inFence {
				inFence = true
				fenceChar = ch
				fenceLen = n
			} else if ch == fenceChar && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				inFence = false
			}
		} else if !inFence && strings.HasPrefix(trimmed, "#") {
			lvl := 0
			for lvl < len(trimmed) && lvl < 6 && trimmed[lvl] == '#' {
				lvl++
			}
			if lvl > 0 && lvl < len(trimmed) && trimmed[lvl] == ' ' {
				title := strings.TrimSpace(strings.TrimRight(trimmed[lvl+1:], "# "))
				if title != "" {
					headings = append(headings, MarkdownHeading{
						Level:  lvl,
						Title:  title,
						Offset: pos,
						End:    len(body),
					})
				}
			}
		}
		pos += len(line)
		if i < len(lines)-1 {
			pos++ // '\n'
		}
	}
	for i := range headings {
		for j := i + 1; j < len(headings); j++ {
			if headings[j].Level <= headings[i].Level {
				headings[i].End = headings[j].Offset
				break
			}
		}
	}
	return headings
}

func FindMarkdownHeading(body, query string) (MarkdownHeading, bool) {
	want := strings.ToLower(strings.TrimSpace(strings.TrimLeft(query, "# ")))
	if want == "" {
		return MarkdownHeading{}, false
	}
	headings := ExtractMarkdownHeadings(body)
	for _, h := range headings {
		if strings.ToLower(h.Title) == want || SafeSkillSlug(h.Title) == want {
			return h, true
		}
	}
	for _, h := range headings {
		if strings.Contains(strings.ToLower(h.Title), want) {
			return h, true
		}
	}
	return MarkdownHeading{}, false
}

type InsertPosition struct {
	Type    string `json:"type"`
	Anchor  string `json:"anchor"`
	Heading string `json:"heading"`
}

func ApplyInsertContent(body, newStr string, pos *InsertPosition) (string, error) {
	if strings.TrimSpace(newStr) == "" {
		return "", &model.Error{Code: "invalid_request", Message: "insert_content requires non-empty new_str"}
	}
	pType := "end"
	if pos != nil && strings.TrimSpace(pos.Type) != "" {
		pType = strings.ToLower(strings.TrimSpace(pos.Type))
	}
	trimmedNew := strings.Trim(newStr, "\n")

	switch pType {
	case "start":
		if strings.TrimSpace(body) == "" {
			return trimmedNew + "\n", nil
		}
		return trimmedNew + "\n\n" + strings.TrimLeft(body, "\n"), nil

	case "end":
		if strings.TrimSpace(body) == "" {
			return trimmedNew + "\n", nil
		}
		base := strings.TrimRight(body, "\n")
		return base + "\n\n" + trimmedNew + "\n", nil

	case "after_content":
		anchor := ""
		if pos != nil {
			anchor = pos.Anchor
		}
		if anchor == "" {
			return "", &model.Error{Code: "invalid_request", Message: "position.anchor is required for after_content"}
		}
		count := strings.Count(body, anchor)
		if count == 0 {
			return "", &model.Error{Code: "no_match", Message: "position.anchor did not match current page body"}
		}
		if count > 1 {
			return "", &model.Error{Code: "ambiguous_match", Message: fmt.Sprintf("position.anchor matched %d places; provide a more specific anchor", count)}
		}
		idx := strings.Index(body, anchor) + len(anchor)
		// Advance to the end of the line containing the anchor.
		if nl := strings.IndexByte(body[idx:], '\n'); nl >= 0 {
			idx += nl + 1
		} else {
			idx = len(body)
		}
		prefix := strings.TrimRight(body[:idx], "\n")
		suffix := strings.TrimLeft(body[idx:], "\n")
		if suffix == "" {
			return prefix + "\n\n" + trimmedNew + "\n", nil
		}
		return prefix + "\n\n" + trimmedNew + "\n\n" + suffix, nil

	case "before_content":
		anchor := ""
		if pos != nil {
			anchor = pos.Anchor
		}
		if anchor == "" {
			return "", &model.Error{Code: "invalid_request", Message: "position.anchor is required for before_content"}
		}
		count := strings.Count(body, anchor)
		if count == 0 {
			return "", &model.Error{Code: "no_match", Message: "position.anchor did not match current page body"}
		}
		if count > 1 {
			return "", &model.Error{Code: "ambiguous_match", Message: fmt.Sprintf("position.anchor matched %d places; provide a more specific anchor", count)}
		}
		idx := strings.Index(body, anchor)
		// Rewind to the start of the line containing the anchor.
		if nl := strings.LastIndexByte(body[:idx], '\n'); nl >= 0 {
			idx = nl + 1
		} else {
			idx = 0
		}
		prefix := strings.TrimRight(body[:idx], "\n")
		suffix := strings.TrimLeft(body[idx:], "\n")
		if prefix == "" {
			return trimmedNew + "\n\n" + suffix, nil
		}
		return prefix + "\n\n" + trimmedNew + "\n\n" + suffix, nil

	case "under_heading":
		heading := ""
		if pos != nil {
			heading = pos.Heading
		}
		if strings.TrimSpace(heading) == "" {
			return "", &model.Error{Code: "invalid_request", Message: "position.heading is required for under_heading"}
		}
		h, ok := FindMarkdownHeading(body, heading)
		if !ok {
			return "", &model.Error{Code: "not_found", Message: fmt.Sprintf("Heading %q not found in page", heading)}
		}
		prefix := strings.TrimRight(body[:h.End], "\n")
		suffix := strings.TrimLeft(body[h.End:], "\n")
		if suffix == "" {
			return prefix + "\n\n" + trimmedNew + "\n", nil
		}
		return prefix + "\n\n" + trimmedNew + "\n\n" + suffix, nil

	default:
		return "", &model.Error{Code: "invalid_request", Message: fmt.Sprintf("Unknown position.type %q; supported: start, end, before_content, after_content, under_heading", pType)}
	}
}

func DroppedWikiLinks(oldBody, newBody string) []string {
	oldRefs := ExtractWikiLinks(oldBody)
	if len(oldRefs) == 0 {
		return nil
	}
	newSet := map[string]bool{}
	for _, r := range ExtractWikiLinks(newBody) {
		newSet[strings.ToLower(r.Target)] = true
	}
	seen := map[string]bool{}
	var dropped []string
	for _, r := range oldRefs {
		if r.Kind != "wikilink" && r.Kind != "embed" {
			continue
		}
		key := strings.ToLower(r.Target)
		if !newSet[key] && !seen[key] {
			seen[key] = true
			if r.Kind == "embed" {
				dropped = append(dropped, "![["+r.Target+"]]")
			} else {
				dropped = append(dropped, "[["+r.Target+"]]")
			}
		}
	}
	return dropped
}
