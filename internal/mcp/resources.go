package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/journal"
	"github.com/open-source-life/open-source-life/internal/processing"
)

func (s *Server) listResources(principal Principal) []Resource {
	resources := []Resource{
		{
			URI:         "osl://docs/setup",
			Name:        "Open Source Life MCP Setup Guide",
			Description: "Official step-by-step agent setup guide for using Open Source Life as a shared AI knowledge base.",
			MimeType:    "text/markdown",
		},
		{
			URI:         "osl://docs/setup/changelog",
			Name:        "MCP Setup Guide Changelog",
			Description: "Version history and changelog for the Open Source Life MCP setup guide.",
			MimeType:    "text/markdown",
		},
		{
			URI:         "osl://docs/memory",
			Name:        "Memories Governance Guide",
			Description: "Rules for saving, recalling, updating, and forgetting personal memories in the Wiki folder.",
			MimeType:    "text/markdown",
		},
		{
			URI:         "osl://docs/skills",
			Name:        "Agent Skills Guide",
			Description: "Rules for saving, discovering, enabling, and using Agent Skills in the Wiki folder.",
			MimeType:    "text/markdown",
		},
		{
			URI:         "osl://docs/markdown-spec",
			Name:        "Wiki Markdown Specification",
			Description: "Obsidian-compatible Markdown, YAML frontmatter, wikilink, embed, and safe editing conventions.",
			MimeType:    "text/markdown",
		},
		{
			URI:         "osl://docs/query-views",
			Name:        "Read-Only SQL Views Guide",
			Description: "Schema and example queries for the read-only SQLite views available via query_streams.",
			MimeType:    "text/markdown",
		},
		{
			URI:         "osl://docs/welcome",
			Name:        "Open Source Life Welcome Guide",
			Description: "Introductory overview prompt for agents learning about Open Source Life.",
			MimeType:    "text/markdown",
		},
		{
			URI:         "osl://streams",
			Name:        "Stream Registry",
			Description: "All authored and archive stream definitions, schemas, and capabilities.",
			MimeType:    "application/json",
		},
		{
			URI:         "osl://timer",
			Name:        "Active Timer & Saved Time Projects",
			Description: "Current running timer, recent time entries, today's tracked seconds, and saved time-tracking projects.",
			MimeType:    "application/json",
		},
		{
			URI:         "osl://journal/data",
			Name:        "Weekly Journal Dataset",
			Description: "Machine-readable weekly hypotheses, daily measurements, and measure definitions (data.json).",
			MimeType:    "application/json",
		},
		{
			URI:         "osl://journal/llms",
			Name:        "Weekly Journal Index (llms.txt)",
			Description: "Concise index of published weekly HADI experiments and datasets.",
			MimeType:    "text/plain",
		},
	}
	if s.wiki != nil && principal.AllowsWiki("wiki:read") {
		resources = append(resources,
			Resource{
				URI:         "osl://wiki/tree",
				Name:        "Wiki Knowledge Base Tree",
				Description: "Full tree of Markdown pages, Memories, Documents, Skills, and files in the Wiki folder.",
				MimeType:    "application/json",
			},
			Resource{
				URI:         "osl://wiki/guide",
				Name:        "Agent Operating Guide",
				Description: "The user's Agent Operating Guide stored in the Wiki folder (Agent Operating Guide.md).",
				MimeType:    "text/markdown",
			},
			Resource{
				URI:         "osl://wiki/memory",
				Name:        "Personal Memories Destination",
				Description: "The user's Memories/About.md summary and saved memory index from the Wiki folder.",
				MimeType:    "application/json",
			},
			Resource{
				URI:         "osl://wiki/skills",
				Name:        "Enabled Agent Skills",
				Description: "Currently enabled reusable Agent Skills stored in the Wiki folder (Skills/).",
				MimeType:    "application/json",
			},
		)
	}
	if principal.IsAuthenticated() && s.sources != nil {
		resources = append(resources, Resource{
			URI:         "osl://sources",
			Name:        "Data Sources & Freshness",
			Description: "Configured data sources, schema IDs, intervals, and freshness health.",
			MimeType:    "application/json",
		})
	}
	return resources
}

