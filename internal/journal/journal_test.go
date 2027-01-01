package journal

import (
	"archive/zip"
	"bytes"
	"context"
	"image/png"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func f64(v float64) *float64 { return &v }

func TestISOWeekMathAndNewYear(t *testing.T) {
	m, err := Monday("2026-w53")
	if err != nil {
		t.Fatalf("2026-w53 should be valid: %v", err)
	}
	if got := m.Format("2006-01-02"); got != "2026-12-28" {
		t.Fatalf("2026-w53 monday = %s, want 2026-12-28", got)
	}
	if got := WeekID(m); got != "2026-w53" {
		t.Fatalf("WeekID(2026-12-28) = %s, want 2026-w53", got)
	}
	if _, err := Monday("2025-w53"); err == nil {
		t.Fatal("2025-w53 should be invalid")
	}
	m2027, err := Monday("2027-w01")
	if err != nil || m2027.Format("2006-01-02") != "2027-01-04" {
		t.Fatalf("2027-w01 monday = %v, %v", m2027, err)
	}
}

func TestWeeklyHypothesisLoadAndPublicArtifacts(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}

	// Configure weekly measures via standard journal preferences.
	cfg := SiteConfig{
		Site:       "https://open-source-life.com/",
		Repository: "https://github.com/open-source-life/open-source-life",
		Author:     "Researcher",
		Email:      "researcher@example.com",
		Days:       []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		TimeZone:   "UTC",
		Measures: map[string]Measure{
			"focus_time": {Name: "Focus time", Unit: "s", Summary: "sum", Chart: "bar"},
		},
	}
	if _, err := a.Store.DB.ExecContext(ctx, "INSERT INTO preferences(key,json) VALUES(?,?)",
		prefKey, app.JSON(model.Object{"revision": "pref-1", "value": cfg})); err != nil {
		t.Fatal(err)
	}

	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	goal := float64(3600)
	week := Week{
		Title:      "Weekly Focus Protocol",
		Hypothesis: "Single-tasking raises daily focus time.",
		Method:     "Work in uninterrupted blocks and log sessions.",
		Metrics: []Metric{{
			Key:         "focus_time",
			DailyTarget: &DailyTarget{Series: []float64{goal, goal, goal, goal, goal, goal, 0}},
			Values:      []*float64{f64(4200), nil, nil, nil, nil, nil, nil},
			Baseline: [][]*float64{
				{f64(1800), f64(2400), f64(1800), f64(2400), f64(1800), f64(2400), nil},
				{f64(2000), f64(2200), f64(2000), f64(2200), f64(2000), f64(2200), nil},
			},
		}},
	}
	rec := &RecordsFile{
		Week: "2026-w51",
		Sources: []ObservationSource{{
			Name:    "Time",
			Metric:  "focus_time",
			Records: []ObservationRecord{{Day: 0, Time: "09:00", Title: "Deep work"}},
		}},
	}
	updated := "2026-12-14T17:00:00Z"
	item, err := WeekToItem("2026-w51", week, rec, def, &updated)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}

	data, records, err := Load(ctx, a, nil, "https://open-source-life.com", time.Date(2026, 12, 14, 17, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	j, err := Parse(data, time.Date(2026, 12, 14, 17, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if j.Latest.ID != "2026-w51" || j.Latest.Title != "Weekly Focus Protocol" {
		t.Fatalf("unexpected latest week: %+v", j.Latest)
	}
	if j.Label != "This week’s hypothesis" {
		t.Fatalf("label = %q, want This week’s hypothesis", j.Label)
	}
	if len(j.BaselineOrder) != 2 || j.BaselineOrder[0] != "2026-w49" || j.BaselineOrder[1] != "2026-w50" {
		t.Fatalf("unexpected baseline pages: %v", j.BaselineOrder)
	}
	if j.Latest.Metrics[0].DaysMet == nil || *j.Latest.Metrics[0].DaysMet != 1 || j.Latest.Metrics[0].GoalDays != 6 {
		t.Fatalf("unexpected metric score: %+v", j.Latest.Metrics[0])
	}

	// Verify ZIP contains only the requested week + its observations.
	var zipBuf bytes.Buffer
	if err := WriteWeekZip(&zipBuf, data, "2026-w51", records["2026-w51"], nil); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["2026-w51-data.json"] || !names["assets/records/2026-w51.json"] {
		t.Fatalf("unexpected zip entries: %v", names)
	}

	// Verify robots, sitemap, llms, and SEO meta.
	if !strings.Contains(RobotsTxt(data), "Sitemap: https://open-source-life.com/sitemap.xml") {
		t.Fatalf("unexpected robots.txt: %s", RobotsTxt(data))
	}
	sitemap := SitemapXML(j)
	for _, want := range []string{"https://open-source-life.com/", "https://open-source-life.com/2026-w51/", "https://open-source-life.com/2026-w49/"} {
		if !strings.Contains(sitemap, "<loc>"+want+"</loc>") {
			t.Fatalf("sitemap missing %s", want)
		}
	}
	llms := LlmsTxt(j, records)
	if !strings.Contains(llms, "2026-w51 — Weekly Focus Protocol") || strings.Contains(llms, "2026-w51-data.zip") {
		t.Fatalf("unexpected llms.txt: %s", llms)
	}
	meta, ok := MetaForRoute(j, "2026-w51")
	if !ok || meta.OGType != "article" || !strings.Contains(meta.JSONLD, `"@type":"BlogPosting"`) {
		t.Fatalf("unexpected week meta: %+v", meta)
	}
	baseMeta, ok := MetaForRoute(j, "2026-w49")
	if !ok || !strings.HasPrefix(baseMeta.Title, "Baseline — 2026-w49") {
		t.Fatalf("unexpected baseline meta: %+v", baseMeta)
	}

	// Verify fallback 1600x900 PNG renders cleanly without Chrome.
	t.Setenv("OSL_DISABLE_CHROME_PNG", "1")
	pngBytes, err := RenderPostPNG(ctx, t.TempDir(), j, "2026-w51", records["2026-w51"], nil)
	if err != nil {
		t.Fatal(err)
	}
	cfgPNG, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || cfgPNG.Width != 1600 || cfgPNG.Height != 900 {
		t.Fatalf("unexpected PNG dimensions: %dx%d (%v)", cfgPNG.Width, cfgPNG.Height, err)
	}
}

func TestLiveStreamProjectionForWeek(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}

	cfg := SiteConfig{
		Site:       "https://open-source-life.com/",
		Repository: "https://github.com/open-source-life/open-source-life",
		Author:     "Researcher",
		Email:      "researcher@example.com",
		Days:       []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		TimeZone:   "UTC",
		Measures: map[string]Measure{
			"focus_time": {Name: "Focus time", Unit: "s", Summary: "sum", Chart: "bar"},
		},
	}
	if _, err := a.Store.DB.ExecContext(ctx, "INSERT INTO preferences(key,json) VALUES(?,?)",
		prefKey, app.JSON(model.Object{"revision": "pref-live", "value": cfg})); err != nil {
		t.Fatal(err)
	}

	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	// Week 2026-w51: Mon 2026-12-14 through Sun 2026-12-20.
	// Leave Monday nil (computed live from time_entries), set Wednesday manually (preserved).
	week := Week{
		Title:      "Live Streaming Study",
		Hypothesis: "Streams project directly without SyncWeek.",
		Method:     "Track time and write notes.",
		Metrics: []Metric{
			{Key: "focus_time", Stream: "time_entries", Values: []*float64{nil, nil, f64(1800), nil, nil, nil, nil}},
		},
	}
	item, err := WeekToItem("2026-w51", week, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}

	// Stream two overlapping Monday time entries (09:00-10:00 and 09:30-10:30 -> 90m = 5400s merged)
	// plus an entry crossing Mon->Tue midnight (23:30-00:30 -> +1800s Mon, +1800s Tue).
	for _, op := range []model.Operation{
		{
			ID: "op-t1", DeviceID: "dev", Kind: "item.create", ItemID: "te-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T10:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{"title": "Block A", "start_time": "2026-12-14T09:00:00Z", "end_time": "2026-12-14T10:00:00Z"},
			},
		},
		{
			ID: "op-t2", DeviceID: "dev", Kind: "item.create", ItemID: "te-2", SchemaVersion: 1,
			EditedAt: "2026-12-14T10:30:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{"title": "Block B", "start_time": "2026-12-14T09:30:00Z", "end_time": "2026-12-14T10:30:00Z"},
			},
		},
		{
			ID: "op-t3", DeviceID: "dev", Kind: "item.create", ItemID: "te-3", SchemaVersion: 1,
			EditedAt: "2026-12-15T00:30:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{"title": "Late session", "start_time": "2026-12-14T23:30:00Z", "end_time": "2026-12-15T00:30:00Z"},
			},
		},
	} {
		if _, err := a.Apply(ctx, op); err != nil {
			t.Fatalf("apply %s: %v", op.ID, err)
		}
	}

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	data, records, err := Load(ctx, a, nil, "https://open-source-life.com", now)
	if err != nil {
		t.Fatal(err)
	}
	w := data.Weeks["2026-w51"]
	if w.Observations != "assets/records/2026-w51.json" {
		t.Fatalf("observations = %q, want assets/records/2026-w51.json", w.Observations)
	}
	// Monday = 5400 + 1800 = 7200s, Tuesday = 1800s, Wednesday = preserved 1800s.
	focusVals := w.Metrics[0].Values
	if focusVals[0] == nil || *focusVals[0] != 7200 {
		t.Fatalf("mon focus = %v, want 7200", focusVals[0])
	}
	if focusVals[1] == nil || *focusVals[1] != 1800 {
		t.Fatalf("tue focus = %v, want 1800", focusVals[1])
	}
	if focusVals[2] == nil || *focusVals[2] != 1800 {
		t.Fatalf("wed focus = %v, want preserved 1800", focusVals[2])
	}

	rec := records["2026-w51"]
	if rec == nil || len(rec.Sources) != 1 {
		t.Fatalf("unexpected live records: %+v", rec)
	}
	if _, err := Parse(data, now); err != nil {
		t.Fatalf("live journal failed validation: %v", err)
	}
}

