package journal

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"strings"
)

// WidgetInfo holds public display metadata for an embeddable node card widget.
type WidgetInfo struct {
	SiteURL         string
	Host            string
	Author          string
	Note            string
	HypothesisCount int
	LogEntries      int64
	Journal         *Journal
}

// NormalizeWidgetTheme normalizes a requested theme to "auto", "light", or "dark".
func NormalizeWidgetTheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "light":
		return "light"
	case "dark":
		return "dark"
	default:
		return "auto"
	}
}

func normalizeNodeURL(raw string) (siteURL, origin, host string) {
	trimmed := strings.TrimSpace(raw)
	if u, err := url.Parse(trimmed); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		origin = strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		siteURL = origin + "/"
		host = u.Hostname()
		if host == "" {
			host = u.Host
		}
		return siteURL, origin, host
	}
	return "https://open-source-life.com/", "https://open-source-life.com", "open-source-life.com"
}

// RenderWidgetCSS returns the self-contained Material 3 Expressive stylesheet
// shared between the standalone /widget iframe document and the /widget.js Shadow DOM card.
func RenderWidgetCSS() string {
	return `:host {
  display: block;
  width: 100%;
  min-width: 0;
  color-scheme: light dark;
}

.osl-widget {
  --osl-primary: #0056d2;
  --osl-on-primary: #ffffff;
  --osl-primary-container: #dae2ff;
  --osl-on-primary-container: #0040a1;
  --osl-secondary-container: #e1dfff;
  --osl-on-secondary-container: #434465;
  --osl-teal: #006971;
  --osl-teal-container: #a3eff8;
  --osl-on-teal-container: #002023;
  --osl-surface: #f4f3fa;
  --osl-surface-hover: #eeedf4;
  --osl-surface-active: #e8e7ef;
  --osl-surface-inner: #ffffff;
  --osl-on-surface: #1a1b21;
  --osl-on-surface-variant: #45464f;
  --osl-outline: #757780;
  --osl-outline-variant: #c5c6d0;
  display: block;
  width: 100%;
  min-width: 0;
  color-scheme: light dark;
  font: 100%/1.5 "Google Sans Flex", system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
  -webkit-font-smoothing: antialiased;
  text-rendering: optimizeLegibility;
  container-type: inline-size;
}

@media (prefers-color-scheme: dark) {
  .osl-widget:not([data-theme="light"]) {
    --osl-primary: #b2c5ff;
    --osl-on-primary: #002b72;
    --osl-primary-container: #304578;
    --osl-on-primary-container: #dae2ff;
    --osl-secondary-container: #434465;
    --osl-on-secondary-container: #e1dfff;
    --osl-teal: #85d3dc;
    --osl-teal-container: #004f55;
    --osl-on-teal-container: #a3eff8;
    --osl-surface: #1e1f25;
    --osl-surface-hover: #24262c;
    --osl-surface-active: #2b2d34;
    --osl-surface-inner: #282a2f;
    --osl-on-surface: #e2e2e9;
    --osl-on-surface-variant: #c5c6d0;
    --osl-outline: #8f909a;
    --osl-outline-variant: #45464f;
  }
}

.osl-widget[data-theme="dark"] {
  --osl-primary: #b2c5ff;
  --osl-on-primary: #002b72;
  --osl-primary-container: #304578;
  --osl-on-primary-container: #dae2ff;
  --osl-secondary-container: #434465;
  --osl-on-secondary-container: #e1dfff;
  --osl-teal: #85d3dc;
  --osl-teal-container: #004f55;
  --osl-on-teal-container: #a3eff8;
  --osl-surface: #1e1f25;
  --osl-surface-hover: #24262c;
  --osl-surface-active: #2b2d34;
  --osl-surface-inner: #282a2f;
  --osl-on-surface: #e2e2e9;
  --osl-on-surface-variant: #c5c6d0;
  --osl-outline: #8f909a;
  --osl-outline-variant: #45464f;
  color-scheme: dark;
}

.osl-widget[data-theme="light"] {
  color-scheme: light;
}

.osl-widget *, .osl-widget *::before, .osl-widget *::after {
  box-sizing: border-box;
}

.osl-card {
  display: flex;
  flex-direction: column;
  gap: 16px;
  width: 100%;
  min-width: 0;
  padding: clamp(20px, 4.5cqi, 28px);
  border-radius: 28px;
  background: var(--osl-surface);
  color: var(--osl-on-surface);
  text-decoration: none;
  overflow-wrap: anywhere;
  transition: background-color 120ms cubic-bezier(0.2, 0, 0, 1), transform 180ms cubic-bezier(0.2, 0, 0, 1);
}

@media (hover: hover) {
  .osl-card:hover {
    background: var(--osl-surface-hover);
  }
}

.osl-card:active {
  background: var(--osl-surface-active);
  transform: scale(0.992);
}

.osl-card:focus-visible {
  outline: 3px solid var(--osl-primary);
  outline-offset: 3px;
}

@media (prefers-reduced-motion: reduce) {
  .osl-card {
    transition: none;
  }
  .osl-card:active {
    transform: none;
  }
}

.osl-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
}

.osl-identity {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}

.osl-badge {
  width: 44px;
  height: 44px;
  border-radius: 16px;
  background: var(--osl-primary-container);
  color: var(--osl-on-primary-container);
  display: grid;
  place-items: center;
  flex-shrink: 0;
}

.osl-badge svg {
  width: 24px;
  height: 24px;
  display: block;
}

.osl-id-text {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
}

.osl-host {
  font-size: 1.0625rem;
  font-weight: 640;
  line-height: 1.2;
  letter-spacing: -0.02em;
  color: var(--osl-on-surface);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.osl-author {
  font-size: 0.875rem;
  line-height: 1.3;
  color: var(--osl-on-surface-variant);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.osl-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 32px;
  padding: 4px 12px;
  border-radius: 999px;
  background: var(--osl-primary-container);
  color: var(--osl-on-primary-container);
  font-size: 0.8125rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  flex-shrink: 0;
}

.osl-pill svg {
  width: 14px;
  height: 14px;
  display: block;
}

.osl-body {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.osl-period {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 10px;
  font-size: 0.84375rem;
  line-height: 1.3;
}

.osl-eyebrow {
  color: var(--osl-primary);
  font-weight: 620;
}

.osl-range {
  color: var(--osl-outline);
  font-variant-numeric: tabular-nums;
}

.osl-title {
  margin: 0;
  font-size: clamp(1.125rem, 3.8cqi, 1.375rem);
  font-weight: 620;
  line-height: 1.22;
  letter-spacing: -0.024em;
  color: var(--osl-on-surface);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.osl-desc {
  margin: 0;
  font-size: 0.9375rem;
  line-height: 1.5;
  color: var(--osl-on-surface-variant);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.osl-metric {
  --osl-m-accent: var(--osl-primary);
  --osl-m-fill: var(--osl-primary-container);
  --osl-m-on-fill: var(--osl-on-primary-container);
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(136px, 1.05fr);
  align-items: center;
  gap: 14px 18px;
  padding: 16px 18px;
  border-radius: 20px;
  background: var(--osl-m-fill);
  color: var(--osl-m-on-fill);
}

.osl-metric[data-chart="line"] {
  --osl-m-accent: var(--osl-teal);
  --osl-m-fill: var(--osl-teal-container);
  --osl-m-on-fill: var(--osl-on-teal-container);
}

.osl-metric-copy {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.osl-metric-name {
  font-size: 0.90625rem;
  font-weight: 600;
  line-height: 1.25;
  letter-spacing: -0.015em;
  color: var(--osl-m-on-fill);
}

.osl-metric-val {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 0 6px;
  color: var(--osl-m-accent);
  font-size: 0.84375rem;
}

.osl-metric-num {
  font-size: clamp(1.375rem, 5.5cqi, 1.875rem);
  font-weight: 580;
  line-height: 1.12;
  letter-spacing: -0.03em;
  font-variant-numeric: tabular-nums;
}

.osl-metric-sub {
  font-size: 0.8125rem;
  line-height: 1.3;
  color: var(--osl-m-on-fill);
  opacity: 0.84;
  font-variant-numeric: tabular-nums;
}

.osl-chart {
  --base-h: 44px;
  --h: calc(var(--base-h) * var(--scale));
  display: grid;
  grid-template-columns: repeat(7, minmax(0, 1fr));
  position: relative;
  font-size: 0.6875rem;
  font-variant-numeric: tabular-nums;
}

.osl-day {
  position: relative;
  text-align: center;
  padding-top: calc(var(--h) + 6px);
  color: var(--osl-m-accent);
  line-height: 1.1;
}

.osl-day i {
  display: block;
  position: absolute;
  inset-inline: 0;
  margin-inline: auto;
  top: calc(var(--h) * (1 - var(--v)));
  height: calc(var(--h) * (var(--v) - var(--zero)));
  width: min(56%, 16px);
  border-radius: 8px 8px 3px 3px;
  background: var(--osl-m-accent);
}

.osl-day.unrecorded i {
  background: transparent;
  border: 1px dashed color-mix(in srgb, currentColor 38%, transparent);
}

.osl-plot {
  display: block;
  position: absolute;
  height: var(--h);
  width: calc(100% * 6 / 7);
  left: calc(100% / 14);
  overflow: visible;
  color: var(--osl-m-accent);
}

.osl-metric[data-chart="line"] .osl-day i {
  width: 2px;
  background: color-mix(in srgb, currentColor 14%, transparent);
}

.osl-metric[data-chart="line"] .osl-day i::before {
  content: "";
  position: absolute;
  top: 0;
  left: 50%;
  transform: translate(-50%, -50%);
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: currentColor;
}

.osl-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  padding-top: 2px;
  font-size: 0.84375rem;
  color: var(--osl-on-surface-variant);
}

.osl-stats {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-variant-numeric: tabular-nums;
}

.osl-dot {
  opacity: 0.45;
}

.osl-cta {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--osl-primary);
  font-weight: 600;
  white-space: nowrap;
}

.osl-cta svg {
  width: 15px;
  height: 15px;
  display: block;
}

@container (max-width: 390px) {
  .osl-metric {
    grid-template-columns: minmax(0, 1fr);
  }
}
`
}

