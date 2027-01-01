package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/model"
)

func (a *API) authorizePingAccess(w http.ResponseWriter, r *http.Request) (isOwner bool, agent *auth.Agent, ok bool) {
	if a.Auth.IsOwner(r) {
		return true, nil, true
	}
	if ag, hasAgent := a.Auth.Agent(r); hasAgent {
		if ag.AllowsDevicePing() {
			return false, &ag, true
		}
		write(w, nil, &model.Error{Code: "source_owned", Message: "Agent does not have 'devices:ping' permission"})
		return false, nil, false
	}
	write(w, nil, &model.Error{Code: "owner_required", Message: "Owner session or authorized agent required"})
	return false, nil, false
}

func (a *API) registerPings(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/pings", func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := a.authorizePingAccess(w, r); !ok {
			return
		}
		q := r.URL.Query()
		activeOnly := strings.EqualFold(q.Get("active"), "true") || q.Get("active") == "1"
		limit, _ := strconv.Atoi(q.Get("limit"))
		items, err := a.App.ListDevicePings(r.Context(), activeOnly, limit, time.Now())
		if err != nil {
			write(w, nil, err)
			return
		}
		nodeName := a.App.Meta(r.Context(), "node_name")
		if a.App.Mesh != nil && a.App.Mesh.NodeName() != "" {
			nodeName = a.App.Mesh.NodeName()
		}
		write(w, model.Object{
			"items":     items,
			"node_id":   a.App.Meta(r.Context(), "node_id"),
			"node_name": nodeName,
		}, nil)
	})

	m.HandleFunc("POST /api/v1/pings", func(w http.ResponseWriter, r *http.Request) {
		_, ag, ok := a.authorizePingAccess(w, r)
		if !ok {
			return
		}
		var in app.CreateDevicePingInput
		if err := decode(w, r, &in); err != nil {
			write(w, nil, err)
			return
		}
		if strings.TrimSpace(in.Caller) == "" && ag != nil && strings.TrimSpace(ag.Name) != "" {
			in.Caller = ag.Name
		}
		ping, err := a.App.CreateDevicePing(r.Context(), in, time.Now())
		write(w, ping, err)
	})

	m.HandleFunc("GET /api/v1/pings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := a.authorizePingAccess(w, r); !ok {
			return
		}
		ping, err := a.App.GetDevicePing(r.Context(), r.PathValue("id"), time.Now())
		write(w, ping, err)
	})

	m.HandleFunc("POST /api/v1/pings/{id}/respond", func(w http.ResponseWriter, r *http.Request) {
		isOwner, ag, ok := a.authorizePingAccess(w, r)
		if !ok {
			return
		}
		var body struct {
			Status         string `json:"status"`
			Device         string `json:"device"`
			SelectedOption string `json:"selected_option"`
			Note           string `json:"note"`
		}
		if err := decode(w, r, &body); err != nil {
			write(w, nil, err)
			return
		}
		status := strings.ToLower(strings.TrimSpace(body.Status))
		if !isOwner && status != app.DevicePingStatusCancelled {
			write(w, nil, &model.Error{Code: "owner_required", Message: "Only the owner can acknowledge or dismiss device pings; agents may only cancel"})
			return
		}
		handledBy := strings.TrimSpace(body.Device)
		if handledBy == "" && ag != nil {
			handledBy = ag.Name
		}
		ping, err := a.App.UpdateDevicePingStatus(r.Context(), r.PathValue("id"), status, handledBy, body.SelectedOption, body.Note, time.Now())
		write(w, ping, err)
	})
}
