package journal

import "time"

// View contains the source document for editing and its canonical projections.
// All calendar offsets are UTC milliseconds, including the journal's local day.
type View struct {
	Data          Data                    `json:"data"`
	Weeks         []WeekView              `json:"weeks"`
	LatestID      string                  `json:"latestId"`
	Label         string                  `json:"label"`
	BaselinePages map[string]BaselineView `json:"baselinePages"`
	Today         int64                   `json:"today"`
	Live          bool                    `json:"live,omitempty"`
}
type WeekView struct {
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	URL           string         `json:"url"`
	Start         int64          `json:"start"`
	Metrics       []MetricView   `json:"metrics"`
	Baseline      []BaselineView `json:"baseline,omitempty"`
	RevisionCount int            `json:"revisionCount,omitempty"`
}
type BaselineView struct {
	ID     string      `json:"id"`
	Start  int64       `json:"start"`
	Values []*float64  `json:"values"`
	Scores []*float64  `json:"scores,omitempty"`
	Score  *float64    `json:"score"`
	Amount *float64    `json:"amount"`
	Metric *MetricView `json:"metric,omitempty"`
}
type MetricView struct {
	MeasuredMetric
	Plot PlotView `json:"plot"`
}
type PlotView struct {
	Scale        float64   `json:"scale"`
	ZeroFraction float64   `json:"zeroFraction"`
	LinePath     string    `json:"linePath"`
	Days         []PlotDay `json:"days"`
}
type PlotDay struct {
	Height   float64 `json:"height"`
	ShowMark bool    `json:"showMark"`
}

func metricView(m MeasuredMetric, days []string) MetricView {
	if m.Values == nil {
		m.Values = []*float64{}
	}
	p := buildMetricPlot(m, days)
	view := MetricView{m, PlotView{p.scale, p.zeroFraction, p.linePath, make([]PlotDay, len(p.days))}}
	for i, d := range p.days {
		view.Plot.Days[i] = PlotDay{d.height, d.showMark}
	}
	return view
}

func BuildView(data Data, j *Journal, now time.Time) View {
	v := View{Data: data, Weeks: []WeekView{}, Label: "Weekly hypotheses", BaselinePages: map[string]BaselineView{}}
	if j == nil {
		loc, err := time.LoadLocation(data.TimeZone)
		if err == nil {
			now = now.In(loc)
		}
		v.Today = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).UnixMilli()
		return v
	}
	v.Today = j.Today.UnixMilli()
	v.Label = j.Label
	v.LatestID = j.Latest.ID
	for _, week := range j.Weeks {
		w := WeekView{ID: week.ID, Title: week.Title, URL: week.URL, Start: week.Start.UnixMilli()}
		for _, m := range week.Metrics {
			w.Metrics = append(w.Metrics, metricView(m, data.Days))
		}
		for _, row := range week.Baseline {
			m := week.Metrics[0]
			scores := DailyScoresWithOp(row.Values, m.DailyTarget, m.TargetOp)
			w.Baseline = append(w.Baseline, BaselineView{ID: row.ID, Start: row.Start.UnixMilli(), Values: row.Values, Scores: scores, Score: Summarize(scores, "sum"), Amount: Summarize(row.Values, m.Summary)})
		}
		v.Weeks = append(v.Weeks, w)
	}
	for id, page := range j.BaselinePages {
		m := metricView(page.Metric, data.Days)
		v.BaselinePages[id] = BaselineView{ID: id, Start: page.Start.UnixMilli(), Values: page.Values, Metric: &m}
	}
	return v
}

// Preview skips incomplete inputs while the user is typing.
func Preview(data Data, metrics []Metric) []MetricView {
	out := []MetricView{}
	for _, input := range metrics {
		if m, err := measureMetric(data, input, "preview"); err == nil {
			out = append(out, metricView(m, data.Days))
		}
	}
	return out
}
