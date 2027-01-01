package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/webui"
)

type oauthClient struct {
	ClientID     string   `json:"client_id"`
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
	CreatedAt    string   `json:"created_at"`
}

type oauthCode struct {
	ClientID      string
	ClientName    string
	RedirectURI   string
	CodeChallenge string
	Actions       []string
	Streams       []string
	Scope         string
	Expires       time.Time
}

const oauthAccessTokenTTL = 30 * 24 * time.Hour

func (m *Manager) registerMCPOAuth(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", m.oauthProtectedResource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", m.oauthProtectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", m.oauthAuthorizationServer)
	mux.HandleFunc("POST /oauth/register", m.oauthRegister)
	mux.HandleFunc("GET /oauth/authorize", m.oauthAuthorizeGet)
	mux.HandleFunc("POST /oauth/authorize", m.oauthAuthorizePost)
	mux.HandleFunc("POST /oauth/token", m.oauthToken)
}

func (m *Manager) oauthProtectedResource(w http.ResponseWriter, r *http.Request) {
	origin := m.Origin()
	resource := origin
	if strings.HasSuffix(r.URL.Path, "/mcp") {
		resource = origin + "/mcp"
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"resource":                 resource,
		"authorization_servers":    []string{origin},
		"scopes_supported":         []string{"default", "wiki:read", "wiki:write", "wiki:delete", "archive:read", "streams:read", "streams:write", "streams:delete", "devices:ping"},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "Open Source Life MCP",
	})
}

func (m *Manager) oauthAuthorizationServer(w http.ResponseWriter, r *http.Request) {
	origin := m.Origin()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer":                                     origin,
		"authorization_endpoint":                     origin + "/oauth/authorize",
		"token_endpoint":                             origin + "/oauth/token",
		"registration_endpoint":                      origin + "/oauth/register",
		"protected_resources":                        []string{origin, origin + "/mcp"},
		"scopes_supported":                           []string{"default", "wiki:read", "wiki:write", "wiki:delete", "archive:read", "streams:read", "streams:write", "streams:delete", "devices:ping"},
		"response_types_supported":                   []string{"code"},
		"response_modes_supported":                   []string{"query"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":      []string{"none", "client_secret_post"},
		"code_challenge_methods_supported":           []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
	})
}

func validOAuthRedirectURI(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme == "http" {
		h := strings.ToLower(u.Hostname())
		return h == "127.0.0.1" || h == "localhost" || h == "::1"
	}
	return false
}

func (m *Manager) persistOAuthClientsLocked() error {
	b, err := json.Marshal(m.oauthClients)
	if err != nil {
		return err
	}
	return writeFileAtomic(m.cfg.DataDir, ".oauth-clients-*", "oauth-clients.json", b)
}

func (m *Manager) oauthRegister(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&req); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "Invalid JSON body")
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 10 {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "Provide 1 to 10 redirect_uris")
		return
	}
	uris := make([]string, 0, len(req.RedirectURIs))
	for _, raw := range req.RedirectURIs {
		trimmed := strings.TrimSpace(raw)
		if !validOAuthRedirectURI(trimmed) {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "Redirect URIs must use https or loopback http")
			return
		}
		uris = append(uris, trimmed)
	}
	name := strings.TrimSpace(req.ClientName)
	if name == "" {
		name = "MCP Client"
	}
	if len(name) > 80 {
		name = name[:80]
	}

	m.mu.Lock()
	if len(m.oauthClients) >= 500 {
		m.mu.Unlock()
		oauthError(w, http.StatusTooManyRequests, "invalid_client_metadata", "Too many registered OAuth clients")
		return
	}
	client := oauthClient{
		ClientID:     "osl_client_" + randomToken(),
		ClientName:   name,
		RedirectURIs: uris,
		CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
	}
	m.oauthClients[client.ClientID] = client
	err := m.persistOAuthClientsLocked()
	m.mu.Unlock()
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", "Failed to store OAuth client")
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"client_id":                  client.ClientID,
		"client_name":                client.ClientName,
		"redirect_uris":              client.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