func renderWidgetMetric(m MeasuredMetric, days []string) string {
	esc := html.EscapeString
	plot := buildMetricPlot(m, days)
	summaryText := SummaryLabel(m.Summary, m.Scope)
	targetPrefix := FormatTargetPrefix(m.TargetOp)

	var valueHTML string
	if m.DailyTarget != nil {
		valueHTML = fmt.Sprintf(`<strong class="osl-metric-num">%s/%d</strong><span>days</span>`, formatMetricValue(m.DaysMet, ""), m.GoalDays)
	} else {
		valueHTML = fmt.Sprintf(`<strong class="osl-metric-num">%s</strong><span>%s</span>`, formatMetricValue(m.Value, m.Unit), esc(summaryText))
	}

	var subParts []string
	if m.DailyTarget != nil && m.Goal != nil {
		subParts = append(subParts, fmt.Sprintf("Goal %s%s/day", esc(targetPrefix), formatMetricValue(m.Goal, m.Unit)))
	} else if m.Target != nil {
		subParts = append(subParts, fmt.Sprintf("Target %s%s", esc(targetPrefix), formatMetricValue(m.Target, m.Unit)))
	}
	if m.DailyTarget != nil && m.Value != nil {
		subParts = append(subParts, fmt.Sprintf("%s %s", formatMetricValue(m.Value, m.Unit), esc(summaryText)))
	}
	subHTML := ""
	if len(subParts) > 0 {
		subHTML = fmt.Sprintf(`<span class="osl-metric-sub">%s</span>`, strings.Join(subParts, " · "))
	}

	if plot.isWeekly {
		return fmt.Sprintf(`<div class="osl-metric" data-chart="none" style="grid-template-columns:minmax(0,1fr)"><div class="osl-metric-copy"><span class="osl-metric-name">%s</span><div class="osl-metric-val">%s</div>%s</div></div>`,
			esc(m.Name), valueHTML, subHTML)
	}

	var daysHTML strings.Builder
	for _, d := range plot.days {
		mark := ""
		if d.showMark {
			mark = "<i></i>"
		}
		state := ""
		if d.state == " unrecorded" {
			state = " unrecorded"
		}
		shortDay := d.label
		if len(shortDay) > 1 {
			shortDay = string([]rune(shortDay)[0])
		}
		fmt.Fprintf(&daysHTML, `<div class="osl-day%s" style="--v:%.6f">%s%s</div>`, state, d.height, esc(shortDay), mark)
	}

	plotSVG := ""
	if plot.linePath != "" && len(days) > 1 {
		plotSVG = fmt.Sprintf(`<svg class="osl-plot" viewBox="0 0 %d 1" preserveAspectRatio="none" aria-hidden="true"><path d="%s" fill="none" stroke="currentColor" stroke-width="2.2" vector-effect="non-scaling-stroke"/></svg>`, len(days)-1, plot.linePath)
	}

	return fmt.Sprintf(`<div class="osl-metric" data-chart="%s"><div class="osl-metric-copy"><span class="osl-metric-name">%s</span><div class="osl-metric-val">%s</div>%s</div><div class="osl-chart" style="--zero:%.6f;--scale:%.6f">%s%s</div></div>`,
		esc(plot.chart), esc(m.Name), valueHTML, subHTML, plot.zeroFraction, plot.scale, plotSVG, daysHTML.String())
}

