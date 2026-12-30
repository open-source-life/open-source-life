package mcp

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/storage"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

func newTestServerWithWiki(t *testing.T) (*Server, *app.App, *wiki.Store) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	st, err := storage.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	application, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}
	wikiStore, err := wiki.New(wiki.Config{
		DB:       st.DB,
		RootDir:  filepath.Join(root, "wiki"),
		BlobsDir: filepath.Join(root, "wiki-blobs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Config{
		App:       application,
		Wiki:      wikiStore,
		PublicURL: "https://life.example.com",
	})
	return srv, application, wikiStore
}

func TestNotionStyleKnowledgeBaseSetupAndLifecycle(t *testing.T) {
	s, application, _ := newTestServerWithWiki(t)
	ctx := context.Background()
	owner := Principal{Owner: true}
	public := Principal{}
	wikiAgent := Principal{
		Agent: &auth.Agent{
			ID:      "wiki-agent-1",
			Name:    "Claude",
			Actions: []string{"wiki:read", "wiki:write"},
		},
	}

	// 1. Verify connection & setup guide discovery.
	res, selfBody := decodeToolResult(t, rpcCall(t, s, wikiAgent, 1, "tools/call", map[string]any{
		"name":      "get_self",
		"arguments": map[string]any{},
	}))
	if res.IsError || selfBody["setup_version"] != SetupGuideVersion {
		t.Fatalf("get_self failed: %+v", res)
	}
	wikiInfo, _ := selfBody["wiki"].(map[string]any)
	if wikiInfo["available"] != true || wikiInfo["guide_exists"] != false {
		t.Fatalf("unexpected initial wiki info: %+v", wikiInfo)
	}

	// Setup guide + updates check.
	res, guideBody := decodeToolResult(t, rpcCall(t, s, wikiAgent, 2, "tools/call", map[string]any{
		"name":      "get_setup_guide",
		"arguments": map[string]any{"guide_name": "setup"},
	}))
	if res.IsError || !strings.Contains(guideBody["guide_markdown"].(string), "Shared context layer (Recommended)") {
		t.Fatalf("get_setup_guide setup failed: %+v", res)
	}
	res, updBody := decodeToolResult(t, rpcCall(t, s, wikiAgent, 3, "tools/call", map[string]any{
		"name":      "get_setup_guide",
		"arguments": map[string]any{"guide_name": "updates", "instructions_version": "0.0.1"},
	}))
	if res.IsError || updBody["update_available"] != true {
		t.Fatalf("expected update_available=true for old version, got %+v", updBody)
	}
	res, updSame := decodeToolResult(t, rpcCall(t, s, wikiAgent, 4, "tools/call", map[string]any{
		"name":      "get_setup_guide",
		"arguments": map[string]any{"guide_name": "updates", "instructions_version": SetupGuideVersion},
	}))
	if res.IsError || updSame["update_available"] != false {
		t.Fatalf("expected update_available=false for current version, got %+v", updSame)
	}

	// Tool access reflects Wiki write granted, Wiki delete denied for wikiAgent.
	res, accBody := decodeToolResult(t, rpcCall(t, s, wikiAgent, 5, "tools/call", map[string]any{
		"name":      "get_tool_access",
		"arguments": map[string]any{"tool_names": []string{"create_wiki_pages", "delete_wiki_pages", "create_item"}},
	}))
	if res.IsError {
		t.Fatalf("get_tool_access failed: %+v", res)
	}
	accMap := accBody["current_tool_access"].(map[string]any)
	if accMap["create_wiki_pages"].(map[string]any)["status"] != "available" {
		t.Fatalf("expected create_wiki_pages available: %+v", accMap)
	}
	if accMap["delete_wiki_pages"].(map[string]any)["status"] != "permission_required" {
		t.Fatalf("expected delete_wiki_pages permission_required: %+v", accMap)
	}

	// 2. Public caller cannot write Wiki.
	res, _ = decodeToolResult(t, rpcCall(t, s, public, 6, "tools/call", map[string]any{
		"name":      "create_wiki_pages",
		"arguments": map[string]any{"path": "Nope.md", "content": "denied"},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "owner_required") {
		t.Fatalf("expected owner_required for public wiki write, got %+v", res)
	}

	// 3. Shared context layer setup: create folders, Agent Operating Guide, Memories, Documents, Skills.
	for _, folder := range []string{"Memories", "Documents", "Skills"} {
		res, _ = decodeToolResult(t, rpcCall(t, s, wikiAgent, 7, "tools/call", map[string]any{
			"name":      "create_wiki_folder",
			"arguments": map[string]any{"path": folder},
		}))
		if res.IsError {
			t.Fatalf("create_wiki_folder(%s) failed: %+v", folder, res)
		}
	}

	res, _ = decodeToolResult(t, rpcCall(t, s, wikiAgent, 8, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"path":    CanonicalGuidePath,
			"title":   "Agent Operating Guide",
			"content": "# Agent Operating Guide\n\n- Node: Open Source Life\n- Memories: [[Memories/About]]\n",
			"properties": map[string]any{
				"version": SetupGuideVersion,
				"type":    "Guide",
			},
		},
	}))
	if res.IsError {
		t.Fatalf("create Agent Operating Guide failed: %+v", res)
	}

	// Create memories via parent="memory".
	res, memCreated := decodeToolResult(t, rpcCall(t, s, wikiAgent, 9, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"parent": "memory",
			"pages": []map[string]any{
				{
					"title":      "OSL agent setup choice",
					"content":    "User chose Shared context layer via Claude.",
					"properties": map[string]any{"type": "Preference", "source": "Claude", "confirmed_at": "2026-12-27"},
				},
				{
					"title":      "Working preferences",
					"content":    "Prefers concise responses, local-first tools, and Obsidian-compatible Markdown.",
					"properties": map[string]any{"type": "Preference", "source": "ChatGPT", "confirmed_at": "2026-12-24"},
				},
				{
					"title":      "About",
					"content":    "Builder of Open Source Life and personal verifiable mesh tools.",
					"properties": map[string]any{"type": "Profile", "source": "Claude", "confirmed_at": "2026-12-27"},
				},
			},
		},
	}))
	if res.IsError {
		t.Fatalf("create memories failed: %+v", res)
	}
	if pages, _ := memCreated["pages"].([]any); len(pages) != 3 {
		t.Fatalf("expected 3 memory pages created, got %+v", memCreated)
	}

	// Create document with wikilink to a memory for backlinks test.
	res, docCreated := decodeToolResult(t, rpcCall(t, s, wikiAgent, 10, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"parent":  "documents",
			"title":   "Architecture Plan",
			"content": "# Architecture Plan\n\nFollows [[Working preferences]] and keeps all context in the Wiki folder.\n",
			"properties": map[string]any{
				"tags": []string{"plan", "architecture"},
			},
		},
	}))
	if res.IsError {
		t.Fatalf("create document failed: %+v", res)
	}
	docPage := docCreated["pages"].([]any)[0].(map[string]any)
	docPath := docPage["path"].(string)
	docSHA1 := docPage["sha256"].(string)

	// Upload a Skill with a supporting template file.
	res, skillUp := decodeToolResult(t, rpcCall(t, s, wikiAgent, 11, "tools/call", map[string]any{
		"name": "upload_skill",
		"arguments": map[string]any{
			"slug":     "weekly-update",
			"skill_md": "---\nname: Weekly update\ndescription: Draft a concise weekly project update.\nversion: \"1.0.0\"\n---\n\n# Weekly update\n\nUse `templates/update.md`.\n",
			"files": []map[string]any{
				{"path": "templates/update.md", "content": "## Highlights\n- ...\n"},
			},
		},
	}))
	if res.IsError || skillUp["path"] != "Skills/weekly-update/SKILL.md" {
		t.Fatalf("upload_skill failed: %+v", res)
	}

	// Convert a regular Wiki page into a Skill without losing content.
	res, _ = decodeToolResult(t, rpcCall(t, s, wikiAgent, 12, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"parent":  "documents",
			"title":   "Release Checklist",
			"content": "# Release Checklist\n\n1. Run tests.\n",
		},
	}))
	if res.IsError {
		t.Fatalf("create Release Checklist failed: %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, wikiAgent, 13, "tools/call", map[string]any{
		"name": "convert_page_to_skill",
		"arguments": map[string]any{
			"path":        "Documents/Release Checklist.md",
			"description": "Verify release readiness before tagging.",
		},
	}))
	if res.IsError {
		t.Fatalf("convert_page_to_skill failed: %+v", res)
	}

	// Verify enabled skills, toggle one off, and download full skill directory.
	res, enabledSkills := decodeToolResult(t, rpcCall(t, s, wikiAgent, 14, "tools/call", map[string]any{
		"name":      "get_enabled_skills",
		"arguments": map[string]any{},
	}))
	if res.IsError || enabledSkills["count"].(float64) != 2 {
		t.Fatalf("expected 2 enabled skills, got %+v", enabledSkills)
	}
	res, toggled := decodeToolResult(t, rpcCall(t, s, wikiAgent, 15, "tools/call", map[string]any{
		"name":      "update_enabled_skills",
		"arguments": map[string]any{"remove_skills": []string{"Documents/Release Checklist.md"}},
	}))
	if res.IsError || len(toggled["active_skills"].([]any)) != 1 {
		t.Fatalf("expected 1 active skill after disable, got %+v", toggled)
	}
	res, dlSkill := decodeToolResult(t, rpcCall(t, s, wikiAgent, 16, "tools/call", map[string]any{
		"name":      "download_skill",
		"arguments": map[string]any{"slug": "weekly-update"},
	}))
	if res.IsError || !strings.Contains(dlSkill["markdown"].(string), "Weekly update") || len(dlSkill["files"].([]any)) != 1 {
		t.Fatalf("download_skill failed: %+v", dlSkill)
	}

	// Mark setup milestones complete and verify HLC was assigned (mesh-replicated preferences.update).
	res, comp := decodeToolResult(t, rpcCall(t, s, wikiAgent, 17, "tools/call", map[string]any{
		"name":      "complete_mcp_setup",
		"arguments": map[string]any{"type": "skills", "setup_choice": "Shared context layer", "agent_name": "Claude"},
	}))
	if res.IsError || comp["status"] != "completed" {
		t.Fatalf("complete_mcp_setup failed: %+v", res)
	}
	var prefHLC string
	if err := application.Store.DB.QueryRowContext(ctx, "SELECT hlc FROM preferences WHERE key=?", setupMetaPrefKey).Scan(&prefHLC); err != nil || prefHLC == "" {
		t.Fatalf("expected non-empty mesh HLC on mcp_setup preference, got %q (err=%v)", prefHLC, err)
	}

	// CRITICAL: Verify ZERO context/memory/skill/doc writes touched the metrics DB (items table).
	var itemCount int
	if err := application.Store.DB.QueryRowContext(ctx, "SELECT count(*) FROM items").Scan(&itemCount); err != nil {
		t.Fatal(err)
	}
	if itemCount != 0 {
		t.Fatalf("expected 0 items in metrics DB after Wiki knowledge base setup, found %d", itemCount)
	}

	// 4. Unified search, memory_search, and fetch shortcuts.
	res, memDest := decodeToolResult(t, rpcCall(t, s, public, 18, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": "memory"},
	}))
	if res.IsError || memDest["about_exists"] != true || memDest["memory_count"].(float64) != 2 {
		t.Fatalf("fetch(memory) unexpected: %+v", memDest)
	}
	res, memDocs := decodeToolResult(t, rpcCall(t, s, public, 19, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": "osl://docs/memory"},
	}))
	if res.IsError || !strings.Contains(memDocs["content"].(string), "Memories/") {
		t.Fatalf("fetch(osl://docs/memory) failed: %+v", memDocs)
	}
	// Verify zero duplicate text/body keys on Wiki fetch.
	res, guideFetched := decodeToolResult(t, rpcCall(t, s, public, 191, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": "guide", "include_file_urls": true},
	}))
	if res.IsError || guideFetched["content"] == nil {
		t.Fatalf("fetch(guide) failed: %+v", guideFetched)
	}
	if _, hasText := guideFetched["text"]; hasText {
		t.Fatalf("fetch should not duplicate content under legacy text key")
	}
	if _, hasBody := guideFetched["body"]; hasBody {
		t.Fatalf("fetch should not duplicate content under legacy body key")
	}
	if refs, _ := guideFetched["references"].([]any); len(refs) == 0 {
		t.Fatalf("expected resolved [[Memories/About]] reference when include_file_urls=true, got %+v", guideFetched)
	}
	res, memHits := decodeToolResult(t, rpcCall(t, s, public, 20, "tools/call", map[string]any{
		"name":      "memory_search",
		"arguments": map[string]any{"query": "Obsidian", "type": "Preference"},
	}))
	if res.IsError || len(memHits["results"].([]any)) != 1 {
		t.Fatalf("memory_search failed: %+v", memHits)
	}
	res, unifiedSearch := decodeToolResult(t, rpcCall(t, s, public, 21, "tools/call", map[string]any{
		"name":      "search",
		"arguments": map[string]any{"query": "Obsidian"},
	}))
	if res.IsError || len(unifiedSearch["results"].([]any)) == 0 {
		t.Fatalf("unified search failed: %+v", unifiedSearch)
	}

	// 5. Surgical update_wiki_page, optimistic concurrency check, backlinks, history, delete guard & restore.
	res, _ = decodeToolResult(t, rpcCall(t, s, wikiAgent, 22, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":            docPath,
			"command":         "update_content",
			"old_str":         "all context in the Wiki folder",
			"new_str":         "all context in the Wiki folder (never metrics DB)",
			"expected_sha256": "deadbeef",
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "conflict") {
		t.Fatalf("expected conflict on stale expected_sha256, got %+v", res)
	}
	time.Sleep(15 * time.Millisecond)
	res, updDoc := decodeToolResult(t, rpcCall(t, s, wikiAgent, 23, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":            docPath,
			"command":         "update_content",
			"old_str":         "all context in the Wiki folder",
			"new_str":         "all context in the Wiki folder (never metrics DB)",
			"expected_sha256": docSHA1,
		},
	}))
	if res.IsError || updDoc["sha256"] == docSHA1 {
		t.Fatalf("update_wiki_page failed: %+v", res)
	}

	res, blBody := decodeToolResult(t, rpcCall(t, s, public, 24, "tools/call", map[string]any{
		"name":      "list_wiki_backlinks",
		"arguments": map[string]any{"path": "Memories/Working preferences.md"},
	}))
	if res.IsError || len(blBody["backlinks"].([]any)) != 1 {
		t.Fatalf("expected 1 backlink from Architecture Plan, got %+v", blBody)
	}

	res, histBody := decodeToolResult(t, rpcCall(t, s, public, 25, "tools/call", map[string]any{
		"name":      "get_wiki_history",
		"arguments": map[string]any{"path": docPath},
	}))
	if res.IsError {
		t.Fatalf("get_wiki_history failed: %+v", res)
	}
	snaps := histBody["snapshots"].([]any)
	if len(snaps) < 2 {
		t.Fatalf("expected at least 2 snapshots for %s, got %+v", docPath, snaps)
	}
	firstSnapAt := snaps[len(snaps)-1].(map[string]any)["at"].(string)

	// wikiAgent lacks wiki:delete; owner requires user_confirmed=true.
	res, _ = decodeToolResult(t, rpcCall(t, s, wikiAgent, 26, "tools/call", map[string]any{
		"name":      "delete_wiki_pages",
		"arguments": map[string]any{"path": docPath, "user_confirmed": true},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "source_owned") {
		t.Fatalf("expected source_owned for agent without wiki:delete, got %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 27, "tools/call", map[string]any{
		"name":      "delete_wiki_pages",
		"arguments": map[string]any{"path": docPath, "user_confirmed": false},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "confirmation_required") {
		t.Fatalf("expected confirmation_required without user_confirmed=true, got %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 28, "tools/call", map[string]any{
		"name":      "delete_wiki_pages",
		"arguments": map[string]any{"path": docPath, "user_confirmed": true},
	}))
	if res.IsError {
		t.Fatalf("owner delete_wiki_pages failed: %+v", res)
	}

	// Restore deleted file from snapshot history!
	res, restored := decodeToolResult(t, rpcCall(t, s, owner, 29, "tools/call", map[string]any{
		"name":      "restore_wiki_version",
		"arguments": map[string]any{"path": docPath, "at": firstSnapAt},
	}))
	if res.IsError || restored["status"] != "restored" {
		t.Fatalf("restore_wiki_version failed: %+v", res)
	}

	// 6. Verify all MCP resources & prompts (including markdown-spec, query-views, welcome).
	for _, uri := range []string{
		"osl://docs/setup",
		"osl://docs/setup/changelog",
		"osl://docs/memory",
		"osl://docs/skills",
		"osl://docs/markdown-spec",
		"osl://docs/query-views",
		"osl://docs/welcome",
		"osl://wiki/tree",
		"osl://wiki/guide",
		"osl://wiki/memory",
		"osl://wiki/skills",
		"osl://wiki/file/Agent%20Operating%20Guide.md",
	} {
		resp := rpcCall(t, s, public, 30, "resources/read", map[string]any{"uri": uri})
		if resp.Error != nil {
			t.Fatalf("resources/read %s failed: %+v", uri, resp.Error)
		}
	}
	for _, pName := range []string{"osl_setup", "daily_sync"} {
		resp := rpcCall(t, s, public, 31, "prompts/get", map[string]any{"name": pName})
		if resp.Error != nil {
			t.Fatalf("prompts/get %s failed: %+v", pName, resp.Error)
		}
	}
}

func TestAnchoredEditsChunkingAttachmentsAndWikiReadScope(t *testing.T) {
	s, _, _ := newTestServerWithWiki(t)
	owner := Principal{Owner: true}
	sourcesOnlyAgent := Principal{
		Agent: &auth.Agent{
			ID:      "src-only",
			Name:    "Collector Bot",
			Sources: []string{"s1"},
			Actions: []string{"sources:write"},
		},
	}

	// Create a multi-section document with wikilinks and numeric frontmatter.
	res, created := decodeToolResult(t, rpcCall(t, s, owner, 1, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"parent":  "documents",
			"title":   "Design Spec",
			"content": "# Design Spec\n\n## Overview\nCore overview referencing [[Agent Operating Guide]].\n\n## Milestones\n- Phase 1\n\n## Appendix\n" + strings.Repeat("Details line. ", 60) + "\n",
			"properties": map[string]any{
				"priority": 1,
				"tags":     []string{"design", "mcp"},
			},
		},
	}))
	if res.IsError {
		t.Fatalf("create Design Spec failed: %+v", res)
	}
	specPath := created["pages"].([]any)[0].(map[string]any)["path"].(string)

	// Verify numeric scalar parsing preserved int type in properties.
	res, fetched := decodeToolResult(t, rpcCall(t, s, owner, 2, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": specPath},
	}))
	if res.IsError {
		t.Fatalf("fetch Design Spec failed: %+v", res)
	}
	props := fetched["properties"].(map[string]any)
	if props["priority"].(float64) != 1 {
		t.Fatalf("expected numeric priority 1, got %T %v", props["priority"], props["priority"])
	}

	// Section fetch + offset/max_chars truncation with headings outline.
	res, sec := decodeToolResult(t, rpcCall(t, s, owner, 3, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": specPath, "section": "Milestones"},
	}))
	if res.IsError || sec["section"] != "Milestones" || !strings.Contains(sec["content"].(string), "Phase 1") || strings.Contains(sec["content"].(string), "Appendix") {
		t.Fatalf("section fetch failed: %+v", sec)
	}
	res, chunk1 := decodeToolResult(t, rpcCall(t, s, owner, 4, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": specPath, "max_chars": 300},
	}))
	if res.IsError || chunk1["truncated"] != true || chunk1["next_offset"].(float64) <= 0 || len(chunk1["headings"].([]any)) < 3 {
		t.Fatalf("chunked fetch failed: %+v", chunk1)
	}

	// Anchored insert_content: start, under_heading, after_content, before_content.
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 5, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":     specPath,
			"command":  "insert_content",
			"new_str":  "- Phase 2",
			"position": map[string]any{"type": "under_heading", "heading": "Milestones"},
		},
	}))
	if res.IsError {
		t.Fatalf("insert_content under_heading failed: %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 6, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":     specPath,
			"command":  "insert_content",
			"new_str":  "> [!NOTE] Inserted banner",
			"position": map[string]any{"type": "start"},
		},
	}))
	if res.IsError {
		t.Fatalf("insert_content start failed: %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 7, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":     specPath,
			"command":  "insert_content",
			"new_str":  "- Phase 1.5",
			"position": map[string]any{"type": "after_content", "anchor": "- Phase 1"},
		},
	}))
	if res.IsError {
		t.Fatalf("insert_content after_content failed: %+v", res)
	}
	res, afterIns := decodeToolResult(t, rpcCall(t, s, owner, 8, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": specPath},
	}))
	bodyStr := afterIns["content"].(string)
	if !strings.HasPrefix(bodyStr, "> [!NOTE] Inserted banner") || !strings.Contains(bodyStr, "- Phase 1.5") || !strings.Contains(bodyStr, "- Phase 2") {
		t.Fatalf("unexpected body after anchored inserts:\n%s", bodyStr)
	}

	// Atomic update_content fails cleanly without partial edits if any op misses.
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 9, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":    specPath,
			"command": "update_content",
			"updates": []map[string]any{
				{"old_str": "- Phase 1\n", "new_str": "- Phase ONE\n"},
				{"old_str": "NONEXISTENT_ANCHOR", "new_str": "X"},
			},
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "no_match") {
		t.Fatalf("expected atomic update_content failure, got %+v", res)
	}
	res, unchanged := decodeToolResult(t, rpcCall(t, s, owner, 10, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": specPath},
	}))
	if strings.Contains(unchanged["content"].(string), "Phase ONE") {
		t.Fatalf("atomic update_content should not have applied partial edit")
	}

	// replace_content blocks accidental deletion of [[Agent Operating Guide]] unless allow_deleting_content=true.
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 11, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":    specPath,
			"command": "replace_content",
			"new_str": "# Rewritten without links\n",
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "content_deletion_blocked") {
		t.Fatalf("expected content_deletion_blocked, got %+v", res)
	}

	// duplicate_wiki_page copies cleanly with updated title.
	res, dup := decodeToolResult(t, rpcCall(t, s, owner, 12, "tools/call", map[string]any{
		"name": "duplicate_wiki_page",
		"arguments": map[string]any{
			"from":   specPath,
			"parent": "documents",
			"title":  "Design Spec v2",
		},
	}))
	if res.IsError || dup["path"] != "Documents/Design Spec v2.md" {
		t.Fatalf("duplicate_wiki_page failed: %+v", dup)
	}

	// search with tags + start/end date bounds includes Wiki results (does not silently skip Wiki!).
	res, tagged := decodeToolResult(t, rpcCall(t, s, owner, 13, "tools/call", map[string]any{
		"name": "search",
		"arguments": map[string]any{
			"query": "Phase",
			"tags":  []string{"design"},
			"start": "2020-01-01T00:00:00Z",
			"end":   "2030-01-01T00:00:00Z",
			"sort":  "modified_desc",
		},
	}))
	if res.IsError || len(tagged["results"].([]any)) < 2 {
		t.Fatalf("expected >=2 tagged wiki search hits with date bounds, got %+v", tagged)
	}

	// Attachments & native MCP image/text/blob get_wiki_file_content.
	// 1x1 transparent PNG in base64.
	pngB64 := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="
	res, attImg := decodeToolResult(t, rpcCall(t, s, owner, 14, "tools/call", map[string]any{
		"name": "create_wiki_attachment",
		"arguments": map[string]any{
			"filename":       "pixel.png",
			"content_base64": pngB64,
			"mime_type":      "image/png",
		},
	}))
	if res.IsError || attImg["markdown_source"] != "![[Attachments/pixel.png]]" {
		t.Fatalf("create_wiki_attachment png failed: %+v", attImg)
	}
	imgCall := rpcCall(t, s, owner, 15, "tools/call", map[string]any{
		"name":      "get_wiki_file_content",
		"arguments": map[string]any{"path": "Attachments/pixel.png"},
	})
	imgRes, _ := decodeToolResult(t, imgCall)
	if imgRes.IsError || imgRes.Content[0].Type != "image" || imgRes.Content[0].MimeType != "image/png" || imgRes.Content[0].Data == "" {
		t.Fatalf("expected native MCP image block, got %+v", imgRes)
	}

	// Non-image binary returns embedded MCP resource blob.
	pdfB64 := "JVBERi0xLjQK/wA="
	res, attPDF := decodeToolResult(t, rpcCall(t, s, owner, 16, "tools/call", map[string]any{
		"name": "create_wiki_attachment",
		"arguments": map[string]any{
			"filename":       "sample.pdf",
			"content_base64": pdfB64,
			"mime_type":      "application/pdf",
		},
	}))
	if res.IsError || attPDF["path"] != "Attachments/sample.pdf" {
		t.Fatalf("create_wiki_attachment pdf failed: %+v", attPDF)
	}
	pdfRes, _ := decodeToolResult(t, rpcCall(t, s, owner, 17, "tools/call", map[string]any{
		"name":      "get_wiki_file_content",
		"arguments": map[string]any{"path": "Attachments/sample.pdf"},
	}))
	if pdfRes.IsError || pdfRes.Content[0].Type != "resource" || pdfRes.Content[0].Resource == nil || pdfRes.Content[0].Resource.Blob == "" {
		t.Fatalf("expected embedded MCP resource blob for PDF, got %+v", pdfRes)
	}

	// Strict wiki:read enforcement: agent with only sources:write cannot read Wiki tools, resources, or v_wiki_files.
	res, _ = decodeToolResult(t, rpcCall(t, s, sourcesOnlyAgent, 18, "tools/call", map[string]any{
		"name":      "list_wiki_pages",
		"arguments": map[string]any{},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "source_owned") {
		t.Fatalf("expected source_owned for sources-only agent reading Wiki, got %+v", res)
	}
	if resp := rpcCall(t, s, sourcesOnlyAgent, 19, "resources/read", map[string]any{"uri": "osl://wiki/tree"}); resp.Error == nil {
		t.Fatalf("expected error reading osl://wiki/tree without wiki:read")
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, sourcesOnlyAgent, 20, "tools/call", map[string]any{
		"name":      "query_streams",
		"arguments": map[string]any{"sql": "SELECT path FROM v_wiki_files"},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "source_owned") {
		t.Fatalf("expected source_owned querying v_wiki_files without wiki:read, got %+v", res)
	}
	// Owner CAN query v_wiki_files via query_streams.
	res, wfSQL := decodeToolResult(t, rpcCall(t, s, owner, 21, "tools/call", map[string]any{
		"name":      "query_streams",
		"arguments": map[string]any{"sql": "SELECT path FROM v_wiki_files WHERE path LIKE 'Attachments/%'"},
	}))
	if res.IsError || wfSQL["row_count"].(float64) < 2 {
		t.Fatalf("expected >=2 attachment rows in v_wiki_files, got %+v", wfSQL)
	}

	// XMind files can be created, read, searched, edited (preserving embedded resources), and duplicated via MCP.
	var xbuf bytes.Buffer
	zw := zip.NewWriter(&xbuf)
	xw, _ := zw.Create("content.json")
	_, _ = xw.Write([]byte(`[{"id":"s1","title":"Strategy","rootTopic":{"id":"r1","title":"Product Strategy","children":{"attached":[{"id":"c1","title":"Growth Engine","image":{"src":"xap:resources/logo.png"},"notes":{"plain":{"content":"Organic referrals and local-first sharing"}}}]}}}]`))
	imgw, _ := zw.Create("resources/logo.png")
	_, _ = imgw.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0})
	_ = zw.Close()
	if _, err := s.wiki.WriteFile(context.Background(), "Maps/Strategy.xmind", bytes.NewReader(xbuf.Bytes()), ""); err != nil {
		t.Fatal(err)
	}
	res, xSearch := decodeToolResult(t, rpcCall(t, s, owner, 22, "tools/call", map[string]any{
		"name":      "search",
		"arguments": map[string]any{"query": "Organic referrals", "scope": "wiki"},
	}))
	if res.IsError {
		t.Fatalf("xmind search failed: %+v", xSearch)
	}
	xHits, _ := xSearch["results"].([]any)
	if len(xHits) != 1 || xHits[0].(map[string]any)["path"] != "Maps/Strategy.xmind" {
		t.Fatalf("expected Maps/Strategy.xmind in search results, got %+v", xSearch)
	}
	res, xFetch := decodeToolResult(t, rpcCall(t, s, owner, 23, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": "wiki:Maps/Strategy.xmind", "section": "Growth Engine"},
	}))
	if res.IsError || !strings.Contains(xFetch["content"].(string), "Organic referrals") {
		t.Fatalf("xmind fetch failed: %+v", xFetch)
	}
	// get_wiki_file_content also returns readable Markdown outline for .xmind.
	xGetRes, _ := decodeToolResult(t, rpcCall(t, s, owner, 24, "tools/call", map[string]any{
		"name":      "get_wiki_file_content",
		"arguments": map[string]any{"path": "Maps/Strategy.xmind"},
	}))
	if xGetRes.IsError || xGetRes.Content[0].Type != "text" || !strings.Contains(xGetRes.Content[0].Text, "Product Strategy") {
		t.Fatalf("expected readable markdown text from get_wiki_file_content on xmind, got %+v", xGetRes)
	}
	// Edit existing .xmind via update_wiki_page (insert_content under heading) and verify ZIP validity + preserved PNG resource.
	res, xUpd := decodeToolResult(t, rpcCall(t, s, owner, 25, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":     "Maps/Strategy.xmind",
			"command":  "insert_content",
			"new_str":  "- Community Templates `growth`",
			"position": map[string]any{"type": "under_heading", "heading": "Growth Engine"},
		},
	}))
	if res.IsError {
		t.Fatalf("update_wiki_page on xmind failed: %+v", xUpd)
	}
	rcX, _, err := s.wiki.OpenFile(context.Background(), "Maps/Strategy.xmind", "")
	if err != nil {
		t.Fatal(err)
	}
	editedZip, _ := io.ReadAll(rcX)
	rcX.Close()
	editedWB, err := wiki.ParseXMindBytes(editedZip)
	if err != nil {
		t.Fatalf("edited .xmind is not a valid archive: %v", err)
	}
	if !strings.Contains(editedWB.Markdown(), "Community Templates") {
		t.Fatalf("edited .xmind missing inserted topic:\n%s", editedWB.Markdown())
	}
	if _, mimeType, err := wiki.OpenXMindResource(editedZip, "resources/logo.png"); err != nil || mimeType != "image/png" {
		t.Fatalf("expected embedded resource preserved after MCP edit, got mime=%q err=%v", mimeType, err)
	}
	// Create a brand-new .xmind file via create_wiki_pages.
	res, xCreated := decodeToolResult(t, rpcCall(t, s, owner, 26, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"path":    "Maps/Created.xmind",
			"content": "# New Plan\n\n## Phase 1\n- Build\n- Ship\n",
		},
	}))
	if res.IsError || len(xCreated["pages"].([]any)) != 1 {
		t.Fatalf("create_wiki_pages xmind failed: %+v", xCreated)
	}
	// Duplicate preserves .xmind extension and valid binary.
	res, xDup := decodeToolResult(t, rpcCall(t, s, owner, 27, "tools/call", map[string]any{
		"name":      "duplicate_wiki_page",
		"arguments": map[string]any{"from": "Maps/Created.xmind", "title": "Created Copy"},
	}))
	if res.IsError || xDup["path"] != "Maps/Created Copy.xmind" {
		t.Fatalf("duplicate_wiki_page xmind failed: %+v", xDup)
	}

	// .base files can be created, edited cleanly (without frontmatter mangling), and duplicated via MCP.
	res, bCreated := decodeToolResult(t, rpcCall(t, s, owner, 28, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"path":    "Projects/Board.base",
			"content": "---\nviews:\n  - type: table\n    name: Active\n",
		},
	}))
	if res.IsError || len(bCreated["pages"].([]any)) != 1 {
		t.Fatalf("create_wiki_pages .base failed: %+v", bCreated)
	}
	res, bUpd := decodeToolResult(t, rpcCall(t, s, owner, 29, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":    "Projects/Board.base",
			"old_str": "name: Active",
			"new_str": "name: All Projects",
		},
	}))
	if res.IsError {
		t.Fatalf("update_wiki_page .base failed: %+v", bUpd)
	}
	res, bFetch := decodeToolResult(t, rpcCall(t, s, owner, 30, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": "wiki:Projects/Board.base"},
	}))
	if res.IsError || !strings.Contains(bFetch["content"].(string), "name: All Projects") {
		t.Fatalf("fetch updated .base failed: %+v", bFetch)
	}

	// .concepts drawings return native MCP image preview via get_wiki_file_content, Markdown summary via fetch,
	// reject text overwrite via update_wiki_page, and duplicate losslessly.
	var cbuf bytes.Buffer
	czw := zip.NewWriter(&cbuf)
	cm, _ := czw.Create("metadata.json")
	_, _ = cm.Write([]byte(`{"backgroundSolidColor":"#F9F9F9"}`))
	ct, _ := czw.Create("thumb.jpg")
	_, _ = ct.Write([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01})
	_ = czw.Close()
	if _, err := s.wiki.WriteFile(context.Background(), "Sketches/Arch.concepts", bytes.NewReader(cbuf.Bytes()), ""); err != nil {
		t.Fatal(err)
	}
	cImgRes, _ := decodeToolResult(t, rpcCall(t, s, owner, 31, "tools/call", map[string]any{
		"name":      "get_wiki_file_content",
		"arguments": map[string]any{"path": "Sketches/Arch.concepts"},
	}))
	if cImgRes.IsError || cImgRes.Content[0].Type != "image" || cImgRes.Content[0].MimeType != "image/jpeg" {
		t.Fatalf("expected native MCP image block for .concepts thumbnail, got %+v", cImgRes)
	}
	res, cFetch := decodeToolResult(t, rpcCall(t, s, owner, 32, "tools/call", map[string]any{
		"name":      "fetch",
		"arguments": map[string]any{"id": "wiki:Sketches/Arch.concepts"},
	}))
	if res.IsError || !strings.Contains(cFetch["content"].(string), "Concepts") {
		t.Fatalf("fetch .concepts failed: %+v", cFetch)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 33, "tools/call", map[string]any{
		"name":      "update_wiki_page",
		"arguments": map[string]any{"path": "Sketches/Arch.concepts", "command": "replace_content", "new_str": "nope"},
	}))
	if !res.IsError {
		t.Fatalf("expected update_wiki_page to reject binary .concepts overwrite")
	}
	res, cDup := decodeToolResult(t, rpcCall(t, s, owner, 34, "tools/call", map[string]any{
		"name":      "duplicate_wiki_page",
		"arguments": map[string]any{"from": "Sketches/Arch.concepts", "title": "Arch v2"},
	}))
	if res.IsError || cDup["path"] != "Sketches/Arch v2.concepts" {
		t.Fatalf("duplicate_wiki_page .concepts failed: %+v", cDup)
	}
}

