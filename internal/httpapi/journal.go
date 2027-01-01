package httpapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-source-life/open-source-life/internal/journal"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/webui"
)

var (
	weekZipPathRe  = regexp.MustCompile(`^/(\d{4}-w(?:0[1-9]|[1-4]\d|5[0-3]))-data\.zip$`)
	weekDirPathRe  = regexp.MustCompile(`^/(\d{4}-w(?:0[1-9]|[1-4]\d|5[0-3]))(/)$`)
	weekBarePathRe = regexp.MustCompile(`^/(\d{4}-w(?:0[1-9]|[1-4]\d|5[0-3]))$`)
)

func (a *API) registerJournal(m *http.ServeMux) {
	m.HandleFunc("GET /data.json", a.journalData)
	m.HandleFunc("GET /api/v1/journal/view", func(w http.ResponseWriter, r *http.Request) {
		now := time.Now()
		running := a.App != nil && a.App.HasRunningTimer(r.Context())
		data, _, parsed, parseErr, err := a.loadJournalRawAt(r, now, running)
		if err == nil && len(data.Weeks) > 0 {
			err = parseErr
		}
		view := journal.BuildView(data, parsed, now)
		if err == nil && a.App != nil {
			counts := journal.LoadRevisionCounts(r.Context(), a.App)
			for i := range view.Weeks {
				if n := counts[view.Weeks[i].ID]; n > 0 {
					view.Weeks[i].RevisionCount = n
				}
			}
		}
		view.Live = running
		write(w, view, err)
	})
	m.HandleFunc("GET /api/v1/journal/weeks/{id}/history", a.journalWeekHistory)
	m.HandleFunc("POST /api/v1/journal/preview", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		var input struct {
			Days     []string                   `json:"days"`
			Measures map[string]journal.Measure `json:"measures"`
			Metrics  []journal.Metric           `json:"metrics"`
		}
		if err := decode(w, r, &input); err != nil {
			write(w, nil, err)
			return
		}
		if len(input.Days) != 7 {
			write(w, nil, &model.Error{Code: "invalid_request", Message: "Expected seven days"})
			return
		}
		write(w, model.Object{"metrics": journal.Preview(journal.Data{Days: input.Days, Measures: input.Measures}, input.Metrics)}, nil)
	})
	m.HandleFunc("POST /api/v1/journal/evaluate", a.journalEvaluate)
	m.HandleFunc("GET /assets/records/{file}", a.journalRecords)
	m.HandleFunc("GET /posts/{file}", a.journalPostImage)
	m.HandleFunc("GET /robots.txt", a.journalRobots)
	m.HandleFunc("GET /sitemap.xml", a.journalSitemap)
	m.HandleFunc("GET /llms.txt", a.journalLlms)
	m.HandleFunc("GET /widget", a.nodeWidgetHTML)
	m.HandleFunc("GET /widget.js", a.nodeWidgetScript)
}

type journalCache struct {
	mu       sync.Mutex
	key      string
	valid    bool
	data     journal.Data
	records  map[string]*journal.RecordsFile
	parsed   *journal.Journal
	parseErr error
}

func (a *API) journalCacheKey(r *http.Request, now time.Time, running bool) string {
	localGen := ""
	if a.App != nil {
		localGen = a.App.ReadGeneration(r.Context())
	}
	archiveGen := ""
	if a.Archive != nil {
		if g, err := a.Archive.Generation(r.Context()); err == nil {
			archiveGen = g
		}
	}
	timeKey := now.Format("2006-01-02")
	if running {
		timeKey = "live:" + strconv.FormatInt(now.Unix(), 10)
	}
	return localGen + "|" + archiveGen + "|" + a.PublicURL + "|" + timeKey
}

func (a *API) loadJournalRaw(r *http.Request) (journal.Data, map[string]*journal.RecordsFile, *journal.Journal, error, error) {
	now := time.Now()
	running := a.App != nil && a.App.HasRunningTimer(r.Context())
	return a.loadJournalRawAt(r, now, running)
}

