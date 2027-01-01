// Package journal implements the Open Source Life weekly experiment model,
// validation, live stream projection, and public artifacts.
package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const SiteName = "Open Source Life"

var (
	weekIDRe       = regexp.MustCompile(`^\d{4}-w(0[1-9]|[1-4]\d|5[0-3])$`)
	siteURLRe      = regexp.MustCompile(`^https://[^?#]+/$`)
	repoURLRe      = regexp.MustCompile(`^https://github\.com/[\w.-]+/[\w.-]+$`)
	updatedAtTZRe  = regexp.MustCompile(`T.*(Z|[+-]\d\d:\d\d)$`)
	observationsRe = regexp.MustCompile(`^assets/(?:[\w-]+/)*[\w-]+\.json$`)
	mediaPathRe    = regexp.MustCompile(`^assets/(?:[\w-]+/)*[\w-]+\.\w+$`)
	localTimeRe    = regexp.MustCompile(`^(?:[01]\d|2[0-3]):[0-5]\d$`)
)

var validSummaries = map[string]string{
	"sum":    "total",
	"mean":   "daily avg",
	"min":    "min",
	"max":    "max",
	"median": "median",
	"count":  "count",
	"first":  "first",
	"last":   "latest",
}

// SummaryLabel returns a human-readable summary caption tailored to daily vs weekly scope.
func SummaryLabel(summary, scope string) string {
	s := strings.ToLower(strings.TrimSpace(summary))
	if NormalizeScope(scope) == "weekly" {
		switch s {
		case "sum", "count", "":
			return "this week"
		case "mean":
			return "weekly avg"
		case "min":
			return "weekly min"
		case "max":
			return "weekly max"
		case "median":
			return "weekly median"
		case "first":
			return "first"
		case "last":
			return "latest"
		}
	}
	if lbl, ok := validSummaries[s]; ok {
		return lbl
	}
	return s
}

// NormalizeScope returns "weekly" if explicitly set, otherwise "daily".
func NormalizeScope(scope string) string {
	if strings.EqualFold(strings.TrimSpace(scope), "weekly") {
		return "weekly"
	}
	return "daily"
}

// NormalizeTargetOp validates and normalizes a target comparator (default ">=").
func NormalizeTargetOp(op string) (string, bool) {
	switch strings.TrimSpace(op) {
	case "", ">=":
		return ">=", true
	case "<=", ">", "<", "=":
		return strings.TrimSpace(op), true
	default:
		return "", false
	}
}

// CompareTarget checks whether reading v satisfies goal under comparator op.
func CompareTarget(v, goal float64, op string) bool {
	norm, ok := NormalizeTargetOp(op)
	if !ok {
		norm = ">="
	}
	switch norm {
	case "<=":
		return v <= goal
	case ">":
		return v > goal
	case "<":
		return v < goal
	case "=":
		return v == goal
	default:
		return v >= goal
	}
}

// FormatTargetPrefix returns a display prefix for non-default comparators (e.g. "≤ ", "< ", "= ").
func FormatTargetPrefix(op string) string {
	switch strings.TrimSpace(op) {
	case "<=":
		return "≤ "
	case "<":
		return "< "
	case ">":
		return "> "
	case "=":
		return "= "
	default:
		return ""
	}
}

type Data struct {
	Site       string             `json:"site"`
	Repository string             `json:"repository"`
	Author     string             `json:"author"`
	Email      string             `json:"email,omitempty"`
	Days       []string           `json:"days"`
	UpdatedAt  *string            `json:"updatedAt"`
	TimeZone   string             `json:"timeZone"`
	Note       string             `json:"note,omitempty"`
	Measures   map[string]Measure `json:"measures"`
	Weeks      map[string]Week    `json:"weeks"`
}

type Measure struct {
	Name    string `json:"name"`
	Unit    string `json:"unit"`
	Summary string `json:"summary"`
	Chart   string `json:"chart,omitempty"`
}

