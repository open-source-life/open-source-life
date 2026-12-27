package journal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// RenderPostPNG renders or retrieves the cached 1600x900 weekly summary PNG for weekID.
// Uses headless Chrome/Chromium when available for pixel-identical typography and charts,
// with a zero-dependency pure-Go 1600x900 PNG fallback if no browser is installed.
func RenderPostPNG(ctx context.Context, cacheDir string, j *Journal, weekID string, records *RecordsFile, fontBytes []byte) ([]byte, error) {
	var target *ParsedWeek
	for i := range j.Weeks {
		if j.Weeks[i].ID == weekID {
			target = &j.Weeks[i]
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("missing week %s", weekID)
	}

	host := "open-source-life.com"
	if u, err := url.Parse(j.Data.Site); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}

	postHTML := buildPostDocument(j, *target, records, host, fontBytes)
	sum := sha256.Sum256([]byte(postHTML))
	hash := hex.EncodeToString(sum[:12])
	var cachePath string
	if cacheDir != "" {
		cachePath = filepath.Join(cacheDir, weekID+"-"+hash+".png")
		if cached, err := os.ReadFile(cachePath); err == nil && len(cached) > 0 {
			return cached, nil
		}
	}

	var out []byte
	var err error
	if chrome := findChrome(); chrome != "" && os.Getenv("OSL_DISABLE_CHROME_PNG") != "1" {
		out, err = renderWithChrome(ctx, chrome, postHTML)
	}
	if len(out) == 0 || err != nil {
		out, err = renderFallbackPNG(j, *target, host)
		if err != nil {
			return nil, err
		}
	}

	if cachePath != "" {
		_ = os.MkdirAll(cacheDir, 0700)
		tmp := cachePath + ".tmp"
		if os.WriteFile(tmp, out, 0600) == nil {
			_ = os.Rename(tmp, cachePath)
		}
	}
	return out, nil
}

func findChrome() string {
	candidates := []string{
		os.Getenv("OSL_CHROME"),
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"google-chrome",
		"google-chrome-stable",
		"chromium",
		"chromium-browser",
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if strings.Contains(c, "/") {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c
			}
		} else if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return ""
}

func renderWithChrome(ctx context.Context, chrome, docHTML string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "osl-post-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	inPath := filepath.Join(dir, "post.html")
	outPath := filepath.Join(dir, "post.png")
	if err := os.WriteFile(inPath, []byte(docHTML), 0600); err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, chrome,
		"--headless=new",
		"--disable-gpu",
		"--no-sandbox",
		"--hide-scrollbars",
		"--force-device-scale-factor=1",
		"--window-size=1600,900",
		"--virtual-time-budget=2000",
		"--screenshot="+outPath,
		"file://"+inPath,
	)
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return os.ReadFile(outPath)
}

func formatNumber(n float64) string {
	if isInteger(n) {
		s := strconv.FormatInt(int64(n), 10)
		return addCommas(s)
	}
	s := strconv.FormatFloat(n, 'f', -1, 64)
	parts := strings.SplitN(s, ".", 2)
	if len(parts) == 2 {
		return addCommas(parts[0]) + "." + parts[1]
	}
	return addCommas(s)
}

func addCommas(s string) string {
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out strings.Builder
	if neg {
		out.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		out.WriteString(s[:rem])
		if len(s) > rem {
			out.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			out.WriteByte(',')
		}
		out.WriteString(s[i : i+3])
	}
	return out.String()
}

func formatDurationMin(minutes int) string {
	h := minutes / 60
	m := minutes % 60
	parts := []string{}
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%sm", formatNumber(float64(m))))
	}
	return strings.Join(parts, " ")
}

func formatMetricValue(v *float64, unit string) string {
	if v == nil {
		return "—"
	}
	n := *v
	if unit == "s" && n >= 0 {
		total := int(math.Round(n))
		dur := formatDurationMin(total / 60)
		sec := total % 60
		parts := []string{}
		if dur != "" {
			parts = append(parts, dur)
		}
		if sec > 0 {
			parts = append(parts, fmt.Sprintf("%ss", formatNumber(float64(sec))))
		}
		if len(parts) == 0 {
			return "0s"
		}
		return strings.Join(parts, " ")
	}
	u := strings.TrimSpace(unit)
	sep := ""
	if len(u) > 1 {
		sep = " "
	}
	return formatNumber(n) + sep + html.EscapeString(u)
}

