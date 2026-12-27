package journal

import (
	"strings"
	"testing"
	"time"
)

func TestRenderWidgetWithJournalAndLineChart(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	data := Data{
		Site:       "https://orest.me/",
		Repository: "https://github.com/open-source-life/open-source-life",
		Author:     "Orest",
		Email:      "orest@orest.me",
		Days:       []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		TimeZone:   "UTC",
		Measures: map[string]Measure{
			"sleep": {Name: "Sleep", Unit: "h", Summary: "mean", Chart: "line"},
		},
		Weeks: map[string]Week{
			"2026-w52": {
				Title:      "Consistent Sleep Window",
				Hypothesis: "Going to bed before 23:00 improves average sleep duration.",
				Method:     "Set an evening wind-down alarm at 22:30.",
				Metrics: []Metric{{
					Key:    "sleep",
					Target: f(8),
					Values: []*float64{f(7.5), f(8.1), f(7.9), nil, f(8.3), nil, nil},
				}},
			},
		},
	}
	j, err := Parse(data, time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	info := WidgetInfo{
		SiteURL:         data.Site,
		Author:          data.Author,
		HypothesisCount: len(j.Weeks),
		LogEntries:      42,
		Journal:         j,
	}

	doc := RenderWidgetHTML(info, "dark")
	for _, want := range []string{
		`data-theme="dark"`,
		`href="https://orest.me/"`,
		`orest.me`,
		`Orest · Open Source Life`,
		`2026-w52`,
		`Consistent Sleep Window`,
		`Going to bed before 23:00 improves average sleep duration.`,
		`data-chart="line"`,
		`class="osl-plot"`,
		`1 hypothesis`,
		`42 verified log entries`,
		`osl-widget:resize`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("RenderWidgetHTML missing %q", want)
		}
	}

	script := RenderWidgetScript(info, "auto")
	for _, want := range []string{
		`const NODE_ORIGIN = "https://orest.me"`,
		`attachShadow({ mode: "open" })`,
		`data-osl-widget`,
		`Consistent Sleep Window`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("RenderWidgetScript missing %q", want)
		}
	}
	if strings.Contains(script, "</script>") {
		t.Errorf("RenderWidgetScript must not contain raw </script> sequence")
	}
}

func TestRenderWidgetWithoutHypothesesAndEscapesHTML(t *testing.T) {
	info := WidgetInfo{
		SiteURL: "https://node.example.com/",
		Author:  `<script>alert("xss")</script>`,
		Note:    `<b>Notes & measurements</b>`,
	}
	doc := RenderWidgetHTML(info, "light")
	if strings.Contains(doc, `<script>alert("xss")</script>`) || strings.Contains(doc, `<b>Notes`) {
		t.Fatalf("unescaped HTML in widget output: %s", doc)
	}
	for _, want := range []string{
		`data-theme="light"`,
		`node.example.com`,
		`Live node`,
		`&lt;b&gt;Notes &amp; measurements&lt;/b&gt;`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("RenderWidgetHTML missing %q", want)
		}
	}
}
