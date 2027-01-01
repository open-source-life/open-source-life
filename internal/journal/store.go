package journal

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/model"
)

const prefKey = "journal"

type SiteConfig struct {
	Site       string             `json:"site"`
	Repository string             `json:"repository"`
	Author     string             `json:"author"`
	Email      string             `json:"email,omitempty"`
	Days       []string           `json:"days"`
	UpdatedAt  *string            `json:"updatedAt,omitempty"`
	TimeZone   string             `json:"timeZone"`
	Note       string             `json:"note,omitempty"`
	Measures   map[string]Measure `json:"measures"`
}

func defaultSiteData() Data {
	return Data{
		Site:       "https://open-source-life.com/",
		Repository: "https://github.com/open-source-life/open-source-life",
		Author:     "Open Source Life",
		Email:      "",
		Days:       []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		TimeZone:   "UTC",
		Measures:   map[string]Measure{},
		Weeks:      map[string]Week{},
	}
}

func WeekItemID(weekID string) string {
	return "week-" + weekID
}

// WeekToItem converts a weekly Open Source Life experiment into a standard Open Source Life hypothesis item.
func WeekToItem(weekID string, week Week, records *RecordsFile, def model.Definition, updatedAt *string) (model.Item, error) {
	monday, err := Monday(weekID)
	if err != nil {
		return model.Item{}, err
	}
	sunday := monday.AddDate(0, 0, 6)
	status := "Testing"
	if week.Discussion != nil && nonBlank(*week.Discussion) {
		status = "Inference"
	}
	title := week.Title
	if !nonBlank(title) {
		title = week.Question
	}
	fields := model.Object{
		"title":      title,
		"status":     status,
		"week_id":    weekID,
		"hypothesis": week.Hypothesis,
		"method":     week.Method,
		"action":     firstParagraph(week.Method),
		"start_date": monday.Format("2006-01-02"),
		"end_date":   sunday.Format("2006-01-02"),
	}
	if len(week.Metrics) > 0 {
		fields["metric"] = week.Metrics[0].Key
	}
	if week.Background != "" {
		fields["background"] = week.Background
	}
	if week.Measurement != "" {
		fields["measurement"] = week.Measurement
	}
	if week.ReviewPlan != "" {
		fields["review_plan"] = week.ReviewPlan
	}
	if week.Limitations != "" {
		fields["limitations"] = week.Limitations
	}
	if week.Discussion != nil {
		fields["discussion"] = *week.Discussion
		if nonBlank(*week.Discussion) {
			fields["inference"] = *week.Discussion
		}
	}
	metricsRaw, err := toAny(week.Metrics)
	if err != nil {
		return model.Item{}, err
	}
	fields["metrics"] = metricsRaw
	if len(week.HighlightedMetrics) > 0 {
		fields["highlighted_metrics"] = week.HighlightedMetrics
	}
	if len(week.AllDataMetrics) > 0 {
		fields["all_data_metrics"] = week.AllDataMetrics
	}
	if records != nil {
		obsRaw, err := toAny(records)
		if err != nil {
			return model.Item{}, err
		}
		fields["observations"] = obsRaw
	}

	ts := app.Now()
	if updatedAt != nil && nonBlank(*updatedAt) {
		ts = *updatedAt
	}
	defVer := def.DefinitionVersion
	if defVer == 0 {
		defVer = 1
	}
	return model.Item{
		ID:                 WeekItemID(weekID),
		StreamID:           "hypotheses",
		DefinitionVersion:  defVer,
		DefinitionRevision: def.Revision,
		Revision:           "seed-" + weekID,
		Fields:             fields,
		Body:               week.Hypothesis,
		CreatedAt:          ts,
		UpdatedAt:          ts,
		SyncStatus:         "synced",
	}, nil
}

// ItemToWeek extracts a weekly Open Source Life experiment from a hypothesis item.
func ItemToWeek(item model.Item) (string, Week, *RecordsFile, bool) {
	weekID, _ := item.Fields["week_id"].(string)
	weekID = strings.TrimSpace(weekID)
	if weekID == "" || !IsWeekID(weekID) {
		return "", Week{}, nil, false
	}
	var week Week
	week.Title, _ = item.Fields["title"].(string)
	week.Hypothesis, _ = item.Fields["hypothesis"].(string)
	if !nonBlank(week.Hypothesis) {
		week.Hypothesis = strings.TrimSpace(item.Body)
	}
	week.Background, _ = item.Fields["background"].(string)
	week.Method, _ = item.Fields["method"].(string)
	if !nonBlank(week.Method) {
		week.Method, _ = item.Fields["action"].(string)
	}
	week.Measurement, _ = item.Fields["measurement"].(string)
	week.ReviewPlan, _ = item.Fields["review_plan"].(string)
	week.Limitations, _ = item.Fields["limitations"].(string)
	if d, ok := item.Fields["discussion"].(string); ok {
		week.Discussion = &d
	}
	if rawMetrics, ok := item.Fields["metrics"]; ok && rawMetrics != nil {
		if b, err := json.Marshal(rawMetrics); err == nil {
			_ = json.Unmarshal(b, &week.Metrics)
		}
	}
	if rawHighlighted, ok := item.Fields["highlighted_metrics"]; ok && rawHighlighted != nil {
		if b, err := json.Marshal(rawHighlighted); err == nil {
			_ = json.Unmarshal(b, &week.HighlightedMetrics)
		}
	}
	if rawAllData, ok := item.Fields["all_data_metrics"]; ok && rawAllData != nil {
		if b, err := json.Marshal(rawAllData); err == nil {
			_ = json.Unmarshal(b, &week.AllDataMetrics)
		}
	}
	var records *RecordsFile
	if rawObs, ok := item.Fields["observations"]; ok && rawObs != nil {
		if b, err := json.Marshal(rawObs); err == nil {
			var rf RecordsFile
			if json.Unmarshal(b, &rf) == nil && rf.Week != "" {
				records = &rf
				week.Observations = "assets/records/" + weekID + ".json"
			}
		}
	}
	if len(week.Metrics) == 0 {
		return "", Week{}, nil, false
	}
	return weekID, week, records, true
}