func TestJournalDefaultsEmailEmptyUntilSetInPreferences(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}
	cfg := SiteConfig{
		Measures: map[string]Measure{
			"focus_time": {Name: "Focus time", Unit: "s", Summary: "sum"},
		},
	}
	if _, err := a.Store.DB.ExecContext(ctx, "INSERT INTO preferences(key,json) VALUES(?,?)",
		prefKey, app.JSON(model.Object{"revision": "pref-empty-email", "value": cfg})); err != nil {
		t.Fatal(err)
	}
	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	item, err := WeekToItem("2026-w51", Week{
		Title:      "No Email Yet",
		Hypothesis: "Journal works without a default email.",
		Method:     "Track sessions.",
		Metrics:    []Metric{{Key: "focus_time", Values: []*float64{f64(600), nil, nil, nil, nil, nil, nil}}},
	}, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	data, _, err := Load(ctx, a, nil, "https://open-source-life.com", now)
	if err != nil {
		t.Fatal(err)
	}
	if data.Email != "" {
		t.Fatalf("default email = %q, want empty", data.Email)
	}
	if _, err := Parse(data, now); err != nil {
		t.Fatalf("Parse failed without email: %v", err)
	}
}

func TestDynamicStreamMeasuresAndCollectorMetricProjection(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}

	// Register a custom collector stream declaring its own metrics (no hardcoded focus_time).
	if err := a.StoreDefinition(ctx, model.Definition{
		ID:                "wearable",
		DefinitionVersion: 1,
		Label:             "Wearable",
		SchemaRef:         "archive.record.v1",
		Origin:            "authored",
		Fields: []model.Field{
			{Path: "title", Label: "Title", Type: "string", Editable: true},
			{Path: "recorded_at", Label: "Recorded at", Type: "datetime", TimeRole: "start", Editable: true},
			{Path: "metrics", Label: "Metrics", Type: "object", Editable: true},
		},
		Display: model.Display{Renderer: "generic", TitleField: "title"},
		Metrics: []model.MetricDefinition{
			{Key: "heartrate", Label: "Heart rate", Unit: "bpm", Aggregate: "mean", Group: "pulse"},
			{Key: "steps", Label: "Steps", Unit: "steps", Aggregate: "sum"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := a.StoreDefinition(ctx, model.Definition{
		ID:                "private_notes",
		DefinitionVersion: 1,
		Label:             "Private notes",
		SchemaRef:         "archive.record.v1",
		Origin:            "authored",
		Fields: []model.Field{
			{Path: "title", Label: "Title", Type: "string", Editable: true},
		},
		Display: model.Display{Renderer: "generic", TitleField: "title"},
	}); err != nil {
		t.Fatal(err)
	}

	// Create a weekly hypothesis referencing dynamically discovered stream/collector metrics,
	// plus explicitly selecting wearable:steps ONLY for Highlighted data / All data (while leaving
	// private_notes unselected so it must never leak into public data or All data).
	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	item, err := WeekToItem("2026-w51", Week{
		Title:      "Dynamic Metrics Study",
		Hypothesis: "Collector metrics project without hardcoded defaults.",
		Method:     "Wear sensor and track time.",
		Metrics: []Metric{
			{Key: "wearable:heartrate", Values: []*float64{nil, nil, nil, nil, nil, nil, nil}},
			{Key: "time_entries", Values: []*float64{nil, nil, nil, nil, nil, nil, nil}},
		},
		HighlightedMetrics: []string{"wearable:heartrate", "wearable:steps"},
		AllDataMetrics:     []string{"time_entries", "wearable:heartrate"},
	}, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}

	// Add two Monday wearable readings (60 and 72 bpm -> mean 66), one Monday time entry (3600s),
	// and an unselected Monday observation item that must NOT leak into All data.
	for _, op := range []model.Operation{
		{
			ID: "op-w-1", DeviceID: "dev", Kind: "item.create", ItemID: "w-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T08:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "wearable", "definition_version": 1,
				"fields": model.Object{
					"title":       "Morning pulse",
					"recorded_at": "2026-12-14T08:00:00Z",
					"metrics": []model.Object{
						{"key": "heartrate", "label": "Heart rate", "unit": "bpm", "aggregate": "mean", "value": 60},
						{"key": "steps", "label": "Steps", "unit": "steps", "aggregate": "sum", "value": 1200},
					},
				},
			},
		},
		{
			ID: "op-w-2", DeviceID: "dev", Kind: "item.create", ItemID: "w-2", SchemaVersion: 1,
			EditedAt: "2026-12-14T20:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "wearable", "definition_version": 1,
				"fields": model.Object{
					"title":       "Evening pulse",
					"recorded_at": "2026-12-14T20:00:00Z",
					"metrics":     model.Object{"heartrate": 72, "steps": 4800},
				},
			},
		},
		{
			ID: "op-te-dyn", DeviceID: "dev", Kind: "item.create", ItemID: "te-dyn-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T11:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{"title": "Study block", "start_time": "2026-12-14T10:00:00Z", "end_time": "2026-12-14T11:00:00Z"},
			},
		},
		{
			ID: "op-note-private", DeviceID: "dev", Kind: "item.create", ItemID: "note-priv-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T12:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "private_notes", "definition_version": 1,
				"fields": model.Object{"title": "Private note"},
			},
		},
	} {
		if _, err := a.Apply(ctx, op); err != nil {
			t.Fatalf("apply %s: %v", op.ID, err)
		}
	}

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	data, records, err := Load(ctx, a, nil, "https://open-source-life.com", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := data.Measures["focus_time"]; ok {
		t.Fatalf("unexpected hardcoded focus_time measure in %+v", data.Measures)
	}
	if _, ok := data.Measures["private_notes"]; ok {
		t.Fatalf("unselected private_notes stream leaked into public data.Measures: %+v", data.Measures)
	}
	hrMeasure, ok := data.Measures["wearable:heartrate"]
	if !ok || hrMeasure.Unit != "bpm" || hrMeasure.Summary != "mean" || hrMeasure.Chart != "line" {
		t.Fatalf("unexpected discovered heartrate measure: %+v (ok=%v)", hrMeasure, ok)
	}
	stepsMeasure, ok := data.Measures["wearable:steps"]
	if !ok || stepsMeasure.Unit != "steps" || stepsMeasure.Summary != "sum" {
		t.Fatalf("unexpected discovered steps measure (selected for Highlighted data): %+v (ok=%v)", stepsMeasure, ok)
	}
	teMeasure, ok := data.Measures["time_entries"]
	if !ok || teMeasure.Unit != "s" || teMeasure.Summary != "sum" {
		t.Fatalf("unexpected discovered time_entries measure: %+v (ok=%v)", teMeasure, ok)
	}

	w := data.Weeks["2026-w51"]
	if w.Metrics[0].Values[0] == nil || *w.Metrics[0].Values[0] != 66 {
		t.Fatalf("mon heartrate = %v, want 66 (mean of 60 and 72)", w.Metrics[0].Values[0])
	}
	if w.Metrics[1].Values[0] == nil || *w.Metrics[1].Values[0] != 3600 {
		t.Fatalf("mon time_entries = %v, want 3600", w.Metrics[1].Values[0])
	}
	if len(w.HighlightedMetrics) != 2 || w.HighlightedMetrics[1] != "wearable:steps" {
		t.Fatalf("highlightedMetrics = %v, want [wearable:heartrate wearable:steps]", w.HighlightedMetrics)
	}
	if len(w.AllDataMetrics) != 2 || w.AllDataMetrics[0] != "time_entries" {
		t.Fatalf("allDataMetrics = %v, want [time_entries wearable:heartrate]", w.AllDataMetrics)
	}
	// Ensure ONLY admin-selected metrics appear in records["2026-w51"].Sources (never unselected observations or bare wearable).
	rec := records["2026-w51"]
	if rec == nil {
		t.Fatal("expected records for 2026-w51")
	}
	seenMetrics := map[string]bool{}
	for _, src := range rec.Sources {
		if src.Metric == "" || src.Metric == "private_notes" || src.Metric == "wearable" {
			t.Fatalf("unselected source leaked into public records: %+v", src)
		}
		seenMetrics[src.Metric] = true
	}
	for _, want := range []string{"wearable:heartrate", "wearable:steps", "time_entries"} {
		if !seenMetrics[want] {
			t.Fatalf("selected metric %q missing from records sources: %+v", want, rec.Sources)
		}
	}
	if _, err := Parse(data, now); err != nil {
		t.Fatalf("Parse failed for dynamic measures: %v", err)
	}
}

