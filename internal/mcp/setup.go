package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
)

func (s *Server) wikiSummary(ctx context.Context) model.Object {
	if s.wiki == nil {
		return model.Object{"available": false}
	}
	tree, err := s.wiki.ListTree(ctx, "")
	if err != nil {
		return model.Object{"available": true, "error": err.Error()}
	}
	var fileCount, memoryCount, docCount, skillCount int
	guideExists := false
	aboutExists := false
	for _, item := range tree.Items {
		if item.IsDir {
			continue
		}
		fileCount++
		low := strings.ToLower(item.Path)
		switch {
		case strings.EqualFold(item.Path, CanonicalGuidePath):
			guideExists = true
		case strings.EqualFold(item.Path, CanonicalAboutPath):
			aboutExists = true
		case strings.HasPrefix(low, strings.ToLower(CanonicalMemoriesDir)+"/"):
			memoryCount++
		case strings.HasPrefix(low, strings.ToLower(CanonicalDocumentsDir)+"/"):
			docCount++
		case strings.HasPrefix(low, strings.ToLower(CanonicalSkillsDir)+"/") && strings.EqualFold(path.Base(item.Path), "SKILL.md"):
			skillCount++
		}
	}
	return model.Object{
		"available":        true,
		"file_count":       fileCount,
		"guide_path":       CanonicalGuidePath,
		"guide_exists":     guideExists,
		"guide_url":        s.wikiURL(CanonicalGuidePath),
		"memories_dir":     CanonicalMemoriesDir,
		"memories_url":     s.wikiURL(CanonicalMemoriesDir),
		"memory_count":     memoryCount,
		"about_path":       CanonicalAboutPath,
		"about_exists":     aboutExists,
		"about_url":        s.wikiURL(CanonicalAboutPath),
		"documents_dir":    CanonicalDocumentsDir,
		"documents_url":    s.wikiURL(CanonicalDocumentsDir),
		"document_count":   docCount,
		"skills_dir":       CanonicalSkillsDir,
		"skills_url":       s.wikiURL(CanonicalSkillsDir),
		"skill_count":      skillCount,
		"storage_boundary": "Store all AI knowledge base context (Guide, Memories, Documents, Skills) in the Wiki folder — never in the metrics DB.",
	}
}

func (s *Server) readSetupState(ctx context.Context) model.Object {
	var raw string
	err := s.app.Store.DB.QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", setupMetaPrefKey).Scan(&raw)
	if err != nil {
		return nil
	}
	var wrap struct {
		Value model.Object `json:"value"`
	}
	if json.Unmarshal([]byte(raw), &wrap) == nil && wrap.Value != nil {
		return wrap.Value
	}
	var obj model.Object
	if json.Unmarshal([]byte(raw), &obj) == nil {
		return obj
	}
	return nil
}

