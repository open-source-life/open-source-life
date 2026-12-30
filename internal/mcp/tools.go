package mcp

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
)

func decodeArgs(raw json.RawMessage, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(dst); err != nil {
		return &model.Error{Code: "invalid_request", Message: "Invalid tool arguments: " + err.Error()}
	}
	return nil
}

func roAnnot(title string) *ToolAnnotations {
	return &ToolAnnotations{Title: title, ReadOnlyHint: boolPtr(true), DestructiveHint: boolPtr(false), IdempotentHint: boolPtr(true), OpenWorldHint: boolPtr(false)}
}

func writeAnnot(title string) *ToolAnnotations {
	return &ToolAnnotations{Title: title, ReadOnlyHint: boolPtr(false), DestructiveHint: boolPtr(false), IdempotentHint: boolPtr(false), OpenWorldHint: boolPtr(false)}
}

func idempAnnot(title string) *ToolAnnotations {
	return &ToolAnnotations{Title: title, ReadOnlyHint: boolPtr(false), DestructiveHint: boolPtr(false), IdempotentHint: boolPtr(true), OpenWorldHint: boolPtr(false)}
}

func destructAnnot(title string) *ToolAnnotations {
	return &ToolAnnotations{Title: title, ReadOnlyHint: boolPtr(false), DestructiveHint: boolPtr(true), IdempotentHint: boolPtr(false), OpenWorldHint: boolPtr(false)}
}

func normalizedProfile(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "wiki":
		return "wiki"
	case "metrics", "streams":
		return "metrics"
	default:
		return "full"
	}
}

