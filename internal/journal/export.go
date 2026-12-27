package journal

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/url"
	"slices"
	"strings"
)

func DataFile(id, ext string) string {
	return id + "-data." + ext
}

// WriteWeekZip builds the single-week public ZIP archive containing only that
// week's data JSON, its referenced measures, its records JSON, and any media.
func WriteWeekZip(w io.Writer, data Data, id string, records *RecordsFile, readAsset func(path string) ([]byte, error)) error {
	week, ok := data.Weeks[id]
	if !ok {
		return fmt.Errorf("missing week %s", id)
	}
	measures := map[string]Measure{}
	for _, m := range week.Metrics {
		if def, exists := data.Measures[m.Key]; exists {
			measures[m.Key] = def
		}
	}
	weekly := data
	weekly.Measures = measures
	weekly.Weeks = map[string]Week{id: week}

	zw := zip.NewWriter(w)
	writeEntry := func(name string, body []byte) error {
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = f.Write(body)
		return err
	}

	weeklyJSON, err := json.MarshalIndent(weekly, "", "  ")
	if err != nil {
		return err
	}
	if err := writeEntry(DataFile(id, "json"), append(weeklyJSON, '\n')); err != nil {
		return err
	}

	if week.Observations != "" && records != nil {
		recJSON, err := json.MarshalIndent(records, "", "  ")
		if err != nil {
			return err
		}
		if err := writeEntry(week.Observations, append(recJSON, '\n')); err != nil {
			return err
		}
		media, err := MediaFiles(records)
		if err != nil {
			return err
		}
		paths := make([]string, 0, len(media))
		for p := range media {
			paths = append(paths, p)
		}
		slices.Sort(paths)
		for _, p := range paths {
			if readAsset == nil {
				return fmt.Errorf("missing asset reader for %s", p)
			}
			body, err := readAsset(p)
			if err != nil {
				return fmt.Errorf("read media %s: %w", p, err)
			}
			if err := writeEntry(p, body); err != nil {
				return err
			}
		}
	}

	return zw.Close()
}

func RobotsTxt(data Data) string {
	return fmt.Sprintf("User-agent: *\nAllow: /\n\nSitemap: %ssitemap.xml\n", data.Site)
}

func SitemapXML(j *Journal) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	b.WriteString("<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n")
	writeURL := func(u string) {
		b.WriteString("  <url><loc>")
		b.WriteString(html.EscapeString(u))
		b.WriteString("</loc></url>\n")
	}
	writeURL(j.Data.Site)
	for _, w := range j.Weeks {
		writeURL(j.Data.Site + w.ID + "/")
	}
	for _, id := range j.BaselineOrder {
		writeURL(j.Data.Site + id + "/")
	}
	b.WriteString("</urlset>\n")
	return b.String()
}