func (s *Server) toolGetSelf(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		IncludeToolAccess bool `json:"include_tool_access"`
	}
	_ = decodeArgs(rawArgs, &in)
	nodeID := s.app.Meta(ctx, "node_id")
	nodeName := ""
	if s.app.Mesh != nil {
		if status, err := s.app.Mesh.Status(ctx, false); err == nil {
			if status.NodeID != "" {
				nodeID = status.NodeID
			}
			nodeName = status.NodeName
		}
	}
	if nodeName == "" {
		nodeName = "Open Source Life"
	}

	caller := model.Object{
		"type":         "public",
		"id":           principal.DeviceID(),
		"name":         "Public Reader",
		"profile":      normalizedProfile(principal.Profile),
		"wiki_read":    s.wiki != nil && principal.AllowsWiki("wiki:read"),
		"wiki_write":   false,
		"wiki_delete":  false,
		"archive_read": principal.AllowsArchiveRead(),
	}
	if principal.IsOwner() {
		caller["type"] = "owner"
		caller["name"] = "Owner"
		caller["wiki_read"] = s.wiki != nil
		caller["wiki_write"] = s.wiki != nil
		caller["wiki_delete"] = s.wiki != nil
		caller["archive_read"] = true
	} else if principal.Agent != nil {
		caller["type"] = "agent"
		caller["id"] = principal.Agent.ID
		caller["name"] = principal.Agent.Name
		caller["actions"] = principal.Agent.Actions
		caller["streams"] = principal.Agent.Streams
		caller["sources"] = principal.Agent.Sources
		caller["wiki_read"] = s.wiki != nil && principal.AllowsWiki("wiki:read")
		caller["wiki_write"] = s.wiki != nil && principal.AllowsWiki("wiki:write")
		caller["wiki_delete"] = s.wiki != nil && principal.AllowsWiki("wiki:delete")
		caller["archive_read"] = principal.AllowsArchiveRead()
		if principal.Agent.LastUsedAt != "" {
			caller["last_used_at"] = principal.Agent.LastUsedAt
		}
		if principal.Agent.ToolCalls > 0 {
			caller["tool_calls"] = principal.Agent.ToolCalls
		}
	}

	out := model.Object{
		"node": model.Object{
			"id":     nodeID,
			"name":   nodeName,
			"mode":   s.app.Mode,
			"public": s.app.IsPublic(),
			"url":    s.nodeBaseURL(),
		},
		"caller":          caller,
		"wiki":            s.wikiSummary(ctx),
		"setup_version":   SetupGuideVersion,
		"setup_published": SetupGuidePublished,
	}
	if state := s.readSetupState(ctx); state != nil {
		out["setup_state"] = state
	}
	if in.IncludeToolAccess {
		out["current_tool_access"] = s.buildToolAccessMap(principal, nil)
	}
	return jsonResult(out)
}

