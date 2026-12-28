package journal

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func TestFormulaParserAndEvaluatorComprehensive(t *testing.T) {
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

	// Register custom streams: toggl (timed), git (commits with additions & repo), wearable (numeric metrics).
	for _, def := range []model.Definition{
		{
			ID: "toggl", DefinitionVersion: 1, Label: "Toggl", SchemaRef: "archive.record.v1", Origin: "authored",
			Fields: []model.Field{
				{Path: "title", Label: "Title", Type: "string", Editable: true},
				{Path: "project", Label: "Project", Type: "string", Editable: true},
				{Path: "start_time", Label: "Start", Type: "datetime", TimeRole: "start", Editable: true},
				{Path: "end_time", Label: "End", Type: "datetime", TimeRole: "end", Editable: true},
			},
			Display: model.Display{Renderer: "generic", TitleField: "title"},
		},
		{
			ID: "git", DefinitionVersion: 1, Label: "Git", SchemaRef: "archive.record.v1", Origin: "authored",
			Fields: []model.Field{
				{Path: "title", Label: "Title", Type: "string", Editable: true},
				{Path: "repo", Label: "Repo", Type: "string", Editable: true},
				{Path: "additions", Label: "Additions", Type: "number", Editable: true},
				{Path: "committed_at", Label: "Committed at", Type: "datetime", TimeRole: "start", Editable: true},
			},
			Display: model.Display{Renderer: "generic", TitleField: "title"},
		},
		{
			ID: "wearable", DefinitionVersion: 1, Label: "Wearable", SchemaRef: "archive.record.v1", Origin: "authored",
			Fields: []model.Field{
				{Path: "title", Label: "Title", Type: "string", Editable: true},
				{Path: "recorded_at", Label: "Recorded at", Type: "datetime", TimeRole: "start", Editable: true},
				{Path: "metrics", Label: "Metrics", Type: "object", Editable: true},
			},
			Display: model.Display{Renderer: "generic", TitleField: "title"},
			Metrics: []model.MetricDefinition{
				{Key: "heartrate", Label: "Heart rate", Unit: "bpm", Aggregate: "mean"},
			},
		},
	} {
		if err := a.StoreDefinition(ctx, def); err != nil {
			t.Fatal(err)
		}
	}

	// Week 2026-w51: Mon 2026-12-14 .. Sun 2026-12-20 (UTC).
	// Now = Wed 2026-12-16 18:00 UTC (Mon, Tue, Wed started; Thu..Sun future).
	ops := []model.Operation{
		// Mon Toggl Study 09:00-11:00 (7200s)
		{
			ID: "op-tg-1", DeviceID: "d", Kind: "item.create", ItemID: "tg-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T11:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "toggl", "definition_version": 1,
				"fields": model.Object{"title": "Math reading", "project": "Study", "start_time": "2026-12-14T09:00:00Z", "end_time": "2026-12-14T11:00:00Z"},
			},
		},
		// Mon time_entries overlapping 10:00-12:00 (7200s raw; union with tg-1 = 09:00-12:00 = 10800s net!)
		{
			ID: "op-te-1", DeviceID: "d", Kind: "item.create", ItemID: "te-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T12:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{"title": "Study notes", "project": "Study", "start_time": "2026-12-14T10:00:00Z", "end_time": "2026-12-14T12:00:00Z"},
			},
		},
		// Mon Toggl Admin 14:00-14:30 (1800s, different project)
		{
			ID: "op-tg-2", DeviceID: "d", Kind: "item.create", ItemID: "tg-2", SchemaVersion: 1,
			EditedAt: "2026-12-14T14:30:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "toggl", "definition_version": 1,
				"fields": model.Object{"title": "Email inbox", "project": "Admin", "start_time": "2026-12-14T14:00:00Z", "end_time": "2026-12-14T14:30:00Z"},
			},
		},
		// Tue->Wed midnight crossing Toggl Study 23:30-00:30 (1800s Tue, 1800s Wed; 3600s whole week; 1 record!)
		{
			ID: "op-tg-3", DeviceID: "d", Kind: "item.create", ItemID: "tg-3", SchemaVersion: 1,
			EditedAt: "2026-12-16T00:30:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "toggl", "definition_version": 1,
				"fields": model.Object{"title": "Late math", "project": "Study", "start_time": "2026-12-15T23:30:00Z", "end_time": "2026-12-16T00:30:00Z"},
			},
		},
		// Git commits: 2 on Mon (repos: osl, docs; additions: 100, 40), 1 on Wed (repo: osl; additions: 260)
		{
			ID: "op-git-1", DeviceID: "d", Kind: "item.create", ItemID: "git-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T10:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "git", "definition_version": 1,
				"fields": model.Object{"title": "Add parser", "repo": "osl", "additions": 100, "committed_at": "2026-12-14T10:00:00Z"},
			},
		},
		{
			ID: "op-git-2", DeviceID: "d", Kind: "item.create", ItemID: "git-2", SchemaVersion: 1,
			EditedAt: "2026-12-14T15:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "git", "definition_version": 1,
				"fields": model.Object{"title": "Update README", "repo": "docs", "additions": 40, "committed_at": "2026-12-14T15:00:00Z"},
			},
		},
		{
			ID: "op-git-3", DeviceID: "d", Kind: "item.create", ItemID: "git-3", SchemaVersion: 1,
			EditedAt: "2026-12-16T11:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "git", "definition_version": 1,
				"fields": model.Object{"title": "Formula tests", "repo": "osl", "additions": 260, "committed_at": "2026-12-16T11:00:00Z"},
			},
		},
		// Wearable heartrate readings: Mon [52, 68, 140], Tue [58, 120]
		{
			ID: "op-w-1", DeviceID: "d", Kind: "item.create", ItemID: "w-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T07:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "wearable", "definition_version": 1,
				"fields": model.Object{"title": "Rest", "recorded_at": "2026-12-14T07:00:00Z", "metrics": model.Object{"heartrate": 52}},
			},
		},
		{
			ID: "op-w-2", DeviceID: "d", Kind: "item.create", ItemID: "w-2", SchemaVersion: 1,
			EditedAt: "2026-12-14T12:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "wearable", "definition_version": 1,
				"fields": model.Object{"title": "Walk", "recorded_at": "2026-12-14T12:00:00Z", "metrics": model.Object{"heartrate": 68}},
			},
		},
		{
			ID: "op-w-3", DeviceID: "d", Kind: "item.create", ItemID: "w-3", SchemaVersion: 1,
			EditedAt: "2026-12-14T18:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "wearable", "definition_version": 1,
				"fields": model.Object{"title": "Run", "recorded_at": "2026-12-14T18:00:00Z", "metrics": model.Object{"heartrate": 140}},
			},
		},
		{
			ID: "op-w-4", DeviceID: "d", Kind: "item.create", ItemID: "w-4", SchemaVersion: 1,
			EditedAt: "2026-12-15T08:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "wearable", "definition_version": 1,
				"fields": model.Object{"title": "Morning", "recorded_at": "2026-12-15T08:00:00Z", "metrics": model.Object{"heartrate": 58}},
			},
		},
		{
			ID: "op-w-5", DeviceID: "d", Kind: "item.create", ItemID: "w-5", SchemaVersion: 1,
			EditedAt: "2026-12-15T17:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "wearable", "definition_version": 1,
				"fields": model.Object{"title": "Bike", "recorded_at": "2026-12-15T17:00:00Z", "metrics": model.Object{"heartrate": 120}},
			},
		},
	}
	for _, op := range ops {
		if _, err := a.Apply(ctx, op); err != nil {
			t.Fatalf("apply %s: %v", op.ID, err)
		}
	}

	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)

	metrics := []Metric{
		{
			// Multi-source merged net time filtered by project="Study"
			Key: "net_study", Name: "Net study time", Unit: "s", Summary: "sum", Scope: "daily",
			Formula:     `net_time("toggl", "time_entries", project="Study")`,
			DailyTarget: &DailyTarget{Scalar: f64(3600)},
		},
		{
			// Weekly-only total git commit count (whole week, not per-day!)
			Key: "weekly_commits", Name: "Weekly commits", Unit: "commits", Summary: "count", Scope: "weekly",
			Formula: `count("git")`,
			Target:  f64(3),
		},
		{
			// Weekly distinct repos count
			Key: "weekly_repos", Name: "Active repos", Scope: "weekly",
			Formula: `count_distinct("git", field="repo")`,
		},
		{
			// Weekly total additions using field extraction
			Key: "weekly_additions", Name: "Lines added", Scope: "weekly",
			Formula: `sum("git", field="additions")`,
		},
		{
			// Daily max heart rate with weekly summary = max and upper-bound target <= 150
			Key: "max_hr", Name: "Peak heart rate", Unit: "bpm", Summary: "max", Chart: "line", Scope: "daily",
			Formula:  `max("wearable:heartrate")`,
			Target:   f64(150),
			TargetOp: "<=",
		},
		{
			// Weekly min heart rate
			Key: "min_hr", Name: "Lowest heart rate", Unit: "bpm", Summary: "min", Scope: "weekly",
			Formula: `min("wearable:heartrate")`,
		},
		{
			// Weekly days meeting >= 1h net study using days_where + duration literal
			Key: "study_days", Name: "Days >= 1h study", Unit: "days", Scope: "weekly",
			Formula: `days_where(net_time("toggl", "time_entries", project="Study") >= 1h)`,
		},
		{
			// Cross-metric derived ratio: additions per study hour (rounded to 1 decimal)
			Key: "additions_per_hr", Name: "Lines per study hour", Scope: "weekly",
			Formula: `round(metric("weekly_additions") / (metric("net_study") / 3600), 1)`,
		},
		{
			// Weekly count of Toggl sessions (midnight crossing tg-3 must count once -> 3 total!)
			Key: "toggl_sessions", Name: "Toggl sessions", Scope: "weekly",
			Formula: `count("toggl")`,
		},
		{
			// Raw time vs net time check (Mon toggl Study 7200 + Mon te Study 7200 + tg-3 3600 = 18000 raw)
			Key: "raw_study", Name: "Raw study time", Unit: "s", Scope: "weekly",
			Formula: `raw_time("toggl", "time_entries", project="Study")`,
		},
		{
			// Daily count of git commits: Mon=2, Tue=0 (started day!), Wed=1, Thu..Sun=nil (future!)
			Key: "daily_commits", Name: "Daily commits", Summary: "sum", Scope: "daily",
			Formula: `count("git")`,
		},
	}

	results, err := EvaluateWeek(ctx, a, nil, "2026-w51", now, metrics)
	if err != nil {
		t.Fatalf("EvaluateWeek failed: %v", err)
	}
	byKey := map[string]FormulaMetricResult{}
	for _, r := range results {
		if r.Error != "" {
			t.Fatalf("metric %s returned unexpected error: %s", r.Key, r.Error)
		}
		byKey[r.Key] = r
	}

	assertPtr := func(name string, got *float64, want float64) {
		t.Helper()
		if got == nil {
			t.Fatalf("%s = nil, want %v", name, want)
		}
		if math.Abs(*got-want) > 1e-6 {
			t.Fatalf("%s = %v, want %v", name, *got, want)
		}
	}

	// Net study: Mon = 10800 (merged 09-11 + 10-12), Tue = 1800, Wed = 1800 -> sum = 14400
	assertPtr("net_study[Mon]", byKey["net_study"].Values[0], 10800)
	assertPtr("net_study[Tue]", byKey["net_study"].Values[1], 1800)
	assertPtr("net_study[Wed]", byKey["net_study"].Values[2], 1800)
	if byKey["net_study"].Values[3] != nil {
		t.Fatalf("net_study[Thu] = %v, want nil", byKey["net_study"].Values[3])
	}
	assertPtr("net_study total", byKey["net_study"].Value, 14400)

	// Weekly-only counts & distinct & field sum
	assertPtr("weekly_commits", byKey["weekly_commits"].Value, 3)
	assertPtr("weekly_repos", byKey["weekly_repos"].Value, 2)
	assertPtr("weekly_additions", byKey["weekly_additions"].Value, 400)
	assertPtr("toggl_sessions (dedup midnight)", byKey["toggl_sessions"].Value, 3)
	assertPtr("raw_study", byKey["raw_study"].Value, 18000)

	// Min & Max heart rate
	assertPtr("max_hr[Mon]", byKey["max_hr"].Values[0], 140)
	assertPtr("max_hr[Tue]", byKey["max_hr"].Values[1], 120)
	assertPtr("max_hr weekly max", byKey["max_hr"].Value, 140)
	assertPtr("min_hr weekly min", byKey["min_hr"].Value, 52)

	// days_where (>= 1h = 3600s: only Mon has 10800 >= 3600; Tue/Wed have 1800)
	assertPtr("study_days", byKey["study_days"].Value, 1)

	// Cross-metric derived: 400 / (14400/3600) = 400 / 4 = 100
	assertPtr("additions_per_hr", byKey["additions_per_hr"].Value, 100)

	// Daily count: Mon=2, Tue=0, Wed=1, Thu=nil
	assertPtr("daily_commits[Mon]", byKey["daily_commits"].Values[0], 2)
	assertPtr("daily_commits[Tue]", byKey["daily_commits"].Values[1], 0)
	assertPtr("daily_commits[Wed]", byKey["daily_commits"].Values[2], 1)
	if byKey["daily_commits"].Values[3] != nil {
		t.Fatalf("daily_commits[Thu future] = %v, want nil", byKey["daily_commits"].Values[3])
	}

	// End-to-end persist as hypothesis item -> Load -> Parse -> RenderWidgetBody & RenderPostPNG!
	hypDef, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	item, err := WeekToItem("2026-w51", Week{
		Title:      "Universal Formula Hypothesis",
		Hypothesis: "Rich formulas track daily and weekly metrics cleanly.",
		Method:     "Measure net study time, commits, and heart rate.",
		Metrics:    metrics,
	}, nil, hypDef, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}

	data, records, err := Load(ctx, a, nil, "https://open-source-life.com", now)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(data, now)
	if err != nil {
		t.Fatalf("Parse failed for formula & weekly metrics: %v", err)
	}
	if len(parsed.Latest.Metrics) != len(metrics) {
		t.Fatalf("parsed metrics len = %d, want %d", len(parsed.Latest.Metrics), len(metrics))
	}
	// Check max_hr TargetMet (140 <= 150 -> true)
	maxHR := parsed.Latest.Metrics[4]
	if maxHR.TargetMet == nil || !*maxHR.TargetMet {
		t.Fatalf("max_hr TargetMet = %v, want true (140 <= 150)", maxHR.TargetMet)
	}
	// Check weekly_commits scope and TargetMet (3 >= 3 -> true)
	wkCommits := parsed.Latest.Metrics[1]
	if wkCommits.Scope != "weekly" || wkCommits.Chart != "none" || wkCommits.TargetMet == nil || !*wkCommits.TargetMet {
		t.Fatalf("weekly_commits unexpected: %+v", wkCommits)
	}
	// Ensure widget and post image render cleanly for both weekly and daily metrics
	widgetHTML := RenderWidgetBody(WidgetInfo{
		SiteURL: "https://open-source-life.com/",
		Author:  "Researcher",
		Journal: parsed,
	}, "light")
	if !strings.Contains(widgetHTML, "Net study time") {
		t.Fatalf("widget missing primary metric: %s", widgetHTML)
	}
	t.Setenv("OSL_DISABLE_CHROME_PNG", "1")
	if _, err := RenderPostPNG(ctx, t.TempDir(), parsed, "2026-w51", records["2026-w51"], nil); err != nil {
		t.Fatalf("RenderPostPNG failed: %v", err)
	}
}