func formatWeekRange(start time.Time) string {
	end := start.AddDate(0, 0, 6)
	if start.Month() == end.Month() {
		return fmt.Sprintf("%s %d–%d", start.Format("Jan"), start.Day(), end.Day())
	}
	return fmt.Sprintf("%s %d–%s %d", start.Format("Jan"), start.Day(), end.Format("Jan"), end.Day())
}

func buildPostDocument(j *Journal, w ParsedWeek, records *RecordsFile, host string, fontBytes []byte) string {
	esc := html.EscapeString
	fontFace := ""
	if len(fontBytes) > 0 {
		fontFace = fmt.Sprintf(`@font-face{font-family:"Google Sans Flex";src:url(data:font/woff2;base64,%s) format("woff2");font-weight:1 1000;font-display:swap}`, base64.StdEncoding.EncodeToString(fontBytes))
	}

	// Build metric cards HTML
	var cardsHTML strings.Builder
	cardsHTML.WriteString(`<div class="cards">`)
	for _, m := range w.Metrics {
		plot := buildMetricPlot(m, j.Data.Days)
		summaryText := SummaryLabel(m.Summary, m.Scope)
		targetPrefix := FormatTargetPrefix(m.TargetOp)
		metricText := fmt.Sprintf(`<strong class="result">%s</strong> %s`, formatMetricValue(m.Value, m.Unit), esc(summaryText))
		if m.DailyTarget != nil {
			metricText = fmt.Sprintf(`<strong class="result">%s/%d</strong> days`, formatMetricValue(m.DaysMet, ""), m.GoalDays)
		}
		targetHTML := ""
		if m.DailyTarget != nil && m.Goal != nil {
			targetHTML = fmt.Sprintf(`<div class="target"><span>Daily goal</span><strong>%s%s</strong></div>`, esc(targetPrefix), formatMetricValue(m.Goal, m.Unit))
		} else if m.Target != nil {
			lbl := "Target"
			if plot.isWeekly {
				lbl = "Weekly target"
			}
			targetHTML = fmt.Sprintf(`<div class="target"><span>%s</span><strong>%s%s</strong></div>`, lbl, esc(targetPrefix), formatMetricValue(m.Target, m.Unit))
		}
		aggHTML := ""
		if m.DailyTarget != nil && m.Value != nil {
			aggHTML = fmt.Sprintf(`<span class="aggregate">%s %s</span>`, formatMetricValue(m.Value, m.Unit), esc(summaryText))
		}
		if plot.isWeekly {
			fmt.Fprintf(&cardsHTML, `<figure class="card" data-chart="none"><figcaption><span class="card-title">%s</span><div class="metric">%s</div>%s%s</figcaption></figure>`,
				esc(m.Name), metricText, targetHTML, aggHTML)
			continue
		}
		var daysHTML strings.Builder
		for _, d := range plot.days {
			mark := ""
			if d.showMark {
				mark = "<i></i>"
			}
			fmt.Fprintf(&daysHTML, `<div class="day%s" style="--v:%.6f">%s %s</div>`, d.state, d.height, esc(d.label), mark)
		}
		plotSVG := ""
		if plot.linePath != "" {
			plotSVG = fmt.Sprintf(`<svg class="plot" viewBox="0 0 %d 1" preserveAspectRatio="none"><path d="%s" fill="none" stroke="currentColor" stroke-width="2.5" vector-effect="non-scaling-stroke"/></svg>`, len(j.Data.Days)-1, plot.linePath)
		}
		fmt.Fprintf(&cardsHTML, `<figure class="card" data-chart="%s"><figcaption><span class="card-title">%s</span><div class="metric">%s</div>%s%s</figcaption><div class="chart" style="--zero:%.6f;--scale:%.6f">%s%s</div></figure>`,
			plot.chart, esc(m.Name), metricText, targetHTML, aggHTML, plot.zeroFraction, plot.scale, plotSVG, daysHTML.String())
	}
	cardsHTML.WriteString(`</div>`)

	// Build daily summary table
	type col struct {
		name    string
		chart   string
		metric  *MeasuredMetric
		summary string
		byDay   map[int][]ObservationRecord
	}
	cols := make([]*col, 0, len(w.Metrics))
	for i := range w.Metrics {
		m := w.Metrics[i]
		ch := m.Chart
		if ch == "" {
			ch = "bar"
		}
		cols = append(cols, &col{name: m.Name, chart: ch, metric: &m, byDay: map[int][]ObservationRecord{}})
	}
	if records != nil {
		for _, src := range records.Sources {
			byDay := map[int][]ObservationRecord{}
			for _, rec := range src.Records {
				byDay[rec.Day] = append(byDay[rec.Day], rec)
			}
			var matched *col
			for _, c := range cols {
				if c.metric != nil && c.metric.Key == src.Metric && len(c.byDay) == 0 {
					matched = c
					break
				}
			}
			if matched != nil {
				matched.byDay = byDay
				matched.summary = src.Summary
			} else {
				cols = append(cols, &col{name: src.Name, summary: src.Summary, byDay: byDay})
			}
		}
	}

	var tableHTML strings.Builder
	tableHTML.WriteString(`<table><thead><tr><th scope="col">Day</th>`)
	for _, c := range cols {
		if c.chart != "" {
			fmt.Fprintf(&tableHTML, `<th scope="col" data-chart="%s">%s</th>`, c.chart, esc(c.name))
		} else {
			fmt.Fprintf(&tableHTML, `<th scope="col">%s</th>`, esc(c.name))
		}
	}
	tableHTML.WriteString(`</tr></thead><tbody>`)
	for i, dayLabel := range j.Data.Days {
		dateLabel := w.Start.AddDate(0, 0, i).Format("Jan 2")
		fmt.Fprintf(&tableHTML, `<tr><th scope="row">%s<small>%s</small></th>`, esc(dayLabel), esc(dateLabel))
		for _, c := range cols {
			entries := c.byDay[i+1]
			reading := ""
			if c.metric != nil && i < len(c.metric.Values) && c.metric.Values[i] != nil {
				reading = formatMetricValue(c.metric.Values[i], c.metric.Unit)
			}
			if len(entries) == 0 {
				if reading != "" {
					fmt.Fprintf(&tableHTML, `<td>%s</td>`, reading)
				} else {
					tableHTML.WriteString(`<td class="empty">—</td>`)
				}
				continue
			}
			if c.metric == nil && c.summary == "count" {
				reading = formatNumber(float64(len(entries)))
			} else if c.metric == nil && c.summary == "duration" {
				totalSec := 0.0
				ok := true
				for _, e := range entries {
					if e.DurationSeconds != nil {
						totalSec += float64(*e.DurationSeconds)
					} else if e.DurationMinutes != nil {
						totalSec += *e.DurationMinutes * 60
					} else {
						ok = false
					}
				}
				if ok {
					v := totalSec
					reading = formatMetricValue(&v, "s")
				}
			}
			inferred := false
			for _, e := range entries {
				if e.Inferred != nil {
					inferred = true
					break
				}
			}
			if reading != "" && inferred {
				reading += " (inferred)"
			}
			more := ""
			if reading == "" && len(entries) > 1 {
				more = fmt.Sprintf(`<small>+%d</small>`, len(entries)-1)
			}
			label := reading
			if label == "" {
				label = esc(entries[0].Title)
			}
			fmt.Fprintf(&tableHTML, `<td>%s%s</td>`, label, more)
		}
		tableHTML.WriteString(`</tr>`)
	}
	tableHTML.WriteString(`</tbody></table>`)

	hostPrefix, _ := json.Marshal(host + " ")
	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><style>
%s
:root{--bg:#faf8ff;--surface:#f4f3fa;--ink:#1a1b21;--text:#45464f;--muted:#757780;--primary:#0056d2;--tint:#dae2ff;--on-tint:#0040a1;--teal:#006971;--mint:#a3eff8;--on-mint:#002023;--violet:#655688;--lilac:#e9ddff;--on-lilac:#4d3f6f;--flow:28px;--gap:14px;--inset:24px;font:100%%/1.5 "Google Sans Flex",system-ui,sans-serif;color:var(--ink);background:var(--bg)}
*{box-sizing:border-box}body,figure,h1,p{margin:0}
body{min-height:100vh;display:flex;flex-direction:column;justify-content:center;padding:32px 56px;background:var(--bg)}
.sheet{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));align-items:center;gap:32px 56px}
.period,.week-meta{display:flex;align-items:center;flex-wrap:wrap;gap:8px 12px;font-size:19px}
#week-label{color:var(--primary);font-weight:630;text-transform:lowercase}
#week-label::before{content:%s;color:var(--ink)}
.week-id{font-size:18px;font-weight:580;font-variant-numeric:tabular-nums;background:var(--tint);color:var(--on-tint);padding:4px 12px;border-radius:12px}
.week-meta time{color:var(--muted)}
h1{margin-top:26px;font-size:60px;font-weight:580;letter-spacing:-.02em;line-height:1.09}
.prediction{margin-top:26px;font-size:28px;line-height:1.35;color:var(--text)}
.cards{display:grid;gap:16px}
.cards:has(> :nth-child(4)){grid-template-columns:1fr 1fr}
.card{--accent:var(--primary);--fill:var(--tint);--on-fill:var(--on-tint);color:var(--on-fill);display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%%,16rem),1fr));align-items:center;align-content:center;gap:16px 32px;padding:18px 24px;border-radius:24px;background:var(--fill)}
.card:not(:first-child){--accent:var(--violet);--fill:var(--lilac);--on-fill:var(--on-lilac)}
.card:not(:first-child)[data-chart="line"]{--accent:var(--teal);--fill:var(--mint);--on-fill:var(--on-mint)}
.card figcaption{display:grid;grid-template-columns:1fr fit-content(45%%);align-items:baseline;gap:2px 12px}
.card-title{font-size:22px;font-weight:590;letter-spacing:-.02em}
.metric{grid-area:2/1;display:flex;align-items:baseline;gap:8px;color:var(--accent)}
.result{font-size:46px;font-weight:560;line-height:1.12;letter-spacing:-.035em}
.aggregate{grid-column:1/-1;font-size:16px}
.target{display:contents;text-align:right}.target span{grid-area:1/2;color:var(--accent);font-size:15px}.target strong{grid-area:2/2;font-size:27px;font-weight:510}
.chart{--base-height:56px;--height:calc(var(--base-height)*var(--scale));display:grid;grid-template-columns:repeat(7,minmax(0,1fr));position:relative;font-size:16px;font-variant-numeric:tabular-nums}
.chart .day{position:relative;text-align:center;padding-top:calc(var(--height) + 8px);color:var(--accent)}
.chart i{display:block;position:absolute;inset-inline:0;margin-inline:auto;top:calc(var(--height)*(1 - var(--v)));height:calc(var(--height)*(var(--v) - var(--zero)));width:min(57%%,48px);border-radius:20px 20px 5px 5px;background:var(--accent)}
.chart .unrecorded i{background:transparent;border:1px dashed color-mix(in srgb,currentColor 32%%,transparent)}
.plot{display:block;position:absolute;height:var(--height);width:calc(100%% * 6 / 7);left:calc(100%% / 14);overflow:visible;color:var(--accent)}
[data-chart="line"] .chart i{width:2px;background:color-mix(in srgb,currentColor 10%%,transparent)}
[data-chart="line"] .chart i::before{content:"";position:absolute;top:0;left:50%%;transform:translate(-50%%,-50%%);width:11px;height:11px;border-radius:50%%;background:currentColor}
.card:only-child{grid-template-columns:1fr;padding:32px;gap:32px}.card:only-child .chart{--base-height:155px;font-size:18px}.card:only-child .result{font-size:72px}.card:only-child .card-title{font-size:28px}.card:only-child .target strong{font-size:40px}
table{grid-column:1/-1;border-spacing:0;font-variant-numeric:tabular-nums;font-size:18px;line-height:1.2;text-align:left;color:var(--text)}
th,td{padding:8px 10px}th{font-weight:590}thead th{padding-block:10px;background:var(--surface)}thead th:first-child{border-radius:12px 0 0 12px}thead th:last-child{border-radius:0 12px 12px 0}
thead [data-chart]{color:var(--violet)}thead [data-chart="line"]{color:var(--teal)}thead [data-chart]:nth-child(2){color:var(--primary)}
tbody th{display:grid;grid-template-columns:minmax(40px,max-content) auto;gap:8px;align-items:baseline;color:var(--ink);white-space:nowrap}
small{font-size:15px;font-weight:420;color:var(--muted)}td small{margin-left:4px}.empty{color:var(--muted)}
</style></head><body><div class="sheet">
<header>
  <div class="period"><strong id="week-label">Hypothesis</strong><span class="week-meta"><span class="week-id">%s</span><time>%s</time></span></div>
  <h1>%s</h1>
  <p class="prediction">%s</p>
