package httpapi

import (
	"context"
	"net/http"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
)

type collectorView struct {
	processing.CollectorConfig
	State            string   `json:"state,omitempty"`
	Freshness        string   `json:"freshness,omitempty"`
	CheckedAt        string   `json:"checked_at,omitempty"`
	ChangedAt        string   `json:"changed_at,omitempty"`
	Detail           string   `json:"detail,omitempty"`
	Paused           bool     `json:"paused"`
	SecretKeys       []string `json:"secret_keys,omitempty"`
	SuggestedSecrets []string `json:"suggested_secrets,omitempty"`
}

type meshNodeOption struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Self   bool   `json:"self,omitempty"`
	Status string `json:"status,omitempty"`
}

func (a *API) clusterNodes(ctx context.Context) []meshNodeOption {
	selfID := a.App.Meta(ctx, "node_id")
	selfName := selfID
	if a.App.Mesh != nil && a.App.Mesh.NodeName() != "" {
		selfName = a.App.Mesh.NodeName()
	}
	nodes := []meshNodeOption{}
	if selfID != "" {
		nodes = append(nodes, meshNodeOption{ID: selfID, Name: selfName, Self: true, Status: "connected"})
	}
	if a.App.Mesh != nil {
		if peers, err := a.App.Mesh.Peers(ctx); err == nil {
			seen := map[string]bool{selfID: true}
			for _, p := range peers {
				if p.RemoteNodeID == "" || seen[p.RemoteNodeID] {
					continue
				}
				seen[p.RemoteNodeID] = true
				label := p.Name
				if label == "" {
					label = p.URL
				}
				nodes = append(nodes, meshNodeOption{ID: p.RemoteNodeID, Name: label, Status: p.Status})
			}
		}
	}
	return nodes
}

func (a *API) buildCollectorViews(ctx context.Context, configs []processing.CollectorConfig) []collectorView {
	sourcesByID := map[string]processing.Source{}
	if a.Sources != nil {
		if list, err := a.Sources.List(ctx); err == nil {
			for _, src := range list {
				sourcesByID[src.ID] = src
			}
		}
	}
	jobsByID := map[string]processing.Job{}
	if a.Processing != nil {
		if list, err := a.Processing.List(ctx); err == nil {
			for _, job := range list {
				jobsByID[job.ID] = job
			}
		}
	}
	views := make([]collectorView, 0, len(configs))
	for _, cfg := range configs {
		view := collectorView{
			CollectorConfig: cfg,
			Paused:          !cfg.IsEnabled(),
		}
		view.ManifestPath = ""
		if src, ok := sourcesByID[cfg.ID]; ok {
			view.Freshness = src.Freshness
			view.CheckedAt = src.CheckedAt
			view.ChangedAt = src.ChangedAt
			view.Detail = src.Detail
			view.Paused = !src.Enabled
			view.Interval = src.Interval
		}
		if a.App != nil {
			if host := a.App.ProcessingSettings(ctx, "collect:"+cfg.ID).Host; host != "" {
				view.Node = host
			}
		}
		if job, ok := jobsByID["collect:"+cfg.ID]; ok {
			view.State = job.State
			if job.Detail != "" {
				view.Detail = job.Detail
			}
			view.Paused = job.Paused
		}
		if a.CollectorSecretKeys != nil {
			if keys, err := a.CollectorSecretKeys(ctx, cfg.ID); err == nil && len(keys) > 0 {
				view.SecretKeys = keys
			}
		}
		if a.SuggestedCollectorSecrets != nil {
			if suggested := a.SuggestedCollectorSecrets(cfg); len(suggested) > 0 {
				view.SuggestedSecrets = suggested
			}
		}
		views = append(views, view)
	}
	return views
}

