package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

type wikiSkillInfo struct {
	ID          string   `json:"id"`
	Path        string   `json:"path"`
	Dir         string   `json:"dir,omitempty"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Version     string   `json:"version,omitempty"`
	Source      string   `json:"source,omitempty"`
	Enabled     bool     `json:"enabled"`
	URL         string   `json:"url"`
	Files       []string `json:"files,omitempty"`
}

func (s *Server) discoverSkills(ctx context.Context, enabledOnly bool) ([]wikiSkillInfo, error) {
	if err := s.requireWiki(); err != nil {
		return nil, err
	}
	tree, err := s.wiki.ListTree(ctx, "")
	if err != nil {
		return nil, err
	}
	skillFilesByDir := map[string][]string{}
	for _, entry := range tree.Items {
		if entry.IsDir {
			continue
		}
		if strings.HasPrefix(strings.ToLower(entry.Path), strings.ToLower(CanonicalSkillsDir)+"/") {
			parts := strings.Split(entry.Path, "/")
			if len(parts) >= 3 && !strings.EqualFold(entry.Path, parts[0]+"/"+parts[1]+"/SKILL.md") {
				dir := parts[0] + "/" + parts[1]
				skillFilesByDir[dir] = append(skillFilesByDir[dir], strings.TrimPrefix(entry.Path, dir+"/"))
			}
		}
	}

	skills := []wikiSkillInfo{}
	for _, entry := range tree.Items {
		if entry.IsDir || !strings.EqualFold(path.Ext(entry.Path), ".md") {
			continue
		}
		inSkillsDir := strings.HasPrefix(strings.ToLower(entry.Path), strings.ToLower(CanonicalSkillsDir)+"/")
		isStandardSkill := inSkillsDir && strings.EqualFold(path.Base(entry.Path), "SKILL.md")
		if !isStandardSkill && inSkillsDir {
			// Supporting markdown file inside a skill directory — not a skill root unless marked.
			continue
		}
		text, _, rerr := s.readWikiText(ctx, entry.Path, "")
		if rerr != nil {
			continue
		}
		props, _, body, _ := wiki.ParseMarkdownDoc(text)
		if !isStandardSkill && !wiki.PropBool(props, "is_skill", false) {
			continue
		}
		enabled := wiki.PropBool(props, "enabled", true)
		if enabledOnly && !enabled {
			continue
		}
		dir := ""
		var files []string
		if isStandardSkill {
			dir = path.Dir(entry.Path)
			files = skillFilesByDir[dir]
			sort.Strings(files)
		}
		skills = append(skills, wikiSkillInfo{
			ID:          "wiki:" + entry.Path,
			Path:        entry.Path,
			Dir:         dir,
			Name:        wiki.DisplayWikiTitle(entry.Path, props, body),
			Description: wiki.PropString(props, "description"),
			Version:     wiki.PropString(props, "version"),
			Source:      wiki.PropString(props, "source"),
			Enabled:     enabled,
			URL:         s.wikiURL(entry.Path),
			Files:       files,
		})
	}
	sort.Slice(skills, func(i, j int) bool {
		return strings.ToLower(skills[i].Name) < strings.ToLower(skills[j].Name)
	})
	return skills, nil
}

func (s *Server) toolGetEnabledSkills(ctx context.Context, principal Principal) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:read"); err != nil {
		return errorResult(err)
	}
	skills, err := s.discoverSkills(ctx, true)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(model.Object{
		"skills_dir": CanonicalSkillsDir,
		"skills_url": s.wikiURL(CanonicalSkillsDir),
		"skills":     skills,
		"count":      len(skills),
	})
}

func (s *Server) toolUpdateEnabledSkills(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		AddSkills    []string `json:"add_skills"`
		RemoveSkills []string `json:"remove_skills"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	addList := in.AddSkills
	remList := in.RemoveSkills
	if len(addList) == 0 && len(remList) == 0 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "Provide add_skills or remove_skills"})
	}
	toggle := func(rawRef string, enabled bool) (string, error) {
		rel := stripWikiPrefix(rawRef)
		if !strings.HasSuffix(strings.ToLower(rel), ".md") {
			if _, _, e := s.readWikiText(ctx, CanonicalSkillsDir+"/"+rel+"/SKILL.md", ""); e == nil {
				rel = CanonicalSkillsDir + "/" + rel + "/SKILL.md"
			} else if _, _, e := s.readWikiText(ctx, rel+"/SKILL.md", ""); e == nil {
				rel = rel + "/SKILL.md"
			}
		}
		text, entry, err := s.readWikiText(ctx, rel, "")
		if err != nil {
			return "", err
		}
		props, order, body, _ := wiki.ParseMarkdownDoc(text)
		if _, ok := props["enabled"]; !ok {
			order = append(order, "enabled")
		}
		props["enabled"] = enabled
		if !strings.HasPrefix(strings.ToLower(entry.Path), strings.ToLower(CanonicalSkillsDir)+"/") {
			props["is_skill"] = true
		}
		if _, err := s.wiki.WriteFile(ctx, entry.Path, strings.NewReader(wiki.RenderMarkdownDoc(props, order, body)), entry.MIME); err != nil {
			return "", err
		}
		return entry.Path, nil
	}

	var enabledPaths, disabledPaths []string
	for _, ref := range addList {
		p, err := toggle(ref, true)
		if err != nil {
			return errorResult(err)
		}
		enabledPaths = append(enabledPaths, p)
	}
	for _, ref := range remList {
		p, err := toggle(ref, false)
		if err != nil {
			return errorResult(err)
		}
		disabledPaths = append(disabledPaths, p)
	}
	skills, _ := s.discoverSkills(ctx, true)
	return jsonResult(model.Object{
		"enabled":       enabledPaths,
		"disabled":      disabledPaths,
		"active_skills": skills,
	})
}