func (s *Server) listResourceTemplates() []ResourceTemplate {
	return []ResourceTemplate{
		{
			URITemplate: "osl://wiki/file/{path}",
			Name:        "Wiki Knowledge Base File",
			Description: "Read a Markdown or text file from the Wiki folder by relative path.",
			MimeType:    "text/markdown",
		},
		{
			URITemplate: "osl://items/{id}",
			Name:        "Authored Item",
			Description: "Read a single authored item by ID.",
			MimeType:    "application/json",
		},
		{
			URITemplate: "osl://records/{id}",
			Name:        "Unified Record",
			Description: "Read any unified record (item:..., record:..., event:...).",
			MimeType:    "application/json",
		},
		{
			URITemplate: "osl://streams/{stream_id}/items",
			Name:        "Stream Collection Items",
			Description: "List items in an authored stream (e.g. hypotheses, time_entries).",
			MimeType:    "application/json",
		},
		{
			URITemplate: "osl://schemas/{ref}",
			Name:        "JSON Schema Contract",
			Description: "Read a contract JSON Schema (e.g. document.v1, hypothesis.v1, osl.raw.v2).",
			MimeType:    "application/schema+json",
		},
		{
			URITemplate: "osl://journal/weeks/{week_id}",
			Name:        "Weekly Experiment",
			Description: "Read a specific ISO week's hypothesis, metrics, measures, and observation records (e.g. 2026-w51).",
			MimeType:    "application/json",
		},
	}
}

func (s *Server) readResource(ctx context.Context, principal Principal, rawURI string) (ReadResourceResult, *rpcError) {
	u, err := url.Parse(rawURI)
	if err != nil || u.Scheme != "osl" {
		return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Unsupported resource URI scheme; expected osl://"}
	}

	path := strings.TrimPrefix(u.Path, "/")
	marshalJSON := func(v any, mime string) (ReadResourceResult, *rpcError) {
		b, e := json.MarshalIndent(v, "", "  ")
		if e != nil {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInternal, Message: e.Error()}
		}
		return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: mime, Text: string(b)}}}, nil
	}

	switch u.Host {
	case "docs":
		switch path {
		case "setup", "":
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/markdown", Text: SetupPromptMarkdown(s.nodeBaseURL())}}}, nil
		case "setup/changelog", "changelog":
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/markdown", Text: SetupChangelogMarkdown(s.nodeBaseURL())}}}, nil
		case "memory", "memories":
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/markdown", Text: MemoryGuideMarkdown()}}}, nil
		case "skills":
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/markdown", Text: SkillsGuideMarkdown()}}}, nil
		case "markdown-spec", "markdown":
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/markdown", Text: MarkdownSpecGuideMarkdown()}}}, nil
		case "query-views", "sql":
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/markdown", Text: QueryViewsGuideMarkdown()}}}, nil
		case "welcome":
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/markdown", Text: WelcomeGuideMarkdown(s.nodeBaseURL())}}}, nil
		default:
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Unknown docs resource: " + rawURI}
		}

	case "wiki":
		if s.wiki == nil {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Wiki store unavailable on this node"}
		}
		if !principal.AllowsWiki("wiki:read") {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Agent does not have 'wiki:read' permission"}
		}
		switch {
		case path == "tree" || path == "":
			tree, e := s.wiki.ListTree(ctx, u.Query().Get("at"))
			if e != nil {
				return ReadResourceResult{}, &rpcError{Code: ErrCodeInternal, Message: e.Error()}
			}
			return marshalJSON(tree, "application/json")
		case path == "guide":
			text, _, e := s.readWikiText(ctx, CanonicalGuidePath, u.Query().Get("at"))
			if e != nil {
				return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: e.Error()}
			}
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/markdown", Text: text}}}, nil
		case path == "memory" || path == "memories":
			res := s.fetchMemoryDestination(ctx)
			if res.IsError || len(res.Content) == 0 {
				return ReadResourceResult{}, &rpcError{Code: ErrCodeInternal, Message: "Failed reading memory destination"}
			}
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "application/json", Text: res.Content[0].Text}}}, nil
		case path == "skills":
			skills, e := s.discoverSkills(ctx, true)
			if e != nil {
				return ReadResourceResult{}, &rpcError{Code: ErrCodeInternal, Message: e.Error()}
			}
			return marshalJSON(map[string]any{"skills": skills}, "application/json")
		case strings.HasPrefix(path, "file/"):
			rel := strings.TrimPrefix(path, "file/")
			if unesc, ue := url.PathUnescape(rel); ue == nil && unesc != "" {
				rel = unesc
			}
			text, entry, e := s.readWikiText(ctx, rel, u.Query().Get("at"))
			if e != nil {
				return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: e.Error()}
			}
			mimeType := entry.MIME
			if mimeType == "" {
				mimeType = "text/markdown"
			}
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: mimeType, Text: text}}}, nil
		default:
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Unknown wiki resource: " + rawURI}
		}

	case "streams":
		if path == "" {
			reg, e := s.app.Registry(ctx)
			if e != nil {
				return ReadResourceResult{}, &rpcError{Code: ErrCodeInternal, Message: e.Error()}
			}
			return marshalJSON(reg, "application/json")
		}
		parts := strings.Split(path, "/")
		if len(parts) == 2 && parts[1] == "items" && parts[0] != "" {
			items, e := s.app.Items(ctx, app.Query{StreamID: parts[0], Limit: 100})
			if e != nil {
				return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: e.Error()}
			}
			return marshalJSON(items, "application/json")
		}
		return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Unknown streams resource path: " + rawURI}

	case "items":
		if path == "" {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Item ID is required"}
		}
		item, e := s.app.Item(ctx, stripItemPrefix(path), u.Query().Get("revision"))
		if e != nil {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: e.Error()}
		}
		return marshalJSON(item, "application/json")

	case "records":
		if path == "" {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Record ID is required"}
		}
		rec, e := s.readRecord(ctx, principal, path, u.Query().Get("revision"))
		if e != nil {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: e.Error()}
		}
		return marshalJSON(rec, "application/json")

	case "schemas":
		ref := strings.TrimSuffix(strings.TrimSpace(path), ".json")
		if ref == "" {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Schema ref is required"}
		}
		raw, e := contracts.Schema(ref)
		if e != nil {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Schema unavailable: " + path}
		}
		return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "application/schema+json", Text: string(raw)}}}, nil

	case "timer":
		res := s.toolGetTimer(ctx)
		if res.IsError || len(res.Content) == 0 {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInternal, Message: "Failed reading timer state"}
		}
		return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "application/json", Text: res.Content[0].Text}}}, nil

	case "journal":
		data, records, j, e := s.loadJournal(ctx, principal)
		if e != nil {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInternal, Message: e.Error()}
		}
		switch {
		case path == "data" || path == "":
			return marshalJSON(data, "application/json")
		case path == "llms":
			return ReadResourceResult{Contents: []ResourceContent{{URI: rawURI, MimeType: "text/plain", Text: journal.LlmsTxt(j, records)}}}, nil
		case strings.HasPrefix(path, "weeks/"):
			weekID := strings.TrimPrefix(path, "weeks/")
			out, ok := s.buildWeekPayload(ctx, principal, weekID, data, records, j, true)
			if !ok {
				return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Week unavailable: " + weekID}
			}
			return marshalJSON(out, "application/json")
		default:
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Unknown journal resource: " + rawURI}
		}

	case "sources":
		if !principal.IsAuthenticated() {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Authentication required to read sources"}
		}
		if s.sources == nil {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Sources unavailable in direct mode"}
		}
		items, e := s.sources.List(ctx)
		if e != nil {
			return ReadResourceResult{}, &rpcError{Code: ErrCodeInternal, Message: e.Error()}
		}
		if !principal.IsOwner() {
			filtered := []processing.Source{}
			for _, src := range items {
				if principal.AllowsSource(src.ID, "sources:read") {
					filtered = append(filtered, src)
				}
			}
			items = filtered
		}
		return marshalJSON(map[string]any{"items": items}, "application/json")

	default:
		return ReadResourceResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "Unknown resource URI: " + rawURI}
	}
}