func (s *Server) listToolsFor(principal Principal) []Tool {
	profile := normalizedProfile(principal.Profile)
	includeWiki := profile == "full" || profile == "wiki"
	includeMetrics := profile == "full" || profile == "metrics"

	canWikiRead := includeWiki && s.wiki != nil && principal.AllowsWiki("wiki:read")
	canWikiWrite := includeWiki && s.wiki != nil && principal.AllowsWiki("wiki:write")
	canWikiDelete := includeWiki && s.wiki != nil && principal.AllowsWiki("wiki:delete")
	canStreamsWrite := includeMetrics && (principal.IsOwner() || (principal.Agent != nil && len(principal.Agent.Streams) > 0))
	canSources := includeMetrics && s.sources != nil && (principal.IsOwner() || (principal.Agent != nil && len(principal.Agent.Sources) > 0))

	tools := []Tool{
		{
			Name:        "get_self",
			Description: "Identify the connected Open Source Life node, caller permissions, setup version, and Wiki status.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"include_tool_access": map[string]any{"type": "boolean", "description": "Include per-tool permission status."},
				},
			},
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"node":            map[string]any{"type": "object"},
					"caller":          map[string]any{"type": "object"},
					"wiki":            map[string]any{"type": "object"},
					"setup_version":   map[string]any{"type": "string"},
					"setup_published": map[string]any{"type": "string"},
				},
			},
			Annotations: roAnnot("Get Node & Caller Info"),
		},
	}

	if profile == "full" {
		tools = append(tools, Tool{
			Name:        "get_tool_access",
			Description: "Report which MCP tools are available or permission-restricted for the current connection.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tool_names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			Annotations: roAnnot("Check Tool Access"),
		})
	}

	if includeWiki {
		tools = append(tools,
			Tool{
				Name:        "get_setup_guide",
				Description: "Fetch setup, changelog ('updates'), memory, skills, markdown, query_views, or welcome guide.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"guide_name":           map[string]any{"type": "string", "enum": []string{"setup", "updates", "memory", "skills", "markdown", "query_views", "welcome"}},
						"instructions_version": map[string]any{"type": "string"},
					},
				},
				Annotations: roAnnot("Get Setup & Reference Guide"),
			},
			Tool{
				Name:        "assemble_context",
				Description: "Single-call session boot bundler: returns Agent Operating Guide, Memories/About, enabled Skills, relevant Memories/Documents, and active weekly experiment within a token budget.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query":           map[string]any{"type": "string", "description": "Optional topic to focus memory/document recall."},
						"max_chars":       map[string]any{"type": "integer", "minimum": 1000, "maximum": 60000, "description": "Total character budget (default 12000)."},
						"include_guide":   map[string]any{"type": "boolean"},
						"include_about":   map[string]any{"type": "boolean"},
						"include_skills":  map[string]any{"type": "boolean"},
						"include_journal": map[string]any{"type": "boolean"},
						"format":          map[string]any{"type": "string", "enum": []string{"json", "markdown"}},
					},
				},
				Annotations: roAnnot("Assemble Session Context"),
			},
		)
	}

	tools = append(tools,
		Tool{
			Name:        "fetch",
			Description: "Fetch Wiki page, shortcut ('self','memory','guide','skills'), osl:// URI, or stream/archive record. Supports section/offset chunking and include_file_urls.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":                map[string]any{"type": "string"},
					"at":                map[string]any{"type": "string", "description": "RFC3339 snapshot timestamp."},
					"section":           map[string]any{"type": "string", "description": "Heading title or slug."},
					"offset":            map[string]any{"type": "integer", "minimum": 0},
					"max_chars":         map[string]any{"type": "integer", "minimum": 256, "maximum": 200000},
					"include_file_urls": map[string]any{"type": "boolean"},
				},
				"required": []string{"id"},
			},
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":        map[string]any{"type": "string"},
					"title":     map[string]any{"type": "string"},
					"content":   map[string]any{"type": "string"},
					"truncated": map[string]any{"type": "boolean"},
				},
			},
			Annotations: roAnnot("Fetch Page, Resource, or Record"),
		},
		Tool{
			Name:        "search",
			Description: "Unified FTS5 BM25 + Porter-stemmed search across Wiki (with aliases/tags/staleness) and structured streams/archive. Returns unified results and notices.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":         map[string]any{"type": "string"},
					"scope":         map[string]any{"type": "string", "enum": []string{"all", "wiki", "memories", "documents", "skills", "streams", "dated", "undated"}},
					"folder":        map[string]any{"type": "string"},
					"title_only":    map[string]any{"type": "boolean"},
					"type":          map[string]any{"type": "string"},
					"status":        map[string]any{"type": "string", "enum": []string{"verified", "draft", "needs_review"}},
					"tags":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"sort":          map[string]any{"type": "string", "enum": []string{"relevance", "modified_desc"}},
					"edited_after":  map[string]any{"type": "string"},
					"edited_before": map[string]any{"type": "string"},
					"streams":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"start":         map[string]any{"type": "string"},
					"end":           map[string]any{"type": "string"},
					"limit":         map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
					"cursor":        map[string]any{"type": "string"},
				},
			},
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"results":     map[string]any{"type": "array"},
					"next_cursor": map[string]any{"type": "string"},
					"notices":     map[string]any{"type": "array"},
				},
			},
			Annotations: roAnnot("Search Wiki & Life Archive"),
		},
	)

	if canWikiWrite {
		tools = append(tools, Tool{
			Name:        "complete_mcp_setup",
			Description: "Record completion of an Open Source Life MCP setup milestone (replicated across mesh peers via signed preferences.put) and verify canonical Wiki destinations.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"type":         map[string]any{"type": "string", "enum": []string{"shared_context", "basic", "skills", "daily_sync", "context_migration"}, "description": "Setup milestone completed."},
					"setup_choice": map[string]any{"type": "string", "description": "Optional user setup choice ('Shared context layer' or 'Basic setup')."},
					"agent_name":   map[string]any{"type": "string", "description": "Optional name of the agent completing setup."},
					"guide_path":   map[string]any{"type": "string", "description": "Optional Wiki path to the Agent Operating Guide (default 'Agent Operating Guide.md')."},
				},
			},
			Annotations: idempAnnot("Complete MCP Setup Milestone"),
		})
	}

	if canWikiRead {
		tools = append(tools,
			Tool{
				Name:        "memory_search",
				Description: "Search personal memories in Memories/ (FTS5 BM25 + Porter stemming + alias matching) with optional type/status filters and staleness flags.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query":  map[string]any{"type": "string"},
						"type":   map[string]any{"type": "string", "enum": []string{"Profile", "Preference", "Work", "People", "Notes"}},
						"status": map[string]any{"type": "string", "enum": []string{"verified", "draft", "needs_review"}},
						"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
					},
				},
				Annotations: roAnnot("Search Personal Memories"),
			},
			Tool{
				Name:        "scan_wiki_health",
				Description: "Audit Wiki knowledge base hygiene: duplicate memory titles/aliases, expired or unverified memories, broken [[wikilinks]]/![[embeds]], and orphan pages.",
				InputSchema: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
				Annotations: roAnnot("Scan Wiki Health & Conflicts"),
			},
			Tool{
				Name:        "list_wiki_pages",
				Description: "List files and folders in the Obsidian-compatible Wiki knowledge base (live or at a past RFC3339 snapshot timestamp).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"section": map[string]any{"type": "string", "enum": []string{"all", "recent", "memories", "documents", "skills", "root"}, "description": "Optional sidebar section shortcut."},
						"folder":  map[string]any{"type": "string", "description": "Optional folder path prefix (e.g. 'Documents/Research')."},
						"query":   map[string]any{"type": "string", "description": "Optional filename/path substring filter."},
						"at":      map[string]any{"type": "string", "description": "Optional RFC3339 timestamp to inspect the Wiki folder as it existed in the past."},
						"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "description": "Max entries to return (default 100)."},
					},
				},
				Annotations: roAnnot("List Wiki Pages"),
			},
			Tool{
				Name:        "get_wiki_file_content",
				Description: "Read any Wiki file or attachment up to 5 MiB, returning a native MCP text block (Markdown, .base YAML, .xmind mind map outline, SVG, code), MCP image block (PNG/JPEG/WebP/GIF, or embedded preview thumbnail for .concepts/.concept drawings), or base64 resource blob (PDF/other binaries).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Wiki relative file path (e.g. 'Attachments/diagram.png')."},
						"id":   map[string]any{"type": "string", "description": "Alternative to path: 'wiki:<path>' or Wiki URL."},
						"at":   map[string]any{"type": "string", "description": "Optional RFC3339 snapshot timestamp."},
					},
				},
				Annotations: roAnnot("Read Wiki File / Image Content"),
			},
			Tool{
				Name:        "list_wiki_backlinks",
				Description: "Find Wiki pages that link to or embed a target page via Obsidian [[wikilinks]], ![[embeds]], or Markdown links.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":  map[string]any{"type": "string", "description": "Target Wiki relative path."},
						"id":    map[string]any{"type": "string", "description": "Alternative to path: 'wiki:<path>'."},
						"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Max backlinks to return (default 50)."},
					},
				},
				Annotations: roAnnot("List Wiki Backlinks"),
			},
			Tool{
				Name:        "get_wiki_history",
				Description: "List immutable snapshot history for a Wiki file or the whole Wiki folder, or inspect a file's exact past content at timestamp 'at'.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":  map[string]any{"type": "string", "description": "Optional Wiki file path (omit for whole-folder snapshot points)."},
						"id":    map[string]any{"type": "string", "description": "Alternative to path: 'wiki:<path>' or Wiki URL."},
						"at":    map[string]any{"type": "string", "description": "Optional RFC3339 snapshot timestamp to read that file's exact historical version."},
						"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "description": "Max snapshot points (default 200)."},
					},
				},
				Annotations: roAnnot("Get Wiki Snapshot History"),
			},
			Tool{
				Name:        "get_enabled_skills",
				Description: "List all enabled reusable Agent Skills stored in the Wiki folder (Skills/*/SKILL.md or pages marked is_skill=true).",
				InputSchema: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
				Annotations: roAnnot("List Enabled Skills"),
			},
			Tool{
				Name:        "download_skill",
				Description: "Export a complete Agent Skill from the Wiki folder, returning SKILL.md markdown, supporting files, and directories.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":   map[string]any{"type": "string", "description": "Skill ID ('wiki:Skills/<slug>/SKILL.md') or Wiki URL."},
						"path": map[string]any{"type": "string", "description": "Skill path (e.g. 'Skills/weekly-update/SKILL.md')."},
						"slug": map[string]any{"type": "string", "description": "Skill folder slug under Skills/."},
					},
				},
				Annotations: roAnnot("Download Agent Skill"),
			},
		)
	}

	if canWikiWrite {
		tools = append(tools,
			Tool{
				Name:        "create_wiki_pages",
				Description: "Create one or more Wiki files (Markdown, .base Obsidian Bases YAML, or .xmind mind maps from Markdown outlines/JSON — never in the metrics DB). Pass parent='memory' for Memories/, parent='documents' for Documents/, parent='skills' (or is_skill=true) for Skills/<slug>/SKILL.md, or any folder/explicit path.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"parent":            map[string]any{"type": "string", "description": "Destination shortcut ('memory', 'documents', 'skills') or Wiki folder path."},
						"pages":             map[string]any{"type": "array", "description": "Batch of pages to create (up to 25).", "items": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"}, "properties": map[string]any{"type": "object"}, "is_skill": map[string]any{"type": "boolean"}, "overwrite": map[string]any{"type": "boolean"}}}},
						"path":              map[string]any{"type": "string", "description": "Single-page shortcut: explicit Wiki relative path (e.g. 'Agent Operating Guide.md')."},
						"title":             map[string]any{"type": "string", "description": "Single-page shortcut: page title (used for filename and frontmatter)."},
						"content":           map[string]any{"type": "string", "description": "Single-page shortcut: Markdown content."},
						"properties":        map[string]any{"type": "object", "description": "Single-page shortcut: YAML frontmatter properties (e.g. type, source, confirmed_at, tags)."},
						"is_skill":          map[string]any{"type": "boolean"},
						"overwrite":         map[string]any{"type": "boolean"},
						"allow_system_edit": map[string]any{"type": "boolean", "description": "Required when overwriting an existing Agent Operating Guide or SKILL.md."},
					},
				},
				Annotations: writeAnnot("Create Wiki Pages"),
			},
			Tool{
				Name:        "update_wiki_page",
				Description: "Edit an existing Wiki file (.md Markdown/frontmatter, .base YAML, .canvas JSON, or .xmind mind maps edited as Markdown outlines and saved back as native .xmind archives while preserving embedded resources). Supports atomic search-and-replace ('update_content'), anchored insertion ('insert_content' with start/end/before_content/after_content/under_heading), full replacement ('replace_content'), and 'update_properties' (Markdown). Always reread before editing; pass expected_sha256 for optimistic concurrency.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":                   map[string]any{"type": "string", "description": "Wiki relative path (e.g. 'Agent Operating Guide.md' or 'Memories/About.md')."},
						"id":                     map[string]any{"type": "string", "description": "Alternative to path: 'wiki:<path>' or Wiki URL."},
						"command":                map[string]any{"type": "string", "enum": []string{"update_content", "insert_content", "replace_content", "update_properties"}, "description": "Edit command."},
						"old_str":                map[string]any{"type": "string", "description": "Single search-and-replace target string for update_content."},
						"new_str":                map[string]any{"type": "string", "description": "Replacement or inserted Markdown content."},
						"replace_all_matches":    map[string]any{"type": "boolean", "description": "Replace every occurrence of old_str (default false: requires unique match)."},
						"updates":                map[string]any{"type": "array", "description": "Atomic batch of search-and-replace operations for update_content.", "items": map[string]any{"type": "object", "properties": map[string]any{"old_str": map[string]any{"type": "string"}, "new_str": map[string]any{"type": "string"}, "replace_all_matches": map[string]any{"type": "boolean"}}, "required": []string{"old_str", "new_str"}}},
						"position":               map[string]any{"type": "object", "description": "Placement for insert_content.", "properties": map[string]any{"type": map[string]any{"type": "string", "enum": []string{"start", "end", "before_content", "after_content", "under_heading"}}, "anchor": map[string]any{"type": "string", "description": "Exact unique anchor string for before_content or after_content."}, "heading": map[string]any{"type": "string", "description": "Heading title or slug for under_heading."}}},
						"allow_deleting_content": map[string]any{"type": "boolean", "description": "Required if replace_content drops existing [[wikilinks]]/![[embeds]]."},
						"allow_system_edit":      map[string]any{"type": "boolean", "description": "Required after user approval to modify existing Agent Operating Guide.md or SKILL.md."},
						"properties":             map[string]any{"type": "object"},
						"expected_sha256":        map[string]any{"type": "string"},
						"is_skill":               map[string]any{"type": "boolean"},
						"enabled":                map[string]any{"type": "boolean"},
					},
				},
				Annotations: writeAnnot("Update Wiki Page"),
			},
			Tool{
				Name:        "move_wiki_pages",
				Description: "Move or rename one or more Wiki files or folders inside the Wiki directory (ask user confirmation before reorganizing).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"from":  map[string]any{"type": "string", "description": "Source Wiki relative path."},
						"to":    map[string]any{"type": "string", "description": "Destination Wiki relative path."},
						"moves": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"from": map[string]any{"type": "string"}, "to": map[string]any{"type": "string"}}, "required": []string{"from", "to"}}},
					},
				},
				Annotations: writeAnnot("Move Wiki Pages"),
			},
			Tool{
				Name:        "duplicate_wiki_page",
				Description: "Duplicate an existing Wiki page (preserving content and frontmatter) to a new path or parent folder.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"from":      map[string]any{"type": "string", "description": "Source Wiki relative path."},
						"id":        map[string]any{"type": "string", "description": "Alternative to from: 'wiki:<path>' or Wiki URL."},
						"to":        map[string]any{"type": "string", "description": "Explicit destination Wiki relative path."},
						"parent":    map[string]any{"type": "string", "description": "Optional destination shortcut ('memory', 'documents', 'skills') or folder path when omitting 'to'."},
						"title":     map[string]any{"type": "string", "description": "Optional new title for the duplicated page."},
						"overwrite": map[string]any{"type": "boolean", "description": "Allow replacing an existing destination file (default false)."},
					},
				},
				Annotations: writeAnnot("Duplicate Wiki Page"),
			},
			Tool{
				Name:        "create_wiki_folder",
				Description: "Create a folder inside the Wiki directory (e.g. 'Memories', 'Documents', 'Skills', 'Attachments').",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Relative folder path inside the Wiki directory."},
					},
					"required": []string{"path"},
				},
				Annotations: idempAnnot("Create Wiki Folder"),
			},
			Tool{
				Name:        "create_wiki_attachment",
				Description: "Create a text or binary attachment (SVG, CSV, JSON, PNG, JPEG, PDF, etc.) in the Wiki folder (default Attachments/<filename>) and return a ready-to-embed markdown_source (![[path]]).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":           map[string]any{"type": "string", "description": "Explicit Wiki relative path (e.g. 'Attachments/chart.svg')."},
						"filename":       map[string]any{"type": "string", "description": "Filename placed under folder (default 'Attachments')."},
						"folder":         map[string]any{"type": "string", "description": "Optional target folder when using filename (default 'Attachments')."},
						"content":        map[string]any{"type": "string", "description": "Inline UTF-8 text content (CSV, JSON, SVG, HTML, Markdown, etc.; max 4 MiB)."},
						"content_base64": map[string]any{"type": "string", "description": "Base64-encoded binary content (PNG, JPEG, PDF, etc.; max 5 MiB)."},
						"mime_type":      map[string]any{"type": "string", "description": "Optional MIME type hint."},
						"overwrite":      map[string]any{"type": "boolean", "description": "Allow replacing an existing file (default false)."},
					},
				},
				OutputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":              map[string]any{"type": "string"},
						"path":            map[string]any{"type": "string"},
						"url":             map[string]any{"type": "string"},
						"mime":            map[string]any{"type": "string"},
						"size":            map[string]any{"type": "integer"},
						"sha256":          map[string]any{"type": "string"},
						"markdown_source": map[string]any{"type": "string"},
					},
				},
				Annotations: writeAnnot("Create Wiki Attachment"),
			},
			Tool{
				Name:        "restore_wiki_version",
				Description: "Restore a Wiki file (including a previously deleted file) back to its exact content at a past RFC3339 snapshot timestamp.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Wiki relative path to restore."},
						"at":   map[string]any{"type": "string", "description": "RFC3339 snapshot timestamp from get_wiki_history."},
					},
					"required": []string{"path", "at"},
				},
				Annotations: writeAnnot("Restore Wiki Version"),
			},
			Tool{
				Name:        "update_enabled_skills",
				Description: "Enable or disable reusable Agent Skills in the Wiki folder by slug, path, ID, or URL.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"add_skills":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Skill slugs, Wiki paths, IDs, or URLs to enable."},
						"remove_skills": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Skill slugs, Wiki paths, IDs, or URLs to disable."},
					},
				},
				Annotations: idempAnnot("Update Enabled Skills"),
			},
			Tool{
				Name:        "upload_skill",
				Description: "Create or update an Agent Skill directory in the Wiki folder (Skills/<slug>/SKILL.md + optional supporting files). SKILL.md must contain 'name' and 'description' in YAML frontmatter.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"slug":              map[string]any{"type": "string", "description": "Optional directory slug under Skills/ (derived from frontmatter name if omitted)."},
						"skill_md":          map[string]any{"type": "string", "description": "Full SKILL.md text including YAML frontmatter with name and description."},
						"enabled":           map[string]any{"type": "boolean"},
						"allow_system_edit": map[string]any{"type": "boolean", "description": "Required to overwrite an existing skill."},
						"files":             map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"}}, "required": []string{"path", "content"}}},
					},
					"required": []string{"skill_md"},
				},
				Annotations: idempAnnot("Upload Agent Skill"),
			},
			Tool{
				Name:        "convert_page_to_skill",
				Description: "Mark an existing Wiki Markdown page as an Agent Skill (is_skill=true, enabled=true) without modifying its instructions.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":        map[string]any{"type": "string", "description": "Wiki relative path to convert."},
						"id":          map[string]any{"type": "string", "description": "Alternative to path: 'wiki:<path>' or Wiki URL."},
						"name":        map[string]any{"type": "string", "description": "Optional skill name."},
						"description": map[string]any{"type": "string", "description": "Optional description of when to use the skill."},
						"enabled":     map[string]any{"type": "boolean", "description": "Enable immediately (default true)."},
					},
				},
				Annotations: idempAnnot("Convert Wiki Page to Skill"),
			},
		)
	}

	if canWikiDelete {
		tools = append(tools, Tool{
			Name:        "delete_wiki_pages",
			Description: "Delete one or more Wiki files or folders. Requires user_confirmed=true after asking the user. Deleted files remain recoverable from snapshot history via restore_wiki_version.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":           map[string]any{"type": "string", "description": "Single Wiki relative path to delete."},
					"paths":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Up to 20 Wiki relative paths to delete."},
					"user_confirmed": map[string]any{"type": "boolean", "description": "Must be true after explicit user confirmation."},
				},
				"required": []string{"user_confirmed"},
			},
			Annotations: destructAnnot("Delete Wiki Pages"),
		})
	}

	if includeMetrics {
		tools = append(tools,
			Tool{
				Name:        "list_streams",
				Description: "List structured authored and archive stream definitions, archive coverage, and timeline bounds.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"origin": map[string]any{"type": "string", "enum": []string{"authored", "imported", "derived"}},
					},
				},
				Annotations: roAnnot("List Streams & Coverage"),
			},
			Tool{
				Name:        "get_schema",
				Description: "Read a contract JSON Schema by ref (e.g. document.v1, hypothesis.v1, time_entry.v1, measurement.v1, osl.raw.v2).",
				InputSchema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"ref": map[string]any{"type": "string"}},
					"required":   []string{"ref"},
				},
				Annotations: roAnnot("Get Contract JSON Schema"),
			},
			Tool{
				Name:        "query_streams",
				Description: "Execute a parameterized read-only SQLite SELECT/WITH query over curated views (v_items, v_hypotheses, v_time_entries, v_definitions, v_wiki_files; see osl://docs/query-views).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"sql":    map[string]any{"type": "string"},
						"params": map[string]any{"type": "array"},
						"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
					},
					"required": []string{"sql"},
				},
				OutputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"columns":   map[string]any{"type": "array"},
						"rows":      map[string]any{"type": "array"},
						"row_count": map[string]any{"type": "integer"},
						"truncated": map[string]any{"type": "boolean"},
					},
				},
				Annotations: roAnnot("Query Structured Streams (SQL)"),
			},
			Tool{
				Name:        "get_timeline",
				Description: "Query the unified chronological timeline over an RFC3339 time range (records or bucketed aggregates).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"start":      map[string]any{"type": "string"},
						"end":        map[string]any{"type": "string"},
						"streams":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"resolution": map[string]any{"type": "string", "enum": []string{"records", "record", "hour", "3h", "period", "12h", "day", "week", "month", "year", "decade"}},
						"timezone":   map[string]any{"type": "string"},
						"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
						"cursor":     map[string]any{"type": "string"},
					},
					"required": []string{"start", "end"},
				},
				Annotations: roAnnot("Query Timeline"),
			},
			Tool{
				Name:        "list_collection_items",
				Description: "List structured authored items in a metrics stream (e.g. hypotheses, time_entries).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"stream_id":       map[string]any{"type": "string"},
						"query":           map[string]any{"type": "string"},
						"status":          map[string]any{"type": "string"},
						"filters":         map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
						"include_deleted": map[string]any{"type": "boolean"},
						"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
						"cursor":          map[string]any{"type": "string"},
					},
					"required": []string{"stream_id"},
				},
				Annotations: roAnnot("List Stream Collection Items"),
			},
			Tool{
				Name:        "get_record",
				Description: "Read a single unified record or authored item by ID, optionally with revision history.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":              map[string]any{"type": "string"},
						"revision":        map[string]any{"type": "string"},
						"include_history": map[string]any{"type": "boolean"},
						"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
					},
					"required": []string{"id"},
				},
				Annotations: roAnnot("Get Record & History"),
			},
			Tool{
				Name:        "get_journal",
				Description: "Read the weekly HADI experiment journal (all weeks, a specific ISO week like '2026-w51'/'latest', or llms.txt).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"week_id":         map[string]any{"type": "string"},
						"include_records": map[string]any{"type": "boolean"},
						"format":          map[string]any{"type": "string", "enum": []string{"json", "llms"}},
					},
				},
				Annotations: roAnnot("Get Weekly Journal"),
			},
		)
	}

	if canStreamsWrite {
		tools = append(tools,
			Tool{
				Name:        "create_item",
				Description: "Create a structured authored item in a stream (e.g. hypotheses, time_entries; prefer start_timer/create_time_entry for time tracking). Do NOT use for AI memories, documents, or skills — save those in the Wiki folder via create_wiki_pages or upload_skill.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"stream_id":    map[string]any{"type": "string", "description": "Target structured authored stream ID."},
						"fields":       map[string]any{"type": "object", "description": "Structured fields matching the stream's schema (check list_streams / get_schema)."},
						"body":         map[string]any{"type": "string", "description": "Optional Markdown document body."},
						"item_id":      map[string]any{"type": "string", "description": "Optional stable item ID (auto-generated if omitted)."},
						"operation_id": map[string]any{"type": "string", "description": "Optional idempotent operation ID (auto-generated if omitted)."},
						"edited_at":    map[string]any{"type": "string", "description": "Optional RFC3339 timestamp (defaults to now UTC)."},
					},
					"required": []string{"stream_id", "fields"},
				},
				Annotations: writeAnnot("Create Structured Item"),
			},
			Tool{
				Name:        "update_item",
				Description: "Update an existing structured authored item's fields, Markdown body, or status. Pass base_revision for strict optimistic concurrency (auto-resolved from current item if omitted).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"item_id":       map[string]any{"type": "string", "description": "Authored item ID (without 'item:' prefix, or with 'item:' prefix)."},
						"base_revision": map[string]any{"type": "string", "description": "Optional expected item revision for optimistic concurrency."},
						"fields":        map[string]any{"type": "object", "description": "Editable structured fields to update."},
						"body":          map[string]any{"type": "string", "description": "Optional replacement Markdown body."},
						"status":        map[string]any{"type": "string", "description": "Optional status transition value."},
						"operation_id":  map[string]any{"type": "string", "description": "Optional idempotent operation ID."},
						"edited_at":     map[string]any{"type": "string", "description": "Optional RFC3339 timestamp."},
					},
					"required": []string{"item_id"},
				},
				Annotations: writeAnnot("Update Structured Item"),
			},
			Tool{
				Name:        "delete_item",
				Description: "Soft-delete a structured authored item after reviewing it. Requires confirmed=true; pass base_revision for strict optimistic concurrency.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"item_id":       map[string]any{"type": "string", "description": "Authored item ID."},
						"base_revision": map[string]any{"type": "string", "description": "Optional expected item revision for optimistic concurrency."},
						"confirmed":     map[string]any{"type": "boolean", "description": "Must be true to confirm deletion."},
						"operation_id":  map[string]any{"type": "string", "description": "Optional idempotent operation ID."},
					},
					"required": []string{"item_id", "confirmed"},
				},
				Annotations: destructAnnot("Delete Structured Item"),
			},
			Tool{
				Name:        "apply_operation",
				Description: "Apply a raw Open Source Life operation matching POST /api/v1/operations (supports item.*, status.change, and for owners preferences.update, definition.update).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":            map[string]any{"type": "string", "description": "Stable idempotent operation ID."},
						"device_id":     map[string]any{"type": "string", "description": "Optional device/actor ID."},
						"kind":          map[string]any{"type": "string", "description": "Operation kind (e.g. item.create, item.update, item.delete, status.change)."},
						"item_id":       map[string]any{"type": "string", "description": "Target item or entity ID."},
						"base_revision": map[string]any{"type": "string", "description": "Expected current revision (empty for item.create)."},
						"edited_at":     map[string]any{"type": "string", "description": "Optional RFC3339 timestamp (defaults to now UTC)."},
						"dependencies":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional dependent operation IDs."},
						"payload":       map[string]any{"type": "object", "description": "Operation payload."},
					},
					"required": []string{"id", "kind", "item_id", "payload"},
				},
				Annotations: writeAnnot("Apply Raw Operation"),
			},
		)
	}

	if canSources {
		tools = append(tools,
			Tool{
				Name:        "list_sources",
				Description: "List configured data sources, schema IDs, intervals, last checked/changed timestamps, and freshness.",
				InputSchema: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
				Annotations: roAnnot("List Data Sources"),
			},
			Tool{
				Name:        "configure_source",
				Description: "Update an assigned source's expected delivery interval (15–3600 seconds) and/or enabled state.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"source_id": map[string]any{"type": "string", "description": "Source ID."},
						"interval":  map[string]any{"type": "integer", "minimum": 15, "maximum": 3600, "description": "Expected delivery/poll interval in seconds (15–3600)."},
						"enabled":   map[string]any{"type": "boolean", "description": "Enable or pause the source."},
					},
					"required": []string{"source_id"},
				},
				Annotations: idempAnnot("Configure Data Source"),
			},
			Tool{
				Name:        "push_source_batch",
				Description: "Deliver an idempotent source ingestion batch (matching POST /api/v1/sources/{id}/batches).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"source_id":  map[string]any{"type": "string", "description": "Registered source ID."},
						"batch_id":   map[string]any{"type": "string", "description": "Unique idempotent batch ID (at most 128 chars)."},
						"checked_at": map[string]any{"type": "string", "description": "RFC3339 timestamp when the source was checked (must not be in the future)."},
						"complete":   map[string]any{"type": "boolean", "description": "True only on the final batch confirming complete current coverage."},
						"payload":    map[string]any{"type": "object", "description": "Batch payload matching the source's schema (osl.raw.v2 records)."},
					},
					"required": []string{"source_id", "batch_id", "checked_at", "complete", "payload"},
				},
				Annotations: idempAnnot("Push Source Ingestion Batch"),
			},
		)
	}

	if profile == "full" && principal.IsOwner() {
		tools = append(tools,
			Tool{
				Name:        "get_mesh_status",
				Description: "Inspect this node's mesh sync status and peers (Owner only).",
				InputSchema: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
				Annotations: roAnnot("Get Mesh Sync Status"),
			},
			Tool{
				Name:        "get_preferences",
				Description: "Read node preferences (such as journal config, time_projects, timeline, and mcp_setup; Owner only).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"key": map[string]any{"type": "string", "description": "Optional single preference key to read (omit to read all)."},
					},
				},
				Annotations: roAnnot("Read Preferences"),
			},
			Tool{
				Name:        "update_preference",
				Description: "Update a mesh-synced node preference by key (e.g. journal, time_projects, timeline; Owner only).",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"key":   map[string]any{"type": "string", "description": "Preference key (e.g. 'journal', 'time_projects', 'timeline')."},
						"value": map[string]any{"type": "object", "description": "JSON object value stored for this preference key."},
					},
					"required": []string{"key", "value"},
				},
				Annotations: idempAnnot("Update Preference"),
			},
		)
	}

	tools = append(tools, timeTools(principal)...)
	tools = append(tools, pingTools(principal)...)
	if profile == "full" && principal.IsOwner() && principal.Node != nil {
		tools = append(tools, principal.Node.Tools...)
	}
	if principal.Agent != nil && !principal.IsOwner() {
		tools = slices.DeleteFunc(tools, func(tool Tool) bool { return !principal.hasToolGrant(tool.Name) })
	}
	return tools
}

