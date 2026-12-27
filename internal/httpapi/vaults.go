package httpapi

import "net/http"

func (a *API) registerVaults(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/vaults", a.listVaults)
	m.HandleFunc("POST /api/v1/vaults", a.createVault)
	m.HandleFunc("POST /api/v1/vaults/{id}/activate", a.activateVault)
	m.HandleFunc("PATCH /api/v1/vaults/{id}", a.renameVault)
	m.HandleFunc("DELETE /api/v1/vaults/{id}", a.deleteVault)
}

func (a *API) listVaults(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	v, err := a.Vaults.List(r.Context())
	write(w, v, err)
}

func (a *API) createVault(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var req struct {
		Name   string `json:"name"`
		Switch *bool  `json:"switch,omitempty"`
	}
	if err := decode(w, r, &req); err != nil {
		write(w, nil, err)
		return
	}
	switchNow := req.Switch == nil || *req.Switch
	v, err := a.Vaults.Create(r.Context(), req.Name, switchNow)
	write(w, v, err)
}

func (a *API) activateVault(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	v, err := a.Vaults.Switch(r.Context(), r.PathValue("id"))
	write(w, v, err)
}

func (a *API) renameVault(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(w, r, &req); err != nil {
		write(w, nil, err)
		return
	}
	v, err := a.Vaults.Rename(r.Context(), r.PathValue("id"), req.Name)
	write(w, v, err)
}

func (a *API) deleteVault(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	v, err := a.Vaults.Delete(r.Context(), r.PathValue("id"))
	write(w, v, err)
}
