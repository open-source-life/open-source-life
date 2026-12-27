package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/journal"
	"github.com/open-source-life/open-source-life/internal/model"
)

func (s *Server) toolListStreams(ctx context.Context, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		Origin string `json:"origin"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	reg, err := s.app.Registry(ctx)
	if err != nil {
		return errorResult(err)
	}
	streams := reg.Streams
	if in.Origin != "" {
		filtered := make([]model.Definition, 0, len(streams))
		for _, d := range streams {
			if d.Origin == in.Origin {
				filtered = append(filtered, d)
			}
		}
		streams = filtered
	}
	coverage := []model.Coverage{}
	minT, maxT, hasBounds := s.app.TimelineBounds(ctx)
	if s.archive != nil {
		coverage = s.archive.Coverage(ctx)
		if aMin, aMax, ok := s.archive.TimelineBounds(ctx); ok {
			if !hasBounds || aMin.Before(minT) {
				minT = aMin
			}
			if !hasBounds || aMax.After(maxT) {
				maxT = aMax
			}
			hasBounds = true
		}
	}
	var bounds *model.TimelineBounds
	if hasBounds {
		bounds = &model.TimelineBounds{
			Start: minT.UTC().Format(time.RFC3339Nano),
			End:   maxT.UTC().Format(time.RFC3339Nano),
		}
	}
	return jsonResult(model.Object{
		"registry_version": reg.RegistryVersion,
		"streams":          streams,
		"coverage":         coverage,
		"timeline_bounds":  bounds,
	})
}

func (s *Server) toolGetSchema(rawArgs json.RawMessage) CallToolResult {
	var in struct {
		Ref string `json:"ref"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	ref := strings.TrimSuffix(strings.TrimSpace(in.Ref), ".json")
	if ref == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "ref is required"})
	}
	raw, err := contracts.Schema(ref)
	if err != nil {
		return errorResult(&model.Error{Code: "not_found", Message: "Schema unavailable: " + in.Ref})
	}
	return textResult(string(raw))
}

func isExternalArchiveRecord(rec model.Record) bool {
	return strings.HasPrefix(rec.ID, "record:") || (rec.ID != "" && !strings.HasPrefix(rec.ID, "item:"))
}

