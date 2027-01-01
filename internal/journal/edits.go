package journal

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/model"
)

// WeekEditEntry is one recorded edit point on a hypothesis timeline.
type WeekEditEntry struct {
	Revision      string   `json:"revision"`
	EditedAt      string   `json:"editedAt"`
	Kind          string   `json:"kind"` // created | updated | status_changed | deleted
	ChangedFields []string `json:"changedFields,omitempty"`
}

// WeekTextFields holds the authored text fields of a week for lightweight inline diffing.
type WeekTextFields struct {
	Title       string `json:"title,omitempty"`
	Hypothesis  string `json:"hypothesis,omitempty"`
	Background  string `json:"background,omitempty"`
	Method      string `json:"method,omitempty"`
	Measurement string `json:"measurement,omitempty"`
	ReviewPlan  string `json:"reviewPlan,omitempty"`
	Discussion  string `json:"discussion,omitempty"`
	Limitations string `json:"limitations,omitempty"`
}

// WeekHistoricalSnapshot is the full point-in-time state of a hypothesis at timestamp At.
type WeekHistoricalSnapshot struct {
	At            string          `json:"at"`
	Revision      string          `json:"revision"`
	EditedAt      string          `json:"editedAt"`
	Kind          string          `json:"kind"`
	ChangedFields []string        `json:"changedFields,omitempty"`
	PreviousText  *WeekTextFields `json:"previousText,omitempty"`
	View          View            `json:"view"`
	Records       *RecordsFile    `json:"records,omitempty"`
}

// WeekHistoryResponse is returned by GET /api/v1/journal/weeks/{id}/history.
type WeekHistoryResponse struct {
	WeekID   string                  `json:"weekId"`
	ItemID   string                  `json:"itemId"`
	Edits    []WeekEditEntry         `json:"edits"`
	Snapshot *WeekHistoricalSnapshot `json:"snapshot,omitempty"`
}

// LoadRevisionCounts returns the total recorded revision count per hypothesis week ID.
func LoadRevisionCounts(ctx context.Context, a *app.App) map[string]int {
	out := map[string]int{}
	if a == nil || a.Store == nil || a.Store.DB == nil {
		return out
	}
	rows, err := a.Store.Read().QueryContext(ctx, `
		SELECT coalesce(json_extract(i.json, '$.fields.week_id'), ''), COUNT(DISTINCT r.revision)
		FROM items i
		LEFT JOIN revisions r ON r.item_id = i.id
		WHERE i.stream_id = 'hypotheses' AND i.deleted = 0
		GROUP BY i.id
		ORDER BY i.updated_at DESC, i.id ASC
	`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var weekID string
		var count int
		if err := rows.Scan(&weekID, &count); err != nil {
			continue
		}
		weekID = strings.TrimSpace(weekID)
		if weekID != "" && IsWeekID(weekID) {
			if count < 1 {
				count = 1
			}
			if _, exists := out[weekID]; !exists {
				out[weekID] = count
			}
		}
	}
	return out
}

type rawRevisionRecord struct {
	revision string
	editedAt string
	parsedAt time.Time
	kind     string
	order    int64
	fromEvt  bool
	item     model.Item
}