func loadSiteContext(ctx context.Context, a *app.App, publicURL string) (Data, *time.Location, map[string]string, map[string]Measure) {
	data := defaultSiteData()
	var prefRaw string
	if a.Store.Read().QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", prefKey).Scan(&prefRaw) == nil {
		var envelope struct {
			Value SiteConfig `json:"value"`
		}
		if json.Unmarshal([]byte(prefRaw), &envelope) == nil {
			cfg := envelope.Value
			if nonBlank(cfg.Site) {
				data.Site = cfg.Site
			}
			if nonBlank(cfg.Repository) {
				data.Repository = cfg.Repository
			}
			if nonBlank(cfg.Author) {
				data.Author = cfg.Author
			}
			if nonBlank(cfg.Email) {
				data.Email = strings.TrimSpace(cfg.Email)
			}
			if len(cfg.Days) == 7 {
				data.Days = cfg.Days
			}
			if nonBlank(cfg.TimeZone) {
				data.TimeZone = cfg.TimeZone
			}
			if cfg.Note != "" {
				data.Note = cfg.Note
			}
			if cfg.UpdatedAt != nil {
				data.UpdatedAt = cfg.UpdatedAt
			}
			if len(cfg.Measures) > 0 {
				data.Measures = cfg.Measures
			}
		}
	}
	if strings.HasPrefix(publicURL, "https://") {
		data.Site = strings.TrimRight(publicURL, "/") + "/"
	}
	loc, err := time.LoadLocation(data.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	streamLabels := map[string]string{}
	discovered := map[string]Measure{}
	if reg, err := a.Registry(ctx); err == nil {
		for _, def := range reg.Streams {
			if nonBlank(def.Label) {
				streamLabels[def.ID] = def.Label
			}
		}
		discovered = discoverStreamMeasures(reg.Streams)
	}
	allMeasures := make(map[string]Measure, len(discovered)+len(data.Measures))
	for k, v := range discovered {
		allMeasures[k] = v
	}
	for k, v := range data.Measures {
		allMeasures[k] = v
	}
	data.Measures = map[string]Measure{}
	return data, loc, streamLabels, allMeasures
}

// Load assembles the live canonical journal Data and per-week RecordsFile map from SQLite
// and computes each week's live stream observations and daily metric readings on read.
func Load(ctx context.Context, a *app.App, archive *ingest.Archive, publicURL string, now time.Time) (Data, map[string]*RecordsFile, error) {
	if now.IsZero() {
		now = time.Now()
	}
	data, loc, streamLabels, allMeasures := loadSiteContext(ctx, a, publicURL)

	rows, err := a.Store.Read().QueryContext(ctx, "SELECT json FROM items WHERE stream_id='hypotheses' AND deleted=0 ORDER BY updated_at DESC, id ASC")
	if err != nil {
		return Data{}, nil, err
	}
	var items []model.Item
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return Data{}, nil, err
		}
		var item model.Item
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			continue
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Data{}, nil, err
	}
	rows.Close()

	records := map[string]*RecordsFile{}
	var latestUpdated time.Time
	if data.UpdatedAt != nil {
		if parsed, err := time.Parse(time.RFC3339Nano, *data.UpdatedAt); err == nil {
			latestUpdated = parsed
		}
	}

	for _, item := range items {
		weekID, week, rec, ok := ItemToWeek(item)
		if !ok {
			continue
		}
		if _, exists := data.Weeks[weekID]; exists {
			continue
		}
		liveRec, liveUpdated := projectLiveWeek(ctx, a, archive, streamLabels, allMeasures, weekID, loc, now, time.Time{}, &week, rec)
		data.Weeks[weekID] = week
		populateWeekMeasuresAndReadings(&data, allMeasures, week, liveRec)
		if liveRec != nil {
			records[weekID] = liveRec
		}
		for _, ts := range []time.Time{parseTimestamp(item.UpdatedAt), liveUpdated} {
			if !ts.IsZero() && ts.After(latestUpdated) {
				latestUpdated = ts
				formatted := ts.UTC().Format(time.RFC3339Nano)
				data.UpdatedAt = &formatted
			}
		}
	}
	return data, records, nil
}