func (s *Server) toolSearch(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		Query        string   `json:"query"`
		Scope        string   `json:"scope"`
		Folder       string   `json:"folder"`
		TitleOnly    bool     `json:"title_only"`
		Type         string   `json:"type"`
		Status       string   `json:"status"`
		Tags         []string `json:"tags"`
		Sort         string   `json:"sort"`
		EditedAfter  string   `json:"edited_after"`
		EditedBefore string   `json:"edited_before"`
		Streams      []string `json:"streams"`
		Start        string   `json:"start"`
		End          string   `json:"end"`
		Limit        int      `json:"limit"`
		Cursor       string   `json:"cursor"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	folder := strings.TrimSpace(in.Folder)
	wikiOnly := false
	streamsOnly := len(in.Streams) > 0 || in.Cursor != ""

	switch scope {
	case "wiki":
		wikiOnly = true
	case "memories":
		wikiOnly = true
		if folder == "" {
			folder = CanonicalMemoriesDir
		}
	case "documents":
		wikiOnly = true
		if folder == "" {
			folder = CanonicalDocumentsDir
		}
	case "skills":
		wikiOnly = true
		if folder == "" {
			folder = CanonicalSkillsDir
		}
	case "streams", "dated", "undated":
		streamsOnly = true
	}
	if (folder != "" || in.Type != "" || len(in.Tags) > 0 || in.TitleOnly) && scope == "" && len(in.Streams) == 0 && in.Cursor == "" {
		wikiOnly = true
	}

	var notices []model.Object
	editedAfter := strings.TrimSpace(in.EditedAfter)
	if editedAfter == "" {
		editedAfter = strings.TrimSpace(in.Start)
	}
	editedBefore := strings.TrimSpace(in.EditedBefore)
	if editedBefore == "" {
		editedBefore = strings.TrimSpace(in.End)
	}

	wikiLimit := in.Limit
	if wikiLimit <= 0 {
		wikiLimit = 25
	}

	unifiedResults := make([]model.Object, 0, wikiLimit)
	if !streamsOnly {
		if s.wiki == nil {
			if wikiOnly {
				return errorResult(&model.Error{Code: "unavailable", Message: "Wiki store is unavailable on this node"})
			}
			notices = append(notices, model.Object{"code": "wiki_unavailable", "message": "Wiki store is not mounted; returned structured stream results only."})
		} else if !principal.AllowsWiki("wiki:read") {
			if wikiOnly {
				return errorResult(&model.Error{Code: "source_owned", Message: "Agent does not have 'wiki:read' permission"})
			}
			notices = append(notices, model.Object{"code": "wiki_permission_required", "message": "Skipped Wiki search because caller lacks 'wiki:read' permission."})
		} else {
			hits, err := s.searchWiki(ctx, wikiSearchOptions{
				Query:        in.Query,
				Folder:       folder,
				Type:         in.Type,
				Status:       in.Status,
				Tags:         in.Tags,
				TitleOnly:    in.TitleOnly,
				Sort:         in.Sort,
				EditedAfter:  editedAfter,
				EditedBefore: editedBefore,
				Limit:        wikiLimit,
			})
			if err != nil {
				return errorResult(err)
			}
			for _, h := range hits {
				entry := model.Object{
					"id":          h.ID,
					"kind":        "wiki",
					"path":        h.Path,
					"title":       h.Title,
					"url":         h.URL,
					"snippet":     h.Snippet,
					"modified_at": h.ModifiedAt,
					"trust":       "authored",
				}
				if h.Type != "" {
					entry["type"] = h.Type
				}
				if h.Status != "" {
					entry["status"] = h.Status
				}
				if h.Stale {
					entry["stale"] = true
					entry["stale_reason"] = h.StaleReason
				}
				if len(h.Tags) > 0 {
					entry["tags"] = h.Tags
				}
				if len(h.Aliases) > 0 {
					entry["aliases"] = h.Aliases
				}
				unifiedResults = append(unifiedResults, entry)
			}
		}
	}

	searchMode := "fts"
	if strings.TrimSpace(in.Query) != "" && s.app != nil && s.app.Embeddings != nil && s.app.Embeddings.Enabled(ctx) {
		searchMode = "hybrid"
	}
	if wikiOnly {
		out := model.Object{
			"results":     unifiedResults,
			"search_mode": searchMode,
		}
		if len(notices) > 0 {
			out["notices"] = notices
		}
		return jsonResult(out)
	}

	streamScope := scope
	if streamScope == "streams" {
		streamScope = "all"
	}
	if s.archive != nil && !principal.AllowsArchiveRead() {
		notices = append(notices, model.Object{"code": "archive_permission_required", "message": "External collector archive excluded because caller lacks 'archive:read' permission."})
	}
	res, err := s.unifiedQuery(ctx, principal, app.UnifiedParams{
		Query:   in.Query,
		Streams: in.Streams,
		Start:   in.Start,
		End:     in.End,
		Scope:   streamScope,
		Limit:   in.Limit,
		Cursor:  in.Cursor,
	}, true)
	if err != nil {
		if len(unifiedResults) > 0 {
			notices = append(notices, model.Object{"code": "stream_search_skipped", "message": err.Error()})
			return jsonResult(model.Object{
				"results": unifiedResults,
				"notices": notices,
			})
		}
		return errorResult(err)
	}

	for _, item := range res.Items {
		title, text, ts := recordTitleAndText(item)
		entry := model.Object{
			"id":         item.ID,
			"kind":       "record",
			"stream_id":  item.StreamID,
			"title":      title,
			"url":        s.nodeBaseURL(),
			"snippet":    buildSnippet(text, strings.Fields(strings.ToLower(in.Query)), 200),
			"event_time": ts,
		}
		if isExternalArchiveRecord(item) {
			entry["trust"] = "external_archive"
			entry["untrusted_content"] = true
		} else {
			entry["trust"] = "authored"
		}
		unifiedResults = append(unifiedResults, entry)
	}

	out := model.Object{
		"results":     unifiedResults,
		"search_mode": searchMode,
		"next_cursor": res.NextCursor,
		"generation":  res.Generation,
	}
	if len(notices) > 0 {
		out["notices"] = notices
	}
	return jsonResult(out)
}

func (s *Server) toolGetTimeline(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		Start      string   `json:"start"`
		End        string   `json:"end"`
		Streams    []string `json:"streams"`
		Resolution string   `json:"resolution"`
		Timezone   string   `json:"timezone"`
		Limit      int      `json:"limit"`
		Cursor     string   `json:"cursor"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if in.Start == "" || in.End == "" {
		return errorResult(&model.Error{Code: "invalid_range", Message: "Timeline requires start and end"})
	}
	if in.Limit == 0 {
		in.Limit = 100
	}
	p := app.UnifiedParams{
		Start:    in.Start,
		End:      in.End,
		Streams:  in.Streams,
		Timezone: in.Timezone,
		Limit:    in.Limit,
		Cursor:   in.Cursor,
	}
	q, err := app.ParseArchiveQuery(p)
	if err != nil {
		return errorResult(err)
	}
	arch := s.archiveFor(principal)
	if in.Resolution == "record" {
		slots := []model.Object{}
		if arch != nil {
			slots, err = arch.Slots(ctx, q)
			if err != nil {
				return errorResult(err)
			}
		}
		slots, err = s.app.WithAuthoredSlots(ctx, q, slots)
		if err != nil {
			return errorResult(err)
		}
		coverage := []model.Coverage{}
		if arch != nil {
			coverage = arch.Coverage(ctx)
		}
		return jsonResult(model.Object{
			"items":       []model.Record{},
			"overview":    slots,
			"next_cursor": nil,
			"generation":  s.app.Generation(ctx),
			"coverage":    coverage,
		})
	}
	if in.Resolution != "" && in.Resolution != "records" {
		buckets := []model.Object{}
		if arch != nil {
			buckets, err = arch.Overview(ctx, q, in.Resolution)
			if err != nil {
				return errorResult(err)
			}
		}
		buckets, err = s.app.WithAuthoredOverview(ctx, q, in.Resolution, buckets)
		if err != nil {
			return errorResult(err)
		}
		coverage := []model.Coverage{}
		if arch != nil {
			coverage = arch.Coverage(ctx)
		}
		return jsonResult(model.Object{
			"items":       []model.Record{},
			"aggregates":  buckets,
			"overview":    buckets,
			"next_cursor": nil,
			"generation":  s.app.Generation(ctx),
			"coverage":    coverage,
		})
	}
	res, err := s.unifiedQuery(ctx, principal, p, false)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}