// LoadWeekHistory returns all recorded edit timestamps for weekID and, when atRFC3339 is
// non-empty, the full point-in-time snapshot (exact article revision + live metrics/records <= at).
func LoadWeekHistory(
	ctx context.Context,
	a *app.App,
	archive *ingest.Archive,
	publicURL string,
	weekID string,
	atRFC3339 string,
) (WeekHistoryResponse, error) {
	weekID = strings.TrimSpace(strings.ToLower(weekID))
	if !IsWeekID(weekID) {
		return WeekHistoryResponse{}, &model.Error{Code: "invalid_request", Message: "invalid week_id"}
	}
	var asOf time.Time
	atRFC3339 = strings.TrimSpace(atRFC3339)
	if atRFC3339 != "" {
		parsed, err := time.Parse(time.RFC3339Nano, atRFC3339)
		if err != nil {
			return WeekHistoryResponse{}, &model.Error{Code: "invalid_request", Message: "at must be an RFC3339 timestamp"}
		}
		asOf = parsed.UTC()
	}

	item, found, err := findWeekItem(ctx, a, weekID)
	if err != nil {
		return WeekHistoryResponse{}, err
	}
	if !found {
		return WeekHistoryResponse{}, &model.Error{Code: "not_found", Message: "Hypothesis not found"}
	}

	chronological, err := loadChronologicalRevisions(ctx, a, item)
	if err != nil {
		return WeekHistoryResponse{}, err
	}

	edits := make([]WeekEditEntry, 0, len(chronological))
	textByIdx := make([]WeekTextFields, len(chronological))
	var prevItem *model.Item
	for i, rec := range chronological {
		kind := rec.kind
		if i == 0 && kind != "deleted" {
			kind = "created"
		} else if rec.item.Deleted {
			kind = "deleted"
		}
		textByIdx[i] = textFieldsFromItem(rec.item)
		var changed []string
		if prevItem != nil && kind != "deleted" {
			changed = changedSectionLabels(*prevItem, rec.item)
		}
		edits = append(edits, WeekEditEntry{
			Revision:      rec.revision,
			EditedAt:      rec.editedAt,
			Kind:          kind,
			ChangedFields: changed,
		})
		if kind != "deleted" {
			copyItem := rec.item
			prevItem = &copyItem
		}
	}

	resp := WeekHistoryResponse{
		WeekID: weekID,
		ItemID: item.ID,
		Edits:  edits,
	}

	if asOf.IsZero() {
		return resp, nil
	}

	// Pick the latest revision active at or before asOf (falling back to the earliest revision).
	activeIdx := 0
	for i, rec := range chronological {
		if !rec.parsedAt.IsZero() && !rec.parsedAt.After(asOf) {
			activeIdx = i
		}
	}
	activeRec := chronological[activeIdx]
	activeEdit := edits[activeIdx]

	data, loc, streamLabels, allMeasures := loadSiteContext(ctx, a, publicURL)
	_, week, savedRec, ok := ItemToWeek(activeRec.item)
	if !ok {
		// Graceful fallback for an early revision without metrics.
		tf := textByIdx[activeIdx]
		week = Week{
			Title:       tf.Title,
			Hypothesis:  tf.Hypothesis,
			Background:  tf.Background,
			Method:      tf.Method,
			Measurement: tf.Measurement,
			ReviewPlan:  tf.ReviewPlan,
			Limitations: tf.Limitations,
		}
		if tf.Discussion != "" {
			d := tf.Discussion
			week.Discussion = &d
		}
	}

	liveRec, _ := projectLiveWeek(ctx, a, archive, streamLabels, allMeasures, weekID, loc, asOf, asOf, &week, savedRec)
	data.Weeks[weekID] = week
	populateWeekMeasuresAndReadings(&data, allMeasures, week, liveRec)

	parsed, parseErr := Parse(data, asOf)
	if parseErr != nil {
		// If an early revision lacked complete schema fields (e.g., empty method), still build a usable view.
		parsed = nil
	}
	view := BuildView(data, parsed, asOf)
	if parsed == nil {
		// Construct minimal WeekView from the raw revision when Parse couldn't validate an incomplete draft.
		if mon, mErr := Monday(weekID); mErr == nil {
			title := week.Title
			if !nonBlank(title) {
				title = week.Question
			}
			view.Weeks = []WeekView{{
				ID:      weekID,
				Title:   title,
				URL:     data.Site + weekID + "/",
				Start:   mon.UnixMilli(),
				Metrics: Preview(data, week.Metrics),
			}}
			view.LatestID = weekID
		}
	}

	var prevText *WeekTextFields
	for j := activeIdx - 1; j >= 0; j-- {
		if edits[j].Kind != "deleted" {
			pt := textByIdx[j]
			prevText = &pt
			break
		}
	}

	resp.Snapshot = &WeekHistoricalSnapshot{
		At:            asOf.Format(time.RFC3339Nano),
		Revision:      activeEdit.Revision,
		EditedAt:      activeEdit.EditedAt,
		Kind:          activeEdit.Kind,
		ChangedFields: activeEdit.ChangedFields,
		PreviousText:  prevText,
		View:          view,
		Records:       liveRec,
	}
	return resp, nil
}