func (a *API) loadJournalRawAt(r *http.Request, now time.Time, running bool) (journal.Data, map[string]*journal.RecordsFile, *journal.Journal, error, error) {
	key := a.journalCacheKey(r, now, running)
	a.journalCache.mu.Lock()
	if a.journalCache.valid && a.journalCache.key == key {
		data, records, parsed, parseErr := a.journalCache.data, a.journalCache.records, a.journalCache.parsed, a.journalCache.parseErr
		a.journalCache.mu.Unlock()
		return data, records, parsed, parseErr, nil
	}
	a.journalCache.mu.Unlock()

	data, records, err := journal.Load(r.Context(), a.App, a.Archive, a.PublicURL, now)
	if err != nil {
		return data, nil, nil, nil, err
	}
	j, parseErr := journal.Parse(data, now)
	a.journalCache.mu.Lock()
	a.journalCache.key = key
	a.journalCache.valid = true
	a.journalCache.data = data
	a.journalCache.records = records
	a.journalCache.parsed = j
	a.journalCache.parseErr = parseErr
	a.journalCache.mu.Unlock()
	return data, records, j, parseErr, nil
}

func (a *API) loadJournal(r *http.Request) (journal.Data, map[string]*journal.RecordsFile, *journal.Journal, error) {
	data, records, j, parseErr, err := a.loadJournalRaw(r)
	if err != nil {
		return data, nil, nil, err
	}
	if parseErr != nil {
		return data, records, nil, parseErr
	}
	return data, records, j, nil
}

