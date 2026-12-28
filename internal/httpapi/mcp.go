package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/open-source-life/open-source-life/internal/mcp"
)

func (a *API) mcpPublicURL() string {
	if u := strings.TrimRight(strings.TrimSpace(a.PublicURL), "/"); u != "" {
		return u
	}
	if a.Auth != nil {
		return strings.TrimRight(strings.TrimSpace(a.Auth.Origin()), "/")
	}
	return ""
}

func (a *API) mcpHandler(handler http.Handler, mux *http.ServeMux) http.Handler {
	actions := nodeActions(handler, mux)
	var wwwAuth string
	if a.Auth != nil {
		wwwAuth = a.Auth.MCPAuthenticateHeader()
	}
	server := mcp.New(mcp.Config{
		App:             a.App,
		Archive:         a.Archive,
		Sources:         a.Sources,
		Wiki:            a.Wiki,
		PublicURL:       a.mcpPublicURL(),
		WWWAuthenticate: wwwAuth,
	})
	return server.HTTPHandler(func(r *http.Request) (mcp.Principal, int, string) {
		owner, agent, status, code := a.Auth.AuthenticateMCP(r)
		if status != 0 {
			return mcp.Principal{}, status, code
		}
		if !owner && agent == nil {
			if !a.App.IsPublic() {
				return mcp.Principal{}, http.StatusUnauthorized, "private_node"
			}
			return mcp.Principal{}, http.StatusUnauthorized, "owner_required"
		}
		profile := strings.TrimSpace(r.URL.Query().Get("profile"))
		principal := mcp.Principal{Owner: owner, Agent: agent, Profile: profile}
		if owner {
			principal.Node = actions(r)
		}
		return principal, 0, ""
	})
}

func (a *API) registerMCPPrompts(m *http.ServeMux) {
	serveMarkdown := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(body))
	}
	m.HandleFunc("GET /.well-known/mcp.json", func(w http.ResponseWriter, r *http.Request) {
		base := a.mcpPublicURL()
		endpoint := "/mcp"
		oauthMeta := "/.well-known/oauth-protected-resource/mcp"
		setupURL := "/prompts/setup"
		welcomeURL := "/prompts/welcome"
		markdownSpecURL := "/prompts/markdown-spec"
		if base != "" {
			endpoint = base + "/mcp"
			oauthMeta = base + "/.well-known/oauth-protected-resource/mcp"
			setupURL = base + "/prompts/setup"
			welcomeURL = base + "/prompts/welcome"
			markdownSpecURL = base + "/prompts/markdown-spec"
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":            mcp.ServerName,
			"version":         mcp.DefaultVersion,
			"protocolVersion": mcp.DefaultProtocolVersion,
			"transport":       "streamable-http",
			"endpoint":        endpoint,
			"profiles":        []string{"full", "wiki", "metrics"},
			"authentication": map[string]any{
				"types":             []string{"oauth2", "bearer"},
				"resource_metadata": oauthMeta,
			},
			"prompts": map[string]string{
				"setup":         setupURL,
				"welcome":       welcomeURL,
				"markdown_spec": markdownSpecURL,
			},
			"capabilities": map[string]bool{
				"tools":     true,
				"resources": true,
				"prompts":   true,
			},
		})
	})
	m.HandleFunc("GET /prompts/setup", func(w http.ResponseWriter, r *http.Request) {
		serveMarkdown(w, mcp.SetupPromptMarkdown(a.mcpPublicURL()))
	})
	m.HandleFunc("GET /prompts/setup.md", func(w http.ResponseWriter, r *http.Request) {
		serveMarkdown(w, mcp.SetupPromptMarkdown(a.mcpPublicURL()))
	})
	m.HandleFunc("GET /prompts/setup/changelog", func(w http.ResponseWriter, r *http.Request) {
		serveMarkdown(w, mcp.SetupChangelogMarkdown(a.mcpPublicURL()))
	})
	m.HandleFunc("GET /prompts/setup/changelog.md", func(w http.ResponseWriter, r *http.Request) {
		serveMarkdown(w, mcp.SetupChangelogMarkdown(a.mcpPublicURL()))
	})
	m.HandleFunc("GET /prompts/welcome", func(w http.ResponseWriter, r *http.Request) {
		serveMarkdown(w, mcp.WelcomeGuideMarkdown(a.mcpPublicURL()))
	})
	m.HandleFunc("GET /prompts/welcome.md", func(w http.ResponseWriter, r *http.Request) {
		serveMarkdown(w, mcp.WelcomeGuideMarkdown(a.mcpPublicURL()))
	})
	m.HandleFunc("GET /prompts/markdown-spec", func(w http.ResponseWriter, r *http.Request) {
		serveMarkdown(w, mcp.MarkdownSpecGuideMarkdown())
	})
	m.HandleFunc("GET /prompts/markdown-spec.md", func(w http.ResponseWriter, r *http.Request) {
		serveMarkdown(w, mcp.MarkdownSpecGuideMarkdown())
	})
}