func (s *Server) toolDownloadSkill(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:read"); err != nil {
		return errorResult(err)
	}
	var in struct {
		ID   string `json:"id"`
		Path string `json:"path"`
		Slug string `json:"slug"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	rel := stripWikiPrefix(in.Path)
	if rel == "" {
		rel = stripWikiPrefix(in.ID)
	}
	if rel == "" && strings.TrimSpace(in.Slug) != "" {
		rel = CanonicalSkillsDir + "/" + wiki.SafeSkillSlug(in.Slug) + "/SKILL.md"
	}
	if rel == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "id, path, or slug is required"})
	}
	if !strings.HasSuffix(strings.ToLower(rel), ".md") {
		if _, _, err := s.readWikiText(ctx, rel+"/SKILL.md", ""); err == nil {
			rel = rel + "/SKILL.md"
		} else if _, _, err := s.readWikiText(ctx, CanonicalSkillsDir+"/"+rel+"/SKILL.md", ""); err == nil {
			rel = CanonicalSkillsDir + "/" + rel + "/SKILL.md"
		}
	}

	markdown, entry, err := s.readWikiText(ctx, rel, "")
	if err != nil {
		return errorResult(err)
	}
	props, _, body, _ := wiki.ParseMarkdownDoc(markdown)
	skillDir := path.Dir(entry.Path)
	files := []model.Object{}
	dirs := []string{}
	if strings.EqualFold(path.Base(entry.Path), "SKILL.md") && skillDir != "." {
		if tree, terr := s.wiki.ListTree(ctx, ""); terr == nil {
			prefix := skillDir + "/"
			for _, item := range tree.Items {
				if !strings.HasPrefix(item.Path, prefix) || strings.EqualFold(item.Path, entry.Path) {
					continue
				}
				sub := strings.TrimPrefix(item.Path, prefix)
				if item.IsDir {
					dirs = append(dirs, sub)
					continue
				}
				fobj := model.Object{
					"path": sub,
					"uri":  "osl://wiki/file/" + item.Path,
					"url":  s.wikiURL(item.Path),
					"mime": item.MIME,
					"size": item.Size,
				}
				if wiki.IsTextMIME(item.MIME, item.Path) {
					if content, _, rerr := s.readWikiText(ctx, item.Path, ""); rerr == nil {
						fobj["content"] = content
					}
				}
				files = append(files, fobj)
			}
		}
	}
	return jsonResult(model.Object{
		"id":          "wiki:" + entry.Path,
		"path":        entry.Path,
		"version_id":  entry.SHA256,
		"name":        wiki.DisplayWikiTitle(entry.Path, props, body),
		"description": wiki.PropString(props, "description"),
		"enabled":     wiki.PropBool(props, "enabled", true),
		"url":         s.wikiURL(entry.Path),
		"markdown":    markdown,
		"files":       files,
		"directories": dirs,
	})
}

func (s *Server) toolUploadSkill(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Slug            string `json:"slug"`
		SkillMD         string `json:"skill_md"`
		Enabled         *bool  `json:"enabled"`
		AllowSystemEdit bool   `json:"allow_system_edit"`
		Files           []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"files"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if strings.TrimSpace(in.SkillMD) == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "skill_md is required and must include YAML frontmatter with name and description"})
	}
	if len(in.SkillMD) > 200000 {
		return errorResult(&model.Error{Code: "payload_too_large", Message: "SKILL.md exceeds 200,000 byte limit"})
	}
	if len(in.Files) > maxSkillFiles {
		return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("At most %d supporting files allowed", maxSkillFiles)})
	}
	props, order, body, hasFM := wiki.ParseMarkdownDoc(in.SkillMD)
	skillName := wiki.PropString(props, "name")
	skillDesc := wiki.PropString(props, "description")
	if !hasFM || skillName == "" || skillDesc == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "SKILL.md must have YAML frontmatter containing non-empty 'name' and 'description'"})
	}
	enabled := wiki.PropBool(props, "enabled", true)
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if _, ok := props["enabled"]; !ok {
		order = append(order, "enabled")
	}
	props["enabled"] = enabled

	slug := wiki.SafeSkillSlug(in.Slug)
	if strings.TrimSpace(in.Slug) == "" {
		slug = wiki.SafeSkillSlug(skillName)
	}
	baseDir := CanonicalSkillsDir + "/" + slug
	skillPath := baseDir + "/SKILL.md"
	if rc, _, openErr := s.wiki.OpenFile(ctx, skillPath, ""); openErr == nil {
		rc.Close()
		if !in.AllowSystemEdit {
			return errorResult(&model.Error{
				Code:    "protected_file",
				Message: fmt.Sprintf("Overwriting existing skill %q requires explicit user approval and allow_system_edit=true", skillPath),
			})
		}
	}

	rendered := wiki.RenderMarkdownDoc(props, order, body)
	if err := checkMemoryOrSkillSafety(skillPath, rendered, true); err != nil {
		return errorResult(err)
	}
	entry, err := s.wiki.WriteFile(ctx, skillPath, strings.NewReader(rendered), "text/markdown")
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
	}

	writtenFiles := []string{}
	for _, f := range in.Files {
		cleanSub, err := wiki.SafeRelPath(f.Path)
		if err != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("invalid supporting file path %q: %v", f.Path, err)})
		}
		if strings.EqualFold(cleanSub, "SKILL.md") {
			continue
		}
		if len(f.Content) > maxWikiWriteBytes {
			return errorResult(&model.Error{Code: "payload_too_large", Message: fmt.Sprintf("supporting file %q exceeds 4 MiB limit", cleanSub)})
		}
		if _, err := s.wiki.WriteFile(ctx, baseDir+"/"+cleanSub, bytes.NewReader([]byte(f.Content)), ""); err != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
		}
		writtenFiles = append(writtenFiles, cleanSub)
	}

	return jsonResult(model.Object{
		"status":      "uploaded",
		"id":          "wiki:" + entry.Path,
		"path":        entry.Path,
		"dir":         baseDir,
		"name":        skillName,
		"description": skillDesc,
		"enabled":     enabled,
		"url":         s.wikiURL(entry.Path),
		"sha256":      entry.SHA256,
		"files":       writtenFiles,
	})
}

func (s *Server) toolConvertPageToSkill(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path        string `json:"path"`
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Enabled     *bool  `json:"enabled"`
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
	text, entry, err := s.readWikiText(ctx, rel, "")
	if err != nil {
		return errorResult(err)
	}
	props, order, body, _ := wiki.ParseMarkdownDoc(text)
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = wiki.DisplayWikiTitle(entry.Path, props, body)
	}
	if _, ok := props["name"]; !ok {
		order = append(order, "name")
	}
	props["name"] = name
	if strings.TrimSpace(in.Description) != "" {
		if _, ok := props["description"]; !ok {
			order = append(order, "description")
		}
		props["description"] = strings.TrimSpace(in.Description)
	}
	if _, ok := props["is_skill"]; !ok {
		order = append(order, "is_skill")
	}
	props["is_skill"] = true
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if _, ok := props["enabled"]; !ok {
		order = append(order, "enabled")
	}
	props["enabled"] = enabled

	written, err := s.wiki.WriteFile(ctx, entry.Path, strings.NewReader(wiki.RenderMarkdownDoc(props, order, body)), entry.MIME)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(model.Object{
		"status":      "converted",
		"id":          "wiki:" + written.Path,
		"path":        written.Path,
		"name":        name,
		"description": wiki.PropString(props, "description"),
		"enabled":     enabled,
		"url":         s.wikiURL(written.Path),
		"sha256":      written.SHA256,
	})
}