func TestSummaryMissingZeroAndFractional(t *testing.T) {
	if Summarize([]*float64{nil, nil}, "sum") != nil {
		t.Fatal("missing readings must stay missing")
	}
	for _, tc := range []struct {
		kind   string
		values []*float64
		want   float64
	}{
		{"sum", []*float64{f64(0), nil, f64(0)}, 0},
		{"mean", []*float64{f64(1), f64(2), nil}, 1.5},
		{"last", []*float64{f64(1.25), f64(2.75)}, 2.75},
		{"min", []*float64{f64(5), f64(1), f64(9)}, 1},
		{"max", []*float64{f64(5), f64(1), f64(9)}, 9},
		{"median", []*float64{f64(5), f64(1), f64(9), f64(3)}, 4},
		{"count", []*float64{f64(5), f64(1), nil, f64(3)}, 3},
		{"first", []*float64{f64(5), f64(1)}, 5},
	} {
		if got := Summarize(tc.values, tc.kind); got == nil || *got != tc.want {
			t.Errorf("%s: %v", tc.kind, got)
		}
	}
}

func TestRunningTimerCarryoverAcrossWeekBoundary(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}
	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-w51 starts Monday 2026-12-14T00:00:00Z.
	week := Week{
		Title:      "Carryover Live Test",
		Hypothesis: "Overnight running timer contributes live seconds into the new week.",
		Method:     "Track time across midnight.",
		Metrics: []Metric{
			{Key: "time_entries", Name: "Time", Unit: "s", Summary: "sum"},
			{Key: "study_formula", Name: "Study formula", Unit: "s", Summary: "sum", Formula: `net_time("time_entries", project="Study")`},
		},
	}
	item, err := WeekToItem("2026-w51", week, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}

	// Start timer Sunday 23:30 UTC (in 2026-w50) and leave it running into Monday 00:15 UTC (in 2026-w51).
	startedAt := time.Date(2026, 12, 13, 23, 30, 0, 0, time.UTC)
	if _, err := a.ChangeTimer(ctx, true, app.TimerCommand{
		Title:     "Late study",
		Project:   "Study",
		StartTime: startedAt.Format(time.RFC3339Nano),
	}, startedAt); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 14, 0, 15, 0, 0, time.UTC)
	data, _, err := Load(ctx, a, nil, "", now)
	if err != nil {
		t.Fatal(err)
	}
	w := data.Weeks["2026-w51"]
	if w.Metrics[0].Values[0] == nil || *w.Metrics[0].Values[0] != 900 {
		t.Fatalf("mon time_entries = %v, want 900s", w.Metrics[0].Values[0])
	}
	if w.Metrics[1].Values[0] == nil || *w.Metrics[1].Values[0] != 900 {
		t.Fatalf("mon formula = %v, want 900s", w.Metrics[1].Values[0])
	}
}