func (m *Manager) lookupOAuthClient(clientID, redirectURI string) (oauthClient, bool) {
	m.mu.Lock()
	c, ok := m.oauthClients[clientID]
	m.mu.Unlock()
	if !ok {
		return oauthClient{}, false
	}
	if !slices.Contains(c.RedirectURIs, redirectURI) {
		return oauthClient{}, false
	}
	return c, true
}

func resolveRequestedScopes(rawScope string) (actions []string, streamsWrite, streamsDelete bool, normalized string) {
	parts := strings.Fields(rawScope)
	if len(parts) == 0 || slices.Contains(parts, "default") {
		return []string{"wiki:read", "wiki:write"}, false, false, "default"
	}
	allowed := []string{"wiki:read", "wiki:write", "wiki:delete", "archive:read", "devices:ping"}
	seen := map[string]bool{}
	var normParts []string
	for _, p := range parts {
		if p == "streams:read" && !seen[p] {
			seen[p] = true
			normParts = append(normParts, p)
			continue
		}
		if p == "streams:write" && !seen[p] {
			seen[p] = true
			streamsWrite = true
			normParts = append(normParts, p)
			continue
		}
		if (p == "streams:delete" || p == "item.delete") && !seen["streams:delete"] {
			seen["streams:delete"] = true
			streamsWrite = true
			streamsDelete = true
			normParts = append(normParts, "streams:delete")
			continue
		}
		if slices.Contains(allowed, p) && !seen[p] {
			seen[p] = true
			actions = append(actions, p)
			normParts = append(normParts, p)
		}
	}
	if len(actions) == 0 && !streamsWrite {
		return []string{"wiki:read", "wiki:write"}, false, false, "wiki:read wiki:write"
	}
	return actions, streamsWrite, streamsDelete, strings.Join(normParts, " ")
}

type oauthPermissionOption struct {
	Field       string `json:"field"`
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Checked     bool   `json:"checked"`
	Locked      bool   `json:"locked,omitempty"`
}

type oauthConsentPayload struct {
	Authenticated bool                    `json:"authenticated"`
	ClientID      string                  `json:"client_id"`
	ClientName    string                  `json:"client_name"`
	RedirectURI   string                  `json:"redirect_uri"`
	RedirectHost  string                  `json:"redirect_host"`
	CodeChallenge string                  `json:"code_challenge"`
	State         string                  `json:"state"`
	Scope         string                  `json:"scope"`
	ReturnTo      string                  `json:"return_to,omitempty"`
	SignInURL     string                  `json:"sign_in_url,omitempty"`
	CSRFToken     string                  `json:"csrf_token,omitempty"`
	Permissions   []oauthPermissionOption `json:"permissions,omitempty"`
}

func renderOAuthConsent(w http.ResponseWriter, r *http.Request, title string, payload oauthConsentPayload) {
	w.Header().Set("Cache-Control", "no-store")
	raw, err := json.Marshal(payload)
	if err != nil {
		failure(w, http.StatusInternalServerError, "server_error")
		return
	}
	accept := r.Header.Get("Accept")
	if strings.Contains(accept, "application/json") && !strings.Contains(accept, "text/html") {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(raw)
		return
	}
	headInject := `<meta name="referrer" content="same-origin"><script id="osl-oauth-consent" type="application/json">` + string(raw) + `</script>`
	webui.ServeIndex(w, r, title, headInject)
}

