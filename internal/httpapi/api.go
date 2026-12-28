package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/bundle"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/media"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

type VaultManager interface {
	List(ctx context.Context) (model.VaultsState, error)
	Create(ctx context.Context, name string, switchNow bool) (model.VaultsState, error)
	Switch(ctx context.Context, id string) (model.VaultsState, error)
	Rename(ctx context.Context, id, name string) (model.VaultsState, error)
	Delete(ctx context.Context, id string) (model.VaultsState, error)
}

type API struct {
	Sources                   *processing.Sources
	Processing                *processing.Runner
	CollectorsDir             string
	ReloadCollectors          func(context.Context) ([]processing.CollectorConfig, error)
	PublishCollectors         func(context.Context) error
	CollectorSecretKeys       func(context.Context, string) ([]string, error)
	SuggestedCollectorSecrets func(processing.CollectorConfig) []string
	SaveCollectorSecrets      func(context.Context, string, map[string]string, []string) ([]string, error)
	ImportBundle              func(context.Context, string) (bundle.ImportResult, error)
	Vaults                    VaultManager
	Embeddings                EmbeddingsManager
	App                       *app.App
	Auth                      *auth.Manager
	Archive                   *ingest.Archive
	Wiki                      *wiki.Store
	MediaMaxSize              int64
	PublicURL                 string
	journalCache              journalCache
}