func loadChronologicalRevisions(ctx context.Context, a *app.App, item model.Item) ([]*rawRevisionRecord, error) {
	byRev := map[string]*rawRevisionRecord{}

	revRows, err := a.Store.Read().QueryContext(ctx, "SELECT rowid, revision, json FROM revisions WHERE item_id=? ORDER BY rowid ASC", item.ID)
	if err != nil {
		return nil, err
	}
	for revRows.Next() {
		var rowID int64
		var rev, raw string
		if err := revRows.Scan(&rowID, &rev, &raw); err != nil {
			revRows.Close()
			return nil, err
		}
		var snap model.Item
		if err := json.Unmarshal([]byte(raw), &snap); err != nil {
			continue
		}
		ts := strings.TrimSpace(snap.UpdatedAt)
		if ts == "" {
			ts = strings.TrimSpace(snap.CreatedAt)
		}
		byRev[rev] = &rawRevisionRecord{
			revision: rev,
			editedAt: ts,
			parsedAt: parseTimestamp(ts),
			kind:     "updated",
			order:    rowID,
			item:     snap,
		}
	}
	if err := revRows.Err(); err != nil {
		revRows.Close()
		return nil, err
	}
	revRows.Close()

	evRows, err := a.Store.Read().QueryContext(ctx,
		"SELECT seq, json FROM events WHERE item_id=? AND kind NOT IN ('preferences.update','source.changed') ORDER BY seq ASC",
		item.ID,
	)
	if err != nil {
		return nil, err
	}
	for evRows.Next() {
		var seq int64
		var raw string
		if err := evRows.Scan(&seq, &raw); err != nil {
			evRows.Close()
			return nil, err
		}
		var ev model.Event
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			continue
		}
		rev := strings.TrimSpace(ev.Revision)
		if rev == "" {
			continue
		}
		var snap model.Item
		if len(ev.Snapshot) > 0 {
			_ = json.Unmarshal(ev.Snapshot, &snap)
		}
		ts := strings.TrimSpace(ev.EventTime)
		if ts == "" {
			ts = strings.TrimSpace(snap.UpdatedAt)
		}
		if existing, ok := byRev[rev]; ok {
			existing.kind = normalizeEditKind(ev.Kind, existing.item.Deleted)
			if ts != "" {
				existing.editedAt = ts
				existing.parsedAt = parseTimestamp(ts)
			}
			existing.order = seq
			existing.fromEvt = true
			if snap.ID != "" {
				existing.item = snap
			}
		} else if snap.ID != "" {
			byRev[rev] = &rawRevisionRecord{
				revision: rev,
				editedAt: ts,
				parsedAt: parseTimestamp(ts),
				kind:     normalizeEditKind(ev.Kind, snap.Deleted),
				order:    seq,
				fromEvt:  true,
				item:     snap,
			}
		}
	}
	if err := evRows.Err(); err != nil {
		evRows.Close()
		return nil, err
	}
	evRows.Close()

	if _, ok := byRev[item.Revision]; !ok {
		ts := strings.TrimSpace(item.UpdatedAt)
		if ts == "" {
			ts = strings.TrimSpace(item.CreatedAt)
		}
		byRev[item.Revision] = &rawRevisionRecord{
			revision: item.Revision,
			editedAt: ts,
			parsedAt: parseTimestamp(ts),
			kind:     "created",
			order:    0,
			item:     item,
		}
	}

	chronological := make([]*rawRevisionRecord, 0, len(byRev))
	for _, rec := range byRev {
		chronological = append(chronological, rec)
	}
	slices.SortStableFunc(chronological, func(a, b *rawRevisionRecord) int {
		if !a.parsedAt.IsZero() && !b.parsedAt.IsZero() {
			if cmp := a.parsedAt.Compare(b.parsedAt); cmp != 0 {
				return cmp
			}
		} else if !a.parsedAt.IsZero() {
			return -1
		} else if !b.parsedAt.IsZero() {
			return 1
		}
		if a.fromEvt != b.fromEvt {
			if !a.fromEvt {
				return -1
			}
			return 1
		}
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return strings.Compare(a.revision, b.revision)
	})
	return chronological, nil
}