func (s *Server) toolListCollectionItems(ctx context.Context, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		StreamID       string            `json:"stream_id"`
		Query          string            `json:"query"`
		Status         string            `json:"status"`
		Filters        map[string]string `json:"filters"`
		IncludeDeleted bool              `json:"include_deleted"`
		Limit          int               `json:"limit"`
		Cursor         string            `json:"cursor"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if in.StreamID == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "stream_id is required"})
	}
	if in.Limit == 0 {
		in.Limit = 50
	}
	filters := map[string]string{}
	for k, v := range in.Filters {
		filters[k] = v
	}
	if in.Status != "" {
		filters["status"] = in.Status
	}
	res, err := s.app.Items(ctx, app.Query{
		StreamID: in.StreamID,
		Search:   in.Query,
		Filters:  filters,
		Deleted:  in.IncludeDeleted,
		Limit:    in.Limit,
		Cursor:   in.Cursor,
	})
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}

func (s *Server) toolGetRecord(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		ID             string `json:"id"`
		Revision       string `json:"revision"`
		IncludeHistory bool   `json:"include_history"`
		Limit          int    `json:"limit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if strings.TrimSpace(in.ID) == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "id is required"})
	}
	rec, err := s.readRecord(ctx, principal, in.ID, in.Revision)
	if err != nil {
		return errorResult(err)
	}
	out := model.Object{"record": rec}
	if isExternalArchiveRecord(rec) {
		out["trust"] = "external_archive"
		out["untrusted_content"] = true
	} else {
		out["trust"] = "authored"
	}
	if !in.IncludeHistory {
		return jsonResult(out)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	arch := s.archiveFor(principal)
	if arch != nil && strings.HasPrefix(in.ID, "record:") {
		h, hErr := arch.HistoryPage(ctx, in.ID, limit, "")
		if hErr != nil {
			return errorResult(hErr)
		}
		out["history"] = h
	} else {
		h, hErr := s.app.RecordHistory(ctx, rec.ID, app.Query{Limit: limit})
		if hErr != nil {
			return errorResult(hErr)
		}
		out["history"] = h
	}
	return jsonResult(out)
}