func write(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	if err != nil {
		code := 500
		problem := &model.Error{Code: "internal_error", Message: "Request could not be completed"}
		var e *model.Error
		if errors.As(err, &e) {
			problem = e
			code = 400
			switch e.Code {
			case "not_found", "historical_unavailable":
				code = 404
			case "conflict", "operation_reused", "cursor_expired":
				code = 409
			case "source_owned", "protected_field":
				code = 403
			case "owner_required", "private_node":
				code = 401
			}
		} else if errors.Is(err, ingest.ErrNotFound) {
			problem = &model.Error{Code: "not_found", Message: "Record unavailable"}
			code = 404
		} else if errors.Is(err, ingest.ErrCursorExpired) {
			problem = &model.Error{Code: "cursor_expired", Message: "Archive changed; restart query"}
			code = 409
		} else if errors.Is(err, ingest.ErrSearchNotReady) {
			problem = &model.Error{Code: "search_not_ready", Message: "Archive search isn’t ready yet. Try again later or filter by collection."}
			code = http.StatusServiceUnavailable
		}
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]any{"error": problem})
		return
	}
	json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	d := json.NewDecoder(r.Body)
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return &model.Error{Code: "invalid_request", Message: "Invalid JSON request: " + err.Error()}
	}
	switch value := v.(type) {
	case *model.Operation:
		return app.CheckJSONNumbers(value.Payload)
	case *model.Object:
		return app.CheckJSONNumbers(*value)
	}
	return nil
}
func (a *API) Handler() http.Handler {
	m := http.NewServeMux()
	a.Auth.Register(m)
	a.registerTimers(m)
	m.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, r *http.Request) { spec, e := LoadSwaggerSpec(); write(w, spec, e) })

	a.registerMCPPrompts(m)
	if a.Sources != nil {
		a.registerSources(m)
	}
	if a.CollectorsDir != "" {
		a.registerCollectors(m)
	}
	if a.Wiki != nil {
		a.registerWiki(m)
	}
	if a.Vaults != nil {
		a.registerVaults(m)
	}
	if a.Embeddings != nil {
		a.registerEmbeddings(m)
	}
	if a.App.Mesh != nil {
		a.App.Mesh.RegisterHTTP(m, a.Auth.IsOwner)
	}
	m.HandleFunc("GET /api/v1/bootstrap", a.bootstrap)
	if a.Processing != nil {
		m.HandleFunc("GET /api/v1/processing", a.processingStatus)
		m.HandleFunc("POST /api/v1/processing/{id}/actions", a.processingAction)
	}
	m.HandleFunc("GET /api/v1/streams", func(w http.ResponseWriter, r *http.Request) { v, e := a.App.Registry(r.Context()); write(w, v, e) })
	m.HandleFunc("GET /api/v1/streams/{id}/definitions/{revision}", func(w http.ResponseWriter, r *http.Request) {
		d, err := a.App.Definition(r.Context(), r.PathValue("id"), 0, r.PathValue("revision"))
		write(w, d, err)
	})
	m.HandleFunc("GET /api/v1/schemas/{ref}", func(w http.ResponseWriter, r *http.Request) {
		raw, e := contracts.Schema(r.PathValue("ref"))
		if e != nil {
			write(w, nil, &model.Error{Code: "not_found", Message: "Schema unavailable"})
			return
		}
		w.Header().Set("Content-Type", "application/schema+json")
		w.Write(raw)
	})
	m.HandleFunc("GET /api/v1/timeline", a.timeline)
	m.HandleFunc("GET /api/v1/search", a.search)
	m.HandleFunc("GET /api/v1/records/{id}", a.record)
	m.HandleFunc("GET /api/v1/records/{id}/revisions/{revision}", a.record)
	m.HandleFunc("GET /api/v1/records/{id}/history", a.recordHistory)
	m.HandleFunc("GET /api/v1/items/{id}", a.item)
	m.HandleFunc("GET /api/v1/items/{id}/revisions/{revision}", a.item)
	m.HandleFunc("GET /api/v1/items/{id}/history", a.history)
	m.HandleFunc("GET /api/v1/collections/{stream_id}/items", func(w http.ResponseWriter, r *http.Request) {
		q := query(r)
		q.StreamID = r.PathValue("stream_id")
		v, e := a.App.Items(r.Context(), q)
		write(w, v, e)
	})
	m.HandleFunc("POST /api/v1/operations", a.operation)
	m.HandleFunc("GET /api/v1/preferences", func(w http.ResponseWriter, r *http.Request) {
		preferences := a.App.Preferences(r.Context())
		if a.Auth.IsOwner(r) {
			preferences = a.App.OwnerPreferences(r.Context())
		}
		write(w, preferences, nil)
	})
	m.HandleFunc("GET /api/v1/drafts", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		rows, err := a.App.Store.DB.QueryContext(r.Context(), "SELECT id,json FROM drafts LIMIT 500")
		if err != nil {
			write(w, nil, err)
			return
		}
		defer rows.Close()
		items := []model.Object{}
		for rows.Next() {
			var id, raw string
			rows.Scan(&id, &raw)
			var v model.Object
			json.Unmarshal([]byte(raw), &v)
			v["id"] = id
			items = append(items, v)
		}
		write(w, model.List[model.Object]{Items: items}, rows.Err())
	})
	m.HandleFunc("GET /api/v1/drafts/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		v, e := a.App.Draft(r.Context(), r.PathValue("id"))
		write(w, v, e)
	})
	m.HandleFunc("GET /api/v1/events", a.events)
	m.HandleFunc("GET /api/v1/media/{id}/metadata", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if a.Archive != nil {
			location, err := a.Archive.MediaLocation(r.Context(), id)
			if err == nil {
				write(w, location.Media, nil)
				return
			}
		}
		write(w, nil, &model.Error{Code: "not_found", Message: "Media unavailable"})
	})
	m.HandleFunc("GET /api/v1/media/{id}", a.media)
	m.HandleFunc("POST /api/v1/exports", a.createExport)
	m.HandleFunc("POST /api/v1/exports/import", a.importExport)
	m.HandleFunc("GET /api/v1/exports", a.exports)
	m.HandleFunc("GET /api/v1/exports/{id}", a.export)
	m.HandleFunc("GET /api/v1/exports/{id}/download", a.downloadExport)
	a.registerJournal(m)
	m.Handle("/", a.webHandler())
	validated, err := ValidateRequests(m)
	if err != nil {
		panic(err)
	}
	handler := a.Auth.Middleware(a.privateGate(validated))
	m.Handle("/mcp", a.mcpHandler(handler, m))
	return handler
}
func (a *API) privateGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		public := a.App.IsPublic()
		if !public {
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		}
		if a.Auth.IsOwner(r) {
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		if strings.HasPrefix(p, "/auth/") ||
			strings.HasPrefix(p, "/oauth/") ||
			strings.HasPrefix(p, "/.well-known/oauth-") ||
			strings.HasPrefix(p, "/prompts/setup") ||
			strings.HasPrefix(p, "/api/v1/mesh/") ||
			p == "/api/v1/bootstrap" ||
			p == "/mcp" ||
			p == "/robots.txt" {
			next.ServeHTTP(w, r)
			return
		}
		if a.App.Mesh != nil && strings.HasPrefix(p, "/api/v1/log/") && a.App.Mesh.AuthorizePeer(r) {
			next.ServeHTTP(w, r)
			return
		}
		if _, ok := a.Auth.Agent(r); ok && (p == "/mcp" || strings.HasPrefix(p, "/api/v1/sources") || p == "/api/v1/operations") {
			next.ServeHTTP(w, r)
			return
		}
		isPublicJournalRoute := p == "/api/v1/journal/view" || p == "/data.json" ||
			(strings.HasPrefix(p, "/api/v1/journal/weeks/") && strings.HasSuffix(p, "/history")) ||
			p == "/sitemap.xml" ||
			p == "/llms.txt" ||
			p == "/widget" ||
			p == "/widget.js" ||
			strings.HasPrefix(p, "/assets/records/") ||
			strings.HasPrefix(p, "/posts/")
		if public && isPublicJournalRoute {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(p, "/api/") ||
			p == "/openapi.json" ||
			p == "/mcp" ||
			isPublicJournalRoute ||
			weekZipPathRe.MatchString(p) {
			w.Header().Set("Cache-Control", "no-store")
			if p == "/mcp" && a.Auth != nil {
				w.Header().Set("WWW-Authenticate", a.Auth.MCPAuthenticateHeader())
			}
			if !public {
				write(w, nil, &model.Error{Code: "private_node", Message: "This node is private. Sign in as the owner to access it."})
			} else {
				write(w, nil, &model.Error{Code: "owner_required", Message: "Owner session required"})
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (a *API) owner(w http.ResponseWriter, r *http.Request) bool {
	if !a.Auth.IsOwner(r) {
		write(w, nil, &model.Error{Code: "owner_required", Message: "Owner session required"})
		return false
	}
	return true
}
func (a *API) bootstrap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	public := a.App.IsPublic()
	owner := a.Auth.IsOwner(r)
	if !owner {
		w.Header().Set("Cache-Control", "no-store")
		deviceID := "private"
		if public {
			deviceID = "public"
		}
		write(w, model.Bootstrap{
			Mode:            a.App.Mode,
			Owner:           false,
			Public:          public,
			DeviceID:        deviceID,
			RegistryVersion: "",
			EventCursor:     "",
			Capabilities: model.Object{
				"edit":                  false,
				"media_upload":          false,
				"offline":               a.App.Mode == "local",
				"exports":               false,
				"background_processing": false,
				"mcp":                   false,
				"google_auth":           a.Auth.GoogleAuthConfigured(),
				"key_auth":              a.Auth.KeyAuthConfigured(),
			},
			Preferences: model.Object{},
			Coverage:    []model.Coverage{},
			Sync:        model.SyncStatus{State: "standalone"},
			Version:     model.AppVersion(),
		}, nil)
		return
	}
	// Subscribe from before the snapshot reads so startup skips old history
	// without losing changes committed while bootstrap is being assembled.
	eventCursor := a.App.Generation(ctx)
	reg, err := a.App.Registry(ctx)
	if err != nil {
		write(w, nil, err)
		return
	}
	coverage := []model.Coverage{}
	minT, maxT, hasBounds := a.App.TimelineBounds(ctx)
	if a.Archive != nil {
		coverage = a.Archive.Coverage(ctx)
		if aMin, aMax, aOK := a.Archive.TimelineBounds(ctx); aOK {
			if !hasBounds || aMin.Before(minT) {
				minT = aMin
			}
			if !hasBounds || aMax.After(maxT) {
				maxT = aMax
			}
			hasBounds = true
		}
	}
	var bounds *model.TimelineBounds
	if hasBounds {
		bounds = &model.TimelineBounds{
			Start: minT.UTC().Format(time.RFC3339Nano),
			End:   maxT.UTC().Format(time.RFC3339Nano),
		}
	}
	write(w, model.Bootstrap{Mode: a.App.Mode, Owner: owner, Public: public, DeviceID: a.App.Meta(ctx, "device_id"), RegistryVersion: reg.RegistryVersion, EventCursor: eventCursor, Capabilities: model.Object{"edit": owner, "media_upload": owner && a.Wiki != nil, "offline": a.App.Mode == "local", "exports": true, "background_processing": a.Processing != nil, "mcp": true, "google_auth": a.Auth.GoogleAuthConfigured(), "key_auth": a.Auth.KeyAuthConfigured()}, Preferences: a.App.Preferences(ctx), Coverage: coverage, Sync: a.App.SyncStatus(ctx), TimelineBounds: bounds, CSRFToken: a.Auth.CSRFToken(r), Version: model.AppVersion()}, nil)
}
func query(r *http.Request) app.Query {
	v := r.URL.Query()
	limit, _ := strconv.Atoi(v.Get("limit"))
	q := app.Query{StreamID: v.Get("stream_id"), Search: v.Get("q"), Start: v.Get("start"), End: v.Get("end"), Cursor: v.Get("cursor"), Scope: v.Get("scope"), Limit: limit, Deleted: v.Get("deleted") == "true"}
	if v.Get("undated") == "true" {
		q.Scope = "undated"
	}
	q.Filters = map[string]string{}
	for key, values := range v {
		if len(values) == 0 {
			continue
		}
		if strings.HasPrefix(key, "filter[") && strings.HasSuffix(key, "]") {
			q.Filters[strings.TrimSuffix(strings.TrimPrefix(key, "filter["), "]")] = values[0]
		}
	}
	if value := v.Get("status"); value != "" {
		q.Filters["status"] = value
	}

	if v.Get("streams") != "" {
		q.Streams = strings.Split(v.Get("streams"), ",")
	}
	return q
}
func unifiedParams(r *http.Request) app.UnifiedParams {
	v := r.URL.Query()
	queryURL := r.URL.Query()
	queryURL.Del("cursor")
	sum := sha256.Sum256([]byte(queryURL.Encode()))
	scope := v.Get("scope")
	if v.Get("undated") == "true" {
		scope = "undated"
	}
	var streams []string
	if v.Get("streams") != "" {
		streams = strings.Split(v.Get("streams"), ",")
	}
	if v.Get("stream_id") != "" {
		streams = []string{v.Get("stream_id")}
	}
	limit := 0
	if v.Get("limit") != "" {
		limit, _ = strconv.Atoi(v.Get("limit"))
		if limit == 0 {
			limit = -1 // let ParseArchiveQuery reject explicit 0
		}
	}
	return app.UnifiedParams{
		Query:    v.Get("q"),
		Streams:  streams,
		Start:    v.Get("start"),
		End:      v.Get("end"),
		Scope:    scope,
		Timezone: v.Get("tz"),
		Limit:    limit,
		Cursor:   v.Get("cursor"),
		Binding:  hex.EncodeToString(sum[:]),
	}
}
func (a *API) unified(r *http.Request, search bool) (model.List[model.Record], error) {
	return a.App.UnifiedQuery(r.Context(), a.Archive, unifiedParams(r), search)
}
func (a *API) timeline(w http.ResponseWriter, r *http.Request) {
	p := unifiedParams(r)
	q, e := app.ParseArchiveQuery(p)
	if e != nil {
		write(w, nil, e)
		return
	}
	if q.Start.IsZero() || q.End.IsZero() {
		write(w, nil, &model.Error{Code: "invalid_range", Message: "Timeline requires start and end"})
		return
	}
	resolution := r.URL.Query().Get("resolution")
	if resolution == "record" {
		slots := []model.Object{}
		if a.Archive != nil {
			var err error
			slots, err = a.Archive.Slots(r.Context(), q)
			if err != nil {
				write(w, nil, err)
				return
			}
		}
		slots, err := a.App.WithAuthoredSlots(r.Context(), q, slots)
		if err != nil {
			write(w, nil, err)
			return
		}
		coverage := []model.Coverage{}
		if a.Archive != nil {
			coverage = a.Archive.Coverage(r.Context())
		}
		write(w, model.Object{"items": []model.Record{}, "overview": slots, "next_cursor": nil, "generation": a.App.Generation(r.Context()), "coverage": coverage}, nil)
		return
	}
	if resolution != "" && resolution != "records" && a.Archive != nil {
		buckets, err := a.Archive.Overview(r.Context(), q, resolution)
		if err != nil {
			write(w, nil, err)
			return
		}
		buckets, err = a.App.WithAuthoredOverview(r.Context(), q, resolution, buckets)
		if err != nil {
			write(w, nil, err)
			return
		}
		write(w, model.Object{"items": []model.Record{}, "aggregates": buckets, "overview": buckets, "next_cursor": nil, "generation": a.App.Generation(r.Context()), "coverage": a.Archive.Coverage(r.Context())}, nil)
		return
	}
	v, e := a.App.UnifiedQuery(r.Context(), a.Archive, p, false)
	write(w, v, e)
}
func (a *API) search(w http.ResponseWriter, r *http.Request) {
	v, e := a.App.UnifiedQuery(r.Context(), a.Archive, unifiedParams(r), true)
	write(w, v, e)
}
func (a *API) item(w http.ResponseWriter, r *http.Request) {
	rev := r.PathValue("revision")
	if rev == "" {
		rev = r.URL.Query().Get("revision")
	}
	v, e := a.App.Item(r.Context(), r.PathValue("id"), rev)
	write(w, v, e)
}
func (a *API) history(w http.ResponseWriter, r *http.Request) {
	v, e := a.App.History(r.Context(), r.PathValue("id"), query(r))
	write(w, v, e)
}
func (a *API) record(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rev := r.PathValue("revision")
	if rev == "" {
		rev = r.URL.Query().Get("revision")
	}
	v, err := a.App.ReadUnifiedRecord(r.Context(), a.Archive, id, rev, false)
	write(w, v, err)
}
func (a *API) recordHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if a.Archive != nil && strings.HasPrefix(id, "record:") {
		q := query(r)
		v, e := a.Archive.HistoryPage(r.Context(), id, q.Limit, q.Cursor)
		write(w, v, e)
		return
	}
	v, e := a.App.RecordHistory(r.Context(), id, query(r))
	write(w, v, e)
}
func (a *API) operation(w http.ResponseWriter, r *http.Request) {
	var op model.Operation
	if err := decode(w, r, &op); err != nil {
		write(w, nil, err)
		return
	}
	if !a.authorizeAgentOperation(w, r, op) {
		return
	}
	v, e := a.App.Apply(r.Context(), op)
	write(w, v, e)
}
func (a *API) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		write(w, nil, fmt.Errorf("streaming unavailable"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = r.URL.Query().Get("cursor")
	}
	seq, _ := strconv.ParseInt(cursor, 10, 64)
	fmt.Fprint(w, ": connected\n\n")
	if currentSeq, _ := strconv.ParseInt(a.App.Generation(r.Context()), 10, 64); seq > currentSeq {
		// Client reconnected with a cursor from a previous vault/log ahead of this node.
		fmt.Fprint(w, "event: reset\ndata: {}\n\n")
		seq = currentSeq
	}
	flusher.Flush()
	updates, unsubscribe := a.App.Subscribe()
	defer unsubscribe()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		events, err := a.App.Events(r.Context(), seq, 100)
		if err != nil {
			return
		}
		for _, event := range events.Items {
			if !a.Auth.IsOwner(r) && (event.Kind == "draft.save" || event.Kind == "preferences.update") {
				seq = event.Sequence
				continue
			}
			fmt.Fprintf(w, "id: %d\nevent: invalidate\ndata: %s\n\n", event.Sequence, app.JSON(model.Object{"item_id": event.ItemID, "stream_id": event.StreamID, "revision": event.Revision, "kind": event.Kind}))
			seq = event.Sequence
		}
		if len(events.Items) == 0 {
			fmt.Fprint(w, ": heartbeat\n\n")
		}
		flusher.Flush()
		if events.NextCursor != nil && len(events.Items) > 0 {
			continue
		}
		select {
		case <-r.Context().Done():
			return
		case <-a.App.Done():
			fmt.Fprint(w, "event: reset\ndata: {}\n\n")
			flusher.Flush()
			return
		case <-updates:
		case <-tick.C:
			fmt.Fprint(w, "event: ping\ndata: {}\n\n")
			flusher.Flush()
		}
	}
}
func (a *API) media(w http.ResponseWriter, r *http.Request) {
	if a.Archive == nil {
		write(w, nil, &model.Error{Code: "not_found", Message: "Media unavailable"})
		return
	}
	location, err := a.Archive.MediaLocation(r.Context(), r.PathValue("id"))
	if err != nil {
		write(w, nil, &model.Error{Code: "not_found", Message: "Media unavailable on this device"})
		return
	}
	f, err := os.Open(location.Path)
	if err != nil {
		write(w, nil, &model.Error{Code: "not_found", Message: "Original file unavailable"})
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		write(w, nil, err)
		return
	}
	media.ServeContent(w, r, f, media.Metadata{Name: location.Media.Name, MIME: location.Media.MIME, Size: stat.Size(), Modified: stat.ModTime(), SHA256: location.Media.SHA256})
}