// RenderWidgetBody renders the inner HTML markup for a node card widget.
func RenderWidgetBody(info WidgetInfo, theme string) string {
	esc := html.EscapeString
	siteURL, _, host := normalizeNodeURL(info.SiteURL)
	if nonBlank(info.Host) {
		host = strings.TrimSpace(info.Host)
	}
	author := strings.TrimSpace(info.Author)
	if author == "" || strings.EqualFold(author, SiteName) {
		author = SiteName + " node"
	} else {
		author = author + " · " + SiteName
	}

	const brandSVG = `<svg viewBox="0 0 32 32" aria-hidden="true"><path fill="currentColor" d="M16 1.5A29 29 0 0 1 21.63 5.74A7.05 7.05 0 0 1 10.37 5.74A29 29 0 0 1 16 1.5ZM7.71 8.69A10.97 10.97 0 0 0 24.29 8.69A29 29 0 0 1 28.04 14.92A18.03 18.03 0 0 1 3.96 14.92A29 29 0 0 1 7.71 8.69ZM2.56 18.85A21.95 21.95 0 0 0 29.44 18.85A29 29 0 0 1 30.5 26.61A29 29 0 0 1 1.5 26.61A29 29 0 0 1 2.56 18.85Z"/></svg>`
	const arrowSVG = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7 17 17 7M9 7h8v8"/></svg>`

	pillText := "Live node"
	var bodyHTML strings.Builder
	var metricHTML string

	if info.Journal != nil && len(info.Journal.Weeks) > 0 {
		latest := info.Journal.Latest
		pillText = latest.ID
		fmt.Fprintf(&bodyHTML, `<div class="osl-body"><div class="osl-period"><span class="osl-eyebrow">%s</span><span class="osl-range">%s</span></div><h3 class="osl-title">%s</h3>`,
			esc(info.Journal.Label), esc(formatWeekRange(latest.Start)), esc(latest.Title))
		if nonBlank(latest.Hypothesis) {
			fmt.Fprintf(&bodyHTML, `<p class="osl-desc">%s</p>`, esc(latest.Hypothesis))
		}
		bodyHTML.WriteString(`</div>`)
		if len(latest.Metrics) > 0 {
			metricHTML = renderWidgetMetric(latest.Metrics[0], info.Journal.Data.Days)
		}
	} else {
		desc := strings.TrimSpace(info.Note)
		if desc == "" {
			desc = "Self-hosted weekly hypothesis lab, unified timeline, and verifiable personal archive."
		}
		fmt.Fprintf(&bodyHTML, `<div class="osl-body"><p class="osl-desc">%s</p></div>`, esc(desc))
	}

	var statItems []string
	hypCount := info.HypothesisCount
	if hypCount == 0 && info.Journal != nil {
		hypCount = len(info.Journal.Weeks)
	}
	if hypCount == 1 {
		statItems = append(statItems, "1 hypothesis")
	} else if hypCount > 1 {
		statItems = append(statItems, fmt.Sprintf("%s hypotheses", formatNumber(float64(hypCount))))
	}
	if info.LogEntries > 0 {
		statItems = append(statItems, fmt.Sprintf("%s verified log entries", formatNumber(float64(info.LogEntries))))
	}
	if len(statItems) == 0 {
		statItems = append(statItems, "Self-hosted Open Source Life node")
	}
	statsHTML := strings.Join(statItems, `<span class="osl-dot" aria-hidden="true">·</span>`)

	themeAttr := ""
	switch NormalizeWidgetTheme(theme) {
	case "light":
		themeAttr = ` data-theme="light"`
	case "dark":
		themeAttr = ` data-theme="dark"`
	}

	return fmt.Sprintf(`<div class="osl-widget"%s><a class="osl-card" href="%s" target="_blank" rel="noopener noreferrer" aria-label="%s — %s"><div class="osl-head"><div class="osl-identity"><div class="osl-badge" aria-hidden="true">%s</div><div class="osl-id-text"><span class="osl-host">%s</span><span class="osl-author">%s</span></div></div><span class="osl-pill">%s</span></div>%s%s<div class="osl-foot"><span class="osl-stats">%s</span><span class="osl-cta">Visit node %s</span></div></a></div>`,
		themeAttr,
		esc(siteURL),
		esc(host),
		esc(SiteName),
		brandSVG,
		esc(host),
		esc(author),
		esc(pillText),
		bodyHTML.String(),
		metricHTML,
		statsHTML,
		arrowSVG,
	)
}

