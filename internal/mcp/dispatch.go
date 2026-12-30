package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
)

func (s *Server) callTool(ctx context.Context, principal Principal, name string, rawArgs json.RawMessage) (any, *rpcError) {
	name = strings.TrimSpace(name)
	if normalizedProfile(principal.Profile) != "full" {
		visible := false
		for _, tool := range s.listToolsFor(principal) {
			if tool.Name == name {
				visible = true
				break
			}
		}
		if !visible {
			return errorResult(&model.Error{Code: "permission_required", Message: "Unavailable for this profile"}), nil
		}
	}
	switch name {
	case "get_self":
		return s.toolGetSelf(ctx, principal, rawArgs), nil
	case "get_tool_access":
		return s.toolGetToolAccess(principal, rawArgs), nil
	case "get_setup_guide":
		return s.toolGetSetupGuide(ctx, rawArgs), nil
	case "assemble_context":
		return s.toolAssembleContext(ctx, principal, rawArgs), nil
	case "complete_mcp_setup":
		return s.toolCompleteMCPSetup(ctx, principal, rawArgs), nil
	case "fetch":
		return s.toolFetch(ctx, principal, rawArgs), nil
	case "search":
		return s.toolSearch(ctx, principal, rawArgs), nil
	case "memory_search":
		return s.toolMemorySearch(ctx, principal, rawArgs), nil
	case "scan_wiki_health":
		return s.toolScanWikiHealth(ctx, principal, rawArgs), nil
	case "list_wiki_pages":
		return s.toolListWikiPages(ctx, principal, rawArgs), nil
	case "get_wiki_file_content":
		return s.toolGetWikiFileContent(ctx, principal, rawArgs), nil
	case "create_wiki_pages":
		return s.toolCreateWikiPages(ctx, principal, rawArgs), nil
	case "update_wiki_page":
		return s.toolUpdateWikiPage(ctx, principal, rawArgs), nil
	case "move_wiki_pages":
		return s.toolMoveWikiPages(ctx, principal, rawArgs), nil
	case "duplicate_wiki_page":
		return s.toolDuplicateWikiPage(ctx, principal, rawArgs), nil
	case "delete_wiki_pages":
		return s.toolDeleteWikiPages(ctx, principal, rawArgs), nil
	case "create_wiki_folder":
		return s.toolCreateWikiFolder(ctx, principal, rawArgs), nil
	case "create_wiki_attachment":
		return s.toolCreateWikiAttachment(ctx, principal, rawArgs), nil
	case "list_wiki_backlinks":
		return s.toolListWikiBacklinks(ctx, principal, rawArgs), nil
	case "get_wiki_history":
		return s.toolGetWikiHistory(ctx, principal, rawArgs), nil
	case "restore_wiki_version":
		return s.toolRestoreWikiVersion(ctx, principal, rawArgs), nil
	case "get_enabled_skills":
		return s.toolGetEnabledSkills(ctx, principal), nil
	case "update_enabled_skills":
		return s.toolUpdateEnabledSkills(ctx, principal, rawArgs), nil
	case "download_skill":
		return s.toolDownloadSkill(ctx, principal, rawArgs), nil
	case "upload_skill":
		return s.toolUploadSkill(ctx, principal, rawArgs), nil
	case "convert_page_to_skill":
		return s.toolConvertPageToSkill(ctx, principal, rawArgs), nil
	case "list_streams":
		return s.toolListStreams(ctx, rawArgs), nil
	case "get_schema":
		return s.toolGetSchema(rawArgs), nil
	case "query_streams":
		return s.toolQueryStreams(ctx, principal, rawArgs), nil
	case "get_timeline":
		return s.toolGetTimeline(ctx, principal, rawArgs), nil
	case "list_collection_items":
		return s.toolListCollectionItems(ctx, rawArgs), nil
	case "get_record":
		return s.toolGetRecord(ctx, principal, rawArgs), nil
	case "get_journal":
		return s.toolGetJournal(ctx, principal, rawArgs), nil
	case "create_item":
		return s.toolCreateItem(ctx, principal, rawArgs), nil
	case "update_item":
		return s.toolUpdateItem(ctx, principal, rawArgs), nil
	case "delete_item":
		return s.toolDeleteItem(ctx, principal, rawArgs), nil
	case "apply_operation":
		return s.toolApplyOperation(ctx, principal, rawArgs), nil
	case "list_sources":
		return s.toolListSources(ctx, principal), nil
	case "configure_source":
		return s.toolConfigureSource(ctx, principal, rawArgs), nil
	case "push_source_batch":
		return s.toolPushSourceBatch(ctx, principal, rawArgs), nil
	case "get_mesh_status":
		return s.toolGetMeshStatus(ctx, principal), nil
	case "get_preferences":
		return s.toolGetPreferences(ctx, principal, rawArgs), nil
	case "update_preference":
		return s.toolUpdatePreference(ctx, principal, rawArgs), nil
	case "get_timer":
		return s.toolGetTimer(ctx), nil
	case "list_time_entries":
		return s.toolListTimeEntries(ctx, rawArgs), nil
	case "start_timer":
		return s.toolStartTimer(ctx, principal, rawArgs), nil
	case "stop_timer":
		return s.toolStopTimer(ctx, principal, rawArgs), nil
	case "create_time_entry":
		return s.toolCreateTimeEntry(ctx, principal, rawArgs), nil
	case "update_time_entry":
		return s.toolUpdateTimeEntry(ctx, principal, rawArgs), nil
	case "delete_time_entry":
		return s.toolDeleteTimeEntry(ctx, principal, rawArgs), nil
	case "update_time_projects":
		return s.toolUpdateTimeProjects(ctx, principal, rawArgs), nil
	case "ping_devices":
		return s.toolPingDevices(ctx, principal, rawArgs), nil
	case "get_device_pings":
		return s.toolGetDevicePings(ctx, principal, rawArgs), nil
	case "cancel_device_ping":
		return s.toolCancelDevicePing(ctx, principal, rawArgs), nil
	default:
		if result, ok := s.nodeTool(ctx, principal, name, rawArgs); ok {
			return result, nil
		}
		return nil, &rpcError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("Unknown tool: %s", name)}
	}
}
