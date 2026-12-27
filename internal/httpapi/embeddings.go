package httpapi

import (
	"context"
	"net/http"

	"github.com/open-source-life/open-source-life/internal/embeddings"
	"github.com/open-source-life/open-source-life/internal/netproxy"
)

// EmbeddingsManager exposes OpenAI and OpenAI API proxy Node Settings.
type EmbeddingsManager interface {
	Status(ctx context.Context) embeddings.Status
	Update(ctx context.Context, req embeddings.UpdateRequest) (embeddings.Status, error)
	Reindex(ctx context.Context, force bool) (embeddings.Status, error)
	ProxyStatus(ctx context.Context) netproxy.Status
	UpdateProxy(ctx context.Context, req netproxy.UpdateRequest) (netproxy.Status, error)
}

func (a *API) registerEmbeddings(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/settings/openai", a.embeddingsStatus)
	m.HandleFunc("PUT /api/v1/settings/openai", a.embeddingsUpdate)
	m.HandleFunc("POST /api/v1/settings/openai/reindex", a.embeddingsReindex)
	m.HandleFunc("GET /api/v1/settings/proxy", a.proxyStatus)
	m.HandleFunc("PUT /api/v1/settings/proxy", a.proxyUpdate)
}

func (a *API) proxyStatus(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	write(w, a.Embeddings.ProxyStatus(r.Context()), nil)
}

func (a *API) proxyUpdate(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var req netproxy.UpdateRequest
	if err := decode(w, r, &req); err != nil {
		write(w, nil, err)
		return
	}
	st, err := a.Embeddings.UpdateProxy(r.Context(), req)
	write(w, st, err)
}

func (a *API) embeddingsStatus(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	write(w, a.Embeddings.Status(r.Context()), nil)
}

func (a *API) embeddingsUpdate(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var req embeddings.UpdateRequest
	if err := decode(w, r, &req); err != nil {
		write(w, nil, err)
		return
	}
	st, err := a.Embeddings.Update(r.Context(), req)
	write(w, st, err)
}

func (a *API) embeddingsReindex(w http.ResponseWriter, r *http.Request) {
	if !a.owner(w, r) {
		return
	}
	var req struct {
		Force bool `json:"force"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decode(w, r, &req); err != nil {
			write(w, nil, err)
			return
		}
	}
	st, err := a.Embeddings.Reindex(r.Context(), req.Force)
	write(w, st, err)
}
