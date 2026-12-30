package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

func isMarkdownWikiPath(relPath string) bool {
	switch strings.ToLower(path.Ext(relPath)) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mdx":
		return true
	}
	return false
}

func (s *Server) toolListWikiPages(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:read"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Section string `json:"section"`
		Folder  string `json:"folder"`
		Query   string `json:"query"`
		At      string `json:"at"`
		Limit   int    `json:"limit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	tree, err := s.wiki.ListTree(ctx, in.At)
	if err != nil {
		return errorResult(err)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	folder := strings.Trim(strings.TrimSpace(in.Folder), "/")
	section := strings.ToLower(strings.TrimSpace(in.Section))
	switch section {
	case "memories":
		folder = CanonicalMemoriesDir
	case "documents":
		folder = CanonicalDocumentsDir
	case "skills":
		folder = CanonicalSkillsDir
	}
	qLower := strings.ToLower(strings.TrimSpace(in.Query))

	type listedItem struct {
		ID         string   `json:"id"`
		Path       string   `json:"path"`
		Name       string   `json:"name"`
		Title      string   `json:"title"`
		IsDir      bool     `json:"is_dir"`
		Size       int64    `json:"size,omitempty"`
		MIME       string   `json:"mime,omitempty"`
		SHA256     string   `json:"sha256,omitempty"`
		ModifiedAt string   `json:"modified_at,omitempty"`
		URL        string   `json:"url"`
		Type       string   `json:"type,omitempty"`
		Tags       []string `json:"tags,omitempty"`
	}

	items := make([]listedItem, 0, len(tree.Items))
	for _, entry := range tree.Items {
		if folder != "" {
			if !strings.EqualFold(entry.Path, folder) && !strings.HasPrefix(strings.ToLower(entry.Path), strings.ToLower(folder)+"/") {
				continue
			}
		}
		if section == "root" && strings.Contains(entry.Path, "/") {
			continue
		}
		if qLower != "" && !strings.Contains(strings.ToLower(entry.Path), qLower) {
			continue
		}
		li := listedItem{
			ID:         "wiki:" + entry.Path,
			Path:       entry.Path,
			Name:       entry.Name,
			Title:      strings.TrimSuffix(entry.Name, path.Ext(entry.Name)),
			IsDir:      entry.IsDir,
			Size:       entry.Size,
			MIME:       entry.MIME,
			SHA256:     entry.SHA256,
			ModifiedAt: entry.ModifiedAt,
			URL:        s.wikiURL(entry.Path),
		}
		if !entry.IsDir && strings.EqualFold(path.Ext(entry.Path), ".md") && in.At == "" {
			if text, _, rerr := s.readWikiText(ctx, entry.Path, ""); rerr == nil {
				props, _, body, _ := wiki.ParseMarkdownDoc(text)
				li.Title = wiki.DisplayWikiTitle(entry.Path, props, body)
				li.Type = wiki.PropString(props, "type")
				li.Tags = wiki.PropStringSlice(props, "tags")
			}
		}
		items = append(items, li)
	}
	if section == "recent" {
		filtered := make([]listedItem, 0, len(items))
		for _, it := range items {
			if !it.IsDir {
				filtered = append(filtered, it)
			}
		}
		sort.Slice(filtered, func(i, j int) bool {
			return filtered[i].ModifiedAt > filtered[j].ModifiedAt
		})
		items = filtered
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return jsonResult(model.Object{
		"at":       tree.At,
		"earliest": tree.Earliest,
		"latest":   tree.Latest,
		"items":    items,
	})
}

type createWikiPageSpec struct {
	Path            string         `json:"path"`
	Title           string         `json:"title"`
	Content         string         `json:"content"`
	Properties      map[string]any `json:"properties"`
	IsSkill         bool           `json:"is_skill"`
	Overwrite       bool           `json:"overwrite"`
	AllowSystemEdit bool           `json:"allow_system_edit"`
}

func (s *Server) toolCreateWikiPages(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Parent          string               `json:"parent"`
		Pages           []createWikiPageSpec `json:"pages"`
		Path            string               `json:"path"`
		Title           string               `json:"title"`
		Content         string               `json:"content"`
		Properties      map[string]any       `json:"properties"`
		IsSkill         bool                 `json:"is_skill"`
		Overwrite       bool                 `json:"overwrite"`
		AllowSystemEdit bool                 `json:"allow_system_edit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	specs := in.Pages
	if len(specs) == 0 && (in.Path != "" || in.Title != "" || in.Content != "") {
		specs = []createWikiPageSpec{{
			Path:            in.Path,
			Title:           in.Title,
			Content:         in.Content,
			Properties:      in.Properties,
			IsSkill:         in.IsSkill,
			Overwrite:       in.Overwrite,
			AllowSystemEdit: in.AllowSystemEdit,
		}}
	}
	if len(specs) == 0 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "Provide pages (or title/path and content)"})
	}
	if len(specs) > 25 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "At most 25 pages per call"})
	}

	parent := strings.Trim(strings.TrimSpace(in.Parent), "/")
	parentLow := strings.ToLower(parent)
	nowRFC := time.Now().UTC().Format(time.RFC3339)

	created := make([]model.Object, 0, len(specs))
	for _, spec := range specs {
		if len(spec.Content) > maxWikiWriteBytes {
			return errorResult(&model.Error{Code: "payload_too_large", Message: "Page content exceeds 4 MiB limit"})
		}
		props := map[string]any{}
		for k, v := range spec.Properties {
			props[k] = v
		}
		title := strings.TrimSpace(spec.Title)
		if title == "" {
			title = wiki.PropString(props, "title", "name")
		}

		isSkill := spec.IsSkill || parentLow == "skills" || wiki.PropBool(props, "is_skill", false)
		relPath := strings.TrimSpace(spec.Path)
		if relPath == "" {
			if title == "" {
				return errorResult(&model.Error{Code: "invalid_request", Message: "Each page requires title or path"})
			}
			switch {
			case isSkill:
				relPath = CanonicalSkillsDir + "/" + wiki.SafeSkillSlug(title) + "/SKILL.md"
			case parentLow == "memory" || parentLow == "memories":
				relPath = CanonicalMemoriesDir + "/" + wiki.SafePageFilename(title) + ".md"
			case parentLow == "documents" || parentLow == "docs":
				relPath = CanonicalDocumentsDir + "/" + wiki.SafePageFilename(title) + ".md"
			case parent != "":
				relPath = parent + "/" + wiki.SafePageFilename(title) + ".md"
			default:
				relPath = wiki.SafePageFilename(title) + ".md"
			}
		} else if !strings.Contains(relPath, "/") && parent != "" {
			switch parentLow {
			case "memory", "memories":
				relPath = CanonicalMemoriesDir + "/" + relPath
			case "documents", "docs":
				relPath = CanonicalDocumentsDir + "/" + relPath
			case "skills":
				relPath = CanonicalSkillsDir + "/" + relPath
			default:
				relPath = parent + "/" + relPath
			}
		}

		cleanPath, err := wiki.SafeRelPath(relPath)
		if err != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
		}
		if rc, _, openErr := s.wiki.OpenFile(ctx, cleanPath, ""); openErr == nil {
			rc.Close()
			if !spec.Overwrite {
				return errorResult(&model.Error{Code: "conflict", Message: fmt.Sprintf("Wiki file %q already exists; use update_wiki_page or set overwrite=true", cleanPath)})
			}
			if isProtectedSystemPath(cleanPath, props) && !spec.AllowSystemEdit && !in.AllowSystemEdit {
				return errorResult(&model.Error{Code: "protected_file", Message: fmt.Sprintf("Overwriting existing system file %q requires explicit user approval and allow_system_edit=true", cleanPath)})
			}
		}

		if wiki.IsXMindPath(cleanPath) {
			fallback := title
			if fallback == "" {
				fallback = strings.TrimSuffix(path.Base(cleanPath), path.Ext(cleanPath))
			}
			wb, perr := wiki.ParseXMindContent(spec.Content, fallback)
			if perr != nil {
				return errorResult(&model.Error{Code: "invalid_request", Message: perr.Error()})
			}
			zipBytes, eerr := wiki.EncodeXMind(wb, nil)
			if eerr != nil {
				return errorResult(&model.Error{Code: "invalid_request", Message: eerr.Error()})
			}
			entry, err := s.wiki.WriteFile(ctx, cleanPath, bytes.NewReader(zipBytes), wiki.XMindMIME)
			if err != nil {
				return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
			}
			created = append(created, model.Object{
				"id":          "wiki:" + entry.Path,
				"path":        entry.Path,
				"title":       wb.Title(fallback),
				"url":         s.wikiURL(entry.Path),
				"sha256":      entry.SHA256,
				"modified_at": entry.ModifiedAt,
			})
			continue
		}

		if !isMarkdownWikiPath(cleanPath) {
			entry, err := s.wiki.WriteFile(ctx, cleanPath, strings.NewReader(spec.Content), "")
			if err != nil {
				return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
			}
			created = append(created, model.Object{
				"id":          "wiki:" + entry.Path,
				"path":        entry.Path,
				"title":       strings.TrimSuffix(path.Base(entry.Path), path.Ext(entry.Path)),
				"url":         s.wikiURL(entry.Path),
				"sha256":      entry.SHA256,
				"modified_at": entry.ModifiedAt,
			})
			continue
		}

		// Merge any frontmatter already embedded inside spec.Content with spec.Properties.
		contentProps, order, body, hasFM := wiki.ParseMarkdownDoc(spec.Content)
		merged := map[string]any{}
		for k, v := range contentProps {
			merged[k] = v
		}
		for k, v := range props {
			if _, exists := merged[k]; !exists {
				order = append(order, k)
			}
			merged[k] = v
		}

		if parentLow == "memory" || parentLow == "memories" {
			if title != "" && wiki.PropString(merged, "title") == "" {
				merged["title"] = title
				order = append([]string{"title"}, order...)
			}
			if wiki.PropString(merged, "type") == "" {
				merged["type"] = "Notes"
				order = append(order, "type")
			}
			if wiki.PropString(merged, "updated_at") == "" {
				merged["updated_at"] = nowRFC
				order = append(order, "updated_at")
			}
		} else if isSkill {
			if wiki.PropString(merged, "name") == "" && title != "" {
				merged["name"] = title
				order = append([]string{"name"}, order...)
			}
			if _, ok := merged["enabled"]; !ok {
				merged["enabled"] = true
				order = append(order, "enabled")
			}
			if !strings.HasPrefix(strings.ToLower(cleanPath), strings.ToLower(CanonicalSkillsDir)+"/") {
				merged["is_skill"] = true
				order = append(order, "is_skill")
			}
		} else if len(merged) > 0 {
			if title != "" && wiki.PropString(merged, "title") == "" {
				merged["title"] = title
				order = append([]string{"title"}, order...)
			}
		}

		finalContent := spec.Content
		if len(merged) > 0 {
			if !hasFM {
				body = spec.Content
			}
			finalContent = wiki.RenderMarkdownDoc(merged, order, body)
		}
		if err := checkMemoryOrSkillSafety(cleanPath, finalContent, isSkill); err != nil {
			return errorResult(err)
		}

		entry, err := s.wiki.WriteFile(ctx, cleanPath, strings.NewReader(finalContent), "text/markdown")
		if err != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
		}
		created = append(created, model.Object{
			"id":          "wiki:" + entry.Path,
			"path":        entry.Path,
			"title":       wiki.DisplayWikiTitle(entry.Path, merged, body),
			"url":         s.wikiURL(entry.Path),
			"sha256":      entry.SHA256,
			"modified_at": entry.ModifiedAt,
			"properties":  merged,
		})
	}
	return jsonResult(model.Object{"pages": created})
}

