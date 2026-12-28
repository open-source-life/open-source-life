package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/journal"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func seedJournalFixture(t *testing.T, ctx context.Context, a *app.App) {
	t.Helper()
	f := func(v float64) *float64 { return &v }
	cfg := journal.SiteConfig{
		Site:       "https://open-source-life.com/",
		Repository: "https://github.com/open-source-life/open-source-life",
		Author:     "Researcher",
		Email:      "researcher@example.com",
		Days:       []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		TimeZone:   "UTC",
		Measures: map[string]journal.Measure{
			"focus_time": {Name: "Focus time", Unit: "s", Summary: "sum", Chart: "bar"},
		},
	}
	if _, err := a.Store.DB.ExecContext(ctx, "INSERT INTO preferences(key,json) VALUES(?,?)",
		"journal", app.JSON(model.Object{"revision": "pref-1", "value": cfg})); err != nil {
		t.Fatal(err)
	}
	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	goal := 3600.0
	week := journal.Week{
		Title:      "Deferred Optimization",
		Hypothesis: "Deferring optimization preserves momentum.",
		Method:     "Measure daily focus sessions.",
		Metrics: []journal.Metric{{
			Key:         "focus_time",
			Stream:      "time_entries",
			DailyTarget: &journal.DailyTarget{Series: []float64{goal, goal, goal, goal, goal, goal, 0}},
			Values:      []*float64{f(4200), f(3800), nil, nil, nil, nil, nil},
			Baseline: [][]*float64{
				{f(1800), f(2400), f(1800), f(2400), f(1800), f(2400), nil},
				{f(2000), f(2200), f(2000), f(2200), f(2000), f(2200), nil},
				{f(2100), f(2100), f(2100), f(2100), f(2100), f(2100), nil},
				{f(2200), f(2300), f(2200), f(2300), f(2200), f(2300), nil},
			},
		}},
	}
	rec := &journal.RecordsFile{
		Week: "2026-w51",
		Sources: []journal.ObservationSource{{
			Name:    "Time",
			Metric:  "focus_time",
			Records: []journal.ObservationRecord{{Day: 0, Time: "09:00", Title: "Deep work"}},
		}},
	}
	updated := "2026-12-14T17:00:00Z"
	item, err := journal.WeekToItem("2026-w51", week, rec, def, &updated)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}
}