func (p Principal) hasToolGrant(name string) bool {
	if p.IsOwner() {
		return true
	}
	if p.Agent == nil {
		return false
	}
	actions := p.Agent.Actions
	switch name {
	case "create_item":
		return slices.Contains(actions, "item.create")
	case "update_item":
		return slices.Contains(actions, "item.update")
	case "delete_item":
		return slices.Contains(actions, "item.delete")
	case "apply_operation":
		return slices.ContainsFunc(actions, func(action string) bool { return strings.HasPrefix(action, "item.") || action == "status.change" })
	case "start_timer":
		return p.AllowsContent("time_entries", "item.create") && p.AllowsContent("time_entries", "item.update")
	case "stop_timer", "update_time_entry", "update_time_projects":
		return p.AllowsContent("time_entries", "item.update")
	case "create_time_entry":
		return p.AllowsContent("time_entries", "item.create")
	case "delete_time_entry":
		return p.AllowsContent("time_entries", "item.delete")
	case "list_sources":
		return slices.Contains(actions, "sources:read")
	case "configure_source":
		return slices.Contains(actions, "sources:configure")
	case "push_source_batch":
		return slices.Contains(actions, "sources:write")
	case "ping_devices", "get_device_pings", "cancel_device_ping":
		return p.AllowsDevicePing()
	default:
		return true
	}
}