func (a *API) registerCollectors(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/collectors", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		configs, err := processing.LoadCollectors(a.CollectorsDir)
		if err != nil {
			write(w, nil, err)
			return
		}
		write(w, map[string]any{
			"directory": a.CollectorsDir,
			"node_id":   a.App.Meta(r.Context(), "node_id"),
			"nodes":     a.clusterNodes(r.Context()),
			"items":     a.buildCollectorViews(r.Context(), configs),
		}, nil)
	})

	m.HandleFunc("POST /api/v1/collectors/reload", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		var (
			configs []processing.CollectorConfig
			err     error
		)
		if a.ReloadCollectors != nil {
			configs, err = a.ReloadCollectors(r.Context())
		} else {
			configs, err = processing.LoadCollectors(a.CollectorsDir)
		}
		if err != nil {
			write(w, nil, err)
			return
		}
		if a.PublishCollectors != nil {
			_ = a.PublishCollectors(r.Context())
		}
		write(w, map[string]any{
			"directory": a.CollectorsDir,
			"node_id":   a.App.Meta(r.Context(), "node_id"),
			"nodes":     a.clusterNodes(r.Context()),
			"items":     a.buildCollectorViews(r.Context(), configs),
		}, nil)
	})

	m.HandleFunc("POST /api/v1/collectors", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		var req struct {
			processing.CollectorConfig
			ScriptContent *string `json:"script_content,omitempty"`
		}
		if err := decode(w, r, &req); err != nil {
			write(w, nil, err)
			return
		}
		saved, err := processing.SaveCollector(a.CollectorsDir, req.CollectorConfig, req.ScriptContent)
		if err != nil {
			write(w, nil, err)
			return
		}
		if a.App != nil && saved.Node != "" {
			settings := a.App.ProcessingSettings(r.Context(), "collect:"+saved.ID)
			settings.Host = saved.Node
			_ = a.App.ConfigureProcessing(r.Context(), "collect:"+saved.ID, settings)
		}
		if a.ReloadCollectors != nil {
			if _, err = a.ReloadCollectors(r.Context()); err != nil {
				write(w, nil, err)
				return
			}
		}
		if a.PublishCollectors != nil {
			_ = a.PublishCollectors(r.Context())
		}
		views := a.buildCollectorViews(r.Context(), []processing.CollectorConfig{saved})
		write(w, views[0], nil)
	})

	m.HandleFunc("PATCH /api/v1/collectors/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		id := r.PathValue("id")
		configs, err := processing.LoadCollectors(a.CollectorsDir)
		if err != nil {
			write(w, nil, err)
			return
		}
		var current *processing.CollectorConfig
		for i := range configs {
			if configs[i].ID == id {
				current = &configs[i]
				break
			}
		}
		if current == nil {
			write(w, nil, &model.Error{Code: "not_found", Message: "Collector unavailable"})
			return
		}
		var req struct {
			Name           *string        `json:"name,omitempty"`
			Source         *string        `json:"source,omitempty"`
			Group          *string        `json:"group,omitempty"`
			Node           *string        `json:"node,omitempty"`
			Interval       *int           `json:"interval,omitempty"`
			TimeoutSeconds *int           `json:"timeout_seconds,omitempty"`
			Enabled        *bool          `json:"enabled,omitempty"`
			Script         *string        `json:"script,omitempty"`
			Entry          *string        `json:"entry,omitempty"`
			ScriptContent  *string        `json:"script_content,omitempty"`
			Config         map[string]any `json:"config,omitempty"`
		}
		if err := decode(w, r, &req); err != nil {
			write(w, nil, err)
			return
		}
		updated := *current
		if req.Name != nil {
			updated.Name = *req.Name
		}
		if req.Source != nil {
			updated.Source = *req.Source
		}
		if req.Group != nil {
			updated.Group = *req.Group
		}
		if req.Node != nil {
			updated.Node = *req.Node
		}
		if req.Interval != nil {
			updated.Interval = *req.Interval
		}
		if req.TimeoutSeconds != nil {
			updated.TimeoutSeconds = *req.TimeoutSeconds
		}
		if req.Enabled != nil {
			updated.Enabled = req.Enabled
		}
		if req.Script != nil {
			updated.Script = *req.Script
		}
		if req.Entry != nil {
			updated.Entry = *req.Entry
		}
		if req.Config != nil {
			updated.Config = req.Config
		}
		saved, err := processing.SaveCollector(a.CollectorsDir, updated, req.ScriptContent)
		if err != nil {
			write(w, nil, err)
			return
		}
		if a.App != nil && req.Node != nil {
			settings := a.App.ProcessingSettings(r.Context(), "collect:"+saved.ID)
			settings.Host = *req.Node
			if err = a.App.ConfigureProcessing(r.Context(), "collect:"+saved.ID, settings); err != nil {
				write(w, nil, err)
				return
			}
		}
		if a.Sources != nil && (req.Interval != nil || req.Enabled != nil) {
			if _, err = a.Sources.Get(r.Context(), id); err == nil {
				if _, err = a.Sources.Configure(r.Context(), id, req.Interval, req.Enabled); err != nil {
					write(w, nil, err)
					return
				}
			}
		}
		if a.ReloadCollectors != nil {
			if _, err = a.ReloadCollectors(r.Context()); err != nil {
				write(w, nil, err)
				return
			}
		}
		if a.PublishCollectors != nil {
			_ = a.PublishCollectors(r.Context())
		}
		views := a.buildCollectorViews(r.Context(), []processing.CollectorConfig{saved})
		write(w, views[0], nil)
	})

	m.HandleFunc("PUT /api/v1/collectors/{id}/secrets", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		if a.SaveCollectorSecrets == nil {
			write(w, nil, &model.Error{Code: "unavailable", Message: "Collector secrets unavailable"})
			return
		}
		id := r.PathValue("id")
		var req struct {
			Set    map[string]string `json:"set,omitempty"`
			Remove []string          `json:"remove,omitempty"`
		}
		if err := decode(w, r, &req); err != nil {
			write(w, nil, err)
			return
		}
		keys, err := a.SaveCollectorSecrets(r.Context(), id, req.Set, req.Remove)
		if err != nil {
			write(w, nil, err)
			return
		}
		write(w, map[string]any{"status": "saved", "id": id, "secret_keys": keys}, nil)
	})

	m.HandleFunc("DELETE /api/v1/collectors/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		id := r.PathValue("id")
		if err := processing.DeleteCollector(a.CollectorsDir, id); err != nil {
			write(w, nil, err)
			return
		}
		if a.SaveCollectorSecrets != nil && a.CollectorSecretKeys != nil {
			if existing, err := a.CollectorSecretKeys(r.Context(), id); err == nil && len(existing) > 0 {
				_, _ = a.SaveCollectorSecrets(r.Context(), id, nil, existing)
			}
		}
		if a.ReloadCollectors != nil {
			if _, err := a.ReloadCollectors(r.Context()); err != nil {
				write(w, nil, err)
				return
			}
		}
		if a.PublishCollectors != nil {
			_ = a.PublishCollectors(r.Context())
		}
		write(w, map[string]any{"status": "deleted", "id": id}, nil)
	})
}