func (s *Server) buildToolAccessMap(principal Principal, filter map[string]bool) map[string]model.Object {
	access := map[string]model.Object{}
	set := func(name, status, reason string) {
		if len(filter) > 0 && !filter[name] {
			return
		}
		entry := model.Object{"status": status}
		if reason != "" {
			entry["reason"] = reason
		}
		access[name] = entry
	}

	wikiReadStatus, wikiReadReason := "available", ""
	wikiWriteStatus, wikiWriteReason := "available", ""
	wikiDeleteStatus, wikiDeleteReason := "available", ""
	if s.wiki == nil {
		wikiReadStatus, wikiReadReason = "not_enabled", "Wiki store is not mounted on this node"
		wikiWriteStatus, wikiWriteReason = "not_enabled", "Wiki store is not mounted on this node"
		wikiDeleteStatus, wikiDeleteReason = "not_enabled", "Wiki store is not mounted on this node"
	} else {
		if !principal.AllowsWiki("wiki:read") {
			wikiReadStatus, wikiReadReason = "permission_required", "Requires owner auth or agent token with 'wiki:read'"
		}
		if !principal.AllowsWiki("wiki:write") {
			wikiWriteStatus, wikiWriteReason = "permission_required", "Requires owner auth or agent token with 'wiki:write'"
		}
		if !principal.AllowsWiki("wiki:delete") {
			wikiDeleteStatus, wikiDeleteReason = "permission_required", "Requires owner auth or agent token with 'wiki:delete'"
		}
	}

	for _, name := range []string{"get_self", "get_tool_access", "get_setup_guide", "assemble_context", "search", "fetch", "list_streams", "get_schema", "query_streams", "get_timeline", "list_collection_items", "get_record", "get_journal", "get_timer", "list_time_entries"} {
		set(name, "available", "")
	}
	for _, name := range []string{"list_wiki_pages", "get_wiki_file_content", "list_wiki_backlinks", "get_wiki_history", "memory_search", "scan_wiki_health", "get_enabled_skills", "download_skill"} {
		set(name, wikiReadStatus, wikiReadReason)
	}
	for _, name := range []string{"create_wiki_pages", "update_wiki_page", "move_wiki_pages", "duplicate_wiki_page", "create_wiki_folder", "create_wiki_attachment", "restore_wiki_version", "update_enabled_skills", "upload_skill", "convert_page_to_skill", "complete_mcp_setup"} {
		set(name, wikiWriteStatus, wikiWriteReason)
	}
	set("delete_wiki_pages", wikiDeleteStatus, wikiDeleteReason)

	if principal.IsOwner() {
		for _, name := range []string{"create_item", "update_item", "delete_item", "apply_operation", "start_timer", "stop_timer", "create_time_entry", "update_time_entry", "delete_time_entry", "update_time_projects", "ping_devices", "get_device_pings", "cancel_device_ping", "get_mesh_status", "get_preferences", "update_preference"} {
			set(name, "available", "")
		}
	} else if principal.Agent != nil {
		if len(principal.Agent.Streams) > 0 {
			for _, name := range []string{"create_item", "update_item", "delete_item", "apply_operation"} {
				set(name, "available_scoped", "Limited to agent's granted streams and actions")
			}
		} else {
			for _, name := range []string{"create_item", "update_item", "delete_item", "apply_operation"} {
				set(name, "permission_required", "Agent has no granted structured streams")
			}
		}
		for _, name := range []string{"start_timer", "stop_timer", "create_time_entry", "update_time_entry", "delete_time_entry", "update_time_projects"} {
			if principal.hasToolGrant(name) {
				set(name, "available", "")
			} else {
				set(name, "permission_required", "Requires granted access on stream 'time_entries'")
			}
		}
		for _, name := range []string{"ping_devices", "get_device_pings", "cancel_device_ping"} {
			if principal.AllowsDevicePing() {
				set(name, "available", "")
			} else {
				set(name, "permission_required", "Requires 'devices:ping' permission")
			}
		}
		for _, name := range []string{"get_mesh_status", "get_preferences", "update_preference"} {
			set(name, "permission_required", "Owner authorization required")
		}
	} else {
		for _, name := range []string{"create_item", "update_item", "delete_item", "apply_operation", "start_timer", "stop_timer", "create_time_entry", "update_time_entry", "delete_time_entry", "update_time_projects", "ping_devices", "get_device_pings", "cancel_device_ping", "get_mesh_status", "get_preferences", "update_preference"} {
			set(name, "permission_required", "Authentication required")
		}
	}

	if s.sources == nil {
		for _, name := range []string{"list_sources", "configure_source", "push_source_batch"} {
			set(name, "not_enabled", "Sources unavailable in direct mode")
		}
	} else if principal.IsOwner() {
		for _, name := range []string{"list_sources", "configure_source", "push_source_batch"} {
			set(name, "available", "")
		}
	} else if principal.Agent != nil && len(principal.Agent.Sources) > 0 {
		for _, name := range []string{"list_sources", "configure_source", "push_source_batch"} {
			set(name, "available_scoped", "Limited to agent's granted sources and actions")
		}
	} else {
		for _, name := range []string{"list_sources", "configure_source", "push_source_batch"} {
			set(name, "permission_required", "Requires owner auth or granted sources")
		}
	}
	for name, entry := range access {
		if entry["status"] == "available_scoped" && !principal.hasToolGrant(name) {
			set(name, "permission_required", "Action not granted to this agent")
		}
	}
	for _, tool := range s.listToolsFor(principal) {
		if _, ok := access[tool.Name]; !ok {
			set(tool.Name, "available", "")
		}
	}
	return access
}