func (s *Server) toolUpdateWikiPage(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path       string `json:"path"`
		ID         string `json:"id"`
		Command    string `json:"command"`
		OldStr     string `json:"old_str"`
		NewStr     string `json:"new_str"`
		ReplaceAll bool   `json:"replace_all_matches"`
		Updates    []struct {
			OldStr     string `json:"old_str"`
			NewStr     string `json:"new_str"`
			ReplaceAll bool   `json:"replace_all_matches"`
		} `json:"updates"`
		Position             *wiki.InsertPosition `json:"position"`
		AllowDeletingContent bool                 `json:"allow_deleting_content"`
		AllowSystemEdit      bool                 `json:"allow_system_edit"`
		Properties           map[string]any       `json:"properties"`
		ExpectedSHA256       string               `json:"expected_sha256"`
		IsSkill              *bool                `json:"is_skill"`
		Enabled              *bool                `json:"enabled"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	rel := stripWikiPrefix(in.Path)
	if rel == "" {
		rel = stripWikiPrefix(in.ID)
	}
	if rel == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "path or id is required"})
	}
	current, entry, err := s.readWikiText(ctx, rel, "")
	if err != nil {
		return errorResult(err)
	}
	if in.ExpectedSHA256 != "" && !strings.EqualFold(strings.TrimSpace(in.ExpectedSHA256), entry.SHA256) {
		return errorResult(&model.Error{Code: "conflict", Message: fmt.Sprintf("Wiki file %q changed since last read (expected sha256 %s, current %s); reread before editing", entry.Path, in.ExpectedSHA256, entry.SHA256)})
	}

	cmd := strings.ToLower(strings.TrimSpace(in.Command))
	if cmd == "" {
		switch {
		case len(in.Updates) > 0 || in.OldStr != "":
			cmd = "update_content"
		case in.Position != nil:
			cmd = "insert_content"
		case in.NewStr != "":
			cmd = "replace_content"
		case len(in.Properties) > 0 || in.IsSkill != nil || in.Enabled != nil:
			cmd = "update_properties"
		default:
			return errorResult(&model.Error{Code: "invalid_request", Message: "Specify command (update_content, insert_content, replace_content, update_properties)"})
		}
	}

	if wiki.IsConceptsFile(entry.MIME, entry.Path) {
		return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("Cannot edit binary Concepts drawing %q as text; upload updated drawings via create_wiki_attachment", entry.Path)})
	}
	isXMind := wiki.IsXMindFile(entry.MIME, entry.Path)
	isMarkdown := isMarkdownWikiPath(entry.Path)
	var baseXMindZip []byte
	if isXMind {
		if rc, _, oerr := s.wiki.OpenFile(ctx, entry.Path, ""); oerr == nil {
			baseXMindZip, _ = io.ReadAll(io.LimitReader(rc, wiki.MaxXMindFileBytes))
			rc.Close()
		}
	}

	var (
		props map[string]any
		order []string
		body  string
		hasFM bool
	)
	if isMarkdown {
		props, order, body, hasFM = wiki.ParseMarkdownDoc(current)
	} else {
		props = map[string]any{}
		body = current
	}
	if isProtectedSystemPath(entry.Path, props) && !in.AllowSystemEdit {
		return errorResult(&model.Error{
			Code:    "protected_file",
			Message: fmt.Sprintf("Modifying existing system file %q requires explicit user approval and allow_system_edit=true", entry.Path),
		})
	}
	updatedText := current

	switch cmd {
	case "update_content":
		ops := in.Updates
		if len(ops) == 0 && in.OldStr != "" {
			ops = append(ops, struct {
				OldStr     string `json:"old_str"`
				NewStr     string `json:"new_str"`
				ReplaceAll bool   `json:"replace_all_matches"`
			}{OldStr: in.OldStr, NewStr: in.NewStr, ReplaceAll: in.ReplaceAll})
		}
		if len(ops) == 0 {
			return errorResult(&model.Error{Code: "invalid_request", Message: "update_content requires updates or old_str/new_str"})
		}
		// Atomic application: validate & apply every op against candidate text; fail cleanly if any op misses or is ambiguous.
		candidate := updatedText
		for idx, op := range ops {
			if op.OldStr == "" {
				return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("updates[%d].old_str must be non-empty", idx)})
			}
			if op.OldStr == op.NewStr {
				continue
			}
			count := strings.Count(candidate, op.OldStr)
			if count == 0 {
				return errorResult(&model.Error{Code: "no_match", Message: fmt.Sprintf("updates[%d].old_str did not match current page text; reread the page before retrying", idx)})
			}
			if count > 1 && !op.ReplaceAll {
				return errorResult(&model.Error{Code: "ambiguous_match", Message: fmt.Sprintf("updates[%d].old_str matched %d places; provide more context or set replace_all_matches=true", idx, count)})
			}
			if op.ReplaceAll {
				candidate = strings.ReplaceAll(candidate, op.OldStr, op.NewStr)
			} else {
				candidate = strings.Replace(candidate, op.OldStr, op.NewStr, 1)
			}
		}
		updatedText = candidate
		if isMarkdown {
			props, order, body, hasFM = wiki.ParseMarkdownDoc(updatedText)
		} else {
			body = updatedText
		}

	case "insert_content":
		nextBody, iErr := wiki.ApplyInsertContent(body, in.NewStr, in.Position)
		if iErr != nil {
			return errorResult(iErr)
		}
		body = nextBody
		if hasFM {
			updatedText = wiki.RenderMarkdownDoc(props, order, body)
		} else {
			updatedText = body
		}

	case "replace_content":
		if isMarkdown {
			newProps, newOrder, newBody, newHasFM := wiki.ParseMarkdownDoc(in.NewStr)
			targetBody := in.NewStr
			if newHasFM {
				targetBody = newBody
			}
			if !in.AllowDeletingContent {
				if dropped := wiki.DroppedWikiLinks(body, targetBody); len(dropped) > 0 {
					return errorResult(&model.Error{
						Code:    "content_deletion_blocked",
						Message: fmt.Sprintf("replace_content would drop existing links/embeds (%s); preserve them or pass allow_deleting_content=true", strings.Join(dropped, ", ")),
					})
				}
			}
			if newHasFM {
				props, order, body, hasFM = newProps, newOrder, newBody, true
				updatedText = in.NewStr
			} else {
				body = in.NewStr
				if hasFM {
					updatedText = wiki.RenderMarkdownDoc(props, order, body)
				} else {
					updatedText = body
				}
			}
		} else {
			body = in.NewStr
			updatedText = in.NewStr
		}

	case "update_properties":
		if !isMarkdown {
			return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("update_properties is only supported on Markdown files, not %q", entry.Path)})
		}
		// Applied below.
	default:
		return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("Unknown command %q; supported: update_content, insert_content, replace_content, update_properties", cmd)})
	}

	propsChanged := false
	if isMarkdown {
		for k, v := range in.Properties {
			if v == nil {
				delete(props, k)
			} else {
				if _, exists := props[k]; !exists {
					order = append(order, k)
				}
				props[k] = v
			}
			propsChanged = true
		}
		if in.IsSkill != nil {
			if _, exists := props["is_skill"]; !exists {
				order = append(order, "is_skill")
			}
			props["is_skill"] = *in.IsSkill
			propsChanged = true
		}
		if in.Enabled != nil {
			if _, exists := props["enabled"]; !exists {
				order = append(order, "enabled")
			}
			props["enabled"] = *in.Enabled
			propsChanged = true
		}
	} else if len(in.Properties) > 0 || in.IsSkill != nil || in.Enabled != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("YAML frontmatter properties are only supported on Markdown files, not %q", entry.Path)})
	}
	if propsChanged {
		if strings.HasPrefix(strings.ToLower(entry.Path), strings.ToLower(CanonicalMemoriesDir)+"/") {
			props["updated_at"] = time.Now().UTC().Format(time.RFC3339)
		}
		updatedText = wiki.RenderMarkdownDoc(props, order, body)
	}
	if len(updatedText) > maxWikiWriteBytes {
		return errorResult(&model.Error{Code: "payload_too_large", Message: "Updated content exceeds 4 MiB limit"})
	}
	if isMarkdown {
		if err := checkMemoryOrSkillSafety(entry.Path, updatedText, wiki.PropBool(props, "is_skill", false)); err != nil {
			return errorResult(err)
		}
	}

	var (
		written      wiki.FileEntry
		displayTitle string
	)
	if isXMind {
		fallback := strings.TrimSuffix(path.Base(entry.Path), path.Ext(entry.Path))
		wb, perr := wiki.ParseXMindContent(updatedText, fallback)
		if perr != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: perr.Error()})
		}
		zipBytes, eerr := wiki.EncodeXMind(wb, baseXMindZip)
		if eerr != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: eerr.Error()})
		}
		written, err = s.wiki.WriteFile(ctx, entry.Path, bytes.NewReader(zipBytes), wiki.XMindMIME)
		displayTitle = wb.Title(fallback)
	} else {
		written, err = s.wiki.WriteFile(ctx, entry.Path, strings.NewReader(updatedText), entry.MIME)
		displayTitle = wiki.DisplayWikiTitle(written.Path, props, body)
	}
	if err != nil {
		return errorResult(err)
	}
	out := model.Object{
		"id":          "wiki:" + written.Path,
		"path":        written.Path,
		"title":       displayTitle,
		"url":         s.wikiURL(written.Path),
		"sha256":      written.SHA256,
		"modified_at": written.ModifiedAt,
	}
	if len(props) > 0 {
		out["properties"] = props
	}
	return jsonResult(out)
}

func (s *Server) toolDuplicateWikiPage(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		From      string `json:"from"`
		ID        string `json:"id"`
		To        string `json:"to"`
		Parent    string `json:"parent"`
		Title     string `json:"title"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	srcRel := stripWikiPrefix(in.From)
	if srcRel == "" {
		srcRel = stripWikiPrefix(in.ID)
	}
	if srcRel == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "from or id is required"})
	}
	srcText, srcEntry, err := s.readWikiText(ctx, srcRel, "")
	if err != nil {
		return errorResult(err)
	}
	srcExt := path.Ext(srcEntry.Path)
	if srcExt == "" {
		srcExt = ".md"
	}
	isMarkdown := isMarkdownWikiPath(srcEntry.Path)
	isXMind := wiki.IsXMindFile(srcEntry.MIME, srcEntry.Path)
	isBinaryCopy := isXMind || wiki.IsConceptsFile(srcEntry.MIME, srcEntry.Path)
	var (
		props map[string]any
		order []string
		body  string
		hasFM bool
	)
	if isMarkdown {
		props, order, body, hasFM = wiki.ParseMarkdownDoc(srcText)
	} else {
		props = map[string]any{}
		body = srcText
	}
	title := strings.TrimSpace(in.Title)
	dstRel := stripWikiPrefix(in.To)
	if dstRel == "" {
		if title == "" {
			title = wiki.DisplayWikiTitle(srcEntry.Path, props, body) + " (Copy)"
		}
		parent := strings.Trim(strings.TrimSpace(in.Parent), "/")
		switch strings.ToLower(parent) {
		case "":
			dir := path.Dir(srcEntry.Path)
			if dir == "." {
				dstRel = wiki.SafePageFilename(title) + srcExt
			} else {
				dstRel = dir + "/" + wiki.SafePageFilename(title) + srcExt
			}
		case "memory", "memories":
			dstRel = CanonicalMemoriesDir + "/" + wiki.SafePageFilename(title) + srcExt
		case "documents", "docs":
			dstRel = CanonicalDocumentsDir + "/" + wiki.SafePageFilename(title) + srcExt
		case "skills":
			dstRel = CanonicalSkillsDir + "/" + wiki.SafeSkillSlug(title) + "/SKILL.md"
		default:
			dstRel = parent + "/" + wiki.SafePageFilename(title) + srcExt
		}
	}
	cleanDst, err := wiki.SafeRelPath(dstRel)
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
	}
	if !in.Overwrite {
		if rc, _, openErr := s.wiki.OpenFile(ctx, cleanDst, ""); openErr == nil {
			rc.Close()
			return errorResult(&model.Error{Code: "conflict", Message: fmt.Sprintf("Destination %q already exists; set overwrite=true or choose another path", cleanDst)})
		}
	}
	var written wiki.FileEntry
	if isBinaryCopy {
		rc, _, oerr := s.wiki.OpenFile(ctx, srcEntry.Path, "")
		if oerr != nil {
			return errorResult(oerr)
		}
		written, err = s.wiki.WriteFile(ctx, cleanDst, rc, srcEntry.MIME)
		rc.Close()
	} else {
		finalContent := srcText
		if isMarkdown && title != "" && (hasFM || len(props) > 0) {
			if _, exists := props["title"]; !exists {
				order = append([]string{"title"}, order...)
			}
			props["title"] = title
			finalContent = wiki.RenderMarkdownDoc(props, order, body)
		}
		written, err = s.wiki.WriteFile(ctx, cleanDst, strings.NewReader(finalContent), srcEntry.MIME)
	}
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(model.Object{
		"status":      "duplicated",
		"from":        srcEntry.Path,
		"id":          "wiki:" + written.Path,
		"path":        written.Path,
		"title":       wiki.DisplayWikiTitle(written.Path, props, body),
		"url":         s.wikiURL(written.Path),
		"sha256":      written.SHA256,
		"modified_at": written.ModifiedAt,
	})
}