func (a *API) journalData(w http.ResponseWriter, r *http.Request) {
	data, _, _, _, err := a.loadJournalRaw(r)
	if err != nil {
		write(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(data)
}

func (a *API) journalWeekHistory(w http.ResponseWriter, r *http.Request) {
	weekID := strings.TrimSpace(strings.ToLower(r.PathValue("id")))
	at := strings.TrimSpace(r.URL.Query().Get("at"))
	history, err := journal.LoadWeekHistory(r.Context(), a.App, a.Archive, a.PublicURL, weekID, at)
	write(w, history, err)
}

func (a *API) journalEvaluate(w http.ResponseWriter, r *http.Request) {
	if !a.Auth.IsOwner(r) {
		write(w, nil, &model.Error{Code: "owner_required", Message: "Owner sign-in required"})
		return
	}
	var req struct {
		WeekID  string           `json:"week_id"`
		Metrics []journal.Metric `json:"metrics"`
	}
	if err := decode(w, r, &req); err != nil {
		write(w, nil, err)
		return
	}
	results, err := journal.EvaluateWeek(r.Context(), a.App, a.Archive, strings.TrimSpace(strings.ToLower(req.WeekID)), time.Now(), req.Metrics)
	if err != nil {
		write(w, nil, err)
		return
	}
	write(w, map[string]any{"results": results}, nil)
}

func (a *API) journalRecords(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if !strings.HasSuffix(file, ".json") {
		http.NotFound(w, r)
		return
	}
	weekID := strings.TrimSuffix(file, ".json")
	if !journal.IsWeekID(weekID) {
		http.NotFound(w, r)
		return
	}
	_, records, _, err := a.loadJournal(r)
	if err != nil {
		write(w, nil, err)
		return
	}
	rec := records[weekID]
	if rec == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rec)
}

func (a *API) journalPostImage(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if !strings.HasSuffix(file, ".png") {
		http.NotFound(w, r)
		return
	}
	weekID := strings.TrimSuffix(file, ".png")
	if !journal.IsWeekID(weekID) {
		http.NotFound(w, r)
		return
	}
	_, records, j, err := a.loadJournal(r)
	if err != nil {
		write(w, nil, err)
		return
	}
	if _, ok := j.Data.Weeks[weekID]; !ok {
		http.NotFound(w, r)
		return
	}
	fontBytes, _ := webui.ReadAsset("assets/fonts/google-sans-flex.woff2")
	cacheDir := filepath.Join(a.App.Store.Dir, "posts")
	pngBytes, err := journal.RenderPostPNG(r.Context(), cacheDir, j, weekID, records[weekID], fontBytes)
	if err != nil {
		write(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(pngBytes)
}

func (a *API) journalRobots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if !a.App.IsPublic() {
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
		return
	}
	data, _, _, err := a.loadJournal(r)
	if err != nil {
		write(w, nil, err)
		return
	}
	_, _ = w.Write([]byte(journal.RobotsTxt(data)))
}

func (a *API) journalSitemap(w http.ResponseWriter, r *http.Request) {
	_, _, j, err := a.loadJournal(r)
	if err != nil {
		write(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(journal.SitemapXML(j)))
}

func (a *API) journalLlms(w http.ResponseWriter, r *http.Request) {
	_, records, j, err := a.loadJournal(r)
	if err != nil {
		write(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(journal.LlmsTxt(j, records)))
}

func (a *API) loadWidgetInfo(r *http.Request) (journal.WidgetInfo, error) {
	data, _, j, parseErr, err := a.loadJournalRaw(r)
	if err != nil {
		return journal.WidgetInfo{}, err
	}
	siteURL := strings.TrimSpace(a.PublicURL)
	if siteURL == "" {
		if data.Site != "" && data.Site != "https://open-source-life.com/" {
			siteURL = data.Site
		} else if r.Host != "" {
			scheme := "http"
			if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
				scheme = "https"
			}
			siteURL = scheme + "://" + r.Host + "/"
		} else {
			siteURL = data.Site
		}
	}
	info := journal.WidgetInfo{
		SiteURL:         siteURL,
		Author:          data.Author,
		Note:            data.Note,
		HypothesisCount: len(data.Weeks),
	}
	if parseErr == nil && j != nil {
		info.Journal = j
		info.HypothesisCount = len(j.Weeks)
	}
	if a.App.Mesh != nil {
		if head, headErr := a.App.Mesh.TreeHead(r.Context()); headErr == nil && head.TreeSize > 0 {
			info.LogEntries = head.TreeSize
		}
	}
	return info, nil
}

func (a *API) nodeWidgetHTML(w http.ResponseWriter, r *http.Request) {
	info, err := a.loadWidgetInfo(r)
	if err != nil {
		write(w, nil, err)
		return
	}
	theme := journal.NormalizeWidgetTheme(r.URL.Query().Get("theme"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", "frame-ancestors *")
	_, _ = w.Write([]byte(journal.RenderWidgetHTML(info, theme)))
}

func (a *API) nodeWidgetScript(w http.ResponseWriter, r *http.Request) {
	info, err := a.loadWidgetInfo(r)
	if err != nil {
		write(w, nil, err)
		return
	}
	theme := journal.NormalizeWidgetTheme(r.URL.Query().Get("theme"))
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	_, _ = w.Write([]byte(journal.RenderWidgetScript(info, theme)))
}

func (a *API) webHandler() http.Handler {
	static := webui.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.App.IsPublic() && !a.Auth.IsOwner(r) {
			static.ServeHTTP(w, r)
			return
		}
		// Local loopback nodes serve the interactive SPA directly without blocking
		// initial HTML paint on server-side OpenGraph/SEO journal evaluation.
		if a.App.Mode == "local" {
			static.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			path := r.URL.Path
			if weekZipPathRe.MatchString(path) {
				http.NotFound(w, r)
				return
			}
			if m := weekBarePathRe.FindStringSubmatch(path); m != nil {
				weekID := m[1]
				if _, _, j, err := a.loadJournal(r); err == nil {
					if _, ok := journal.MetaForRoute(j, weekID); ok {
						target := "/" + weekID + "/"
						if r.URL.RawQuery != "" {
							target += "?" + r.URL.RawQuery
						}
						http.Redirect(w, r, target, http.StatusPermanentRedirect)
						return
					}
				}
			}
			if path == "/" {
				if _, _, j, err := a.loadJournal(r); err == nil {
					if meta, ok := journal.MetaForRoute(j, ""); ok {
						webui.ServeIndex(w, r, meta.Title, meta.HeadHTML())
						return
					}
				}
			}
			if m := weekDirPathRe.FindStringSubmatch(path); m != nil {
				weekID := m[1]
				if _, _, j, err := a.loadJournal(r); err == nil {
					if meta, ok := journal.MetaForRoute(j, weekID); ok {
						webui.ServeIndex(w, r, meta.Title, meta.HeadHTML())
						return
					}
				}
			}
		}
		static.ServeHTTP(w, r)
	})
}