type Week struct {
	Observations       string   `json:"observations,omitempty"`
	Title              string   `json:"title,omitempty"`
	Question           string   `json:"question,omitempty"`
	Hypothesis         string   `json:"hypothesis"`
	Background         string   `json:"background,omitempty"`
	Method             string   `json:"method"`
	Measurement        string   `json:"measurement,omitempty"`
	Metrics            []Metric `json:"metrics"`
	HighlightedMetrics []string `json:"highlightedMetrics,omitempty"`
	AllDataMetrics     []string `json:"allDataMetrics,omitempty"`
	ReviewPlan         string   `json:"reviewPlan,omitempty"`
	Limitations        string   `json:"limitations,omitempty"`
	Discussion         *string  `json:"discussion,omitempty"`
}

// DailyTarget supports either a single repeated number or seven Monday–Sunday numbers.
type DailyTarget struct {
	Scalar *float64
	Series []float64
}

func (d *DailyTarget) UnmarshalJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		d.Scalar = nil
		d.Series = nil
		return nil
	}
	if trimmed[0] == '[' {
		var list []float64
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		d.Scalar = nil
		d.Series = list
		return nil
	}
	var single float64
	if err := json.Unmarshal(trimmed, &single); err != nil {
		return err
	}
	d.Scalar = &single
	d.Series = nil
	return nil
}

func (d DailyTarget) MarshalJSON() ([]byte, error) {
	if d.Series != nil {
		return json.Marshal(d.Series)
	}
	if d.Scalar != nil {
		return json.Marshal(*d.Scalar)
	}
	return []byte("null"), nil
}

func (d *DailyTarget) IsSet() bool {
	return d != nil && (d.Scalar != nil || d.Series != nil)
}

func (d *DailyTarget) Expand(days int) []float64 {
	if d == nil {
		return nil
	}
	if d.Series != nil {
		return slices.Clone(d.Series)
	}
	if d.Scalar != nil {
		out := make([]float64, days)
		for i := range out {
			out[i] = *d.Scalar
		}
		return out
	}
	return nil
}

type Metric struct {
	Key         string       `json:"key"`
	Name        string       `json:"name,omitempty"`
	Unit        string       `json:"unit,omitempty"`
	Summary     string       `json:"summary,omitempty"`
	Chart       string       `json:"chart,omitempty"`
	Scope       string       `json:"scope,omitempty"`
	Formula     string       `json:"formula,omitempty"`
	Stream      string       `json:"stream,omitempty"`
	Target      *float64     `json:"target,omitempty"`
	DailyTarget *DailyTarget `json:"dailyTarget,omitempty"`
	TargetOp    string       `json:"targetOp,omitempty"`
	Value       *float64     `json:"value,omitempty"`
	Values      []*float64   `json:"values,omitempty"`
	Baseline    [][]*float64 `json:"baseline,omitempty"`
}

type RecordsFile struct {
	Week    string              `json:"week"`
	Sources []ObservationSource `json:"sources"`
}

type ObservationSource struct {
	Readings []*float64          `json:"readings,omitempty"`
	Name     string              `json:"name"`
	Metric   string              `json:"metric,omitempty"`
	Summary  string              `json:"summary,omitempty"`
	Records  []ObservationRecord `json:"records"`
}

type ObservationRecord struct {
	Day             int        `json:"day"`
	Time            string     `json:"time,omitempty"`
	End             string     `json:"end,omitempty"`
	DurationSeconds *int       `json:"durationSeconds,omitempty"`
	DurationMinutes *float64   `json:"durationMinutes,omitempty"`
	Title           string     `json:"title"`
	Text            string     `json:"text,omitempty"`
	Value           *float64   `json:"value,omitempty"`
	Unit            string     `json:"unit,omitempty"`
	Inferred        *float64   `json:"inferred,omitempty"`
	Media           []MediaRef `json:"media,omitempty"`
}

type MediaRef struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Alt  string `json:"alt,omitempty"`
}