func (m *Manager) oauthAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID := strings.TrimSpace(q.Get("client_id"))
	redirectURI := strings.TrimSpace(q.Get("redirect_uri"))
	responseType := strings.TrimSpace(q.Get("response_type"))
	codeChallenge := strings.TrimSpace(q.Get("code_challenge"))
	codeChallengeMethod := strings.TrimSpace(q.Get("code_challenge_method"))
	state := q.Get("state")
	scope := strings.TrimSpace(q.Get("scope"))

	client, ok := m.lookupOAuthClient(clientID, redirectURI)
	if !ok {
		failure(w, http.StatusBadRequest, "invalid_client")
		return
	}
	if responseType != "code" || codeChallenge == "" || codeChallengeMethod != "S256" {
		redirectOAuthError(w, r, redirectURI, state, m.Origin(), "invalid_request", "response_type=code and S256 PKCE code_challenge are required")
		return
	}

	ru, _ := url.Parse(redirectURI)
	redirectHost := ""
	if ru != nil {
		redirectHost = ru.Host
	}

	sess, isOwner := m.current(r)
	if !isOwner {
		returnTo := safeReturnTo(r.URL.RequestURI())
		signInURL := "/?return_to=" + url.QueryEscape(returnTo)
		if m.GoogleAuthConfigured() {
			signInURL = "/auth/login?return_to=" + url.QueryEscape(returnTo)
		}
		renderOAuthConsent(w, r, "Sign in — Open Source Life", oauthConsentPayload{
			Authenticated: false,
			ClientID:      clientID,
			ClientName:    client.ClientName,
			RedirectURI:   redirectURI,
			RedirectHost:  redirectHost,
			CodeChallenge: codeChallenge,
			State:         state,
			Scope:         scope,
			ReturnTo:      returnTo,
			SignInURL:     signInURL,
		})
		return
	}

	actions, streamsWrite, streamsDelete, normScope := resolveRequestedScopes(scope)
	canWrite := slices.Contains(actions, "wiki:write")
	canDelete := slices.Contains(actions, "wiki:delete")
	canArchive := slices.Contains(actions, "archive:read")
	canDevicePing := slices.Contains(actions, "devices:ping")

	renderOAuthConsent(w, r, fmt.Sprintf("Connect %s — Open Source Life", client.ClientName), oauthConsentPayload{
		Authenticated: true,
		ClientID:      clientID,
		ClientName:    client.ClientName,
		RedirectURI:   redirectURI,
		RedirectHost:  redirectHost,
		CodeChallenge: codeChallenge,
		State:         state,
		Scope:         normScope,
		CSRFToken:     sess.CSRF,
		Permissions: []oauthPermissionOption{
			{
				Field:       "perm",
				Value:       "wiki:read",
				Label:       "Read Wiki & authored streams",
				Description: "Search & read your Wiki folder, Memories, Skills, Documents, and authored life streams.",
				Checked:     true,
				Locked:      true,
			},
			{
				Field:       "perm",
				Value:       "wiki:write",
				Label:       "Write Wiki knowledge base",
				Description: "Save Agent Operating Guide, Memories, Documents, and Skills in the Wiki folder (never in metrics DB).",
				Checked:     canWrite,
			},
			{
				Field:       "perm",
				Value:       "wiki:delete",
				Label:       "Delete Wiki files",
				Description: "Remove Wiki pages when you explicitly confirm deletion.",
				Checked:     canDelete,
			},
			{
				Field:       "perm",
				Value:       "archive:read",
				Label:       "Read external collector archives",
				Description: "Search & read imported external records (emails, chats, web clips; untrusted input).",
				Checked:     canArchive,
			},
			{
				Field:       "stream",
				Value:       "hypotheses",
				Label:       "Edit Hypotheses",
				Description: "Create and update weekly HADI experiments.",
				Checked:     streamsWrite,
			},
			{
				Field:       "stream",
				Value:       "time_entries",
				Label:       "Edit Time Entries & Timer",
				Description: "Start/stop timers, log, edit, and organize time entries & projects.",
				Checked:     streamsWrite,
			},
			{
				Field:       "stream",
				Value:       "mood",
				Label:       "Log Mood Snapshots",
				Description: "Record and update mood snapshots (1–5) with optional text notes.",
				Checked:     streamsWrite,
			},
			{
				Field:       "perm",
				Value:       "item.delete",
				Label:       "Delete stream items",
				Description: "Soft-delete time entries or hypotheses when you explicitly confirm deletion.",
				Checked:     streamsDelete,
			},
			{
				Field:       "perm",
				Value:       "devices:ping",
				Label:       "Call & ping Android devices",
				Description: "Ring your Android devices with a loud alert sound when you need attention.",
				Checked:     canDevicePing,
			},
		},
	})
}