func LlmsTxt(j *Journal, records map[string]*RecordsFile) string {
	site := j.Data.Site
	lines := []string{
		"# " + SiteName + " by " + j.Data.Author,
		"",
		"> One personal experiment per ISO week. The results describe one person and cannot establish causation.",
		"",
		"- [Weekly measurements](" + site + "data.json)",
		"- [Dashboard and method](" + site + ")",
		"- [MCP endpoint (Streamable HTTP)](" + site + "mcp)",
		"- [Source repository](" + j.Data.Repository + ")",
		"",
		"Join each weeks[id].metrics[].key to measures for units and summary (inline metric fields override defaults). The first metric is primary.",
		"Daily metrics have 7 values (Monday through Sunday); weekly metrics (scope='weekly') report a single whole-week value. Optional formula documents live computation.",
		"dailyTarget is a single goal or seven daily goals; target is a weekly goal. Optional targetOp defaults to '>=' (also supports '<=', '>', '<', '=').",
		"Baseline arrays are historical weeks in chronological order. Keep them separate from the experiment.",
		"Each optional observations path links to the week’s source records.",
		j.Data.Note,
		"",
		"## Hypotheses",
		"",
	}
	for _, w := range j.Weeks {
		source := ""
		if w.Observations != "" && records[w.ID] != nil {
			source = fmt.Sprintf(" · [Weekly records](%s%s)", site, w.Observations)
		}
		lines = append(lines, fmt.Sprintf("- [%s — %s](%s)%s",
			w.ID, w.Title, w.URL, source))
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

type PageMeta struct {
	Title       string
	Description string
	Canonical   string
	OGType      string
	ImageURL    string
	DataURL     string
	JSONLD      string
}

// MetaForRoute computes SEO, OpenGraph, and JSON-LD metadata for "/", "/{week}/", or "/{baseline}/".
func MetaForRoute(j *Journal, weekID string) (PageMeta, bool) {
	u, err := url.Parse(j.Data.Site)
	host := "open-source-life.com"
	if err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	dataURL := j.Data.Site + "data.json"

	if weekID == "" {
		desc := j.Data.Author + "’s weekly hypotheses, daily measurements and the ideas behind " + SiteName + "."
		ld := marshalScriptJSON(map[string]any{
			"@context": "https://schema.org",
			"@type":    "WebSite",
			"name":     SiteName,
			"url":      j.Data.Site,
		})
		return PageMeta{
			Title:       SiteName + " — " + host,
			Description: desc,
			Canonical:   j.Data.Site,
			OGType:      "website",
			ImageURL:    j.Data.Site + "posts/" + j.Latest.ID + ".png",
			DataURL:     dataURL,
			JSONLD:      ld,
		}, true
	}

	if _, isBaseline := j.BaselinePages[weekID]; isBaseline {
		desc := "No hypothesis was published for this week."
		canonical := j.Data.Site + weekID + "/"
		return PageMeta{
			Title:       "Baseline — " + weekID + " — " + host,
			Description: desc,
			Canonical:   canonical,
			OGType:      "article",
			ImageURL:    j.Data.Site + "icons/icon-192.png",
			DataURL:     dataURL,
		}, true
	}

	for _, w := range j.Weeks {
		if w.ID != weekID {
			continue
		}
		imageURL := j.Data.Site + "posts/" + w.ID + ".png"
		ld := marshalScriptJSON(map[string]any{
			"@context":    "https://schema.org",
			"@type":       "BlogPosting",
			"url":         w.URL,
			"headline":    w.Title,
			"description": w.Hypothesis,
			"image":       imageURL,
			"author":      map[string]any{"@type": "Person", "name": j.Data.Author},
		})
		return PageMeta{
			Title:       w.Title + " — " + w.ID + " — " + host,
			Description: w.Hypothesis,
			Canonical:   w.URL,
			OGType:      "article",
			ImageURL:    imageURL,
			DataURL:     dataURL,
			JSONLD:      ld,
		}, true
	}
	return PageMeta{}, false
}

func marshalScriptJSON(v any) string {
	b, _ := json.Marshal(v)
	return strings.ReplaceAll(string(b), "<", `\u003c`)
}

// RenderMetaHead returns the HTML meta/link/ld+json tags to inject into <head>.
func (m PageMeta) HeadHTML() string {
	esc := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, "\n\t\t<meta name=\"description\" content=\"%s\" />", esc(m.Description))
	fmt.Fprintf(&b, "\n\t\t<link rel=\"canonical\" href=\"%s\" />", esc(m.Canonical))
	fmt.Fprintf(&b, "\n\t\t<meta property=\"og:type\" content=\"%s\" />", esc(m.OGType))
	fmt.Fprintf(&b, "\n\t\t<meta property=\"og:title\" content=\"%s\" />", esc(m.Title))
	fmt.Fprintf(&b, "\n\t\t<meta property=\"og:description\" content=\"%s\" />", esc(m.Description))
	fmt.Fprintf(&b, "\n\t\t<meta property=\"og:url\" content=\"%s\" />", esc(m.Canonical))
	fmt.Fprintf(&b, "\n\t\t<meta property=\"og:image\" content=\"%s\" />", esc(m.ImageURL))
	fmt.Fprintf(&b, "\n\t\t<meta name=\"twitter:card\" content=\"summary_large_image\" />")
	fmt.Fprintf(&b, "\n\t\t<meta name=\"twitter:image\" content=\"%s\" />", esc(m.ImageURL))
	fmt.Fprintf(&b, "\n\t\t<link rel=\"alternate\" type=\"application/json\" title=\"All weekly hypotheses and daily readings\" href=\"%s\" />", esc(m.DataURL))
	if m.JSONLD != "" {
		fmt.Fprintf(&b, "\n\t\t<script type=\"application/ld+json\">%s</script>", m.JSONLD)
	}
	return b.String()
}