type MeasuredMetric struct {
	Measure
	Key         string       `json:"key"`
	Scope       string       `json:"scope"`
	Formula     string       `json:"formula,omitempty"`
	TargetOp    string       `json:"targetOp"`
	Values      []*float64   `json:"values"`
	Target      *float64     `json:"target,omitempty"`
	TargetMet   *bool        `json:"targetMet,omitempty"`
	DailyTarget []float64    `json:"dailyTarget,omitempty"`
	Value       *float64     `json:"value"`
	DaysMet     *float64     `json:"daysMet,omitempty"`
	GoalDays    int          `json:"goalDays,omitempty"`
	Goal        *float64     `json:"goal,omitempty"`
	Baseline    [][]*float64 `json:"baseline,omitempty"`
}

type BaselineRow struct {
	ID     string
	Start  time.Time
	Values []*float64
}

type BaselinePage struct {
	ID     string
	Start  time.Time
	Values []*float64
	Metric MeasuredMetric
}

type ParsedWeek struct {
	Week
	ID       string
	Title    string
	URL      string
	Start    time.Time
	Metrics  []MeasuredMetric
	Baseline []BaselineRow
}

type Journal struct {
	Data          Data
	Weeks         []ParsedWeek
	Latest        ParsedWeek
	Label         string
	BaselinePages map[string]BaselinePage
	BaselineOrder []string
	Today         time.Time
}