// RenderWidgetHTML renders the standalone embeddable HTML document for GET /widget.
func RenderWidgetHTML(info WidgetInfo, theme string) string {
	esc := html.EscapeString
	_, _, host := normalizeNodeURL(info.SiteURL)
	if nonBlank(info.Host) {
		host = strings.TrimSpace(info.Host)
	}
	normalizedTheme := NormalizeWidgetTheme(theme)
	colorScheme := "light dark"
	if normalizedTheme == "light" || normalizedTheme == "dark" {
		colorScheme = normalizedTheme
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="%s">
  <title>%s — %s</title>
  <style>
    @font-face {
      font-family: "Google Sans Flex";
      src: url("/assets/fonts/google-sans-flex.woff2") format("woff2");
      font-weight: 100 900;
      font-display: swap;
    }
    html, body {
      margin: 0;
      padding: 0;
      background: transparent;
      overflow: hidden;
    }
%s
  </style>
</head>
<body>
%s
  <script>
    (() => {
      const notify = () => {
        if (window.parent === window) return;
        const h = Math.ceil(document.documentElement.scrollHeight);
        if (h > 0) {
          window.parent.postMessage({ type: "osl-widget:resize", src: window.location.href, height: h }, "*");
        }
      };
      notify();
      if (typeof ResizeObserver === "function") {
        new ResizeObserver(notify).observe(document.body);
      }
      if (document.fonts && document.fonts.ready) {
        document.fonts.ready.then(notify).catch(() => {});
      }
    })();
  </script>
</body>
</html>
`, colorScheme, esc(host), esc(SiteName), RenderWidgetCSS(), RenderWidgetBody(info, normalizedTheme))
}

func jsSafeJSON(v any) string {
	b, _ := json.Marshal(v)
	s := string(b)
	s = strings.ReplaceAll(s, "<", `\u003c`)
	s = strings.ReplaceAll(s, "\u2028", `\u2028`)
	s = strings.ReplaceAll(s, "\u2029", `\u2029`)
	return s
}

// RenderWidgetScript renders the self-contained progressive embed script for GET /widget.js.
func RenderWidgetScript(info WidgetInfo, theme string) string {
	_, origin, _ := normalizeNodeURL(info.SiteURL)
	normalizedTheme := NormalizeWidgetTheme(theme)
	cssJSON := jsSafeJSON(RenderWidgetCSS())
	bodyJSON := jsSafeJSON(RenderWidgetBody(info, normalizedTheme))
	originJSON := jsSafeJSON(origin)
	defaultThemeJSON := jsSafeJSON(normalizedTheme)

	return fmt.Sprintf(`(() => {
  const NODE_ORIGIN = %s;
  const CARD_CSS = %s;
  const CARD_HTML = %s;
  const DEFAULT_THEME = %s;
  const currentScript = document.currentScript;

  const normalizeOrigin = (raw) => {
    if (!raw) return "";
    try {
      return new URL(raw, window.location.href).origin.toLowerCase();
    } catch {
      return "";
    }
  };
  const SCRIPT_ORIGIN = currentScript && currentScript.src ? normalizeOrigin(currentScript.src) : "";
  const matchesOrigin = (raw) => {
    const o = normalizeOrigin(raw);
    return Boolean(o) && (o === NODE_ORIGIN || (SCRIPT_ORIGIN && o === SCRIPT_ORIGIN));
  };

  const makeHost = (theme) => {
    const host = document.createElement("div");
    host.className = "osl-widget-host";
    host.setAttribute("data-osl-widget-mounted", "true");
    host.style.display = "block";
    host.style.width = "100%%";
    host.style.minWidth = "0";
    const shadow = host.attachShadow({ mode: "open" });
    const style = document.createElement("style");
    style.textContent = CARD_CSS;
    const tpl = document.createElement("template");
    tpl.innerHTML = CARD_HTML;
    const root = tpl.content.querySelector(".osl-widget");
    const chosen = (theme || DEFAULT_THEME || "").toLowerCase();
    if (root) {
      if (chosen === "light" || chosen === "dark") {
        root.setAttribute("data-theme", chosen);
      } else if (chosen === "auto") {
        root.removeAttribute("data-theme");
      }
    }
    shadow.appendChild(style);
    shadow.appendChild(tpl.content);
    return host;
  };

  const mountTargets = () => {
    let mounted = 0;
    const nodes = document.querySelectorAll("[data-osl-widget]:not([data-osl-widget-mounted])");
    for (const el of nodes) {
      const target = el.getAttribute("data-osl-widget") || el.getAttribute("href") || "";
      if (target && !matchesOrigin(target)) continue;
      if (!target && nodes.length > 1) continue;
      const theme = el.getAttribute("data-theme") || "";
      el.replaceWith(makeHost(theme));
      mounted++;
    }
    return mounted;
  };

  let totalMounted = mountTargets();
  const finish = () => {
    totalMounted += mountTargets();
    if (totalMounted > 0) return;
    if (currentScript && currentScript.parentNode && !currentScript.hasAttribute("data-osl-widget-mounted")) {
      const target = currentScript.getAttribute("data-osl-widget");
      if (target && !matchesOrigin(target)) return;
      currentScript.setAttribute("data-osl-widget-mounted", "true");
      const theme = currentScript.getAttribute("data-theme") || "";
      currentScript.parentNode.insertBefore(makeHost(theme), currentScript);
      totalMounted++;
    }
  };

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", finish, { once: true });
  } else {
    finish();
  }
})();
`, originJSON, cssJSON, bodyJSON, defaultThemeJSON)
}