func TestJournalPublicRoutesAndAuth(t *testing.T) {
	t.Setenv("OSL_DISABLE_CHROME_PNG", "1")
	ctx := context.Background()
	dir := t.TempDir()
	st, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "hosted")
	if err != nil {
		t.Fatal(err)
	}
	if a.IsPublic() {
		t.Fatal("hosted node should default to private")
	}
	if err := a.SetPublic(ctx, true); err != nil {
		t.Fatal(err)
	}
	seedJournalFixture(t, ctx, a)
	mgr, err := auth.New(auth.Config{
		Mode:      "hosted",
		DataDir:   filepath.Join(dir, "private"),
		PublicURL: "https://open-source-life.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{App: a, Auth: mgr, PublicURL: "https://open-source-life.com"}
	h := api.Handler()

	req := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://open-source-life.com"+path, nil)
		r.Host = "open-source-life.com"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 1. Homepage SSR meta & JSON-LD
	home := req(http.MethodGet, "/")
	if home.Code != http.StatusOK {
		t.Fatalf("GET / = %d", home.Code)
	}
	homeBody := home.Body.String()
	for _, want := range []string{
		"<title>Open Source Life — open-source-life.com</title>",
		`rel="canonical" href="https://open-source-life.com/"`,
		`rel="alternate" type="application/json"`,
		`"@type":"WebSite"`,
	} {
		if !strings.Contains(homeBody, want) {
			t.Errorf("GET / missing %q", want)
		}
	}

	// 2. Bare week path redirects 308 -> trailing slash
	redir := req(http.MethodGet, "/2026-w51")
	if redir.Code != http.StatusPermanentRedirect || redir.Header().Get("Location") != "/2026-w51/" {
		t.Fatalf("GET /2026-w51 = %d loc=%q", redir.Code, redir.Header().Get("Location"))
	}

	// 3. Week detail page SSR meta & BlogPosting JSON-LD
	weekRes := req(http.MethodGet, "/2026-w51/")
	if weekRes.Code != http.StatusOK {
		t.Fatalf("GET /2026-w51/ = %d", weekRes.Code)
	}
	for _, want := range []string{
		"Deferred Optimization — 2026-w51 — open-source-life.com",
		`og:type" content="article"`,
		`https://open-source-life.com/posts/2026-w51.png`,
		`"@type":"BlogPosting"`,
	} {
		if !strings.Contains(weekRes.Body.String(), want) {
			t.Errorf("GET /2026-w51/ missing %q", want)
		}
	}

	// 4. Baseline week page
	baseRes := req(http.MethodGet, "/2026-w47/")
	if baseRes.Code != http.StatusOK || !strings.Contains(baseRes.Body.String(), "Baseline — 2026-w47 — open-source-life.com") {
		t.Fatalf("GET /2026-w47/ = %d", baseRes.Code)
	}

	// 5. /data.json & /assets/records/2026-w51.json
	dataRes := req(http.MethodGet, "/data.json")
	if dataRes.Code != http.StatusOK {
		t.Fatalf("GET /data.json = %d", dataRes.Code)
	}
	var parsed journal.Data
	if err := json.Unmarshal(dataRes.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid /data.json: %v", err)
	}
	if parsed.Weeks["2026-w51"].Title != "Deferred Optimization" {
		t.Fatalf("unexpected /data.json content: %+v", parsed.Weeks["2026-w51"])
	}
	recRes := req(http.MethodGet, "/assets/records/2026-w51.json")
	if recRes.Code != http.StatusOK || !strings.Contains(recRes.Body.String(), `"week": "2026-w51"`) {
		t.Fatalf("GET /assets/records/2026-w51.json = %d", recRes.Code)
	}

	// 6. /2026-w51-data.zip is disabled for now (not downloadable).
	zipRes := req(http.MethodGet, "/2026-w51-data.zip")
	if zipRes.Code != http.StatusUnauthorized && zipRes.Code != http.StatusNotFound {
		t.Fatalf("GET /2026-w51-data.zip = %d, want 401 or 404 (disabled)", zipRes.Code)
	}

	// 7. /posts/2026-w51.png
	pngRes := req(http.MethodGet, "/posts/2026-w51.png")
	if pngRes.Code != http.StatusOK || pngRes.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("GET /posts/2026-w51.png = %d ct=%q", pngRes.Code, pngRes.Header().Get("Content-Type"))
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pngRes.Body.Bytes()))
	if err != nil || cfg.Width != 1600 || cfg.Height != 900 {
		t.Fatalf("unexpected PNG dimensions: %dx%d (%v)", cfg.Width, cfg.Height, err)
	}

	// 8. /robots.txt, /sitemap.xml, /llms.txt
	if r := req(http.MethodGet, "/robots.txt"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Sitemap: https://open-source-life.com/sitemap.xml") {
		t.Fatalf("GET /robots.txt = %d %s", r.Code, r.Body.String())
	}
	if r := req(http.MethodGet, "/sitemap.xml"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "https://open-source-life.com/2026-w51/") {
		t.Fatalf("GET /sitemap.xml = %d", r.Code)
	}
	if r := req(http.MethodGet, "/llms.txt"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "2026-w51 — Deferred Optimization") || strings.Contains(r.Body.String(), "2026-w51-data.zip") {
		t.Fatalf("GET /llms.txt = %d %s", r.Code, r.Body.String())
	}

	// 8b. /widget (embeddable HTML card) & /widget.js (progressive Shadow DOM script)
	widgetRes := req(http.MethodGet, "/widget")
	if widgetRes.Code != http.StatusOK {
		t.Fatalf("GET /widget = %d %s", widgetRes.Code, widgetRes.Body.String())
	}
	if ct := widgetRes.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("GET /widget Content-Type = %q", ct)
	}
	if xfo := widgetRes.Header().Get("X-Frame-Options"); xfo != "" {
		t.Fatalf("GET /widget should allow framing, got X-Frame-Options=%q", xfo)
	}
	if csp := widgetRes.Header().Get("Content-Security-Policy"); csp != "frame-ancestors *" {
		t.Fatalf("GET /widget Content-Security-Policy = %q, want frame-ancestors *", csp)
	}
	if xfo := home.Header().Get("X-Frame-Options"); xfo != "DENY" {
		t.Fatalf("GET / must keep X-Frame-Options=DENY, got %q", xfo)
	}
	for _, want := range []string{
		"open-source-life.com",
		"Researcher · Open Source Life",
		"2026-w51",
		"Deferred Optimization",
		"Focus time",
		`href="https://open-source-life.com/"`,
	} {
		if !strings.Contains(widgetRes.Body.String(), want) {
			t.Errorf("GET /widget missing %q", want)
		}
	}

	widgetJSRes := req(http.MethodGet, "/widget.js")
	if widgetJSRes.Code != http.StatusOK {
		t.Fatalf("GET /widget.js = %d %s", widgetJSRes.Code, widgetJSRes.Body.String())
	}
	if ct := widgetJSRes.Header().Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
		t.Fatalf("GET /widget.js Content-Type = %q", ct)
	}
	if corp := widgetJSRes.Header().Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Fatalf("GET /widget.js Cross-Origin-Resource-Policy = %q", corp)
	}
	if !strings.Contains(widgetJSRes.Body.String(), `const NODE_ORIGIN = "https://open-source-life.com"`) ||
		!strings.Contains(widgetJSRes.Body.String(), "Deferred Optimization") {
		t.Fatalf("GET /widget.js missing expected payload")
	}

	// 9. Live stream records immediately project into /data.json and /assets/records/{week}.json.
	if _, err := a.Apply(ctx, model.Operation{
		ID: "op-live-time", DeviceID: "dev", Kind: "item.create", ItemID: "te-live-1", SchemaVersion: 1,
		EditedAt: "2026-12-16T11:00:00Z", Dependencies: []string{},
		Payload: model.Object{
			"stream_id": "time_entries", "definition_version": 1,
			"fields": model.Object{"title": "Deep focus", "start_time": "2026-12-16T09:00:00Z", "end_time": "2026-12-16T11:00:00Z"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	liveData := req(http.MethodGet, "/data.json")
	if liveData.Code != http.StatusOK {
		t.Fatalf("live GET /data.json = %d", liveData.Code)
	}
	var updated journal.Data
	if err := json.Unmarshal(liveData.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	wed := updated.Weeks["2026-w51"].Metrics[0].Values[2]
	if wed == nil || *wed != 7200 {
		t.Fatalf("expected live Wednesday reading 7200s, got %v", wed)
	}
	liveRec := req(http.MethodGet, "/assets/records/2026-w51.json")
	if liveRec.Code != http.StatusOK || !strings.Contains(liveRec.Body.String(), "Deep focus") {
		t.Fatalf("expected live time entry in records: %d %s", liveRec.Code, liveRec.Body.String())
	}
}

func TestPrivateNodeBoundaryAndLiveToggle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "hosted")
	if err != nil {
		t.Fatal(err)
	}
	seedJournalFixture(t, ctx, a)
	node, err := mesh.New(mesh.Config{
		DB:        st.DB,
		KeyDir:    filepath.Join(dir, "private"),
		NodeID:    a.Meta(ctx, "node_id"),
		NodeName:  "vps-private",
		SelfURL:   "https://private.example.com",
		IsPublic:  a.IsPublic,
		SetPublic: a.SetPublic,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Mesh = node

	mgr, err := auth.New(auth.Config{
		Mode:      "hosted",
		DataDir:   filepath.Join(dir, "private"),
		PublicURL: "https://private.example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetOwnerKeyCheck(node.CheckClusterKey)

	api := &API{App: a, Auth: mgr, PublicURL: "https://private.example.com"}
	h := api.Handler()

	do := func(method, path string, body string, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		var rBody *bytes.Buffer
		if body != "" {
			rBody = bytes.NewBufferString(body)
		} else {
			rBody = bytes.NewBuffer(nil)
		}
		r := httptest.NewRequest(method, "https://private.example.com"+path, rBody)
		r.Host = "private.example.com"
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 1. Anonymous bootstrap is redacted with public:false and key_auth:true.
	bootRes := do(http.MethodGet, "/api/v1/bootstrap", "", nil)
	if bootRes.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/bootstrap = %d %s", bootRes.Code, bootRes.Body.String())
	}
	if bootRes.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("expected X-Robots-Tag noindex, nofollow; got %q", bootRes.Header().Get("X-Robots-Tag"))
	}
	var boot model.Bootstrap
	if err := json.Unmarshal(bootRes.Body.Bytes(), &boot); err != nil {
		t.Fatal(err)
	}
	if boot.Public || boot.Owner || boot.DeviceID != "private" || boot.Capabilities["key_auth"] != true || boot.TimelineBounds != nil {
		t.Fatalf("unexpected redacted bootstrap: %+v", boot)
	}

	// 2. robots.txt disallows everything without leaking domain or sitemap.
	robots := do(http.MethodGet, "/robots.txt", "", nil)
	if robots.Code != http.StatusOK || strings.TrimSpace(robots.Body.String()) != "User-agent: *\nDisallow: /" {
		t.Fatalf("GET /robots.txt = %d %q", robots.Code, robots.Body.String())
	}

	// 3. HTML root serves bare SPA shell without journal title/meta injection.
	home := do(http.MethodGet, "/", "", nil)
	if home.Code != http.StatusOK || strings.Contains(home.Body.String(), "Deferred Optimization") || strings.Contains(home.Body.String(), `"@type":"WebSite"`) {
		t.Fatalf("private GET / leaked metadata: code=%d", home.Code)
	}

	// 4. All data, journal, log, OpenAPI, and anonymous MCP routes return 401 private_node.
	blockedPaths := []string{
		"/api/v1/streams",
		"/api/v1/search?q=test",
		"/api/v1/collections/notes/items",
		"/api/v1/preferences",
		"/api/v1/exports",
		"/api/v1/log/head",
		"/api/v1/log/entries",
		"/api/v1/log/verify",
		"/openapi.json",
		"/data.json",
		"/assets/records/2026-w51.json",
		"/posts/2026-w51.png",
		"/2026-w51-data.zip",
		"/sitemap.xml",
		"/llms.txt",
		"/widget",
		"/widget.js",
	}
	for _, p := range blockedPaths {
		res := do(http.MethodGet, p, "", nil)
		if res.Code != http.StatusUnauthorized || !strings.Contains(res.Body.String(), "private_node") {
			t.Fatalf("private GET %s = %d %s, want 401 private_node", p, res.Code, res.Body.String())
		}
	}
	mcpRes := do(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, map[string]string{"Content-Type": "application/json"})
	if mcpRes.Code != http.StatusUnauthorized || !strings.Contains(mcpRes.Body.String(), "private_node") {
		t.Fatalf("private anonymous POST /mcp = %d %s", mcpRes.Code, mcpRes.Body.String())
	}

	// 5. Mesh peer sync still works with cluster key while node is private, reporting public:false.
	peerInfo := do(http.MethodGet, "/api/v1/mesh/info", "", map[string]string{"Authorization": "Bearer " + node.ClusterKey()})
	if peerInfo.Code != http.StatusOK || !strings.Contains(peerInfo.Body.String(), `"public":false`) {
		t.Fatalf("peer GET /api/v1/mesh/info = %d %s", peerInfo.Code, peerInfo.Body.String())
	}

	// 6. Owner signs in via POST /auth/key with the node's cluster key.
	badLogin := do(http.MethodPost, "/auth/key", `{"key":"wrong"}`, map[string]string{"Content-Type": "application/json", "Origin": "https://private.example.com"})
	if badLogin.Code != http.StatusUnauthorized {
		t.Fatalf("bad cluster key login = %d", badLogin.Code)
	}
	login := do(http.MethodPost, "/auth/key", `{"key":"`+node.ClusterKey()+`"}`, map[string]string{"Content-Type": "application/json", "Origin": "https://private.example.com"})
	if login.Code != http.StatusOK || len(login.Result().Cookies()) == 0 {
		t.Fatalf("valid cluster key login = %d %s", login.Code, login.Body.String())
	}
	sessionCookie := login.Result().Cookies()[0]

	// 7. Authenticated owner can read private data and toggle node to public live.
	ownerBootRes := do(http.MethodGet, "/api/v1/bootstrap", "", nil, sessionCookie)
	if ownerBootRes.Code != http.StatusOK {
		t.Fatalf("owner bootstrap = %d", ownerBootRes.Code)
	}
	var ownerBoot model.Bootstrap
	if err := json.Unmarshal(ownerBootRes.Body.Bytes(), &ownerBoot); err != nil {
		t.Fatal(err)
	}
	if !ownerBoot.Owner || ownerBoot.Public || ownerBoot.CSRFToken == "" {
		t.Fatalf("unexpected owner bootstrap: %+v", ownerBoot)
	}
	if res := do(http.MethodGet, "/api/v1/streams", "", nil, sessionCookie); res.Code != http.StatusOK {
		t.Fatalf("owner GET /api/v1/streams = %d", res.Code)
	}
	if res := do(http.MethodGet, "/api/v1/log/verify", "", nil, sessionCookie); res.Code != http.StatusOK {
		t.Fatalf("owner GET /api/v1/log/verify = %d", res.Code)
	}

	toggle := do(http.MethodPatch, "/api/v1/mesh/node", `{"public":true}`, map[string]string{
		"Content-Type": "application/json",
		"Origin":       "https://private.example.com",
		"X-CSRF-Token": ownerBoot.CSRFToken,
	}, sessionCookie)
	if toggle.Code != http.StatusOK || !strings.Contains(toggle.Body.String(), `"public":true`) {
		t.Fatalf("PATCH /api/v1/mesh/node = %d %s", toggle.Code, toggle.Body.String())
	}

	// 8. When public, ONLY the hypotheses pages & public journal endpoints are open anonymously;
	// private app APIs (streams, search, timeline, wiki, log, anonymous MCP) remain owner-only.
	if res := do(http.MethodGet, "/data.json", "", nil); res.Code != http.StatusOK {
		t.Fatalf("public GET /data.json = %d", res.Code)
	}
	if res := do(http.MethodGet, "/widget", "", nil); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "private.example.com") {
		t.Fatalf("public GET /widget = %d", res.Code)
	}
	if res := do(http.MethodGet, "/widget.js", "", nil); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `const NODE_ORIGIN = "https://private.example.com"`) {
		t.Fatalf("public GET /widget.js = %d", res.Code)
	}
	pubBootRes := do(http.MethodGet, "/api/v1/bootstrap", "", nil)
	if pubBootRes.Code != http.StatusOK {
		t.Fatalf("public GET /api/v1/bootstrap = %d", pubBootRes.Code)
	}
	var pubBoot model.Bootstrap
	if err := json.Unmarshal(pubBootRes.Body.Bytes(), &pubBoot); err != nil {
		t.Fatal(err)
	}
	if !pubBoot.Public || pubBoot.Owner || pubBoot.DeviceID != "public" || pubBoot.TimelineBounds != nil || len(pubBoot.Coverage) != 0 {
		t.Fatalf("public anonymous bootstrap should be redacted: %+v", pubBoot)
	}
	for _, p := range []string{
		"/api/v1/streams",
		"/api/v1/search?q=test",
		"/api/v1/collections/notes/items",
		"/api/v1/preferences",
		"/api/v1/exports",
		"/api/v1/log/verify",
		"/openapi.json",
	} {
		if res := do(http.MethodGet, p, "", nil); res.Code != http.StatusUnauthorized || !strings.Contains(res.Body.String(), "owner_required") {
			t.Fatalf("public anonymous GET %s = %d %s, want 401 owner_required", p, res.Code, res.Body.String())
		}
	}
	if res := do(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`, map[string]string{"Content-Type": "application/json"}); res.Code != http.StatusUnauthorized {
		t.Fatalf("public anonymous POST /mcp = %d %s, want 401", res.Code, res.Body.String())
	}
	// Peer mesh verification still works with cluster key on /api/v1/log/head.
	if res := do(http.MethodGet, "/api/v1/log/head", "", map[string]string{"Authorization": "Bearer " + node.ClusterKey()}); res.Code != http.StatusOK {
		t.Fatalf("peer GET /api/v1/log/head = %d %s", res.Code, res.Body.String())
	}
	// Owner still retains full access while public.
	if res := do(http.MethodGet, "/api/v1/streams", "", nil, sessionCookie); res.Code != http.StatusOK {
		t.Fatalf("public owner GET /api/v1/streams = %d", res.Code)
	}

	// 9. Toggle back to private immediately re-locks anonymous access.
	toggleOff := do(http.MethodPatch, "/api/v1/mesh/node", `{"public":false}`, map[string]string{
		"Content-Type": "application/json",
		"Origin":       "https://private.example.com",
		"X-CSRF-Token": ownerBoot.CSRFToken,
	}, sessionCookie)
	if toggleOff.Code != http.StatusOK || !strings.Contains(toggleOff.Body.String(), `"public":false`) {
		t.Fatalf("PATCH /api/v1/mesh/node off = %d %s", toggleOff.Code, toggleOff.Body.String())
	}
	if res := do(http.MethodGet, "/data.json", "", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("re-locked GET /data.json = %d, want 401", res.Code)
	}
	if res := do(http.MethodGet, "/widget", "", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("re-locked GET /widget = %d, want 401", res.Code)
	}
	if res := do(http.MethodGet, "/widget.js", "", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("re-locked GET /widget.js = %d, want 401", res.Code)
	}
}

func TestNodeWidgetWithoutHypotheses(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "hosted")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetPublic(ctx, true); err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New(auth.Config{
		Mode:      "hosted",
		DataDir:   filepath.Join(dir, "private"),
		PublicURL: "https://orest.me",
	})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{App: a, Auth: mgr, PublicURL: "https://orest.me"}
	h := api.Handler()

	r := httptest.NewRequest(http.MethodGet, "https://orest.me/widget", nil)
	r.Host = "orest.me"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /widget on empty node = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "orest.me") || !strings.Contains(w.Body.String(), "Live node") {
		t.Fatalf("unexpected empty-node widget HTML: %s", w.Body.String())
	}

	// GET /data.json should also return 200 with empty weeks map on an empty node.
	dr := httptest.NewRequest(http.MethodGet, "https://orest.me/data.json", nil)
	dr.Host = "orest.me"
	dw := httptest.NewRecorder()
	h.ServeHTTP(dw, dr)
	if dw.Code != http.StatusOK {
		t.Fatalf("GET /data.json on empty node = %d %s", dw.Code, dw.Body.String())
	}
	var emptyData journal.Data
	if err := json.Unmarshal(dw.Body.Bytes(), &emptyData); err != nil {
		t.Fatalf("invalid empty /data.json: %v", err)
	}
	if len(emptyData.Weeks) != 0 {
		t.Fatalf("expected 0 weeks on empty node, got %d", len(emptyData.Weeks))
	}
}

func TestJournalEvaluateEndpoint(t *testing.T) {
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
	if _, err := a.Apply(ctx, model.Operation{
		ID: "op-eval-te", DeviceID: "dev", Kind: "item.create", ItemID: "te-eval-1", SchemaVersion: 1,
		EditedAt: "2026-12-14T11:00:00Z", Dependencies: []string{},
		Payload: model.Object{
			"stream_id": "time_entries", "definition_version": 1,
			"fields": model.Object{"title": "Study block", "start_time": "2026-12-14T09:00:00Z", "end_time": "2026-12-14T11:00:00Z"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	mgr, err := auth.New(auth.Config{Mode: "hosted", DataDir: filepath.Join(dir, "private"), PublicURL: "https://eval.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetOwnerKeyCheck(func(candidate string) bool { return candidate == "test-owner-key" })
	api := &API{App: a, Auth: mgr, PublicURL: "https://eval.example.com"}
	h := api.Handler()

	body := `{
		"week_id": "2026-w51",
		"metrics": [
			{"key": "net_study", "unit": "s", "scope": "daily", "formula": "net_time(\"time_entries\")"},
			{"key": "sessions", "scope": "weekly", "formula": "count(\"time_entries\")"},
			{"key": "bad", "scope": "weekly", "formula": "unknown_fn(\"time_entries\")"}
		]
	}`

	// Anonymous request must be rejected (401).
	anon := httptest.NewRequest(http.MethodPost, "https://eval.example.com/api/v1/journal/evaluate", bytes.NewBufferString(body))
	anon.Host = "eval.example.com"
	anon.Header.Set("Origin", "https://eval.example.com")
	anon.Header.Set("Content-Type", "application/json")
	anonW := httptest.NewRecorder()
	h.ServeHTTP(anonW, anon)
	if anonW.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous POST /api/v1/journal/evaluate = %d, want 401", anonW.Code)
	}

	// Owner sign-in + bootstrap CSRF token.
	loginReq := httptest.NewRequest(http.MethodPost, "https://eval.example.com/auth/key", bytes.NewBufferString(`{"key":"test-owner-key"}`))
	loginReq.Host = "eval.example.com"
	loginReq.Header.Set("Origin", "https://eval.example.com")
	loginReq.Header.Set("Content-Type", "application/json")
	loginRes := httptest.NewRecorder()
	h.ServeHTTP(loginRes, loginReq)
	if loginRes.Code != http.StatusOK || len(loginRes.Result().Cookies()) == 0 {
		t.Fatalf("owner login = %d %s", loginRes.Code, loginRes.Body.String())
	}
	sessionCookie := loginRes.Result().Cookies()[0]

	bootReq := httptest.NewRequest(http.MethodGet, "https://eval.example.com/api/v1/bootstrap", nil)
	bootReq.Host = "eval.example.com"
	bootReq.AddCookie(sessionCookie)
	bootRes := httptest.NewRecorder()
	h.ServeHTTP(bootRes, bootReq)
	var boot model.Bootstrap
	if err := json.Unmarshal(bootRes.Body.Bytes(), &boot); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodPost, "https://eval.example.com/api/v1/journal/evaluate", bytes.NewBufferString(body))
	r.Host = "eval.example.com"
	r.Header.Set("Origin", "https://eval.example.com")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", boot.CSRFToken)
	r.AddCookie(sessionCookie)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/journal/evaluate = %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Results []journal.FormulaMetricResult `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(resp.Results))
	}
	if resp.Results[0].Value == nil || *resp.Results[0].Value != 7200 {
		t.Fatalf("net_study = %+v, want 7200", resp.Results[0])
	}
	if resp.Results[1].Scope != "weekly" || resp.Results[1].Value == nil || *resp.Results[1].Value != 1 {
		t.Fatalf("sessions = %+v, want 1", resp.Results[1])
	}
	if resp.Results[2].Error == "" {
		t.Fatalf("expected formula error on bad metric, got %+v", resp.Results[2])
	}
}

func TestJournalLiveRunningTimerNeverServesStaleCache(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "hosted")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetPublic(ctx, true); err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New(auth.Config{Mode: "hosted", DataDir: filepath.Join(dir, "private"), PublicURL: "https://live.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{App: a, Auth: mgr, PublicURL: "https://live.example.com"}
	h := api.Handler()

	// Seed a hypothesis for the current ISO week with a formula referencing time_entries.
	now := time.Now().UTC().Truncate(time.Second)
	y, wk := now.ISOWeek()
	weekID := fmt.Sprintf("%04d-w%02d", y, wk)
	def, err := a.Definition(ctx, "hypotheses", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	week := journal.Week{
		Title:      "Live Timer Formula",
		Hypothesis: "Hypothesis calculations stay live while timer runs.",
		Method:     "Run stopwatch.",
		Metrics: []journal.Metric{{
			Key:     "live_focus",
			Name:    "Live focus",
			Unit:    "s",
			Summary: "sum",
			Formula: `net_time("time_entries")`,
		}},
	}
	item, err := journal.WeekToItem(weekID, week, nil, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ImportItem(ctx, item); err != nil {
		t.Fatal(err)
	}

	// Start a running timer 2 minutes ago.
	startedAt := now.Add(-2 * time.Minute)
	startRes, err := a.ChangeTimer(ctx, true, app.TimerCommand{
		Title:     "Deep work",
		Project:   "Study",
		StartTime: startedAt.Format(time.RFC3339Nano),
	}, startedAt)
	if err != nil || startRes.Running == nil {
		t.Fatalf("start timer failed: %+v %v", startRes, err)
	}

	// First live read at t1, then a second live read 30s later with zero DB writes in between.
	req := httptest.NewRequest(http.MethodGet, "https://live.example.com/api/v1/journal/view", nil)
	req.Host = "live.example.com"
	_, _, j1, pErr1, err := api.loadJournalRawAt(req, now, true)
	if err != nil || pErr1 != nil {
		t.Fatalf("loadJournalRawAt(now) failed: %v %v", err, pErr1)
	}
	_, _, j2, pErr2, err := api.loadJournalRawAt(req, now.Add(30*time.Second), true)
	if err != nil || pErr2 != nil {
		t.Fatalf("loadJournalRawAt(now+30s) failed: %v %v", err, pErr2)
	}
	v1 := j1.Latest.Metrics[0].Value
	v2 := j2.Latest.Metrics[0].Value
	if v1 == nil || v2 == nil || *v2 < *v1+29 {
		t.Fatalf("expected live formula value to advance while timer runs without DB writes: v1=%v v2=%v", v1, v2)
	}

	// HTTP /api/v1/journal/view must flag live=true while running and live=false after stopping.
	rec1 := httptest.NewRecorder()
	httpReq1 := httptest.NewRequest(http.MethodGet, "https://live.example.com/api/v1/journal/view", nil)
	httpReq1.Host = "live.example.com"
	h.ServeHTTP(rec1, httpReq1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/journal/view = %d %s", rec1.Code, rec1.Body.String())
	}
	var view1 journal.View
	if err := json.Unmarshal(rec1.Body.Bytes(), &view1); err != nil {
		t.Fatal(err)
	}
	if !view1.Live {
		t.Fatalf("expected view.Live=true while timer is running")
	}

	if _, err := a.ChangeTimer(ctx, false, app.TimerCommand{ID: startRes.Running.ID, Revision: startRes.Running.Revision}, now.Add(30*time.Second)); err != nil {
		t.Fatalf("stop timer failed: %v", err)
	}
	rec2 := httptest.NewRecorder()
	httpReq2 := httptest.NewRequest(http.MethodGet, "https://live.example.com/api/v1/journal/view", nil)
	httpReq2.Host = "live.example.com"
	h.ServeHTTP(rec2, httpReq2)
	var view2 journal.View
	if err := json.Unmarshal(rec2.Body.Bytes(), &view2); err != nil {
		t.Fatal(err)
	}
	if view2.Live {
		t.Fatalf("expected view.Live=false after stopping timer")
	}
}

func TestJournalWeekHistoryAndPointInTimeSnapshots(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, "hosted")
	if err != nil {
		t.Fatal(err)
	}
	seedJournalFixture(t, ctx, a)
	mgr, err := auth.New(auth.Config{
		Mode:      "hosted",
		DataDir:   filepath.Join(dir, "private"),
		PublicURL: "https://open-source-life.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{App: a, Auth: mgr, PublicURL: "https://open-source-life.com"}
	h := api.Handler()

	req := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "https://open-source-life.com"+path, nil)
		r.Host = "open-source-life.com"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// Private node blocks anonymous reads of week history.
	if w := req("/api/v1/journal/weeks/2026-w51/history"); w.Code != http.StatusUnauthorized {
		t.Fatalf("private GET history = %d, want 401", w.Code)
	}

	if err := a.SetPublic(ctx, true); err != nil {
		t.Fatal(err)
	}

	// Add a 2-hour Wednesday time entry (09:00–11:00 UTC) so we can verify point-in-time clipping!
	if _, err := a.Apply(ctx, model.Operation{
		ID:            "op-wed-focus",
		DeviceID:      "dev",
		Kind:          "item.create",
		ItemID:        "te-wed-1",
		SchemaVersion: 1,
		EditedAt:      "2026-12-16T11:00:00Z",
		Dependencies:  []string{},
		Payload: model.Object{
			"stream_id":          "time_entries",
			"definition_version": 1,
			"fields": model.Object{
				"title":      "Wednesday focus",
				"start_time": "2026-12-16T09:00:00Z",
				"end_time":   "2026-12-16T11:00:00Z",
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Apply two edits to the hypothesis article: one on Tue Dec 15, one on Fri Dec 18.
	current, err := a.Item(ctx, "week-2026-w51", "")
	if err != nil {
		t.Fatal(err)
	}
	fields1 := model.Object{}
	for k, v := range current.Fields {
		fields1[k] = v
	}
	fields1["title"] = "Deferred Optimization (Revised)"
	fields1["method"] = "Measure daily focus sessions and log notes."
	res1, err := a.Apply(ctx, model.Operation{
		ID:            "op-edit-1",
		DeviceID:      "dev",
		Kind:          "item.update",
		ItemID:        current.ID,
		BaseRevision:  current.Revision,
		SchemaVersion: 1,
		EditedAt:      "2026-12-15T10:00:00Z",
		Dependencies:  []string{},
		Payload:       model.Object{"fields": fields1, "body": current.Body},
	})
	if err != nil {
		t.Fatal(err)
	}

	fields2 := model.Object{}
	for k, v := range fields1 {
		fields2[k] = v
	}
	fields2["discussion"] = "Deferring optimization worked on 5 of 6 days."
	fields2["status"] = "Inference"
	if _, err := a.Apply(ctx, model.Operation{
		ID:            "op-edit-2",
		DeviceID:      "dev",
		Kind:          "item.update",
		ItemID:        current.ID,
		BaseRevision:  res1.Revision,
		SchemaVersion: 1,
		EditedAt:      "2026-12-18T18:30:00Z",
		Dependencies:  []string{},
		Payload:       model.Object{"fields": fields2, "body": current.Body},
	}); err != nil {
		t.Fatal(err)
	}

	// View reports revisionCount=3.
	vRes := req("/api/v1/journal/view")
	var view journal.View
	if err := json.Unmarshal(vRes.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Weeks) != 1 || view.Weeks[0].RevisionCount != 3 {
		t.Fatalf("expected revisionCount=3 after two edits, got %+v", view.Weeks)
	}

	// 1. Metadata-only history call lists all 3 chronological edits with changed section labels.
	listRes := req("/api/v1/journal/weeks/2026-w51/history")
	if listRes.Code != http.StatusOK {
		t.Fatalf("GET history = %d %s", listRes.Code, listRes.Body.String())
	}
	var list journal.WeekHistoryResponse
	if err := json.Unmarshal(listRes.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Edits) != 3 || list.Edits[0].Kind != "created" || list.Edits[1].Revision != "op-edit-1" || list.Edits[2].Revision != "op-edit-2" {
		t.Fatalf("unexpected edits list: %+v", list.Edits)
	}
	if !strings.Contains(strings.Join(list.Edits[1].ChangedFields, ","), "Title") {
		t.Fatalf("expected Title in edit 1 changedFields, got %+v", list.Edits[1].ChangedFields)
	}

	// 2. Point-in-time snapshot mid-session on Wednesday 10:00 UTC:
	//    - Article must be op-edit-1 (from Tue Dec 15, NOT Fri Dec 18's discussion!)
	//    - Wednesday focus timer (09:00–11:00) must be clipped to 3600s (1h), NOT 7200s (2h)!
	midRes := req("/api/v1/journal/weeks/2026-w51/history?at=2026-12-16T10:00:00Z")
	if midRes.Code != http.StatusOK {
		t.Fatalf("GET snapshot at mid-Wednesday = %d %s", midRes.Code, midRes.Body.String())
	}
	var mid journal.WeekHistoryResponse
	if err := json.Unmarshal(midRes.Body.Bytes(), &mid); err != nil {
		t.Fatal(err)
	}
	if mid.Snapshot == nil {
		t.Fatalf("expected snapshot in response")
	}
	if mid.Snapshot.Revision != "op-edit-1" {
		t.Fatalf("expected revision op-edit-1 at Wed 10:00, got %s", mid.Snapshot.Revision)
	}
	if mid.Snapshot.PreviousText == nil || mid.Snapshot.PreviousText.Title != "Deferred Optimization" {
		t.Fatalf("expected previousText title from v1, got %+v", mid.Snapshot.PreviousText)
	}
	snapWeek := mid.Snapshot.View.Data.Weeks["2026-w51"]
	if snapWeek.Title != "Deferred Optimization (Revised)" || snapWeek.Discussion != nil {
		t.Fatalf("unexpected article state at Wed 10:00: %+v", snapWeek)
	}
	wedVal := snapWeek.Metrics[0].Values[2]
	if wedVal == nil || *wedVal != 3600 {
		t.Fatalf("expected Wednesday live timer clipped to 3600s at 10:00, got %v", wedVal)
	}

	// 3. Snapshot on Tuesday 10:00 UTC (before Wednesday's session started): Wednesday must be nil!
	tueRes := req("/api/v1/journal/weeks/2026-w51/history?at=2026-12-15T10:00:00Z")
	var tue journal.WeekHistoryResponse
	if err := json.Unmarshal(tueRes.Body.Bytes(), &tue); err != nil {
		t.Fatal(err)
	}
	if tue.Snapshot.View.Data.Weeks["2026-w51"].Metrics[0].Values[2] != nil {
		t.Fatalf("future Wednesday reading leaked into Tuesday snapshot: %v", tue.Snapshot.View.Data.Weeks["2026-w51"].Metrics[0].Values[2])
	}

	// 4. Invalid week ID / invalid timestamp / missing week return 400 and 404.
	if w := req("/api/v1/journal/weeks/not-a-week/history"); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid week id = %d, want 400", w.Code)
	}
	if w := req("/api/v1/journal/weeks/2026-w51/history?at=not-a-date"); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid at = %d, want 400", w.Code)
	}
	if w := req("/api/v1/journal/weeks/2026-w01/history"); w.Code != http.StatusNotFound {
		t.Fatalf("missing week id = %d, want 404", w.Code)
	}
}