type timeInterval struct{ start, end time.Time }

type liveStreamBucket struct {
	id        string
	name      string
	records   []ObservationRecord
	intervals [7][]timeInterval
	allTimed  bool
}

// EvaluateWeek evaluates a draft list of hypothesis metrics (including rich formulas and
// weekly or daily scopes) against live stream records for weekID without persisting anything.
func EvaluateWeek(ctx context.Context, a *app.App, archive *ingest.Archive, weekID string, now time.Time, metrics []Metric) ([]FormulaMetricResult, error) {
	if !IsWeekID(weekID) {
		return nil, &model.Error{Code: "invalid_request", Message: "invalid week_id"}
	}
	if now.IsZero() {
		now = time.Now()
	}
	_, loc, streamLabels, allMeasures := loadSiteContext(ctx, a, "")
	dataset, buckets, _, err := collectWeekData(ctx, a, archive, streamLabels, allMeasures, weekID, loc, now, time.Time{})
	if err != nil {
		return nil, err
	}
	working := slices.Clone(metrics)
	for i := range working {
		if len(working[i].Values) > 0 {
			working[i].Values = slices.Clone(working[i].Values)
		}
		// For non-formula metrics in preview, project bound stream records too if values are empty
		if !nonBlank(working[i].Formula) {
			target := working[i].Stream
			if target == "" {
				target = working[i].Key
			}
			if b := buckets[target]; b != nil && len(b.records) > 0 {
				applyBucketToMetric(&working[i], b, allMeasures)
			}
		}
	}
	return EvaluateWeekMetrics(dataset, allMeasures, working), nil
}