func TestFormulaEdgeCasesAndValidation(t *testing.T) {
	// Circular reference detection
	res := EvaluateWeekMetrics(&WeekDataset{}, nil, []Metric{
		{Key: "a", Scope: "weekly", Formula: `metric("b") + 1`},
		{Key: "b", Scope: "weekly", Formula: `metric("a") + 1`},
	})
	if res[0].Error == "" && res[1].Error == "" {
		t.Fatalf("expected circular reference error, got %+v", res)
	}

	// Unknown function & syntax errors
	for _, bad := range []string{
		"",
		`unknown_fn("toggl")`,
		`net_time(123)`,
		`1 + (2 * 3`,
		`bare_ident`,
	} {
		if _, err := ParseFormula(bad); err == nil {
			t.Fatalf("expected ParseFormula(%q) to fail", bad)
		}
	}

	// Pure math, duration literals, null propagation, coalesce, if, dual min/max/sum
	for _, tc := range []struct {
		formula string
		want    float64
	}{
		{`6h`, 21600},
		{`1h30m15s`, 5415},
		{`round(10 / 3, 2)`, 3.33},
		{`clamp(15, 0, 10)`, 10},
		{`max(3, 9, 5)`, 9},
		{`min(3, 9, 5)`, 3},
		{`sum(10, null, 20)`, 30},
		{`coalesce(null, 42)`, 42},
		{`if(5 >= 3, 100, 0)`, 100},
		{`nz(null) + 7`, 7},
	} {
		out := EvaluateWeekMetrics(&WeekDataset{Now: time.Now()}, nil, []Metric{
			{Key: "test", Scope: "weekly", Formula: tc.formula},
		})
		if out[0].Error != "" {
			t.Fatalf("formula %q error: %s", tc.formula, out[0].Error)
		}
		if out[0].Value == nil || math.Abs(*out[0].Value-tc.want) > 1e-6 {
			t.Fatalf("formula %q = %v, want %v", tc.formula, out[0].Value, tc.want)
		}
	}

	// DailyTarget with "<=" allows 0 as a scored target (e.g. 0 task switches/day)
	zero := 0.0
	data := Data{
		Site: "https://open-source-life.com/", Repository: "https://github.com/open-source-life/open-source-life",
		Author: "Test", TimeZone: "UTC", Days: []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		Measures: map[string]Measure{"switches": {Name: "Task switches", Unit: "", Summary: "sum"}},
		Weeks: map[string]Week{
			"2026-w51": {
				Title: "Zero switches", Hypothesis: "Avoid switching", Method: "Stay focused",
				Metrics: []Metric{{
					Key:         "switches",
					DailyTarget: &DailyTarget{Scalar: &zero},
					TargetOp:    "<=",
					Values:      []*float64{f64(0), f64(2), f64(0), nil, nil, nil, nil},
				}},
			},
		},
	}
	j, err := Parse(data, time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Parse with <= 0 target failed: %v", err)
	}
	m := j.Latest.Metrics[0]
	if m.GoalDays != 7 || m.DaysMet == nil || *m.DaysMet != 2 {
		t.Fatalf("unexpected <= 0 target scoring: goalDays=%d daysMet=%v", m.GoalDays, m.DaysMet)
	}
}