func (s *Server) listPrompts() []Prompt {
	return []Prompt{
		{
			Name:        "osl_setup",
			Description: "Interactive Notion-style setup flow to configure this Open Source Life node as your shared AI knowledge base (Agent Operating Guide, Memories, Documents, and Skills in the Wiki folder).",
		},
		{
			Name:        "daily_sync",
			Description: "Run the Daily Open Source Life memory and setup check: sync durable memories and completed artifacts to Wiki Memories/ and Documents/, and check for setup guide updates.",
			Arguments: []PromptArgument{
				{Name: "instructions_version", Description: "Current setup guide version from Agent Operating Guide.md (default 1.0.0).", Required: false},
			},
		},
		{
			Name:        "weekly_review",
			Description: "Prepare a weekly HADI experiment review from journal metrics, timeline records, time entries, and Wiki notes.",
			Arguments: []PromptArgument{
				{Name: "week_id", Description: "ISO week ID such as 2026-w51 (defaults to latest).", Required: false},
			},
		},
		{
			Name:        "daily_check_in",
			Description: "Run a daily check-in reviewing the active weekly hypothesis and recent time entries.",
			Arguments: []PromptArgument{
				{Name: "date", Description: "Optional YYYY-MM-DD date.", Required: false},
				{Name: "timezone", Description: "Optional IANA timezone (e.g. UTC).", Required: false},
			},
		},
		{
			Name:        "search_archive",
			Description: "Search across the Wiki knowledge base, hypotheses, and archive records on a topic and synthesize evidence with paths and record IDs.",
			Arguments: []PromptArgument{
				{Name: "topic", Description: "Topic or keyword to investigate.", Required: true},
			},
		},
	}
}