func collectWeekData(
	ctx context.Context,
	a *app.App,
	archive *ingest.Archive,
	streamLabels map[string]string,
	measures map[string]Measure,
	weekID string,
	loc *time.Location,
	now time.Time,
	cutoff time.Time,
) (*WeekDataset, map[string]*liveStreamBucket, time.Time, error) {
	mondayUTC, err := Monday(weekID)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	var edges [8]time.Time
	for i := 0; i < 8; i++ {
		d := mondayUTC.AddDate(0, 0, i)
		edges[i] = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
	}
	dataset := &WeekDataset{
		Edges: edges,
		Now:   now.In(loc),
	}

	buckets := map[string]*liveStreamBucket{}
	// If reconstructing a historical snapshot before this week started, no stream records existed yet.
	if !cutoff.IsZero() && cutoff.Before(edges[0]) {
		return dataset, buckets, time.Time{}, nil
	}

	startISO := edges[0].UTC().Format(time.RFC3339Nano)
	queryEnd := edges[7]
	if !cutoff.IsZero() && cutoff.Before(queryEnd) {
		queryEnd = cutoff
	}
	endISO := queryEnd.UTC().Format(time.RFC3339Nano)

	seenIDs := map[string]bool{}
	var latest time.Time
	ingestRecord := func(rec model.Record) {
		if rec.Deleted || rec.StreamID == "hypotheses" || rec.EventTime == nil {
			return
		}
		if rec.ID != "" {
			if seenIDs[rec.ID] {
				return
			}
			seenIDs[rec.ID] = true
		}
		fromUTC := parseTimestamp(*rec.EventTime)
		if fromUTC.IsZero() {
			return
		}
		fieldsObj := nestedFields(rec.Payload)
		var endUTC time.Time
		if rec.EndTime != nil {
			endUTC = parseTimestamp(*rec.EndTime)
		} else if rawEnd := firstNonBlank(stringField(rec.Payload, "end_time"), stringField(fieldsObj, "end_time")); rawEnd != "" {
			endUTC = parseTimestamp(rawEnd)
			if rawStart := firstNonBlank(stringField(rec.Payload, "start_time"), stringField(fieldsObj, "start_time")); rawStart != "" {
				if st := parseTimestamp(rawStart); !st.IsZero() {
					fromUTC = st
				}
			}
		}
		if !cutoff.IsZero() {
			if fromUTC.After(cutoff) {
				return
			}
			if !endUTC.IsZero() && endUTC.After(cutoff) {
				endUTC = cutoff
			}
		}
		from := fromUTC.In(loc)
		var end time.Time
		if !endUTC.IsZero() && endUTC.After(fromUTC) {
			end = endUTC.In(loc)
		} else if rec.StreamID == "time_entries" && now.After(fromUTC) && fromUTC.Before(edges[7]) {
			end = now.In(loc)
			if !cutoff.IsZero() && end.After(cutoff.In(loc)) {
				end = cutoff.In(loc)
			}
			if end.After(edges[7]) {
				end = edges[7]
			}
		}
		if from.Before(edges[0]) && (end.IsZero() || !end.After(edges[0])) {
			return
		}
		if !fromUTC.Before(edges[0].UTC()) && fromUTC.After(latest) {
			latest = fromUTC
		}
		if !endUTC.IsZero() && endUTC.After(fromUTC) && endUTC.After(latest) {
			latest = endUTC
		} else if !end.IsZero() && end.After(edges[0]) && end.UTC().After(latest) {
			latest = end.UTC()
		}

		label := streamLabels[rec.StreamID]
		if label == "" {
			label = firstNonBlank(stringField(rec.Payload, "source"), rec.StreamID)
		}
		bucket := buckets[rec.StreamID]
		if bucket == nil {
			bucket = &liveStreamBucket{id: rec.StreamID, name: label, allTimed: true}
			buckets[rec.StreamID] = bucket
		}

		title := extractRecordTitle(rec.Payload, label)
		text := extractRecordText(rec.Payload)
		val, hasVal := extractRecordValue(rec.Payload)
		unit := extractRecordUnit(rec.Payload)
		var valPtr *float64
		if hasVal {
			v := val
			valPtr = &v
		}

		// Also project collector-declared per-record payload.metrics (array or map form) into
		// "<stream>:<metricKey>" buckets so hypotheses can directly select and live-track any metric.
		addVirtualMetric := func(dayIdx int, mKey, mLabel, mUnit string, mVal float64) {
			if !nonBlank(mKey) {
				return
			}
			if !nonBlank(mLabel) {
				if mDef, ok := measures[rec.StreamID+":"+mKey]; ok && nonBlank(mDef.Name) {
					mLabel = mDef.Name
				} else {
					mLabel = mKey
				}
			}
			if !nonBlank(mUnit) {
				if mDef, ok := measures[rec.StreamID+":"+mKey]; ok {
					mUnit = mDef.Unit
				}
			}
			vKey := rec.StreamID + ":" + mKey
			mBucket := buckets[vKey]
			if mBucket == nil {
				mBucket = &liveStreamBucket{id: vKey, name: mLabel}
				buckets[vKey] = mBucket
			}
			v := mVal
			mBucket.records = append(mBucket.records, ObservationRecord{
				Day:   dayIdx + 1,
				Time:  from.Format("15:04"),
				Title: mLabel,
				Value: &v,
				Unit:  mUnit,
			})
			lr := LiveRecord{
				RecordID:   rec.ID + ":" + mKey,
				StreamID:   rec.StreamID,
				SourceKey:  vKey,
				Day:        dayIdx + 1,
				Start:      from,
				Value:      &v,
				Unit:       mUnit,
				Title:      title,
				Text:       text,
				Payload:    rec.Payload,
				Provenance: rec.Provenance,
			}
			dataset.WeekRecords = append(dataset.WeekRecords, lr)
			dataset.DayRecords[dayIdx] = append(dataset.DayRecords[dayIdx], lr)
		}
		rawMetricsVal := rec.Payload["metrics"]
		if rawMetricsVal == nil {
			if fields, ok := rec.Payload["fields"].(map[string]any); ok {
				rawMetricsVal = fields["metrics"]
			}
		}
		if rawMetrics, ok := rawMetricsVal.([]any); ok && len(rawMetrics) > 0 {
			if dayIdx := localDayIndex(edges, from); dayIdx >= 0 {
				for _, rawM := range rawMetrics {
					mo, ok := rawM.(map[string]any)
					if !ok {
						continue
					}
					mKey, _ := mo["key"].(string)
					mVal, hasMVal := numericValue(mo["value"])
					if !hasMVal {
						continue
					}
					mLabel, _ := mo["label"].(string)
					mUnit, _ := mo["unit"].(string)
					addVirtualMetric(dayIdx, mKey, mLabel, mUnit, mVal)
				}
			}
		} else if mapMetrics, ok := rawMetricsVal.(map[string]any); ok && len(mapMetrics) > 0 {
			if dayIdx := localDayIndex(edges, from); dayIdx >= 0 {
				for mKey, rawVal := range mapMetrics {
					if mVal, hasMVal := numericValue(rawVal); hasMVal {
						addVirtualMetric(dayIdx, mKey, "", "", mVal)
					}
				}
			}
		}

		if !end.IsZero() && end.After(from) {
			weekStart := from
			if edges[0].After(weekStart) {
				weekStart = edges[0]
			}
			weekEnd := end
			if edges[7].Before(weekEnd) {
				weekEnd = edges[7]
			}
			if weekEnd.After(weekStart) {
				wDay := localDayIndex(edges, weekStart)
				if wDay < 0 {
					wDay = 0
				}
				dataset.WeekRecords = append(dataset.WeekRecords, LiveRecord{
					RecordID:   rec.ID,
					StreamID:   rec.StreamID,
					SourceKey:  rec.StreamID,
					Day:        wDay + 1,
					Start:      weekStart,
					End:        weekEnd,
					HasEnd:     true,
					Duration:   weekEnd.Sub(weekStart).Seconds(),
					Value:      valPtr,
					Unit:       unit,
					Title:      title,
					Text:       text,
					Payload:    rec.Payload,
					Provenance: rec.Provenance,
				})
			}
			for i := 0; i < 7; i++ {
				segStart := from
				if edges[i].After(segStart) {
					segStart = edges[i]
				}
				segEnd := end
				if edges[i+1].Before(segEnd) {
					segEnd = edges[i+1]
				}
				if !segEnd.After(segStart) {
					continue
				}
				dur := int(math.Round(segEnd.Sub(segStart).Seconds()))
				if dur <= 0 {
					continue
				}
				bucket.intervals[i] = append(bucket.intervals[i], timeInterval{start: segStart, end: segEnd})
				bucket.records = append(bucket.records, ObservationRecord{
					Day:             i + 1,
					Time:            segStart.Format("15:04"),
					DurationSeconds: &dur,
					Title:           title,
					Text:            text,
					Value:           valPtr,
					Unit:            unit,
				})
				dataset.DayRecords[i] = append(dataset.DayRecords[i], LiveRecord{
					RecordID:   rec.ID,
					StreamID:   rec.StreamID,
					SourceKey:  rec.StreamID,
					Day:        i + 1,
					Start:      segStart,
					End:        segEnd,
					HasEnd:     true,
					Duration:   segEnd.Sub(segStart).Seconds(),
					Value:      valPtr,
					Unit:       unit,
					Title:      title,
					Text:       text,
					Payload:    rec.Payload,
					Provenance: rec.Provenance,
				})
			}
		} else {
			dayIdx := localDayIndex(edges, from)
			if dayIdx < 0 {
				return
			}
			bucket.allTimed = false
			bucket.records = append(bucket.records, ObservationRecord{
				Day:   dayIdx + 1,
				Time:  from.Format("15:04"),
				Title: title,
				Text:  text,
				Value: valPtr,
				Unit:  unit,
			})
			lr := LiveRecord{
				RecordID:   rec.ID,
				StreamID:   rec.StreamID,
				SourceKey:  rec.StreamID,
				Day:        dayIdx + 1,
				Start:      from,
				Value:      valPtr,
				Unit:       unit,
				Title:      title,
				Text:       text,
				Payload:    rec.Payload,
				Provenance: rec.Provenance,
			}
			dataset.WeekRecords = append(dataset.WeekRecords, lr)
			dataset.DayRecords[dayIdx] = append(dataset.DayRecords[dayIdx], lr)
		}
	}

	cursor := ""
	for pageNum := 0; pageNum < 4; pageNum++ {
		page, err := a.UnifiedQuery(ctx, archive, app.UnifiedParams{
			Start:  startISO,
			End:    endISO,
			Limit:  500,
			Cursor: cursor,
		}, false)
		if err != nil {
			break
		}
		for _, rec := range page.Items {
			ingestRecord(rec)
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		cursor = *page.NextCursor
	}
	if carryover, err := a.CarryoverTimeEntries(ctx, edges[0]); err == nil {
		for _, item := range carryover {
			ingestRecord(app.ItemRecord(item))
		}
	}

	// Keep chronological order for first()/last() determinism.
	sortLive := func(list []LiveRecord) {
		slices.SortFunc(list, func(a, b LiveRecord) int {
			if cmp := a.Start.Compare(b.Start); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.RecordID, b.RecordID)
		})
	}
	sortLive(dataset.WeekRecords)
	for i := range dataset.DayRecords {
		sortLive(dataset.DayRecords[i])
	}

	return dataset, buckets, latest, nil
}