func nonBlank(s string) bool {
	return strings.TrimSpace(s) != ""
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isInteger(v float64) bool {
	return isFinite(v) && math.Trunc(v) == v
}

func IsWeekID(id string) bool {
	_, err := Monday(id)
	return err == nil
}

// Monday returns the UTC midnight of Monday for an ISO week ID like "2026-w51".
func Monday(id string) (time.Time, error) {
	if !weekIDRe.MatchString(id) {
		return time.Time{}, fmt.Errorf("invalid ISO week %s", id)
	}
	year, _ := strconv.Atoi(id[:4])
	weekNum, _ := strconv.Atoi(id[6:])
	jan4 := time.Date(year, time.January, 4, 0, 0, 0, 0, time.UTC)
	jan4Offset := (int(jan4.Weekday()) + 6) % 7
	start := jan4.AddDate(0, 0, 7*(weekNum-1)-jan4Offset)
	if start.AddDate(0, 0, 3).Year() != year {
		return time.Time{}, fmt.Errorf("invalid ISO week %s", id)
	}
	return start, nil
}

// WeekID returns the ISO week ID (e.g. "2026-w51") for a UTC Monday date.
func WeekID(monday time.Time) string {
	thursday := monday.UTC().AddDate(0, 0, 3)
	year := thursday.Year()
	w01, _ := Monday(fmt.Sprintf("%04d-w01", year))
	days := int(monday.UTC().Sub(w01).Hours() / 24)
	num := 1 + days/7
	return fmt.Sprintf("%04d-w%02d", year, num)
}

// DefaultChart returns the default chart kind for a given summary and scope.
func DefaultChart(summary, scope string) string {
	if NormalizeScope(scope) == "weekly" {
		return "none"
	}
	switch strings.ToLower(strings.TrimSpace(summary)) {
	case "mean", "min", "max", "median", "last":
		return "line"
	default:
		return "bar"
	}
}

type metricPlotDay struct {
	label    string
	height   float64
	showMark bool
	state    string
}

type metricPlot struct {
	chart        string
	isWeekly     bool
	zeroFraction float64
	scale        float64
	linePath     string
	days         []metricPlotDay
}

func buildMetricPlot(m MeasuredMetric, days []string) metricPlot {
	isWeekly := NormalizeScope(m.Scope) == "weekly" || m.Chart == "none" || len(m.Values) == 0
	chart := m.Chart
	if chart == "" {
		if isWeekly {
			chart = "none"
		} else {
			chart = "bar"
		}
	}
	if isWeekly {
		return metricPlot{chart: "none", isWeekly: true, scale: 1}
	}
	line := chart == "line"
	ref := 0.0
	if m.Unit == "%" {
		ref = 100
	}
	for _, g := range m.DailyTarget {
		if g > ref {
			ref = g
		}
	}
	low := 0.0
	hi := ref
	for _, v := range m.Values {
		if v == nil {
			continue
		}
		if *v < low {
			low = *v
		}
		if *v > hi {
			hi = *v
		}
	}
	rng := hi - low
	if rng == 0 {
		rng = 1
	}
	scale := 1.0
	if !line && ref > 0 {
		scale = math.Min(1.25, rng/ref)
	}
	var path strings.Builder
	plotDays := make([]metricPlotDay, 0, len(days))
	for i, dayLabel := range days {
		var v *float64
		if i < len(m.Values) {
			v = m.Values[i]
		}
		var pt *float64
		if v != nil {
			pt = v
		} else if i < len(m.DailyTarget) {
			g := m.DailyTarget[i]
			pt = &g
		} else if ref > 0 {
			r := ref
			pt = &r
		}
		h := 1.0
		if pt != nil {
			h = (*pt - low) / rng
		}
		showMark := (line && v != nil) || (!line && (pt == nil || *pt != 0))
		if line && v != nil {
			cmd := "L"
			if i == 0 || i-1 >= len(m.Values) || m.Values[i-1] == nil {
				cmd = "M"
			}
			fmt.Fprintf(&path, "%s%d,%.6f", cmd, i, 1-h)
		}
		state := ""
		if v == nil {
			state = " unrecorded"
		} else if *v < 0 {
			state = " negative"
		}
		plotDays = append(plotDays, metricPlotDay{label: dayLabel, height: h, showMark: showMark, state: state})
	}
	return metricPlot{
		chart:        chart,
		isWeekly:     false,
		zeroFraction: -low / rng,
		scale:        scale,
		linePath:     path.String(),
		days:         plotDays,
	}
}

// summarizeSlice aggregates a non-empty slice of finite readings.
func summarizeSlice(readings []float64, summary string) float64 {
	switch strings.ToLower(strings.TrimSpace(summary)) {
	case "first":
		return readings[0]
	case "last":
		return readings[len(readings)-1]
	case "count":
		return float64(len(readings))
	case "min":
		out := readings[0]
		for _, v := range readings[1:] {
			if v < out {
				out = v
			}
		}
		return out
	case "max":
		out := readings[0]
		for _, v := range readings[1:] {
			if v > out {
				out = v
			}
		}
		return out
	case "median", "p50":
		return computePercentile(readings, 50)
	}
	sum := 0.0
	allInt := true
	for _, v := range readings {
		sum += v
		if !isInteger(v) {
			allInt = false
		}
	}
	if strings.EqualFold(strings.TrimSpace(summary), "sum") {
		return roundPrecision(sum, 14)
	}
	mean := sum / float64(len(readings))
	if allInt {
		return math.Round(mean*10) / 10
	}
	return roundPrecision(mean, 8)
}

// Summarize computes sum, mean, min, max, median, count, first, or last over non-nil finite readings.
func Summarize(values []*float64, summary string) *float64 {
	readings := make([]float64, 0, len(values))
	for _, v := range values {
		if v != nil && isFinite(*v) {
			readings = append(readings, *v)
		}
	}
	if len(readings) == 0 {
		return nil
	}
	out := summarizeSlice(readings, summary)
	return &out
}

func roundPrecision(v float64, sig int) float64 {
	if v == 0 || !isFinite(v) {
		return v
	}
	formatted := strconv.FormatFloat(v, 'g', sig, 64)
	parsed, err := strconv.ParseFloat(formatted, 64)
	if err != nil {
		return v
	}
	return parsed
}

// DailyScores scores daily goals against non-nil readings using default ">=".
func DailyScores(values []*float64, goals []float64) []*float64 {
	return DailyScoresWithOp(values, goals, ">=")
}

// DailyScoresWithOp scores daily goals against non-nil readings using comparator op.
// For ">=" and ">", a goal of 0 represents an unscheduled/rest day (skipped).
// For "<=", "<", and "=", a goal of 0 is scored as a real target (e.g. 0 task switches).
func DailyScoresWithOp(values []*float64, goals []float64, op string) []*float64 {
	norm, _ := NormalizeTargetOp(op)
	zeroIsRest := norm == ">=" || norm == ">"
	out := make([]*float64, len(values))
	for i, v := range values {
		if v == nil || i >= len(goals) || (zeroIsRest && goals[i] == 0) {
			continue
		}
		score := 0.0
		if CompareTarget(*v, goals[i], norm) {
			score = 1.0
		}
		out[i] = &score
	}
	return out
}

func resolveMeasure(data Data, metric Metric) (Measure, bool) {
	key := strings.TrimSpace(metric.Key)
	if key == "" {
		return Measure{}, false
	}
	def, _ := data.Measures[key]
	if nonBlank(metric.Name) {
		def.Name = strings.TrimSpace(metric.Name)
	}
	if !nonBlank(def.Name) {
		def.Name = key
	}
	if metric.Unit != "" {
		def.Unit = strings.TrimSpace(metric.Unit)
	}
	if nonBlank(metric.Summary) {
		def.Summary = strings.ToLower(strings.TrimSpace(metric.Summary))
	}
	if def.Summary == "" {
		def.Summary = "sum"
	}
	if nonBlank(metric.Chart) {
		def.Chart = strings.ToLower(strings.TrimSpace(metric.Chart))
	}
	return def, true
}

func measureMetric(data Data, metric Metric, id string) (MeasuredMetric, error) {
	def, ok := resolveMeasure(data, metric)
	if !nonBlank(metric.Key) || !ok || !nonBlank(def.Name) {
		return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
	}
	if _, ok := validSummaries[def.Summary]; !ok {
		return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
	}
	scope := NormalizeScope(metric.Scope)
	chart := def.Chart
	if chart == "" {
		if scope == "weekly" {
			chart = "none"
		} else {
			chart = "bar"
		}
	}
	if chart != "bar" && chart != "line" && chart != "none" {
		return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
	}
	def.Chart = chart

	targetOp, opOK := NormalizeTargetOp(metric.TargetOp)
	if !opOK {
		return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
	}
	if nonBlank(metric.Formula) {
		if _, err := ParseFormula(metric.Formula); err != nil {
			return MeasuredMetric{}, fmt.Errorf("check metric %s formula in %s: %w", metric.Key, id, err)
		}
	}

	validValue := func(v float64) bool {
		if !isFinite(v) {
			return false
		}
		if def.Unit == "s" && v < 0 {
			return false
		}
		return true
	}
	validSeries := func(series []*float64) bool {
		if len(series) != len(data.Days) {
			return false
		}
		for _, v := range series {
			if v == nil {
				continue
			}
			if !validValue(*v) {
				return false
			}
		}
		return true
	}

	if scope == "weekly" {
		if metric.DailyTarget.IsSet() {
			return MeasuredMetric{}, fmt.Errorf("check metric %s in %s: weekly metric cannot have dailyTarget", metric.Key, id)
		}
		if len(metric.Values) > 0 && !validSeries(metric.Values) {
			return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
		}
		if metric.Value != nil && !validValue(*metric.Value) {
			return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
		}
		if metric.Target != nil && !isFinite(*metric.Target) {
			return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
		}
		val := metric.Value
		if val == nil && len(metric.Values) > 0 {
			val = Summarize(metric.Values, def.Summary)
		}
		if val != nil && !isFinite(*val) {
			return MeasuredMetric{}, fmt.Errorf("invalid result for %s in %s", metric.Key, id)
		}
		var targetMet *bool
		if metric.Target != nil && val != nil {
			met := CompareTarget(*val, *metric.Target, targetOp)
			targetMet = &met
		}
		return MeasuredMetric{
			Measure:   def,
			Key:       metric.Key,
			Scope:     scope,
			Formula:   strings.TrimSpace(metric.Formula),
			TargetOp:  targetOp,
			Values:    metric.Values,
			Target:    metric.Target,
			TargetMet: targetMet,
			Value:     val,
		}, nil
	}

	if !validSeries(metric.Values) {
		return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
	}
	var expanded []float64
	if metric.DailyTarget.IsSet() {
		if metric.Target != nil {
			return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
		}
		expanded = metric.DailyTarget.Expand(len(data.Days))
		if len(expanded) != len(data.Days) {
			return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
		}
		zeroIsRest := targetOp == ">=" || targetOp == ">"
		hasGoal := false
		for _, g := range expanded {
			if !isFinite(g) || (def.Unit == "s" && g < 0) || (zeroIsRest && g < 0) {
				return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
			}
			if !zeroIsRest || g > 0 {
				hasGoal = true
			}
		}
		if !hasGoal {
			return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
		}
	}
	if metric.Baseline != nil {
		if expanded == nil || len(metric.Baseline) == 0 {
			return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
		}
		for _, row := range metric.Baseline {
			if !validSeries(row) {
				return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
			}
		}
	}
	if metric.Target != nil && !isFinite(*metric.Target) {
		return MeasuredMetric{}, fmt.Errorf("check metric %s in %s", metric.Key, id)
	}
	val := Summarize(metric.Values, def.Summary)
	if val != nil && !isFinite(*val) {
		return MeasuredMetric{}, fmt.Errorf("invalid result for %s in %s", metric.Key, id)
	}
	var targetMet *bool
	if metric.Target != nil && val != nil {
		met := CompareTarget(*val, *metric.Target, targetOp)
		targetMet = &met
	}
	res := MeasuredMetric{
		Measure:   def,
		Key:       metric.Key,
		Scope:     scope,
		Formula:   strings.TrimSpace(metric.Formula),
		TargetOp:  targetOp,
		Values:    metric.Values,
		Target:    metric.Target,
		TargetMet: targetMet,
		Value:     val,
		Baseline:  metric.Baseline,
	}
	if expanded != nil {
		res.DailyTarget = expanded
		res.DaysMet = Summarize(DailyScoresWithOp(metric.Values, expanded, targetOp), "sum")
		zeroIsRest := targetOp == ">=" || targetOp == ">"
		unique := map[float64]struct{}{}
		for _, g := range expanded {
			if !zeroIsRest || g > 0 {
				res.GoalDays++
				unique[g] = struct{}{}
			}
		}
		if len(unique) == 1 {
			for g := range unique {
				v := g
				res.Goal = &v
			}
		}
	}
	return res, nil
}

// Parse validates Data and derives sorted weeks, baseline pages, and the active/latest week.
func Parse(data Data, now time.Time) (*Journal, error) {
	if !siteURLRe.MatchString(data.Site) || !repoURLRe.MatchString(data.Repository) {
		return nil, errors.New("check site (HTTPS with trailing slash) and repository (https://github.com/owner/repo)")
	}
	if !nonBlank(data.Author) || !nonBlank(data.TimeZone) || len(data.Days) != 7 {
		return nil, errors.New("provide author, timeZone and seven day labels")
	}
	for _, day := range data.Days {
		if !nonBlank(day) {
			return nil, errors.New("provide author, timeZone and seven day labels")
		}
	}
	loc, err := time.LoadLocation(data.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("invalid timeZone %q: %w", data.TimeZone, err)
	}
	if data.UpdatedAt != nil {
		if !updatedAtTZRe.MatchString(*data.UpdatedAt) {
			return nil, errors.New("updatedAt must include a time zone offset or be null")
		}
		if _, err := time.Parse(time.RFC3339Nano, *data.UpdatedAt); err != nil {
			return nil, errors.New("updatedAt must include a time zone offset or be null")
		}
	}
	ids := make([]string, 0, len(data.Weeks))
	for id := range data.Weeks {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	if len(ids) == 0 {
		return nil, errors.New("add at least one experiment")
	}

	baselinePages := map[string]BaselinePage{}
	baselineOrder := []string{}
	weeks := make([]ParsedWeek, 0, len(ids))
	for _, id := range ids {
		week := data.Weeks[id]
		title := week.Title
		if !nonBlank(title) {
			title = week.Question
		}
		if week.Observations != "" && !observationsRe.MatchString(week.Observations) {
			return nil, fmt.Errorf("check observations file in %s", id)
		}
		if !nonBlank(title) || !nonBlank(week.Hypothesis) || !nonBlank(week.Method) || len(week.Metrics) == 0 {
			return nil, fmt.Errorf("check title, hypothesis, method and metrics in %s", id)
		}
		start, err := Monday(id)
		if err != nil {
			return nil, err
		}
		seenKeys := map[string]bool{}
		measured := make([]MeasuredMetric, 0, len(week.Metrics))
		for _, m := range week.Metrics {
			if seenKeys[m.Key] {
				return nil, fmt.Errorf("duplicate metric %s in %s", m.Key, id)
			}
			seenKeys[m.Key] = true
			mm, err := measureMetric(data, m, id)
			if err != nil {
				return nil, err
			}
			measured = append(measured, mm)
		}
		var rows []BaselineRow
		primary := measured[0]
		if len(primary.Baseline) > 0 {
			rows = make([]BaselineRow, 0, len(primary.Baseline))
			for i, vals := range primary.Baseline {
				first := start.AddDate(0, 0, -7*(len(primary.Baseline)-i))
				rowID := WeekID(first)
				rows = append(rows, BaselineRow{ID: rowID, Start: first, Values: vals})
				if _, published := data.Weeks[rowID]; !published {
					if _, exists := baselinePages[rowID]; !exists {
						bm, err := measureMetric(data, Metric{
							Key:     primary.Key,
							Name:    primary.Name,
							Unit:    primary.Unit,
							Summary: primary.Summary,
							Chart:   primary.Chart,
							Values:  vals,
						}, rowID)
						if err != nil {
							return nil, err
						}
						baselinePages[rowID] = BaselinePage{ID: rowID, Start: first, Values: vals, Metric: bm}
						baselineOrder = append(baselineOrder, rowID)
					}
				}
			}
		}
		weeks = append(weeks, ParsedWeek{
			Week:     week,
			ID:       id,
			Title:    title,
			URL:      data.Site + id + "/",
			Start:    start,
			Metrics:  measured,
			Baseline: rows,
		})
	}

	localNow := now.In(loc)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, time.UTC)
	latest := weeks[len(weeks)-1]
	for _, w := range weeks {
		if !w.Start.After(today) {
			latest = w
			break
		}
	}
	label := "Latest hypothesis"
	if today.Before(latest.Start) {
		label = "Upcoming hypothesis"
	} else if today.Before(latest.Start.AddDate(0, 0, 7)) {
		label = "This week’s hypothesis"
	}

	return &Journal{
		Data:          data,
		Weeks:         weeks,
		Latest:        latest,
		Label:         label,
		BaselinePages: baselinePages,
		BaselineOrder: baselineOrder,
		Today:         today,
	}, nil
}

// MediaFiles validates and collects unique media attachments referenced by a week's records.
func MediaFiles(records *RecordsFile) (map[string]string, error) {
	files := map[string]string{}
	if records == nil {
		return files, nil
	}
	for _, source := range records.Sources {
		for _, rec := range source.Records {
			for _, m := range rec.Media {
				if (m.Type != "image" && m.Type != "audio" && m.Type != "video") || !mediaPathRe.MatchString(m.Path) {
					return nil, errors.New("invalid attachment")
				}
				files[m.Path] = m.Type
			}
		}
	}
	return files, nil
}