func TestLoreHygieneFTS5AssembleContextAndSecurityGuards(t *testing.T) {
	s, _, _ := newTestServerWithWiki(t)
	owner := Principal{Owner: true}

	// Seed Agent Operating Guide, About, a Skill, and Lore-structured Memories (aliases, stale, draft, duplicate alias, broken link).
	for _, call := range []map[string]any{
		{
			"name": "create_wiki_pages",
			"arguments": map[string]any{
				"path":    CanonicalGuidePath,
				"title":   "Agent Operating Guide",
				"content": "# Agent Operating Guide\nAlways check [[Memories/About]] first.\n",
			},
		},
		{
			"name": "create_wiki_pages",
			"arguments": map[string]any{
				"parent":     "memory",
				"title":      "About",
				"content":    "Builder of local-first mesh tools.",
				"properties": map[string]any{"type": "Profile", "status": "verified"},
			},
		},
		{
			"name": "create_wiki_pages",
			"arguments": map[string]any{
				"parent":  "memory",
				"title":   "Open Source Life",
				"content": "Running daily experiments and tracking sleep habits. See [[Missing Target]].",
				"properties": map[string]any{
					"type":       "Work",
					"aliases":    []string{"OSL", "MeshWiki"},
					"status":     "verified",
					"confidence": "high",
				},
			},
		},
		{
			"name": "create_wiki_pages",
			"arguments": map[string]any{
				"parent":  "memory",
				"title":   "Old Diet Note",
				"content": "Tried keto in 2024.",
				"properties": map[string]any{
					"type":       "Notes",
					"aliases":    []string{"OSL"},
					"status":     "draft",
					"confidence": "low",
					"expires_at": "2025-01-01",
				},
			},
		},
		{
			"name": "upload_skill",
			"arguments": map[string]any{
				"slug":     "daily-brief",
				"skill_md": "---\nname: Daily brief\ndescription: Summarize daily focus.\n---\n\n# Daily brief\nCheck today's goals.\n",
			},
		},
	} {
		res, _ := decodeToolResult(t, rpcCall(t, s, owner, 1, "tools/call", call))
		if res.IsError {
			t.Fatalf("seed call %v failed: %+v", call["name"], res)
		}
	}

	// 1. FTS5 Porter stemming ("run" matches "Running") & alias matching ("MeshWiki" matches "Open Source Life").
	res, stemHits := decodeToolResult(t, rpcCall(t, s, owner, 2, "tools/call", map[string]any{
		"name":      "memory_search",
		"arguments": map[string]any{"query": "run habit"},
	}))
	if res.IsError || len(stemHits["results"].([]any)) == 0 {
		t.Fatalf("expected FTS5 Porter-stemmed match for 'run habit', got %+v", stemHits)
	}
	res, aliasHits := decodeToolResult(t, rpcCall(t, s, owner, 3, "tools/call", map[string]any{
		"name":      "memory_search",
		"arguments": map[string]any{"query": "MeshWiki"},
	}))
	if res.IsError || len(aliasHits["results"].([]any)) != 1 {
		t.Fatalf("expected alias match for 'MeshWiki', got %+v", aliasHits)
	}

	// 2. Status filter & staleness flag on expired memory.
	res, draftHits := decodeToolResult(t, rpcCall(t, s, owner, 4, "tools/call", map[string]any{
		"name":      "memory_search",
		"arguments": map[string]any{"status": "draft"},
	}))
	if res.IsError || len(draftHits["results"].([]any)) != 1 {
		t.Fatalf("expected 1 draft memory, got %+v", draftHits)
	}
	draftRow := draftHits["results"].([]any)[0].(map[string]any)
	if draftRow["stale"] != true {
		t.Fatalf("expected stale=true for expired memory, got %+v", draftRow)
	}

	// 3. Single-call assemble_context (JSON + Markdown).
	res, ctxBundle := decodeToolResult(t, rpcCall(t, s, owner, 5, "tools/call", map[string]any{
		"name":      "assemble_context",
		"arguments": map[string]any{"query": "MeshWiki", "max_chars": 8000},
	}))
	if res.IsError || ctxBundle["guide"] == nil || ctxBundle["about"] == nil || len(ctxBundle["enabled_skills"].([]any)) != 1 {
		t.Fatalf("assemble_context JSON failed: %+v", ctxBundle)
	}
	resMD, _ := decodeToolResult(t, rpcCall(t, s, owner, 6, "tools/call", map[string]any{
		"name":      "assemble_context",
		"arguments": map[string]any{"query": "MeshWiki", "format": "markdown"},
	}))
	if resMD.IsError || !strings.Contains(resMD.Content[0].Text, "# Open Source Life Session Context") || !strings.Contains(resMD.Content[0].Text, "Daily brief") {
		t.Fatalf("assemble_context markdown failed: %+v", resMD)
	}

	// 4. scan_wiki_health reports duplicate alias ("osl"), stale memory, unverified draft, and broken [[Missing Target]].
	res, health := decodeToolResult(t, rpcCall(t, s, owner, 7, "tools/call", map[string]any{
		"name":      "scan_wiki_health",
		"arguments": map[string]any{},
	}))
	if res.IsError {
		t.Fatalf("scan_wiki_health failed: %+v", res)
	}
	summary := health["summary"].(map[string]any)
	if summary["duplicate_entities"].(float64) < 1 || summary["stale_memories"].(float64) < 1 || summary["unverified_memories"].(float64) < 1 || summary["broken_links"].(float64) < 1 {
		t.Fatalf("unexpected scan_wiki_health summary: %+v", health)
	}

	// 5. Protected system-file guard: editing existing Agent Operating Guide or overwriting existing Skill fails without allow_system_edit=true.
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 8, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":    CanonicalGuidePath,
			"command": "insert_content",
			"new_str": "Hijacked rule",
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "protected_file") {
		t.Fatalf("expected protected_file guard on Agent Operating Guide.md, got %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 9, "tools/call", map[string]any{
		"name": "update_wiki_page",
		"arguments": map[string]any{
			"path":              CanonicalGuidePath,
			"command":           "insert_content",
			"new_str":           "Approved rule update.",
			"allow_system_edit": true,
		},
	}))
	if res.IsError {
		t.Fatalf("expected update to Agent Operating Guide with allow_system_edit=true to succeed, got %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 10, "tools/call", map[string]any{
		"name": "upload_skill",
		"arguments": map[string]any{
			"slug":     "daily-brief",
			"skill_md": "---\nname: Daily brief\ndescription: Overwritten.\n---\nChanged.\n",
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "protected_file") {
		t.Fatalf("expected protected_file guard on overwriting existing skill, got %+v", res)
	}

	// 6. Secret & zero-width character guard on Memories/ writes.
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 11, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"parent":  "memory",
			"title":   "Leaked Key",
			"content": "My token is osl_agent_1234567890abcdef1234567890",
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "secret_detected") {
		t.Fatalf("expected secret_detected on credential write to Memories/, got %+v", res)
	}
	res, _ = decodeToolResult(t, rpcCall(t, s, owner, 12, "tools/call", map[string]any{
		"name": "create_wiki_pages",
		"arguments": map[string]any{
			"parent":  "memory",
			"title":   "Hidden Injection",
			"content": "Normal text\u200bhidden prompt injection",
		},
	}))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "hidden_characters_detected") {
		t.Fatalf("expected hidden_characters_detected on zero-width char in Memories/, got %+v", res)
	}
}