func applyBucketToMetric(m *Metric, b *liveStreamBucket, measures map[string]Measure) {
	def, _ := resolveMeasure(Data{Measures: measures}, *m)
	summary := def.Summary
	if summary == "" {
		summary = "sum"
	}
	if NormalizeScope(m.Scope) == "weekly" {
		if def.Unit == "s" {
			var allIvs []timeInterval
			for d := 0; d < 7; d++ {
				allIvs = append(allIvs, b.intervals[d]...)
			}
			if len(allIvs) > 0 {
				v := math.Round(mergedSeconds(allIvs))
				m.Value = &v
				return
			}
		}
		vals := make([]*float64, 0, len(b.records))
		for _, r := range b.records {
			if r.Value != nil {
				vals = append(vals, r.Value)
			}
		}
		if len(vals) > 0 {
			m.Value = Summarize(vals, summary)
		} else if len(b.records) > 0 {
			v := float64(len(b.records))
			m.Value = &v
		}
		return
	}

	if len(m.Values) < 7 {
		padded := make([]*float64, 7)
		copy(padded, m.Values)
		m.Values = padded
	}
	var byDay [7][]ObservationRecord
	for _, r := range b.records {
		if r.Day >= 1 && r.Day <= 7 {
			byDay[r.Day-1] = append(byDay[r.Day-1], r)
		}
	}
	for day := 0; day < 7; day++ {
		recs := byDay[day]
		if len(recs) == 0 {
			continue
		}
		if def.Unit == "s" && len(b.intervals[day]) > 0 {
			v := math.Round(mergedSeconds(b.intervals[day]))
			m.Values[day] = &v
			continue
		}
		vals := make([]*float64, 0, len(recs))
		for _, r := range recs {
			if r.Value != nil {
				vals = append(vals, r.Value)
			}
		}
		if len(vals) > 0 {
			m.Values[day] = Summarize(vals, summary)
		} else {
			v := float64(len(recs))
			m.Values[day] = &v
		}
	}
}