</header>
%s
%s
</div><script>
(async () => {
  await document.fonts.ready;
  const sheet = document.querySelector('.sheet');
  for (let s = 1; s > 0.25; s *= 0.96) {
    sheet.style.zoom = s;
    const rect = sheet.getBoundingClientRect();
    if (rect.height <= window.innerHeight - 64 && rect.width <= window.innerWidth - 112) break;
  }
})();
</script></body></html>`,
		fontFace, string(hostPrefix), esc(w.ID), esc(formatWeekRange(w.Start)), esc(w.Title), esc(w.Hypothesis), cardsHTML.String(), tableHTML.String())
}

// renderFallbackPNG generates a clean 1600x900 PNG using only the Go standard library
// when Chrome/Chromium is not installed on the host.
func renderFallbackPNG(j *Journal, w ParsedWeek, _ string) ([]byte, error) {
	const width, height = 1600, 900
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	bg := color.RGBA{255, 255, 255, 255}
	surface := color.RGBA{242, 244, 249, 255}
	tint := color.RGBA{230, 239, 255, 255}
	primary := color.RGBA{7, 86, 207, 255}
	violet := color.RGBA{104, 81, 182, 255}
	lilac := color.RGBA{239, 235, 255, 255}
	muted := color.RGBA{200, 208, 222, 255}

	draw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	// Header badge & subtle content frame
	fillRect(img, 56, 64, 280, 108, tint)
	fillRect(img, 56, 136, 700, 184, surface)
	fillRect(img, 56, 208, 660, 236, surface)

	// Draw metric cards on the right half
	cardTop := 64
	cardH := 180
	for idx, m := range w.Metrics {
		if idx >= 2 {
			break
		}
		cardBg, barColor := tint, primary
		if idx > 0 {
			cardBg, barColor = lilac, violet
		}
		y0 := cardTop + idx*(cardH+20)
		fillRect(img, 820, y0, 1544, y0+cardH, cardBg)
		maxV := 1.0
		for _, g := range m.DailyTarget {
			if g > maxV {
				maxV = g
			}
		}
		for _, v := range m.Values {
			if v != nil && *v > maxV {
				maxV = *v
			}
		}
		chartX, chartW := 1160, 350
		barW := 30
		step := chartW / 7
		baseY := y0 + cardH - 28
		maxH := cardH - 64
		for d := 0; d < 7 && d < len(m.Values); d++ {
			bx := chartX + d*step + 8
			if m.Values[d] == nil {
				h := maxH / 2
				if d < len(m.DailyTarget) && m.DailyTarget[d] > 0 {
					h = int(math.Round((m.DailyTarget[d] / maxV) * float64(maxH)))
				}
				fillRect(img, bx, baseY-h, bx+barW, baseY, muted)
			} else if *m.Values[d] > 0 {
				h := int(math.Round((*m.Values[d] / maxV) * float64(maxH)))
				if h < 4 {
					h = 4
				}
				fillRect(img, bx, baseY-h, bx+barW, baseY, barColor)
			}
		}
	}

	// Table band at bottom
	fillRect(img, 56, 480, 1544, 526, surface)
	for r := 0; r < 7; r++ {
		ry := 536 + r*44
		if r%2 == 1 {
			fillRect(img, 56, ry, 1544, ry+38, color.RGBA{249, 250, 253, 255})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	draw.Draw(img, image.Rect(x0, y0, x1, y1), &image.Uniform{c}, image.Point{}, draw.Src)
}