func (s *Server) toolGetJournal(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		WeekID         string `json:"week_id"`
		IncludeRecords bool   `json:"include_records"`
		Format         string `json:"format"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	data, records, j, err := s.loadJournal(ctx, principal)
	if err != nil {
		return errorResult(err)
	}
	if in.Format == "llms" {
		return textResult(journal.LlmsTxt(j, records))
	}
	if in.WeekID != "" {
		out, ok := s.buildWeekPayload(ctx, principal, in.WeekID, data, records, j, in.IncludeRecords)
		if !ok {
			return errorResult(&model.Error{Code: "not_found", Message: "Week unavailable: " + in.WeekID})
		}
		return jsonResult(out)
	}

	// Full journal view: include published weeks, computed metric summaries, item metadata (item_id/revision/status),
	// and any draft hypotheses not yet represented in data.Weeks.
	itemMeta := map[string]model.Object{}
	weekSummaries := map[string][]model.Object{}
	if j != nil {
		for _, pw := range j.Weeks {
			weekSummaries[pw.ID] = summarizeParsedMetrics(pw.Metrics)
		}
	}
	var drafts []model.Item
	if list, lerr := s.app.Items(ctx, app.Query{StreamID: "hypotheses", Limit: 500}); lerr == nil {
		for _, item := range list.Items {
			wid, _ := item.Fields["week_id"].(string)
			wid = strings.TrimSpace(wid)
			if wid != "" {
				if _, published := data.Weeks[wid]; published {
					m := model.Object{
						"item_id":    item.ID,
						"revision":   item.Revision,
						"updated_at": item.UpdatedAt,
					}
					for _, k := range []string{"status", "start_date", "end_date"} {
						if v, ok := item.Fields[k].(string); ok && v != "" {
							m[k] = v
						}
					}
					itemMeta[wid] = m
					continue
				}
			}
			drafts = append(drafts, item)
		}
	}
	out := model.Object{
		"site":             data.Site,
		"repository":       data.Repository,
		"author":           data.Author,
		"days":             data.Days,
		"updatedAt":        data.UpdatedAt,
		"timeZone":         data.TimeZone,
		"measures":         data.Measures,
		"weeks":            data.Weeks,
		"item_meta":        itemMeta,
		"metric_summaries": weekSummaries,
	}
	if data.Note != "" {
		out["note"] = data.Note
	}
	if len(drafts) > 0 {
		out["drafts"] = drafts
	}
	if in.IncludeRecords {
		if len(records) > 0 {
			out["records"] = records
		}
		if s.archive != nil && !principal.AllowsArchiveRead() {
			out["notices"] = []model.Object{{
				"code":    "archive_permission_required",
				"message": "External collector archive records excluded because caller lacks 'archive:read' permission.",
			}}
		}
	}
	return jsonResult(out)
}