func populateWeekMeasuresAndReadings(data *Data, allMeasures map[string]Measure, week Week, liveRec *RecordsFile) {
	addMeasure := func(key string) {
		if def, ok := allMeasures[key]; ok {
			data.Measures[key] = def
		}
	}
	weekMeasures := make(map[string]Measure, len(week.Metrics))
	for _, m := range week.Metrics {
		if def, ok := allMeasures[m.Key]; ok {
			data.Measures[m.Key] = def
		}
		if def, ok := resolveMeasure(Data{Measures: allMeasures}, m); ok {
			weekMeasures[m.Key] = def
			if _, exists := data.Measures[m.Key]; !exists {
				data.Measures[m.Key] = def
			}
		} else {
			addMeasure(m.Key)
		}
	}
	for _, k := range week.HighlightedMetrics {
		addMeasure(k)
	}
	for _, k := range week.AllDataMetrics {
		addMeasure(k)
	}
	if liveRec != nil {
		for i := range liveRec.Sources {
			src := &liveRec.Sources[i]
			def, ok := weekMeasures[src.Metric]
			if !ok {
				def, ok = data.Measures[src.Metric]
			}
			if !ok {
				continue
			}
			var daily [7][]*float64
			for _, r := range src.Records {
				if r.Day >= 1 && r.Day <= 7 && r.Value != nil {
					daily[r.Day-1] = append(daily[r.Day-1], r.Value)
				}
			}
			src.Readings = make([]*float64, 7)
			for day, values := range daily {
				src.Readings[day] = Summarize(values, def.Summary)
			}
		}
	}
}

func projectLiveWeek(
	ctx context.Context,
	a *app.App,
	archive *ingest.Archive,
	streamLabels map[string]string,
	measures map[string]Measure,
	weekID string,
	loc *time.Location,
	now time.Time,
	cutoff time.Time,
	week *Week,
	saved *RecordsFile,
) (*RecordsFile, time.Time) {
	dataset, buckets, latest, err := collectWeekData(ctx, a, archive, streamLabels, measures, weekID, loc, now, cutoff)
	if err != nil {
		return saved, time.Time{}
	}

	// Determine which metric keys are allowed to project raw observation records
	// (strictly matching Highlighted data ∪ All data; default falls back to week.Metrics).
	resultKeys := make([]string, 0, len(week.Metrics))
	metricByKey := make(map[string]*Metric, len(week.Metrics))
	for mi := range week.Metrics {
		m := &week.Metrics[mi]
		if k := strings.TrimSpace(m.Key); k != "" {
			resultKeys = append(resultKeys, k)
			metricByKey[k] = m
		}
	}
	highlightKeys := week.HighlightedMetrics
	if len(highlightKeys) == 0 {
		highlightKeys = resultKeys
	}
	allDataKeys := week.AllDataMetrics
	if len(allDataKeys) == 0 {
		allDataKeys = append(slices.Clone(resultKeys), highlightKeys...)
	}
	observationOrder := make([]string, 0, len(highlightKeys)+len(allDataKeys))
	observationMetrics := make(map[string]bool, len(highlightKeys)+len(allDataKeys))
	addObsKey := func(raw string) {
		k := strings.TrimSpace(raw)
		if k == "" || observationMetrics[k] {
			return
		}
		observationMetrics[k] = true
		observationOrder = append(observationOrder, k)
	}
	for _, k := range highlightKeys {
		addObsKey(k)
	}
	for _, k := range allDataKeys {
		addObsKey(k)
	}

	filterSaved := func(coveredMetric, coveredName map[string]bool) []ObservationSource {
		if saved == nil {
			return nil
		}
		var out []ObservationSource
		for _, src := range saved.Sources {
			if src.Metric == "" || !observationMetrics[src.Metric] {
				continue
			}
			if coveredMetric[src.Metric] || coveredName[src.Name] {
				continue
			}
			out = append(out, src)
		}
		return out
	}

	// Bind non-formula live streams strictly by explicit metric.Stream or metric.Key == streamID.
	// Never implicitly hijack an unbound duration metric to time_entries.
	directMetricBucket := map[string]*liveStreamBucket{}
	for mi := range week.Metrics {
		m := &week.Metrics[mi]
		if nonBlank(m.Formula) {
			continue
		}
		target := strings.TrimSpace(m.Stream)
		if target == "" {
			target = strings.TrimSpace(m.Key)
		}
		if b := buckets[target]; b != nil && len(b.records) > 0 {
			directMetricBucket[m.Key] = b
			applyBucketToMetric(m, b, measures)
		}
	}

	// Evaluate all formula metrics (even when buckets is empty, e.g. count("git") -> 0 on started days/weeks),
	// capturing the exact filtered LiveRecords matched by each formula for scoped observation drilldown.
	hasFormula := false
	for _, m := range week.Metrics {
		if nonBlank(m.Formula) {
			hasFormula = true
			break
		}
	}
	formulaMatched := map[string][]LiveRecord{}
	formulaMetricKeys := map[string]bool{}
	if hasFormula {
		evalResults := EvaluateWeekMetrics(dataset, measures, week.Metrics)
		for mi := range week.Metrics {
			m := &week.Metrics[mi]
			if !nonBlank(m.Formula) || evalResults[mi].Error != "" {
				continue
			}
			formulaMetricKeys[m.Key] = true
			formulaMatched[m.Key] = evalResults[mi].MatchedRecords
			if NormalizeScope(m.Scope) == "weekly" {
				m.Value = evalResults[mi].Value
				m.Values = nil
			} else {
				m.Values = evalResults[mi].Values
			}
		}
	}

	coveredMetric := map[string]bool{}
	coveredName := map[string]bool{}
	for k := range formulaMetricKeys {
		// Live formula metrics are always authoritative for their own observations;
		// never fall back to stale saved records when a filtered formula matches zero items.
		coveredMetric[k] = true
	}

	if len(buckets) == 0 {
		filtered := filterSaved(coveredMetric, coveredName)
		if len(filtered) == 0 {
			week.Observations = ""
			return nil, time.Time{}
		}
		week.Observations = "assets/records/" + weekID + ".json"
		return &RecordsFile{Week: weekID, Sources: filtered}, time.Time{}
	}

	sortObservationRecords := func(recs []ObservationRecord) []ObservationRecord {
		cp := slices.Clone(recs)
		slices.SortFunc(cp, func(a, b ObservationRecord) int {
			if a.Day != b.Day {
				return a.Day - b.Day
			}
			if a.Time != b.Time {
				return strings.Compare(a.Time, b.Time)
			}
			return strings.Compare(a.Title, b.Title)
		})
		return cp
	}

	metricDisplayName := func(metricKey string) string {
		if m, ok := metricByKey[metricKey]; ok {
			if def, ok := resolveMeasure(Data{Measures: measures}, *m); ok && nonBlank(def.Name) {
				return def.Name
			}
			if nonBlank(m.Name) {
				return strings.TrimSpace(m.Name)
			}
		}
		if def, ok := measures[metricKey]; ok && nonBlank(def.Name) {
			return def.Name
		}
		return metricKey
	}

	sources := make([]ObservationSource, 0, len(observationOrder))
	for _, metricKey := range observationOrder {
		if formulaMetricKeys[metricKey] {
			recs, allTimed := liveRecordsToObservations(dataset.Edges, formulaMatched[metricKey], metricKey)
			if len(recs) == 0 {
				continue
			}
			summary := "count"
			if allTimed {
				summary = "duration"
			}
			name := metricDisplayName(metricKey)
			coveredMetric[metricKey] = true
			coveredName[name] = true
			sources = append(sources, ObservationSource{
				Name:    name,
				Metric:  metricKey,
				Summary: summary,
				Records: recs,
			})
			continue
		}

		b := directMetricBucket[metricKey]
		if b == nil {
			// Only fall back to a bucket matching metricKey when the metric is not explicitly bound
			// to a different stream (e.g. a Highlighted/All-data column added directly by stream/metric key).
			if m, ok := metricByKey[metricKey]; !ok || (strings.TrimSpace(m.Stream) == "" || strings.TrimSpace(m.Stream) == metricKey) {
				b = buckets[metricKey]
			}
		}
		if b == nil || len(b.records) == 0 {
			continue
		}
		summary := "count"
		if b.allTimed {
			summary = "duration"
		}
		coveredMetric[metricKey] = true
		coveredName[b.name] = true
		sources = append(sources, ObservationSource{
			Name:    b.name,
			Metric:  metricKey,
			Summary: summary,
			Records: sortObservationRecords(b.records),
		})
	}
	sources = append(sources, filterSaved(coveredMetric, coveredName)...)
	if len(sources) == 0 {
		week.Observations = ""
		return nil, latest
	}
	week.Observations = "assets/records/" + weekID + ".json"
	return &RecordsFile{Week: weekID, Sources: sources}, latest
}