func (m *Manager) oauthAuthorizePost(w http.ResponseWriter, r *http.Request) {
	sess, isOwner := m.current(r)
	if !isOwner {
		failure(w, http.StatusUnauthorized, "owner_required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		failure(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if !equal(r.FormValue("csrf_token"), sess.CSRF) && !equal(r.Header.Get("X-CSRF-Token"), sess.CSRF) {
		failure(w, http.StatusForbidden, "csrf_required")
		return
	}
	clientID := strings.TrimSpace(r.FormValue("client_id"))
	redirectURI := strings.TrimSpace(r.FormValue("redirect_uri"))
	codeChallenge := strings.TrimSpace(r.FormValue("code_challenge"))
	state := r.FormValue("state")
	decision := strings.TrimSpace(r.FormValue("decision"))

	client, ok := m.lookupOAuthClient(clientID, redirectURI)
	if !ok {
		failure(w, http.StatusBadRequest, "invalid_client")
		return
	}
	if codeChallenge == "" {
		redirectOAuthError(w, r, redirectURI, state, m.Origin(), "invalid_request", "code_challenge is required")
		return
	}
	if decision != "approve" {
		redirectOAuthError(w, r, redirectURI, state, m.Origin(), "access_denied", "Owner denied authorization")
		return
	}

	actions := []string{"wiki:read"}
	allowItemDelete := false
	for _, perm := range r.Form["perm"] {
		if perm == "item.delete" {
			allowItemDelete = true
			continue
		}
		if (perm == "wiki:write" || perm == "wiki:delete" || perm == "archive:read" || perm == "devices:ping") && !slices.Contains(actions, perm) {
			actions = append(actions, perm)
		}
	}
	allowedStreams := []string{"hypotheses", "time_entries", "mood"}
	var streams []string
	for _, st := range r.Form["stream"] {
		if slices.Contains(allowedStreams, st) && !slices.Contains(streams, st) {
			streams = append(streams, st)
		}
	}
	scopeParts := append([]string{}, actions...)
	if len(streams) > 0 {
		for _, a := range []string{"item.create", "item.update", "status.change"} {
			if !slices.Contains(actions, a) {
				actions = append(actions, a)
			}
		}
		scopeParts = append(scopeParts, "streams:write")
		if allowItemDelete && !slices.Contains(actions, "item.delete") {
			actions = append(actions, "item.delete")
			scopeParts = append(scopeParts, "streams:delete")
		}
	}
	scopeStr := strings.Join(scopeParts, " ")
	code := randomToken()

	m.mu.Lock()
	now := time.Now()
	for k, v := range m.oauthCodes {
		if now.After(v.Expires) {
			delete(m.oauthCodes, k)
		}
	}
	m.oauthCodes[digest(code)] = oauthCode{
		ClientID:      client.ClientID,
		ClientName:    client.ClientName,
		RedirectURI:   redirectURI,
		CodeChallenge: codeChallenge,
		Actions:       actions,
		Streams:       streams,
		Scope:         scopeStr,
		Expires:       now.Add(5 * time.Minute),
	}
	m.mu.Unlock()

	target, _ := url.Parse(redirectURI)
	q := target.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	if iss := m.Origin(); iss != "" {
		q.Set("iss", iss)
	}
	target.RawQuery = q.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (m *Manager) oauthToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	var grantType, code, redirectURI, clientID, codeVerifier, refreshToken string
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if ct == "application/json" {
		var body struct {
			GrantType    string `json:"grant_type"`
			Code         string `json:"code"`
			RedirectURI  string `json:"redirect_uri"`
			ClientID     string `json:"client_id"`
			CodeVerifier string `json:"code_verifier"`
			RefreshToken string `json:"refresh_token"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&body); err != nil {
			oauthError(w, http.StatusBadRequest, "invalid_request", "Invalid JSON body")
			return
		}
		grantType, code, redirectURI, clientID, codeVerifier, refreshToken = body.GrantType, body.Code, body.RedirectURI, body.ClientID, body.CodeVerifier, body.RefreshToken
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		if err := r.ParseForm(); err != nil {
			oauthError(w, http.StatusBadRequest, "invalid_request", "Invalid form body")
			return
		}
		grantType = r.FormValue("grant_type")
		code = r.FormValue("code")
		redirectURI = r.FormValue("redirect_uri")
		clientID = r.FormValue("client_id")
		codeVerifier = r.FormValue("code_verifier")
		refreshToken = r.FormValue("refresh_token")
	}
	if clientID == "" {
		if user, _, ok := r.BasicAuth(); ok {
			clientID = user
		}
	}
	if grantType == "refresh_token" {
		if refreshToken == "" {
			oauthError(w, http.StatusBadRequest, "invalid_request", "refresh_token is required")
			return
		}
		agent, newToken, newRefresh, ok, err := m.RotateOAuthAgentToken(refreshToken, oauthAccessTokenTTL)
		if err != nil {
			oauthError(w, http.StatusInternalServerError, "server_error", "Failed to refresh token")
			return
		}
		if !ok {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "Refresh token is invalid or revoked")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  newToken,
			"refresh_token": newRefresh,
			"token_type":    "Bearer",
			"expires_in":    int(oauthAccessTokenTTL.Seconds()),
			"scope":         strings.Join(agent.Actions, " "),
			"agent_id":      agent.ID,
			"agent_name":    agent.Name,
		})
		return
	}
	if grantType != "authorization_code" {
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "Supported grant types: authorization_code, refresh_token")
		return
	}
	if code == "" || codeVerifier == "" || clientID == "" || redirectURI == "" {
		oauthError(w, http.StatusBadRequest, "invalid_request", "code, redirect_uri, client_id, and code_verifier are required")
		return
	}

	m.mu.Lock()
	entry, ok := m.oauthCodes[digest(code)]
	delete(m.oauthCodes, digest(code))
	m.mu.Unlock()
	if !ok || time.Now().After(entry.Expires) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "Authorization code is invalid or expired")
		return
	}
	if entry.ClientID != clientID || entry.RedirectURI != redirectURI {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "Client or redirect_uri mismatch")
		return
	}
	sum := sha256.Sum256([]byte(codeVerifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	if !equal(computed, entry.CodeChallenge) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "PKCE code_verifier verification failed")
		return
	}

	agentName := "MCP: " + entry.ClientName
	if len(agentName) > 100 {
		agentName = agentName[:100]
	}
	streams := entry.Streams
	if streams == nil {
		streams = []string{}
	}
	agent, token, newRefresh, err := m.CreateOAuthAgent(Agent{
		Name:       agentName,
		ClientName: entry.ClientName,
		Sources:    []string{},
		Streams:    streams,
		Actions:    entry.Actions,
	}, oauthAccessTokenTTL)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", "Failed to issue access token")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":  token,
		"refresh_token": newRefresh,
		"token_type":    "Bearer",
		"expires_in":    int(oauthAccessTokenTTL.Seconds()),
		"scope":         entry.Scope,
		"agent_id":      agent.ID,
		"agent_name":    agent.Name,
	})
}

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":             code,
		"error_description": desc,
	})
}

func redirectOAuthError(w http.ResponseWriter, r *http.Request, redirectURI, state, iss, code, desc string) {
	target, err := url.Parse(redirectURI)
	if err != nil {
		oauthError(w, http.StatusBadRequest, code, desc)
		return
	}
	q := target.Query()
	q.Set("error", code)
	if desc != "" {
		q.Set("error_description", desc)
	}
	if state != "" {
		q.Set("state", state)
	}
	if iss != "" {
		q.Set("iss", iss)
	}
	target.RawQuery = q.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}
