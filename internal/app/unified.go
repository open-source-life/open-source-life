package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/embeddings"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/model"
)

// CheckJSONNumbers rejects integers beyond IEEE-754 safe JavaScript precision.
func CheckJSONNumbers(value any) error {
	switch v := value.(type) {
	case json.Number:
		n, ok := new(big.Rat).SetString(string(v))
		if !ok {
			return &model.Error{Code: "invalid_number", Message: "Invalid numeric value"}
		}
		if n.IsInt() && n.Num().BitLen() > 53 {
			return &model.Error{Code: "unsafe_integer", Message: "Represent integers beyond JavaScript precision as strings"}
		}
	case map[string]any:
		for _, x := range v {
			if err := CheckJSONNumbers(x); err != nil {
				return err
			}
		}
	case []any:
		for _, x := range v {
			if err := CheckJSONNumbers(x); err != nil {
				return err
			}
		}
	}
	return nil
}

// UnifiedParams describes a chronological timeline or search query across authored items and archive records.
type UnifiedParams struct {
	Query      string
	Streams    []string
	Start      string
	End        string
	Scope      string
	Timezone   string
	Limit      int
	Cursor     string
	Binding    string
	DefaultLim int
}

// ParseArchiveQuery validates and converts UnifiedParams into an ingest.Query.
func ParseArchiveQuery(p UnifiedParams) (ingest.Query, error) {
	limit := p.Limit
	if limit == 0 {
		if p.DefaultLim > 0 {
			limit = p.DefaultLim
		} else {
			limit = 100
		}
	}
	if limit < 1 || limit > 500 {
		return ingest.Query{}, &model.Error{Code: "invalid_limit", Message: "Limit must be 1–500"}
	}
	q := ingest.Query{
		Timezone:  p.Timezone,
		DatedOnly: p.Scope == "dated",
		Limit:     limit,
		Search:    p.Query,
		Undated:   p.Scope == "undated",
		Cursor:    p.Cursor,
		Streams:   p.Streams,
	}
	for _, bound := range []struct {
		raw string
		dst *time.Time
	}{{p.Start, &q.Start}, {p.End, &q.End}} {
		if bound.raw != "" {
			t, err := time.Parse(time.RFC3339Nano, bound.raw)
			if err != nil {
				return q, &model.Error{Code: "invalid_time", Message: "Use RFC3339 bounds"}
			}
			*bound.dst = t
		}
	}
	if !q.Start.IsZero() && !q.End.IsZero() && !q.Start.Before(q.End) {
		return q, &model.Error{Code: "invalid_range", Message: "End must follow start"}
	}
	return q, nil
}

// Each source resumes immediately after its last emitted record. Skipping
// part of an old page can leave a short tail and hide a newer record from
// the following page when the two sources are interleaved.
type mergedCursor struct {
	Version       int    `json:"v"`
	Query         string `json:"q"`
	Generation    string `json:"g"`
	LocalOffset   int    `json:"l,omitempty"`
	ArchiveCursor string `json:"a,omitempty"`
	LocalDone     bool   `json:"ld,omitempty"`
	ArchiveDone   bool   `json:"ad,omitempty"`
}