func (s *Server) getPrompt(name string, args map[string]string) (GetPromptResult, *rpcError) {
	switch strings.ReplaceAll(strings.TrimSpace(name), "-", "_") {
	case "osl_setup", "setup":
		return GetPromptResult{
			Description: "Set up Open Source Life as a shared AI knowledge base",
			Messages: []PromptMessage{{
				Role: "user",
				Content: Content{
					Type: "text",
					Text: "Read the official Open Source Life setup guide by calling get_setup_guide (and get_self to verify the connected node) and follow its instructions step by step to set up Open Source Life as my shared AI knowledge base in the Wiki folder (never storing context in the metrics database).",
				},
			}},
		}, nil

	case "daily_sync":
		ver := strings.TrimSpace(args["instructions_version"])
		if ver == "" {
			ver = SetupGuideVersion
		}
		changelogURL := "/prompts/setup/changelog"
		if base := s.nodeBaseURL(); base != "" {
			changelogURL = base + "/prompts/setup/changelog"
		}
		return GetPromptResult{
			Description: "Daily Open Source Life memory and setup check",
			Messages: []PromptMessage{{
				Role: "user",
				Content: Content{
					Type: "text",
					Text: fmt.Sprintf(
						"Read the approved Agent Operating Guide (fetch id=\"guide\") before making changes. Review only approved accessible context and completed artifacts since the last successful run. Apply exclusions and forget requests first. Update or add durable items in the Open Source Life Wiki folder under Memories/ and Documents/ (never in the metrics database). Deduplicate, preserve source links and dates, verify writes. Do not harvest full transcripts, save secrets or sensitive personal information, reorganize Wiki folders, or expand scope. Check for a newer setup version using get_setup_guide with guide_name=\"updates\" and instructions_version=\"%s\" (or %s if unavailable). Compare with guide version %s and custom instructions; propose exact changes without applying them. Report additions, updates, skips, conflicts, access limitations, version updates, and direct Open Source Life links; if nothing changed give a brief no-change report. Claim only completed actions.",
						ver, changelogURL, ver,
					),
				},
			}},
		}, nil

	case "weekly_review":
		week := args["week_id"]
		if week == "" {
			week = "latest"
		}
		return GetPromptResult{
			Description: "Weekly HADI experiment review",
			Messages: []PromptMessage{{
				Role: "user",
				Content: Content{
					Type: "text",
					Text: fmt.Sprintf(
						"Review weekly experiment '%s' in Open Source Life:\n1. Call get_journal with week_id='%s' and include_records=true.\n2. Inspect related notes, time_entries, and timeline activity for that week's date range using get_timeline and list_collection_items.\n3. Summarize: hypothesis, primary metric vs baseline/target, missingness/data gaps, key observations with record IDs, and concrete adjustments for next week.",
						week, week,
					),
				},
			}},
		}, nil

	case "daily_check_in":
		date := args["date"]
		tz := args["timezone"]
		if tz == "" {
			tz = "UTC"
		}
		target := "today"
		if date != "" {
			target = date
		}
		return GetPromptResult{
			Description: "Daily activity check-in",
			Messages: []PromptMessage{{
				Role: "user",
				Content: Content{
					Type: "text",
					Text: fmt.Sprintf(
						"Run a daily check-in for %s (timezone: %s) in Open Source Life:\n1. Check recent time_entries and the active weekly hypothesis via list_collection_items and get_journal.\n2. Review today's timeline activity via get_timeline.",
						target, tz,
					),
				},
			}},
		}, nil

	case "search_archive":
		topic := strings.TrimSpace(args["topic"])
		if topic == "" {
			return GetPromptResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: "topic argument is required"}
		}
		return GetPromptResult{
			Description: "Evidence synthesis from Open Source Life",
			Messages: []PromptMessage{{
				Role: "user",
				Content: Content{
					Type: "text",
					Text: fmt.Sprintf(
						"Investigate '%s' in Open Source Life:\n1. Call search with query='%s' (and follow pagination if needed).\n2. Call get_record on the most relevant matches to inspect full details and transcripts.\n3. Synthesize findings chronologically, citing exact record IDs and timestamps, and note any missing evidence.",
						topic, topic,
					),
				},
			}},
		}, nil

	default:
		return GetPromptResult{}, &rpcError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("Unknown prompt: %s", name)}
	}
}