func (s *Server) toolGetToolAccess(principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		ToolNames []string `json:"tool_names"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	filter := map[string]bool{}
	for _, n := range in.ToolNames {
		if norm := strings.TrimSpace(n); norm != "" {
			filter[norm] = true
		}
	}
	return jsonResult(model.Object{
		"current_tool_access": s.buildToolAccessMap(principal, filter),
		"setup_version":       SetupGuideVersion,
		"setup_published":     SetupGuidePublished,
	})
}

func (s *Server) toolGetSetupGuide(ctx context.Context, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		GuideName           string `json:"guide_name"`
		InstructionsVersion string `json:"instructions_version"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	name := strings.ToLower(strings.TrimSpace(in.GuideName))
	if name == "" {
		name = "setup"
	}
	base := s.nodeBaseURL()
	switch name {
	case "setup", "default":
		return jsonResult(model.Object{
			"guide_name":       "setup",
			"version":          SetupGuideVersion,
			"published":        SetupGuidePublished,
			"update_available": in.InstructionsVersion != "" && in.InstructionsVersion != SetupGuideVersion,
			"guide_markdown":   SetupPromptMarkdown(base),
			"wiki":             s.wikiSummary(ctx),
		})
	case "updates", "changelog":
		return jsonResult(model.Object{
			"guide_name":           "updates",
			"latest_version":       SetupGuideVersion,
			"published":            SetupGuidePublished,
			"instructions_version": in.InstructionsVersion,
			"update_available":     in.InstructionsVersion != "" && in.InstructionsVersion != SetupGuideVersion,
			"changelog_markdown":   SetupChangelogMarkdown(base),
		})
	case "memory", "memories":
		return jsonResult(model.Object{
			"guide_name":     "memory",
			"version":        SetupGuideVersion,
			"guide_markdown": MemoryGuideMarkdown(),
		})
	case "skills":
		return jsonResult(model.Object{
			"guide_name":     "skills",
			"version":        SetupGuideVersion,
			"guide_markdown": SkillsGuideMarkdown(),
		})
	case "markdown", "markdown-spec", "markdown_spec":
		return jsonResult(model.Object{
			"guide_name":     "markdown",
			"version":        SetupGuideVersion,
			"guide_markdown": MarkdownSpecGuideMarkdown(),
		})
	case "query_views", "query-views", "sql":
		return jsonResult(model.Object{
			"guide_name":     "query_views",
			"version":        SetupGuideVersion,
			"guide_markdown": QueryViewsGuideMarkdown(),
		})
	case "welcome":
		return jsonResult(model.Object{
			"guide_name":     "welcome",
			"version":        SetupGuideVersion,
			"guide_markdown": WelcomeGuideMarkdown(base),
		})
	default:
		return errorResult(&model.Error{Code: "invalid_request", Message: fmt.Sprintf("Unknown guide_name %q; supported: setup, updates, memory, skills, markdown, query_views, welcome", in.GuideName)})
	}
}

func (s *Server) toolCompleteMCPSetup(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Type        string `json:"type"`
		SetupChoice string `json:"setup_choice"`
		AgentName   string `json:"agent_name"`
		GuidePath   string `json:"guide_path"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	milestone := strings.ToLower(strings.TrimSpace(in.Type))
	if milestone == "" {
		milestone = "shared_context"
	}
	switch milestone {
	case "basic", "shared_context", "skills", "daily_sync", "context_migration":
	default:
		return errorResult(&model.Error{Code: "invalid_request", Message: "type must be one of: basic, shared_context, skills, daily_sync, context_migration"})
	}

	state := s.readSetupState(ctx)
	if state == nil {
		state = model.Object{}
	}
	completed, _ := state["completed"].(map[string]any)
	if completed == nil {
		completed = map[string]any{}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	completed[milestone] = now
	state["completed"] = completed
	state["version"] = SetupGuideVersion
	state["published"] = SetupGuidePublished
	state["updated_at"] = now
	if strings.TrimSpace(in.SetupChoice) != "" {
		state["setup_choice"] = strings.TrimSpace(in.SetupChoice)
	}
	if strings.TrimSpace(in.AgentName) != "" {
		state["agent_name"] = strings.TrimSpace(in.AgentName)
	}
	guidePath := strings.TrimSpace(in.GuidePath)
	if guidePath == "" {
		guidePath = CanonicalGuidePath
	}
	state["guide_path"] = guidePath

	if _, err := s.app.Apply(ctx, model.Operation{
		ID:            app.ID(),
		DeviceID:      principal.DeviceID(),
		Kind:          "preferences.update",
		ItemID:        setupMetaPrefKey,
		SchemaVersion: 1,
		EditedAt:      app.Now(),
		Dependencies:  []string{},
		Payload:       state,
	}); err != nil {
		return errorResult(err)
	}

	return jsonResult(model.Object{
		"status":      "completed",
		"type":        milestone,
		"setup_state": state,
		"wiki":        s.wikiSummary(ctx),
	})
}