// UnifiedQuery merges authored records and archive records into a single
// generation-bound, deterministic page.
func (a *App) UnifiedQuery(ctx context.Context, archive *ingest.Archive, p UnifiedParams, search bool) (model.List[model.Record], error) {
	q, err := ParseArchiveQuery(p)
	if err != nil {
		return model.List[model.Record]{}, err
	}
	binding := p.Binding
	if binding == "" {
		rawBind, _ := json.Marshal(map[string]any{
			"search":  search,
			"q":       p.Query,
			"streams": p.Streams,
			"start":   p.Start,
			"end":     p.End,
			"scope":   p.Scope,
			"tz":      p.Timezone,
			"limit":   q.Limit,
		})
		sum := sha256.Sum256(rawBind)
		binding = hex.EncodeToString(sum[:])
	}

	includeArchive := len(q.Streams) == 0
	for _, stream := range q.Streams {
		if strings.HasPrefix(stream, "archive.") {
			includeArchive = true
		}
	}

	localGen := a.ReadGeneration(ctx)
	generation := localGen
	var archiveGen string
	if archive != nil && includeArchive {
		archiveGen, err = archive.QueryGeneration(ctx, q)
		if err != nil {
			return model.List[model.Record]{}, err
		}
		generation += ";" + archiveGen
	}

	const version = 2
	var state mergedCursor
	expired := &model.Error{Code: "cursor_expired", Message: "Data changed; restart query"}
	if p.Cursor == "" {
		state = mergedCursor{Version: version, Query: binding, Generation: generation}
	} else {
		raw, e := base64.RawURLEncoding.DecodeString(p.Cursor)
		if e != nil || json.Unmarshal(raw, &state) != nil || state.Query != binding || state.LocalOffset < 0 {
			return model.List[model.Record]{}, &model.Error{Code: "invalid_cursor", Message: "Cursor belongs to a different query"}
		}
		if state.Version != version || state.Generation != generation {
			return model.List[model.Record]{}, expired
		}
	}

	var local, archPage model.List[model.Record]
	if !state.LocalDone {
		aq := Query{
			Search:  p.Query,
			Start:   p.Start,
			End:     p.End,
			Scope:   p.Scope,
			Limit:   q.Limit,
			Streams: q.Streams,
		}.AtOffset(localGen, state.LocalOffset)
		if search {
			local, err = a.SearchRecords(ctx, aq)
		} else {
			local, err = a.Timeline(ctx, aq)
		}
		if err != nil {
			return model.List[model.Record]{}, err
		}
		if local.Generation != localGen {
			return model.List[model.Record]{}, expired
		}
	}
	if archive != nil && includeArchive && !state.ArchiveDone {
		q.Cursor = state.ArchiveCursor
		if search && q.Search != "" {
			archPage, err = archive.Search(ctx, q)
			if err == nil && state.ArchiveCursor == "" {
				archPage = a.augmentArchiveSearchWithEmbeddings(ctx, archive, q, archPage)
			}
		} else {
			archPage, err = archive.Timeline(ctx, q)
		}
		if err != nil {
			return model.List[model.Record]{}, err
		}
		if archPage.Generation != archiveGen {
			return model.List[model.Record]{}, expired
		}
	}

	out := model.List[model.Record]{Items: []model.Record{}, Generation: generation}
	i, j := 0, 0
	for len(out.Items) < q.Limit && (i < len(local.Items) || j < len(archPage.Items)) {
		if j == len(archPage.Items) || (i < len(local.Items) && model.RecordBefore(&local.Items[i], &archPage.Items[j])) {
			out.Items = append(out.Items, local.Items[i])
			i++
		} else {
			out.Items = append(out.Items, archPage.Items[j])
			j++
		}
	}
	state.LocalDone = i == len(local.Items) && local.NextCursor == nil
	state.ArchiveDone = j == len(archPage.Items) && archPage.NextCursor == nil
	if !state.LocalDone || !state.ArchiveDone {
		state.LocalOffset += i
		if !state.ArchiveDone && j > 0 {
			state.ArchiveCursor = q.CursorAfter(archiveGen, archPage.Items[j-1])
		}
		raw, _ := json.Marshal(state)
		cursor := base64.RawURLEncoding.EncodeToString(raw)
		out.NextCursor = &cursor
	}
	return out, nil
}

func (a *App) augmentArchiveSearchWithEmbeddings(ctx context.Context, archive *ingest.Archive, q ingest.Query, page model.List[model.Record]) model.List[model.Record] {
	var archiveStreams []string
	for _, st := range q.Streams {
		if strings.HasPrefix(st, "archive.") {
			archiveStreams = append(archiveStreams, st)
		}
	}
	vecIDs := a.semanticDocIDs(ctx, q.Search, "record", archiveStreams, max(q.Limit*2, 50))
	if len(vecIDs) == 0 {
		return page
	}
	byKey := make(map[string]model.Record, len(page.Items)+len(vecIDs))
	ftsKeys := make([]string, 0, len(page.Items))
	for _, rec := range page.Items {
		key := strings.TrimPrefix(rec.ID, "record:")
		byKey[key] = rec
		ftsKeys = append(ftsKeys, key)
	}
	allowedStreams := map[string]bool{}
	for _, st := range q.Streams {
		allowedStreams[st] = true
	}
	for _, key := range vecIDs {
		if _, ok := byKey[key]; ok {
			continue
		}
		rec, err := archive.Record(ctx, "record:"+key, "")
		if err != nil {
			continue
		}
		if len(allowedStreams) > 0 && !allowedStreams[rec.StreamID] {
			continue
		}
		if q.Undated && rec.EventTime != nil && *rec.EventTime != "" {
			continue
		}
		if q.DatedOnly && (rec.EventTime == nil || *rec.EventTime == "") {
			continue
		}
		if (!q.Start.IsZero() || !q.End.IsZero()) && rec.EventTime != nil && *rec.EventTime != "" {
			t, err := time.Parse(time.RFC3339Nano, *rec.EventTime)
			if err != nil {
				continue
			}
			if !q.Start.IsZero() && t.Before(q.Start) {
				continue
			}
			if !q.End.IsZero() && !t.Before(q.End) {
				continue
			}
		} else if (!q.Start.IsZero() || !q.End.IsZero()) && (rec.EventTime == nil || *rec.EventTime == "") {
			continue
		}
		byKey[key] = rec
	}
	fused := embeddings.FuseRRF(ftsKeys, vecIDs, 60)
	merged := make([]model.Record, 0, len(fused))
	for _, key := range fused {
		if rec, ok := byKey[key]; ok {
			merged = append(merged, rec)
		}
	}
	// Preserve chronological ordering expected by UnifiedQuery's two-source merge cursor.
	sort.Slice(merged, func(i, j int) bool {
		return model.RecordBefore(&merged[i], &merged[j])
	})
	if len(merged) > q.Limit {
		merged = merged[:q.Limit]
	}
	page.Items = merged
	return page
}