func TestScopedPublicObservationProjectionPreventsCalendarLeaks(t *testing.T) {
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

	for _, def := range []model.Definition{
		{
			ID: "toggl", DefinitionVersion: 1, Label: "Toggl", SchemaRef: "archive.record.v1", Origin: "authored",
			Fields: []model.Field{
				{Path: "title", Label: "Title", Type: "string", Editable: true},
				{Path: "project", Label: "Project", Type: "string", Editable: true},
				{Path: "start_time", Label: "Start", Type: "datetime", TimeRole: "start", Editable: true},
				{Path: "end_time", Label: "End", Type: "datetime", TimeRole: "end", Editable: true},
			},
			Display: model.Display{Renderer: "generic", TitleField: "title"},
		},
		{
			ID: "private_diary", DefinitionVersion: 1, Label: "Private Diary", SchemaRef: "archive.record.v1", Origin: "authored",
			Fields: []model.Field{
				{Path: "title", Label: "Title", Type: "string", Editable: true},
				{Path: "recorded_at", Label: "Recorded at", Type: "datetime", TimeRole: "start", Editable: true},
			},
			Display: model.Display{Renderer: "generic", TitleField: "title"},
		},
	} {
		if err := a.StoreDefinition(ctx, def); err != nil {
			t.Fatal(err)
		}
	}

	// Week 2026-w51: Mon 2026-12-14 .. Sun 2026-12-20 (UTC).
	// Seed time_entries across multiple projects + a running personal timer + a private diary note + toggl entries.
	ops := []model.Operation{
		{
			ID: "op-osl-1", DeviceID: "d", Kind: "item.create", ItemID: "te-osl-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T11:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{
					"title": "Build mesh sync", "project": "Open Source Life",
					"start_time": "2026-12-14T09:00:00Z", "end_time": "2026-12-14T11:00:00Z",
				},
			},
		},
		{
			ID: "op-osl-overnight", DeviceID: "d", Kind: "item.create", ItemID: "te-osl-2", SchemaVersion: 1,
			EditedAt: "2026-12-15T00:30:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{
					"title": "Late OSL release", "project": "Open Source Life",
					"start_time": "2026-12-14T23:30:00Z", "end_time": "2026-12-15T00:30:00Z",
				},
			},
		},
		{
			ID: "op-personal-1", DeviceID: "d", Kind: "item.create", ItemID: "te-priv-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T14:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{
					"title": "Private therapy session", "project": "Personal",
					"start_time": "2026-12-14T13:00:00Z", "end_time": "2026-12-14T14:00:00Z",
				},
			},
		},
		{
			ID: "op-running-personal", DeviceID: "d", Kind: "item.create", ItemID: "te-priv-running", SchemaVersion: 1,
			EditedAt: "2026-12-15T11:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{
					"title": "Confidential call", "project": "Personal",
					"start_time": "2026-12-15T11:00:00Z",
				},
			},
		},
		{
			ID: "op-study-te", DeviceID: "d", Kind: "item.create", ItemID: "te-study-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T16:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "time_entries", "definition_version": 1,
				"fields": model.Object{
					"title": "Read papers", "project": "Study",
					"start_time": "2026-12-14T15:00:00Z", "end_time": "2026-12-14T16:00:00Z",
				},
			},
		},
		{
			ID: "op-study-tg", DeviceID: "d", Kind: "item.create", ItemID: "tg-study-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T17:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "toggl", "definition_version": 1,
				"fields": model.Object{
					"title": "Math exercises", "project": "Study",
					"start_time": "2026-12-14T16:00:00Z", "end_time": "2026-12-14T17:00:00Z",
				},
			},
		},
		{
			ID: "op-admin-tg", DeviceID: "d", Kind: "item.create", ItemID: "tg-admin-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T18:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "toggl", "definition_version": 1,
				"fields": model.Object{
					"title": "Secret taxes", "project": "Admin",
					"start_time": "2026-12-14T17:30:00Z", "end_time": "2026-12-14T18:00:00Z",
				},
			},
		},
		{
			ID: "op-diary", DeviceID: "d", Kind: "item.create", ItemID: "diary-1", SchemaVersion: 1,
			EditedAt: "2026-12-14T21:00:00Z", Dependencies: []string{},
			Payload: model.Object{
				"stream_id": "private_diary", "definition_version": 1,
				"fields": model.Object{
					"title": "Very private diary entry", "recorded_at": "2026-12-14T21:00:00Z",
				},
			},
		},
	}
	for _, op := range ops {
		if _, err := a.Apply(ctx, op); err != nil {
			t.Fatalf("apply %s: %v", op.ID, err)
		}
	}

	hypDef, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	saveWeek := func(week Week, saved *RecordsFile) (Data, *RecordsFile) {
		t.Helper()
		item, err := WeekToItem("2026-w51", week, saved, hypDef, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Store.DB.ExecContext(ctx, "DELETE FROM items WHERE id=?", item.ID); err != nil {
			t.Fatal(err)
		}
		if err := a.ImportItem(ctx, item); err != nil {
			t.Fatal(err)
		}
		data, recs, err := Load(ctx, a, nil, "https://open-source-life.com", now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(data, now); err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		return data, recs["2026-w51"]
	}

	assertNoLeaks := func(rec *RecordsFile, forbidden ...string) {
		t.Helper()
		if rec == nil {
			return
		}
		for _, src := range rec.Sources {
			for _, r := range src.Records {
				for _, bad := range forbidden {
					if strings.Contains(r.Title, bad) || strings.Contains(r.Text, bad) {
						t.Fatalf("private record %q leaked into source %q (metric=%q)", r.Title, src.Name, src.Metric)
					}
				}
			}
		}
	}

	// 1. Specific project formula ONLY (Time NOT in Results, Highlighted, or All Data):
	//    must expose ONLY "Open Source Life" records under metric name "Open Source Life", never "Time" or other projects.
	_, rec := saveWeek(Week{
		Title:      "OSL Focus Week",
		Hypothesis: "Dedicate focused blocks to Open Source Life.",
		Method:     "Track Open Source Life project.",
		Metrics: []Metric{
			{
				Key: "osl_project", Name: "Open Source Life", Unit: "s", Summary: "sum",
				Formula: `net_time("time_entries", project="Open Source Life")`,
			},
			// Unbound duration metric with unit="s" must NEVER implicitly hijack time_entries.
			{Key: "sleep", Name: "Sleep", Unit: "s", Summary: "sum", Values: make([]*float64, 7)},
			// Filtered ratio & conditional & wildcard formulas must NEVER leak unfiltered calendar/diary.
			{
				Key: "osl_share", Name: "OSL Share", Unit: "%", Summary: "mean",
				Formula: `round(net_time("time_entries", project="Open Source Life") / net_time("time_entries") * 100, 1)`,
			},
			{
				Key: "osl_cond", Name: "OSL Conditional", Unit: "s", Summary: "sum",
				Formula: `if(count("time_entries") > 0, net_time("time_entries", project="Open Source Life"), 0)`,
			},
			{
				Key: "all_count", Name: "All Events Count", Summary: "sum",
				Formula: `count("*")`,
			},
			// Weekly-scope filtered formula with overnight entry must split cleanly into day 1 & day 2 without duplicates.
			{
				Key: "osl_weekly", Name: "OSL Weekly", Unit: "s", Scope: "weekly",
				Formula: `net_time("time_entries", project="Open Source Life")`,
			},
			// Multi-source filtered formula combines ONLY Study from toggl + time_entries.
			{
				Key: "study_multi", Name: "Study Combined", Unit: "s", Summary: "sum",
				Formula: `net_time("toggl", "time_entries", project="Study")`,
			},
		},
	}, nil)

	if rec == nil {
		t.Fatal("expected non-nil records")
	}
	assertNoLeaks(rec, "Private therapy", "Confidential call", "Secret taxes", "Very private diary")

	byMetric := map[string]ObservationSource{}
	for _, src := range rec.Sources {
		byMetric[src.Metric] = src
	}

	oslSrc, ok := byMetric["osl_project"]
	if !ok {
		t.Fatalf("missing osl_project observation source: %+v", rec.Sources)
	}
	if oslSrc.Name != "Open Source Life" {
		t.Fatalf("osl_project source name = %q, want %q (never raw stream name Time)", oslSrc.Name, "Open Source Life")
	}
	// Expect 3 segments: Mon 09:00-11:00, Mon 23:30-00:00, Tue 00:00-00:30.
	if len(oslSrc.Records) != 3 {
		t.Fatalf("osl_project records len = %d, want 3: %+v", len(oslSrc.Records), oslSrc.Records)
	}
	if _, leaked := byMetric["sleep"]; leaked {
		t.Fatalf("unbound duration metric sleep hijacked time_entries: %+v", byMetric["sleep"])
	}
	if _, leaked := byMetric["all_count"]; leaked {
		t.Fatalf("wildcard formula leaked raw observations: %+v", byMetric["all_count"])
	}
	if shareSrc := byMetric["osl_share"]; len(shareSrc.Records) != 3 {
		t.Fatalf("osl_share should only include filtered OSL records (3), got %d: %+v", len(shareSrc.Records), shareSrc.Records)
	}
	if condSrc := byMetric["osl_cond"]; len(condSrc.Records) != 3 {
		t.Fatalf("osl_cond should only include filtered OSL records (3), got %d: %+v", len(condSrc.Records), condSrc.Records)
	}
	if weeklySrc := byMetric["osl_weekly"]; len(weeklySrc.Records) != 3 || weeklySrc.Records[0].Day != 1 || weeklySrc.Records[2].Day != 2 {
		t.Fatalf("osl_weekly should split overnight entry cleanly into 3 day segments, got: %+v", weeklySrc.Records)
	}
	if studySrc := byMetric["study_multi"]; len(studySrc.Records) != 2 {
		t.Fatalf("study_multi should include exactly 2 Study records (1 time_entries + 1 toggl), got %d: %+v", len(studySrc.Records), studySrc.Records)
	}

	// 2. Results includes "time_entries" (aggregate total), while HighlightedMetrics & AllDataMetrics ONLY select "osl_project":
	//    time_entries daily aggregate still computes, while ZERO raw time_entries records leak into public records!
	data2, rec2 := saveWeek(Week{
		Title:      "Results-Only Total Time",
		Hypothesis: "Show total time aggregate only, stream only OSL calendar.",
		Method:     "Track time.",
		Metrics: []Metric{
			{Key: "time_entries", Name: "Time", Unit: "s", Summary: "sum"},
			{Key: "osl_project", Name: "Open Source Life", Unit: "s", Summary: "sum", Formula: `net_time("time_entries", project="Open Source Life")`},
			{Key: "osl_ratio", Name: "OSL Ratio", Unit: "%", Summary: "mean", Formula: `round(metric("osl_project") / metric("time_entries") * 100, 1)`},
		},
		HighlightedMetrics: []string{"osl_project"},
		AllDataMetrics:     []string{"osl_project"},
	}, nil)

	w2 := data2.Weeks["2026-w51"]
	if w2.Metrics[0].Values[0] == nil || *w2.Metrics[0].Values[0] <= 0 {
		t.Fatalf("expected time_entries aggregate reading on Mon, got %v", w2.Metrics[0].Values[0])
	}
	if rec2 == nil || len(rec2.Sources) != 1 || rec2.Sources[0].Metric != "osl_project" {
		t.Fatalf("expected ONLY osl_project in public records, got: %+v", rec2)
	}
	assertNoLeaks(rec2, "Private therapy", "Confidential call", "Read papers", "Secret taxes")

	// 3. Filtered formula matching ZERO records (even if stale saved observations existed):
	//    must emit ZERO records and never fall back to unfiltered time_entries or stale saved records.
	staleSaved := &RecordsFile{
		Week: "2026-w51",
		Sources: []ObservationSource{{
			Name:    "Time",
			Metric:  "nonexistent_project",
			Records: []ObservationRecord{{Day: 1, Time: "13:00", Title: "Private therapy session"}},
		}},
	}
	_, rec3 := saveWeek(Week{
		Title:      "Zero Matches Week",
		Hypothesis: "No entries yet for this project.",
		Method:     "Filter to project with zero entries.",
		Metrics: []Metric{
			{Key: "nonexistent_project", Name: "New Project", Unit: "s", Summary: "sum", Formula: `net_time("time_entries", project="DoesNotExist")`},
		},
	}, staleSaved)
	if rec3 != nil && len(rec3.Sources) > 0 {
		t.Fatalf("expected zero public records when filtered formula matches nothing, got: %+v", rec3.Sources)
	}
}