func TestMetricFallbackNameAndIsolatedInlineOverrides(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}

	cfg := SiteConfig{
		Site:       "https://open-source-life.com/",
		Repository: "https://github.com/open-source-life/open-source-life",
		Author:     "Open Source Life",
		Days:       []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		TimeZone:   "Europe/Moscow",
		Measures: map[string]Measure{
			"study": {Name: "Net study time", Unit: "s", Summary: "sum"},
		},
	}
	if _, err := a.Store.DB.ExecContext(ctx, "INSERT INTO preferences(key,json) VALUES(?,?)",
		prefKey, app.JSON(model.Object{"revision": "pref-1", "value": cfg})); err != nil {
		t.Fatal(err)
	}
	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}

	// Older week uses shared "study" definition without inline name.
	w51, err := WeekToItem("2026-w51", Week{
		Title:      "Baseline Study",
		Hypothesis: "Track study time.",
		Method:     "Use stopwatch.",
		Metrics: []Metric{
			{Key: "study", Values: []*float64{f64(3600), nil, nil, nil, nil, nil, nil}},
		},
	}, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, w51); err != nil {
		t.Fatal(err)
	}

	// Newer week overrides "study" name inline AND includes an unregistered metric key with no inline name.
	w53, err := WeekToItem("2026-w53", Week{
		Title:      "Zero-Input 6h Gate",
		Hypothesis: "Eliminate context switching before 6h study.",
		Method:     "Keep phone away until 6h study.",
		Metrics: []Metric{
			{Key: "study", Name: "Study (Project: Edu)", Values: []*float64{nil, nil, nil, nil, nil, nil, nil}},
			{Key: "pre_gate_breaches", DailyTarget: &DailyTarget{Series: []float64{0, 0, 0, 0, 0, 0, 0}}, TargetOp: "<=", Values: []*float64{nil, nil, nil, nil, nil, nil, nil}},
		},
	}, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, w53); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	data, _, err := Load(ctx, a, nil, "", now)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := data.Measures["study"].Name; got != "Net study time" {
		t.Fatalf("shared measure study.Name = %q, want Net study time", got)
	}
	parsed, err := Parse(data, now)
	if err != nil {
		t.Fatalf("Parse failed when custom metric omitted inline name: %v", err)
	}
	byID := map[string]ParsedWeek{}
	for _, w := range parsed.Weeks {
		byID[w.ID] = w
	}
	if got := byID["2026-w51"].Metrics[0].Name; got != "Net study time" {
		t.Fatalf("2026-w51 study name = %q, want Net study time", got)
	}
	if got := byID["2026-w53"].Metrics[0].Name; got != "Study (Project: Edu)" {
		t.Fatalf("2026-w53 study name = %q, want Study (Project: Edu)", got)
	}
	if got := byID["2026-w53"].Metrics[1].Name; got != "pre_gate_breaches" {
		t.Fatalf("2026-w53 fallback name = %q, want pre_gate_breaches", got)
	}
}