// WithAuthoredOverview appends authored timeline bucket counts to archive overview buckets.
func (a *App) WithAuthoredOverview(ctx context.Context, q ingest.Query, resolution string, buckets []model.Object) ([]model.Object, error) {
	points, err := a.TimelinePoints(ctx, q.Start.UTC().Format(time.RFC3339Nano), q.End.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	zone := time.UTC
	if q.Timezone != "" {
		zone, err = time.LoadLocation(q.Timezone)
		if err != nil {
			return nil, err
		}
	}
	selected := map[string]bool{}
	for _, id := range q.Streams {
		selected[id] = true
	}
	counts := map[string]int{}
	groups := map[string]model.Object{}
	for _, point := range points {
		if len(selected) > 0 && !selected[point.Stream] {
			continue
		}
		at, e := time.Parse(time.RFC3339Nano, point.At)
		if e != nil {
			continue
		}
		start, end, e := ingest.BucketBounds(at, resolution, zone)
		if e != nil {
			return nil, e
		}
		from, to := start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano)
		key := point.Stream + "|" + from
		counts[key]++
		if groups[key] == nil {
			groups[key] = model.Object{
				"stream_id":   point.Stream,
				"start":       from,
				"end":         to,
				"calculation": model.Calculation{ID: "count", Version: 1},
				"coverage":    model.Object{"complete": true, "timezone": zone.String()},
				"drilldown":   "/api/v1/timeline?" + url.Values{"start": {from}, "end": {to}, "streams": {point.Stream}}.Encode(),
			}
		}
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		groups[key]["count"] = strconv.Itoa(counts[key])
		buckets = append(buckets, groups[key])
	}
	return buckets, nil
}

// WithAuthoredSlots appends authored timeline minute-slot markers to archive slots.
func (a *App) WithAuthoredSlots(ctx context.Context, q ingest.Query, slots []model.Object) ([]model.Object, error) {
	points, err := a.TimelinePoints(ctx, q.Start.UTC().Format(time.RFC3339Nano), q.End.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	selected := map[string]bool{}
	for _, id := range q.Streams {
		selected[id] = true
	}
	seen := map[string]bool{}
	for _, point := range points {
		if len(selected) > 0 && !selected[point.Stream] {
			continue
		}
		at, e := time.Parse(time.RFC3339Nano, point.At)
		if e != nil {
			continue
		}
		key := point.Stream + "|" + strconv.FormatInt(at.UnixMilli()/60000, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		iso := at.UTC().Format(time.RFC3339Nano)
		slots = append(slots, model.Object{
			"stream_id":   point.Stream,
			"start":       iso,
			"end":         iso,
			"count":       "1",
			"calculation": model.Calculation{ID: "slot", Version: 1},
			"coverage":    model.Object{"complete": true},
		})
	}
	return slots, nil
}

// ReadUnifiedRecord resolves an authored item, event, or archive record and enriches cached transcripts.
func (a *App) ReadUnifiedRecord(ctx context.Context, archive *ingest.Archive, id, rev string, allowBareItem bool) (model.Record, error) {
	if strings.HasPrefix(id, "item:") {
		item, err := a.Item(ctx, strings.TrimPrefix(id, "item:"), rev)
		return ItemRecord(item), err
	}
	if archive != nil && strings.HasPrefix(id, "record:") {
		v, err := archive.Record(ctx, id, rev)
		if err == nil && len(v.Media) > 0 {
			cached := []model.Object{}
			for _, attachment := range v.Media {
				data, e := a.CachedProcessingTranscript(ctx, attachment.ID, attachment.SHA256)
				if e != nil && attachment.Local {
					if mediaPath, locErr := archive.ResolveRecordMediaPath(v, attachment.ID); locErr == nil {
						data, e = archive.CachedTranscript(ctx, mediaPath)
					}
				}
				if e != nil {
					continue
				}
				data["media_id"] = attachment.ID
				cached = append(cached, data)
			}
			if len(cached) > 0 {
				v.Payload["cached_media"] = cached
				v.Payload["transcript"] = cached[0]["text"]
				if summary, ok := cached[0]["summary"]; ok {
					v.Payload["summary"] = summary
				}
			}
		}
		return v, err
	}
	rec, err := a.Record(ctx, id, rev)
	if err != nil && allowBareItem {
		var e *model.Error
		if errors.As(err, &e) && e.Code == "not_found" && !strings.Contains(id, ":") {
			if item, itemErr := a.Item(ctx, id, rev); itemErr == nil {
				return ItemRecord(item), nil
			}
		}
	}
	return rec, err
}