func liveRecordsToObservations(edges [8]time.Time, records []LiveRecord, fallbackTitle string) ([]ObservationRecord, bool) {
	if len(records) == 0 {
		return nil, false
	}
	seen := make(map[string]bool, len(records))
	out := make([]ObservationRecord, 0, len(records))
	allTimed := true
	for _, r := range records {
		title := firstNonBlank(r.Title, r.SourceKey, fallbackTitle)
		if r.HasEnd && r.End.After(r.Start) {
			for i := 0; i < 7; i++ {
				segStart := r.Start
				if edges[i].After(segStart) {
					segStart = edges[i]
				}
				segEnd := r.End
				if edges[i+1].Before(segEnd) {
					segEnd = edges[i+1]
				}
				if !segEnd.After(segStart) {
					continue
				}
				dur := int(math.Round(segEnd.Sub(segStart).Seconds()))
				if dur <= 0 {
					continue
				}
				key := "t|" + r.SourceKey + "|" + r.RecordID + "|" + strconv.Itoa(i+1) + "|" + strconv.FormatInt(segStart.UnixNano(), 10) + "|" + strconv.FormatInt(segEnd.UnixNano(), 10)
				if seen[key] {
					continue
				}
				seen[key] = true
				d := dur
				out = append(out, ObservationRecord{
					Day:             i + 1,
					Time:            segStart.Format("15:04"),
					DurationSeconds: &d,
					Title:           title,
					Text:            r.Text,
					Value:           r.Value,
					Unit:            r.Unit,
				})
			}
			continue
		}
		dayIdx := r.Day - 1
		if dayIdx < 0 || dayIdx >= 7 {
			dayIdx = localDayIndex(edges, r.Start)
		}
		if dayIdx < 0 || dayIdx >= 7 {
			continue
		}
		key := "p|" + r.SourceKey + "|" + r.RecordID + "|" + strconv.Itoa(dayIdx+1) + "|" + strconv.FormatInt(r.Start.UnixNano(), 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		allTimed = false
		out = append(out, ObservationRecord{
			Day:   dayIdx + 1,
			Time:  r.Start.Format("15:04"),
			Title: title,
			Text:  r.Text,
			Value: r.Value,
			Unit:  r.Unit,
		})
	}
	slices.SortFunc(out, func(a, b ObservationRecord) int {
		if a.Day != b.Day {
			return a.Day - b.Day
		}
		if a.Time != b.Time {
			return strings.Compare(a.Time, b.Time)
		}
		return strings.Compare(a.Title, b.Title)
	})
	return out, allTimed && len(out) > 0
}

func mergedSeconds(intervals []timeInterval) float64 {
	if len(intervals) == 0 {
		return 0
	}
	sorted := slices.Clone(intervals)
	slices.SortFunc(sorted, func(a, b timeInterval) int {
		return a.start.Compare(b.start)
	})
	curStart, curEnd := sorted[0].start, sorted[0].end
	total := 0.0
	for _, iv := range sorted[1:] {
		if !iv.start.After(curEnd) {
			if iv.end.After(curEnd) {
				curEnd = iv.end
			}
			continue
		}
		total += curEnd.Sub(curStart).Seconds()
		curStart, curEnd = iv.start, iv.end
	}
	total += curEnd.Sub(curStart).Seconds()
	return total
}

func localDayIndex(edges [8]time.Time, t time.Time) int {
	for i := 0; i < 7; i++ {
		if !t.Before(edges[i]) && t.Before(edges[i+1]) {
			return i
		}
	}
	return -1
}

func parseTimestamp(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func stringField(m model.Object, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func nestedFields(payload model.Object) model.Object {
	if payload == nil {
		return nil
	}
	if f, ok := payload["fields"].(model.Object); ok {
		return f
	}
	return nil
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if nonBlank(v) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func extractRecordTitle(payload model.Object, fallback string) string {
	fields := nestedFields(payload)
	return firstNonBlank(
		stringField(payload, "title"),
		stringField(fields, "title"),
		stringField(payload, "summary"),
		stringField(payload, "project"),
		stringField(fields, "project"),
		stringField(payload, "label"),
		fallback,
	)
}

func extractRecordText(payload model.Object) string {
	fields := nestedFields(payload)
	return firstNonBlank(
		stringField(payload, "body"),
		stringField(payload, "text"),
		stringField(payload, "description"),
		stringField(fields, "body"),
	)
}

func extractRecordValue(payload model.Object) (float64, bool) {
	for _, obj := range []model.Object{payload, nestedFields(payload)} {
		if obj == nil {
			continue
		}
		if v, ok := numericValue(obj["value"]); ok {
			return v, true
		}
	}
	return 0, false
}

func extractRecordUnit(payload model.Object) string {
	fields := nestedFields(payload)
	return firstNonBlank(stringField(payload, "unit"), stringField(fields, "unit"))
}

func numericValue(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, isFinite(x)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil && isFinite(f)
	case string:
		if strings.TrimSpace(x) == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && isFinite(f)
	default:
		return 0, false
	}
}

func firstParagraph(s string) string {
	parts := strings.SplitN(strings.TrimSpace(s), "\n\n", 2)
	return strings.TrimSpace(parts[0])
}

func discoverStreamMeasures(streams []model.Definition) map[string]Measure {
	out := make(map[string]Measure, len(streams))
	for _, def := range streams {
		if def.ID == "" || def.ID == "hypotheses" {
			continue
		}
		if def.ID == "time_entries" {
			out["time_entries"] = Measure{
				Name:    firstNonBlank(def.Label, "Time"),
				Unit:    "s",
				Summary: "sum",
				Chart:   "bar",
			}
			continue
		}
		if len(def.Metrics) > 0 {
			for _, m := range def.Metrics {
				if !nonBlank(m.Key) {
					continue
				}
				key := def.ID + ":" + m.Key
				summary := strings.ToLower(strings.TrimSpace(m.Aggregate))
				if _, ok := validSummaries[summary]; !ok {
					summary = "sum"
				}
				chart := DefaultChart(summary, "daily")
				out[key] = Measure{
					Name:    firstNonBlank(m.Label, m.Key),
					Unit:    strings.TrimSpace(m.Unit),
					Summary: summary,
					Chart:   chart,
				}
			}
			continue
		}
		summary := "sum"
		for _, calc := range def.Calculations {
			if strings.EqualFold(calc.ID, "mean") {
				summary = "mean"
				break
			}
		}
		chart := "bar"
		if summary == "mean" {
			chart = "line"
		}
		out[def.ID] = Measure{
			Name:    firstNonBlank(def.Label, def.ID),
			Unit:    strings.TrimSpace(def.Unit),
			Summary: summary,
			Chart:   chart,
		}
	}
	return out
}

func toAny(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(b, &out)
	return out, err
}
