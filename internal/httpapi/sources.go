package httpapi

import (
	"net/http"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
)

func (a *API) sourceAccess(w http.ResponseWriter, r *http.Request, id, action string) bool {
	if a.Auth.IsOwner(r) {
		return true
	}
	if agent, ok := a.Auth.Agent(r); ok && agent.Allows(id, action) {
		return true
	}
	write(w, nil, &model.Error{Code: "source_owned", Message: "Agent does not have this source permission"})
	return false
}
func (a *API) registerSources(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/agents", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		v, e := a.Auth.Agents()
		write(w, map[string]any{"items": v}, e)
	})
	m.HandleFunc("POST /api/v1/agents", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		var v auth.Agent
		if e := decode(w, r, &v); e != nil {
			write(w, nil, e)
			return
		}
		for _, id := range v.Sources {
			if _, e := a.Sources.Get(r.Context(), id); e != nil {
				write(w, nil, e)
				return
			}
		}
		registry, e := a.App.Registry(r.Context())
		if e != nil {
			write(w, nil, e)
			return
		}
		for _, id := range v.Streams {
			found := false
			for _, d := range registry.Streams {
				if d.ID == id {
					found = true
				}
			}
			if !found {
				write(w, nil, &model.Error{Code: "invalid_request", Message: "Unknown content stream"})
				return
			}
		}
		agent, token, e := a.Auth.CreateAgent(v)
		if e != nil {
			e = &model.Error{Code: "invalid_request", Message: e.Error()}
		}
		write(w, map[string]any{"agent": agent, "token": token}, e)
	})
	m.HandleFunc("DELETE /api/v1/agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		write(w, map[string]any{"status": "revoked"}, a.Auth.RevokeAgent(r.PathValue("id")))
	})
	m.HandleFunc("GET /api/v1/sources", func(w http.ResponseWriter, r *http.Request) {
		agent, ok := a.Auth.Agent(r)
		owner := a.Auth.IsOwner(r)
		if !owner && !ok {
			a.owner(w, r)
			return
		}
		items, e := a.Sources.List(r.Context())
		if !owner {
			filtered := []processing.Source{}
			for _, s := range items {
				if agent.Allows(s.ID, "sources:read") {
					filtered = append(filtered, s)
				}
			}
			items = filtered
		}
		write(w, map[string]any{"items": items}, e)
	})
	m.HandleFunc("POST /api/v1/sources", func(w http.ResponseWriter, r *http.Request) {
		if !a.owner(w, r) {
			return
		}
		var source processing.Source
		if e := decode(w, r, &source); e != nil {
			write(w, nil, e)
			return
		}
		source.Kind = "agent"
		if source.Schema == "" {
			source.Schema = "osl.raw.v2"
		}
		if source.Interval == 0 {
			source.Interval = 1800
		}
		source.MaxAge = 3600
		source.Enabled = true
		if _, e := a.Sources.Get(r.Context(), source.ID); e == nil {
			write(w, nil, &model.Error{Code: "conflict", Message: "Source already registered"})
			return
		}
		e := a.Sources.Register(r.Context(), source)
		write(w, source, e)
	})
	m.HandleFunc("GET /api/v1/sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !a.sourceAccess(w, r, id, "sources:read") {
			return
		}
		v, e := a.Sources.Get(r.Context(), id)
		write(w, v, e)
	})
	m.HandleFunc("PATCH /api/v1/sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !a.sourceAccess(w, r, id, "sources:configure") {
			return
		}
		var in struct {
			Interval *int  `json:"interval"`
			Enabled  *bool `json:"enabled"`
		}
		if e := decode(w, r, &in); e != nil {
			write(w, nil, e)
			return
		}
		v, e := a.Sources.Configure(r.Context(), id, in.Interval, in.Enabled)
		write(w, v, e)
	})
	m.HandleFunc("POST /api/v1/sources/{id}/batches", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !a.sourceAccess(w, r, id, "sources:write") {
			return
		}
		var batch processing.Batch
		if e := decode(w, r, &batch); e != nil {
			write(w, nil, e)
			return
		}
		agentID := "owner"
		if agent, ok := a.Auth.Agent(r); ok {
			agentID = agent.ID
		}
		v, e := a.Sources.Ingest(r.Context(), id, agentID, batch)
		write(w, v, e)
	})
}

func (a *API) authorizeAgentOperation(w http.ResponseWriter, r *http.Request, op model.Operation) bool {
	if a.Auth.IsOwner(r) {
		return true
	}
	agent, ok := a.Auth.Agent(r)
	if !ok {
		a.owner(w, r)
		return false
	}
	stream, _ := op.Payload["stream_id"].(string)
	if op.Kind != "item.create" {
		item, e := a.App.Item(r.Context(), op.ItemID, "")
		if e != nil {
			write(w, nil, e)
			return false
		}
		stream = item.StreamID
	}
	if !agent.AllowsContent(stream, op.Kind) {
		write(w, nil, &model.Error{Code: "source_owned", Message: "Agent does not have this content permission"})
		return false
	}
	return true
}
