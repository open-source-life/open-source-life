package httpapi

import (
	"net/http"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
	"strings"
)

func (a *API) processingStatus(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	jobs, err := a.Processing.List(r.Context())
	if err == nil && a.Sources != nil {
		sources, e := a.Sources.List(r.Context())
		if e != nil {
			write(w, nil, e)
			return
		}
		for _, source := range sources {
			found := false
			for i := range jobs {
				if jobs[i].ID == "collect:"+source.ID {
					jobs[i].Freshness = source.Freshness
					jobs[i].CheckedAt = source.CheckedAt
					jobs[i].ChangedAt = source.ChangedAt
					found = true
				}
			}
			if !found {
				jobs = append(jobs, processing.Job{ID: "collect:" + source.ID, Label: source.Name, Kind: source.Kind, State: "idle", Freshness: source.Freshness, CheckedAt: source.CheckedAt, ChangedAt: source.ChangedAt, Detail: source.Detail, Paused: !source.Enabled, ExecutionHost: a.Processing.Host})
			}
		}
	}
	write(w, map[string]any{"host": a.Processing.Host, "jobs": jobs}, err)
}
func (a *API) processingAction(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var request struct {
		Action     string `json:"action"`
		Host       string `json:"host,omitempty"`
		DailyLimit *int   `json:"daily_limit,omitempty"`
	}
	if err := decode(w, r, &request); err != nil {
		write(w, nil, err)
		return
	}
	id := r.PathValue("id")
	if a.Sources != nil && strings.HasPrefix(id, "collect:") && (request.Action == "pause" || request.Action == "resume") {
		if _, e := a.Sources.Get(r.Context(), strings.TrimPrefix(id, "collect:")); e == nil {
			enabled := request.Action == "resume"
			source, e := a.Sources.Configure(r.Context(), strings.TrimPrefix(id, "collect:"), nil, &enabled)
			write(w, map[string]any{"status": "saved", "source": source}, e)
			return
		}
	}

	_, known := a.Processing.Definition(id)
	if !known {
		write(w, nil, &model.Error{Code: "not_found", Message: "Worker unavailable"})
		return
	}
	settings := a.App.ProcessingSettings(r.Context(), id)
	var err error
	switch request.Action {
	case "pause":
		settings.Paused = true
	case "resume":
		settings.Paused = false
	case "retry":
		err = a.Processing.Retry(r.Context(), id)
	case "configure":
		if request.DailyLimit != nil {
			settings.DailyLimit = *request.DailyLimit
		}
		if request.Host != "" && request.Host != settings.Host {
			settings.Host = request.Host
		}
	default:
		write(w, nil, &model.Error{Code: "invalid_request", Message: "Unknown worker action"})
		return
	}
	if err == nil && request.Action != "retry" {
		err = a.App.ConfigureProcessing(r.Context(), id, settings)
	}
	write(w, map[string]any{"status": "saved", "settings": settings}, err)
}