func findWeekItem(ctx context.Context, a *app.App, weekID string) (model.Item, bool, error) {
	rows, err := a.Store.Read().QueryContext(ctx, "SELECT json FROM items WHERE stream_id='hypotheses' AND deleted=0 ORDER BY updated_at DESC, id ASC")
	if err != nil {
		return model.Item{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return model.Item{}, false, err
		}
		var item model.Item
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			continue
		}
		wid, _ := item.Fields["week_id"].(string)
		if strings.EqualFold(strings.TrimSpace(wid), weekID) {
			return item, true, nil
		}
	}
	return model.Item{}, false, rows.Err()
}

func normalizeEditKind(eventKind string, deleted bool) string {
	if deleted || eventKind == "item.delete" {
		return "deleted"
	}
	switch eventKind {
	case "item.create":
		return "created"
	case "status.change":
		return "status_changed"
	default:
		return "updated"
	}
}

func textFieldsFromItem(item model.Item) WeekTextFields {
	title, _ := item.Fields["title"].(string)
	hypothesis, _ := item.Fields["hypothesis"].(string)
	if !nonBlank(hypothesis) {
		hypothesis = strings.TrimSpace(item.Body)
	}
	background, _ := item.Fields["background"].(string)
	method, _ := item.Fields["method"].(string)
	if !nonBlank(method) {
		method, _ = item.Fields["action"].(string)
	}
	measurement, _ := item.Fields["measurement"].(string)
	reviewPlan, _ := item.Fields["review_plan"].(string)
	discussion, _ := item.Fields["discussion"].(string)
	limitations, _ := item.Fields["limitations"].(string)
	return WeekTextFields{
		Title:       strings.TrimSpace(title),
		Hypothesis:  strings.TrimSpace(hypothesis),
		Background:  strings.TrimSpace(background),
		Method:      strings.TrimSpace(method),
		Measurement: strings.TrimSpace(measurement),
		ReviewPlan:  strings.TrimSpace(reviewPlan),
		Discussion:  strings.TrimSpace(discussion),
		Limitations: strings.TrimSpace(limitations),
	}
}

func metricsConfigFingerprint(item model.Item) string {
	rawMetrics, ok := item.Fields["metrics"]
	if !ok || rawMetrics == nil {
		return ""
	}
	b, err := json.Marshal(rawMetrics)
	if err != nil {
		return ""
	}
	var metrics []Metric
	if err := json.Unmarshal(b, &metrics); err != nil {
		return ""
	}
	// Strip volatile live readings so only intentional metric definition changes trigger a diff.
	for i := range metrics {
		metrics[i].Value = nil
		metrics[i].Values = nil
	}
	out, _ := json.Marshal(metrics)
	return string(out)
}

func jsonFieldFingerprint(item model.Item, key string) string {
	v, ok := item.Fields[key]
	if !ok || v == nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func changedSectionLabels(prev, next model.Item) []string {
	a := textFieldsFromItem(prev)
	b := textFieldsFromItem(next)
	checks := []struct {
		label string
		same  bool
	}{
		{"Title", a.Title == b.Title},
		{"Prediction", a.Hypothesis == b.Hypothesis},
		{"Background", a.Background == b.Background},
		{"Method", a.Method == b.Method},
		{"Measures", a.Measurement == b.Measurement},
		{"Review plan", a.ReviewPlan == b.ReviewPlan},
		{"Discussion", a.Discussion == b.Discussion},
		{"Limitations", a.Limitations == b.Limitations},
		{"Metrics", metricsConfigFingerprint(prev) == metricsConfigFingerprint(next)},
		{"Data columns", jsonFieldFingerprint(prev, "highlighted_metrics") == jsonFieldFingerprint(next, "highlighted_metrics") &&
			jsonFieldFingerprint(prev, "all_data_metrics") == jsonFieldFingerprint(next, "all_data_metrics")},
		{"Status", strings.TrimSpace(stringField(prev.Fields, "status")) == strings.TrimSpace(stringField(next.Fields, "status"))},
	}
	var out []string
	for _, c := range checks {
		if !c.same {
			out = append(out, c.label)
		}
	}
	return out
}
