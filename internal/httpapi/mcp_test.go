package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/mcp"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/processing"
	"github.com/open-source-life/open-source-life/internal/storage"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

func TestMCPEndpointAuthAndScopedOperations(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := storage.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	application, err := app.New(ctx, store, "local")
	if err != nil {
		t.Fatal(err)
	}
	manager, err := auth.New(auth.Config{Mode: "local", DataDir: root + "/private", PublicURL: "http://127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	process, err := processing.NewProcess(root, root+"/archive")
	if err != nil {
		t.Fatal(err)
	}
	sources := &processing.Sources{DB: store.DB, Process: process}
	for _, id := range []string{"fixture", "other"} {
		if err := sources.Register(ctx, processing.Source{ID: id, Name: id, Source: id, Kind: "agent", Schema: "osl.raw.v2", Interval: 1800, MaxAge: 3600, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	agent, agentToken, err := manager.CreateAgent(auth.Agent{
		Name:    "MCP Fixture",
		Sources: []string{"fixture"},
		Streams: []string{"time_entries"},
		Actions: []string{"sources:read", "sources:write", "sources:configure", "item.create", "item.update"},
	})
	if err != nil {
		t.Fatal(err)
	}

	api := API{App: application, Auth: manager, Sources: sources}
	handler := api.Handler()

	postMCP := func(token, origin string, body any) (int, []byte) {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes()
	}

	// GET returns 405, DELETE returns 204.
	getW := httptest.NewRecorder()
	handler.ServeHTTP(getW, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/mcp", nil))
	if getW.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp expected 405, got %d", getW.Code)
	}
	delW := httptest.NewRecorder()
	handler.ServeHTTP(delW, httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:8080/mcp", nil))
	if delW.Code != http.StatusNoContent {
		t.Fatalf("DELETE /mcp expected 204, got %d", delW.Code)
	}

	// Cross-origin request is rejected by auth.Middleware.
	if code, _ := postMCP("", "https://evil.example", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != http.StatusForbidden {
		t.Fatalf("cross-origin /mcp expected 403, got %d", code)
	}

	// Invalid bearer token is rejected with 401.
	if code, _ := postMCP("osl_agent_wrong", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); code != http.StatusUnauthorized {
		t.Fatalf("invalid token /mcp expected 401, got %d", code)
	}

	// Unauthenticated /mcp is rejected with 401 even when node is public; scoped agents and owners succeed.
	if code, _ := postMCP("", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-03-26"}}); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /mcp expected 401, got %d", code)
	}
	if code, body := postMCP(agentToken, "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-03-26"}}); code != 200 || !strings.Contains(string(body), "open-source-life") {
		t.Fatalf("agent initialize failed: %d %s", code, body)
	}
	if code, _ := postMCP(agentToken, "", map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); code != http.StatusAccepted {
		t.Fatalf("notification expected 202, got %d", code)
	}
	if code, body := postMCP(agentToken, "", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "list_streams", "arguments": map[string]any{}}}); code != 200 || strings.Contains(string(body), `"isError":true`) {
		t.Fatalf("agent list_streams failed: %d %s", code, body)
	}
	// Agent write to an ungranted stream fails inside tool result.
	if code, body := postMCP(agentToken, "", map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": map[string]any{"name": "create_item", "arguments": map[string]any{"stream_id": "notes", "fields": map[string]any{"title": "Nope"}}}}); code != 200 || (!strings.Contains(string(body), "forbidden") && !strings.Contains(string(body), "owner_required") && !strings.Contains(string(body), `"isError":true`)) {
		t.Fatalf("expected ungranted stream create_item rejection, got %d %s", code, body)
	}

	// Scoped Agent can create note, list only granted source, and push batch to granted source.
	if code, body := postMCP(agentToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{
			"name":      "create_item",
			"arguments": map[string]any{"stream_id": "time_entries", "fields": map[string]any{"title": "HTTP MCP Entry", "start_time": "2026-12-27T08:00:00Z"}, "body": "Hello"},
		},
	}); code != 200 || strings.Contains(string(body), `"isError":true`) {
		t.Fatalf("agent create_item failed: %d %s", code, body)
	}

	if code, body := postMCP(agentToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]any{"name": "list_sources", "arguments": map[string]any{}},
	}); code != 200 || !strings.Contains(string(body), "fixture") || strings.Contains(string(body), "other") {
		t.Fatalf("agent list_sources should see only fixture: %d %s", code, body)
	}

	if code, body := postMCP(agentToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 6, "method": "tools/call",
		"params": map[string]any{
			"name": "push_source_batch",
			"arguments": map[string]any{
				"source_id":  "fixture",
				"batch_id":   "mcp-batch-1",
				"checked_at": time.Now().UTC().Format(time.RFC3339Nano),
				"complete":   true,
				"payload":    map[string]any{"records": []any{}},
			},
		},
	}); code != 200 || strings.Contains(string(body), `"isError":true`) {
		t.Fatalf("agent push_source_batch failed: %d %s", code, body)
	}

	if code, body := postMCP(agentToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 7, "method": "tools/call",
		"params": map[string]any{
			"name": "push_source_batch",
			"arguments": map[string]any{
				"source_id":  "other",
				"batch_id":   "mcp-batch-2",
				"checked_at": time.Now().UTC().Format(time.RFC3339Nano),
				"complete":   true,
				"payload":    map[string]any{"records": []any{}},
			},
		},
	}); code != 200 || !strings.Contains(string(body), "source_owned") {
		t.Fatalf("expected source_owned for cross-source push: %d %s", code, body)
	}

	// Owner bearer token (local widget token) sees all sources and owner tools.
	ownerToken := manager.LocalWidgetToken()
	if code, body := postMCP(ownerToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 8, "method": "tools/call",
		"params": map[string]any{"name": "list_sources", "arguments": map[string]any{}},
	}); code != 200 || !strings.Contains(string(body), "fixture") || !strings.Contains(string(body), "other") {
		t.Fatalf("owner list_sources failed: %d %s", code, body)
	}
	if code, body := postMCP(ownerToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 9, "method": "tools/call",
		"params": map[string]any{"name": "get_mesh_status", "arguments": map[string]any{}},
	}); code != 200 || strings.Contains(string(body), `"isError":true`) || strings.Contains(string(body), `"error":`) {
		t.Fatalf("owner get_mesh_status failed: %d %s", code, body)
	}

	// Revoking agent immediately rejects its MCP token with 401.
	if err := manager.RevokeAgent(agent.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := postMCP(agentToken, "", map[string]any{"jsonrpc": "2.0", "id": 10, "method": "ping"}); code != http.StatusUnauthorized {
		t.Fatalf("revoked token expected 401, got %d", code)
	}
}

func TestMCPOAuth21PKCEAndWikiKnowledgeBase(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := storage.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	application, err := app.New(ctx, store, "local")
	if err != nil {
		t.Fatal(err)
	}
	if err := application.SetPublic(ctx, false); err != nil {
		t.Fatal(err)
	}
	wikiStore, err := wiki.New(wiki.Config{
		DB:       store.DB,
		RootDir:  filepath.Join(root, "wiki"),
		BlobsDir: filepath.Join(root, "wiki-blobs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := auth.New(auth.Config{Mode: "local", DataDir: filepath.Join(root, "private"), PublicURL: "http://127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	api := API{App: application, Auth: manager, Wiki: wikiStore}
	handler := api.Handler()

	// 1. Private node /mcp returns 401 with RFC 9728 WWW-Authenticate header.
	r401 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	r401.Header.Set("Content-Type", "application/json")
	w401 := httptest.NewRecorder()
	handler.ServeHTTP(w401, r401)
	if w401.Code != http.StatusUnauthorized || !strings.Contains(w401.Header().Get("WWW-Authenticate"), "oauth-protected-resource/mcp") {
		t.Fatalf("expected 401 with WWW-Authenticate, got %d header=%q", w401.Code, w401.Header().Get("WWW-Authenticate"))
	}

	// 2. OAuth discovery, /.well-known/mcp.json & /prompts/* endpoints work cleanly even on private nodes.
	for _, p := range []string{
		"/.well-known/mcp.json",
		"/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server",
		"/prompts/setup",
		"/prompts/setup/changelog",
		"/prompts/welcome",
		"/prompts/markdown-spec",
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+p, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d %s", p, w.Code, w.Body.String())
		}
	}

	// Unsupported MCP-Protocol-Version header is rejected with 400.
	badProtoReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	badProtoReq.Header.Set("Content-Type", "application/json")
	badProtoReq.Header.Set("MCP-Protocol-Version", "1999-01-01")
	badProtoW := httptest.NewRecorder()
	handler.ServeHTTP(badProtoW, badProtoReq)
	if badProtoW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported MCP-Protocol-Version, got %d", badProtoW.Code)
	}

	// 3. Dynamic Client Registration (RFC 7591).
	regReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/register", strings.NewReader(`{"client_name":"ChatGPT","redirect_uris":["https://chatgpt.com/connector_platform_oauth_redirect"]}`))
	regReq.Header.Set("Content-Type", "application/json")
	regW := httptest.NewRecorder()
	handler.ServeHTTP(regW, regReq)
	if regW.Code != http.StatusCreated {
		t.Fatalf("oauth register failed: %d %s", regW.Code, regW.Body.String())
	}
	var regResp struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(regW.Body.Bytes(), &regResp)
	if regResp.ClientID == "" {
		t.Fatalf("missing client_id in register response")
	}

	// 4. Sign in as owner to get session cookie & CSRF token.
	bootURL, _ := url.Parse(manager.BootstrapURL("http://127.0.0.1:8080"))
	bootW := httptest.NewRecorder()
	handler.ServeHTTP(bootW, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+bootURL.RequestURI(), nil))
	if bootW.Code != http.StatusSeeOther || len(bootW.Result().Cookies()) == 0 {
		t.Fatalf("owner bootstrap login failed: %d", bootW.Code)
	}
	ownerCookie := bootW.Result().Cookies()[0]
	csrfReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/", nil)
	csrfReq.AddCookie(ownerCookie)
	csrf := manager.CSRFToken(csrfReq)

	// 5. PKCE S256 authorize GET + POST approval.
	verifier := "test-pkce-code-verifier-1234567890-abcdefghijklmnopqrstuvwxyz"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	redirectURI := "https://chatgpt.com/connector_platform_oauth_redirect"

	// Unauthenticated /oauth/authorize serves embedded SPA with return_to in consent payload.
	unauthGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/oauth/authorize?"+url.Values{
		"client_id":             {regResp.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"state":                 {"st-42"},
	}.Encode(), nil)
	unauthW := httptest.NewRecorder()
	handler.ServeHTTP(unauthW, unauthGet)
	if unauthW.Code != http.StatusOK || unauthW.Header().Get("Cache-Control") != "no-store" || !strings.Contains(unauthW.Body.String(), "osl-oauth-consent") || !strings.Contains(unauthW.Body.String(), "return_to=") {
		t.Fatalf("expected SPA with return_to on unauthenticated authorize page: %d %s", unauthW.Code, unauthW.Body.String())
	}

	authGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/oauth/authorize?"+url.Values{
		"client_id":             {regResp.ClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"state":                 {"st-42"},
	}.Encode(), nil)
	authGet.AddCookie(ownerCookie)
	authGetW := httptest.NewRecorder()
	handler.ServeHTTP(authGetW, authGet)
	if authGetW.Code != http.StatusOK || authGetW.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("oauth authorize GET failed: %d %s", authGetW.Code, authGetW.Body.String())
	}
	if got := authGetW.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("oauth authorize GET Referrer-Policy got %q want same-origin", got)
	}
	if !strings.Contains(authGetW.Body.String(), `<meta name="referrer" content="same-origin">`) {
		t.Fatalf("oauth authorize GET missing same-origin referrer meta tag")
	}
	const consentMarker = `<script id="osl-oauth-consent" type="application/json">`
	bodyStr := authGetW.Body.String()
	startIdx := strings.Index(bodyStr, consentMarker)
	if startIdx < 0 {
		t.Fatalf("missing osl-oauth-consent payload in SPA HTML: %s", bodyStr)
	}
	jsonStart := startIdx + len(consentMarker)
	jsonEnd := strings.Index(bodyStr[jsonStart:], "</script>")
	if jsonEnd < 0 {
		t.Fatalf("unterminated osl-oauth-consent script tag")
	}
	var consent struct {
		Authenticated bool   `json:"authenticated"`
		ClientName    string `json:"client_name"`
		CSRFToken     string `json:"csrf_token"`
		Permissions   []struct {
			Field   string `json:"field"`
			Value   string `json:"value"`
			Checked bool   `json:"checked"`
			Locked  bool   `json:"locked"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(bodyStr[jsonStart:jsonStart+jsonEnd]), &consent); err != nil {
		t.Fatalf("invalid osl-oauth-consent JSON: %v", err)
	}
	if !consent.Authenticated || consent.ClientName != "ChatGPT" || consent.CSRFToken == "" {
		t.Fatalf("unexpected consent payload: %+v", consent)
	}
	permsByKey := map[string]struct {
		checked bool
		locked  bool
	}{}
	for _, p := range consent.Permissions {
		permsByKey[p.Field+":"+p.Value] = struct {
			checked bool
			locked  bool
		}{checked: p.Checked, locked: p.Locked}
	}
	for _, reqKey := range []string{"perm:wiki:read", "perm:wiki:write", "perm:wiki:delete", "perm:archive:read", "stream:hypotheses", "stream:time_entries", "perm:item.delete"} {
		if _, ok := permsByKey[reqKey]; !ok {
			t.Fatalf("missing expected OAuth permission %s in %+v", reqKey, consent.Permissions)
		}
	}
	if _, ok := permsByKey["stream:observations"]; ok {
		t.Fatalf("imported stream observations must not be offered as editable on OAuth consent screen")
	}
	if !permsByKey["perm:wiki:read"].checked || !permsByKey["perm:wiki:read"].locked || !permsByKey["perm:wiki:write"].checked {
		t.Fatalf("expected wiki:read (locked) and wiki:write pre-checked by default: %+v", permsByKey)
	}
	if permsByKey["perm:wiki:delete"].checked || permsByKey["perm:archive:read"].checked || permsByKey["perm:item.delete"].checked {
		t.Fatalf("wiki:delete, item.delete, and archive:read must not be pre-checked by default on consent screen: %+v", permsByKey)
	}

	form := url.Values{
		"csrf_token":     {csrf},
		"client_id":      {regResp.ClientID},
		"redirect_uri":   {redirectURI},
		"code_challenge": {challenge},
		"state":          {"st-42"},
		"decision":       {"approve"},
		"perm":           {"wiki:write", "item.delete"},
		"stream":         {"time_entries"},
	}

	// Cross-origin and cross-site null-origin POSTs must still be rejected.
	evilPost := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/authorize", strings.NewReader(form.Encode()))
	evilPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	evilPost.Header.Set("Origin", "https://evil.example")
	evilPost.AddCookie(ownerCookie)
	evilPostW := httptest.NewRecorder()
	handler.ServeHTTP(evilPostW, evilPost)
	if evilPostW.Code != http.StatusForbidden {
		t.Fatalf("cross-origin authorize POST expected 403, got %d %s", evilPostW.Code, evilPostW.Body.String())
	}

	crossSiteNullPost := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/authorize", strings.NewReader(form.Encode()))
	crossSiteNullPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	crossSiteNullPost.Header.Set("Origin", "null")
	crossSiteNullPost.Header.Set("Sec-Fetch-Site", "cross-site")
	crossSiteNullPost.AddCookie(ownerCookie)
	crossSiteNullW := httptest.NewRecorder()
	handler.ServeHTTP(crossSiteNullW, crossSiteNullPost)
	if crossSiteNullW.Code != http.StatusForbidden {
		t.Fatalf("cross-site null-origin authorize POST expected 403, got %d %s", crossSiteNullW.Code, crossSiteNullW.Body.String())
	}

	badCSRFNullForm := url.Values{
		"csrf_token":     {"wrong-csrf"},
		"client_id":      {regResp.ClientID},
		"redirect_uri":   {redirectURI},
		"code_challenge": {challenge},
		"state":          {"st-42"},
		"decision":       {"approve"},
	}
	badCSRFNullPost := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/authorize", strings.NewReader(badCSRFNullForm.Encode()))
	badCSRFNullPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badCSRFNullPost.Header.Set("Origin", "null")
	badCSRFNullPost.Header.Set("Sec-Fetch-Site", "same-origin")
	badCSRFNullPost.AddCookie(ownerCookie)
	badCSRFNullW := httptest.NewRecorder()
	handler.ServeHTTP(badCSRFNullW, badCSRFNullPost)
	if badCSRFNullW.Code != http.StatusForbidden || !strings.Contains(badCSRFNullW.Body.String(), "csrf_required") {
		t.Fatalf("null-origin authorize POST with bad CSRF expected 403 csrf_required, got %d %s", badCSRFNullW.Code, badCSRFNullW.Body.String())
	}

	// Same-origin HTML form POST arriving with Origin: null (e.g. behind a proxy with no-referrer) succeeds with valid owner session + CSRF token.
	nullOriginPost := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/authorize", strings.NewReader(form.Encode()))
	nullOriginPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	nullOriginPost.Header.Set("Origin", "null")
	nullOriginPost.Header.Set("Sec-Fetch-Site", "same-origin")
	nullOriginPost.AddCookie(ownerCookie)
	nullOriginW := httptest.NewRecorder()
	handler.ServeHTTP(nullOriginW, nullOriginPost)
	if nullOriginW.Code != http.StatusFound {
		t.Fatalf("same-origin null-origin authorize POST expected 302, got %d %s", nullOriginW.Code, nullOriginW.Body.String())
	}

	authPost := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/authorize", strings.NewReader(form.Encode()))
	authPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	authPost.Header.Set("Origin", "http://127.0.0.1:8080")
	authPost.AddCookie(ownerCookie)
	authPostW := httptest.NewRecorder()
	handler.ServeHTTP(authPostW, authPost)
	if authPostW.Code != http.StatusFound {
		t.Fatalf("oauth authorize POST expected 302, got %d %s", authPostW.Code, authPostW.Body.String())
	}
	loc, _ := url.Parse(authPostW.Header().Get("Location"))
	code := loc.Query().Get("code")
	if code == "" || loc.Query().Get("state") != "st-42" {
		t.Fatalf("unexpected authorize redirect: %s", loc)
	}

	// 6. Exchange authorization code + PKCE verifier for a real revocable osl_agent_ token.
	tokForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {regResp.ClientID},
		"code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/token", strings.NewReader(tokForm.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokW := httptest.NewRecorder()
	handler.ServeHTTP(tokW, tokReq)
	if tokW.Code != http.StatusOK {
		t.Fatalf("oauth token exchange failed: %d %s", tokW.Code, tokW.Body.String())
	}
	var tokResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		AgentID      string `json:"agent_id"`
	}
	_ = json.Unmarshal(tokW.Body.Bytes(), &tokResp)
	if !strings.HasPrefix(tokResp.AccessToken, "osl_agent_") || !strings.HasPrefix(tokResp.RefreshToken, "osl_refresh_") || tokResp.ExpiresIn <= 0 || tokResp.AgentID == "" {
		t.Fatalf("unexpected token response: %s", tokW.Body.String())
	}

	// 7. Call /mcp with the OAuth token to save a Memory into the Wiki folder and check usage audit!
	saveReqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_wiki_pages",
			"arguments": map[string]any{
				"parent":  "memory",
				"title":   "OAuth Connected Memory",
				"content": "Saved by ChatGPT over OAuth 2.1 + PKCE.",
				"properties": map[string]any{
					"type":   "Notes",
					"source": "ChatGPT",
				},
			},
		},
	})
	mcpReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", bytes.NewReader(saveReqBody))
	mcpReq.Header.Set("Content-Type", "application/json")
	mcpReq.Header.Set("MCP-Protocol-Version", "2025-11-25")
	mcpReq.Header.Set("Authorization", "Bearer "+tokResp.AccessToken)
	mcpW := httptest.NewRecorder()
	handler.ServeHTTP(mcpW, mcpReq)
	if mcpW.Code != http.StatusOK || mcpW.Header().Get("MCP-Protocol-Version") != "2025-11-25" || strings.Contains(mcpW.Body.String(), `"isError":true`) || !strings.Contains(mcpW.Body.String(), "Memories/OAuth Connected Memory.md") {
		t.Fatalf("OAuth MCP wiki write failed: %d %s", mcpW.Code, mcpW.Body.String())
	}

	// Verify agent usage stats (last_used_at & tool_calls) are recorded.
	agents, err := manager.Agents()
	if err != nil || len(agents) != 1 || agents[0].ToolCalls < 1 || agents[0].LastUsedAt == "" {
		t.Fatalf("expected agent usage audit stats, got %+v (err=%v)", agents, err)
	}

	// 8. Refresh token rotation + 30s concurrent-refresh grace window!
	refForm := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokResp.RefreshToken},
	}
	refReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/token", strings.NewReader(refForm.Encode()))
	refReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	refW := httptest.NewRecorder()
	handler.ServeHTTP(refW, refReq)
	if refW.Code != http.StatusOK {
		t.Fatalf("refresh_token grant failed: %d %s", refW.Code, refW.Body.String())
	}
	var refResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(refW.Body.Bytes(), &refResp)
	if !strings.HasPrefix(refResp.AccessToken, "osl_agent_") || refResp.AccessToken == tokResp.AccessToken || refResp.RefreshToken == tokResp.RefreshToken {
		t.Fatalf("expected rotated tokens, got %s", refW.Body.String())
	}
	// Concurrent retry with the same previous refresh token succeeds idempotently within the grace window.
	refReq2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/oauth/token", strings.NewReader(refForm.Encode()))
	refReq2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	refW2 := httptest.NewRecorder()
	handler.ServeHTTP(refW2, refReq2)
	if refW2.Code != http.StatusOK || !strings.Contains(refW2.Body.String(), refResp.AccessToken) {
		t.Fatalf("expected concurrent refresh grace replay to return same rotated token, got %d %s", refW2.Code, refW2.Body.String())
	}

	// /mcp?profile=wiki returns lean wiki tool surface over HTTP.
	wikiReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp?profile=wiki", strings.NewReader(`{"jsonrpc":"2.0","id":31,"method":"tools/list"}`))
	wikiReq.Header.Set("Content-Type", "application/json")
	wikiReq.Header.Set("Authorization", "Bearer "+refResp.AccessToken)
	wikiW := httptest.NewRecorder()
	handler.ServeHTTP(wikiW, wikiReq)
	if wikiW.Code != http.StatusOK || !strings.Contains(wikiW.Body.String(), `"assemble_context"`) || strings.Contains(wikiW.Body.String(), `"query_streams"`) {
		t.Fatalf("expected lean wiki profile over HTTP, got %d %s", wikiW.Code, wikiW.Body.String())
	}
	// Old access token is now rejected.
	oldTokReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	oldTokReq.Header.Set("Authorization", "Bearer "+tokResp.AccessToken)
	oldTokW := httptest.NewRecorder()
	handler.ServeHTTP(oldTokW, oldTokReq)
	if oldTokW.Code != http.StatusUnauthorized {
		t.Fatalf("expected old rotated token 401, got %d", oldTokW.Code)
	}
	// New rotated access token succeeds.
	newTokReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"ping"}`))
	newTokReq.Header.Set("Authorization", "Bearer "+refResp.AccessToken)
	newTokW := httptest.NewRecorder()
	handler.ServeHTTP(newTokW, newTokReq)
	if newTokW.Code != http.StatusOK {
		t.Fatalf("expected rotated token 200, got %d %s", newTokW.Code, newTokW.Body.String())
	}

	// Revoking the OAuth-created agent immediately invalidates the rotated access token and refresh token.
	if err := manager.RevokeAgent(tokResp.AgentID); err != nil {
		t.Fatal(err)
	}
	revokedReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"ping"}`))
	revokedReq.Header.Set("Content-Type", "application/json")
	revokedReq.Header.Set("Authorization", "Bearer "+refResp.AccessToken)
	revokedW := httptest.NewRecorder()
	handler.ServeHTTP(revokedW, revokedReq)
	if revokedW.Code != http.StatusUnauthorized {
		t.Fatalf("revoked OAuth token expected 401, got %d", revokedW.Code)
	}
}

func TestNodeActionDiscoveryAndDispatch(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	st, err := storage.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	application, err := app.New(ctx, st, "local")
	if err != nil {
		t.Fatal(err)
	}
	const origin = "http://127.0.0.1:8080"
	manager, err := auth.New(auth.Config{Mode: "local", DataDir: root + "/private", PublicURL: origin})
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := manager.CreateAgent(auth.Agent{Name: "Reader", Streams: []string{"time_entries"}, Actions: []string{"item.update"}})
	if err != nil {
		t.Fatal(err)
	}
	application.Mesh, err = mesh.New(mesh.Config{DB: st.DB, NodeID: application.Meta(ctx, "node_id"), KeyDir: t.TempDir(), ClusterKey: "must-not-reach-mcp"})
	if err != nil {
		t.Fatal(err)
	}
	h := (&API{App: application, Auth: manager}).Handler()
	call := func(bearer, profile, name, args string) string {
		method, params := "tools/list", "{}"
		if name != "" {
			method = "tools/call"
			params = `{"name":"` + name + `","arguments":` + args + `}`
		}
		r := httptest.NewRequest("POST", origin+"/mcp?profile="+profile, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	owner := manager.LocalWidgetToken()
	tools := call(owner, "full", "", "")
	for _, name := range []string{"get_timer", "start_timer", "stop_timer", "list_time_entries", "create_time_entry", "update_time_entry", "delete_time_entry", "update_time_projects", "get_preferences", "update_preference", "evaluate_journal_metrics"} {
		if !strings.Contains(tools, `"name":"`+name+`"`) {
			t.Fatalf("missing %s", name)
		}
	}
	for _, name := range []string{"get_preferences", "start_timer", "get_timer", "stop_timer", "list_time_entries"} {
		args := "{}"
		if name == "start_timer" {
			args = `{"title":"Test"}`
		}
		out := call(owner, "full", name, args)
		if !strings.Contains(out, "structuredContent") || strings.Contains(out, `"isError":true`) {
			t.Fatalf("%s: %s", name, out)
		}
	}
	if out := call(owner, "full", "update_node", `{"body":{"node_name":"MCP test"}}`); !strings.Contains(out, "MCP test") || strings.Contains(out, "cluster_key") || strings.Contains(out, "must-not-reach-mcp") {
		t.Fatal(out)
	}
	if out := call(owner, "full", "preview_journal", `{"body":{"days":["M","T","W","T","F","S","S"],"measures":{},"metrics":[{"key":"study","name":"Study","summary":"sum","values":[1,2,null,null,null,null,null]}]}}`); !strings.Contains(out, `"value":3`) {
		t.Fatal(out)
	}
	scoped := call(token, "full", "", "")
	if strings.Contains(scoped, `"name":"delete_item"`) || !strings.Contains(scoped, `"name":"update_item"`) {
		t.Fatal("incorrect action grants")
	}
	for _, pair := range [][2]string{{owner, "wiki"}, {token, "full"}} {
		for _, name := range []string{"start_timer", "get_preferences", "update_node"} {
			if strings.Contains(call(pair[0], pair[1], "", ""), `"name":"`+name+`"`) {
				t.Fatal("exposed", name)
			}
			out := call(pair[0], pair[1], name, "{}")
			if !strings.Contains(out, `"error"`) && !strings.Contains(out, `"isError":true`) {
				t.Fatal("unauthorized", out)
			}
		}
	}
}

// Every public contract operation must have a live owner action, a domain tool,
// or a documented reason to stay outside the MCP JSON interface.
func TestMCPOperationCoverage(t *testing.T) {
	spec, err := LoadSwaggerSpec()
	if err != nil {
		t.Fatal(err)
	}
	domain := map[string]string{
		"getMeshStatusHttp": "get_mesh_status", "getTimer": "get_timer", "startTimer": "start_timer", "stopTimer": "stop_timer",
		"listDevicePings": "get_device_pings", "createDevicePing": "ping_devices", "getDevicePing": "get_device_pings", "respondDevicePing": "cancel_device_ping",
		"getPreferences": "get_preferences",
		"getBootstrap": "get_self", "getStreams": "list_streams", "getSchema": "get_schema", "getTimeline": "get_timeline",
		"getRecord": "get_record", "getRecordRevision": "get_record", "getRecordHistory": "get_record",
		"search": "search", "searchWiki": "search",
		"getCollectionItems": "list_collection_items",
		"getItem": "get_record", "getItemRevision": "get_record", "getItemHistory": "get_record",
		"applyOperation": "apply_operation",
		"listSources": "list_sources", "configureSource": "configure_source", "ingestSourceBatch": "push_source_batch",
		"getWikiTree": "list_wiki_pages", "listWikiSnapshots": "get_wiki_history",
		"getWikiFile": "get_wiki_file_content", "headWikiFile": "list_wiki_pages", "putWikiFile": "update_wiki_page", "deleteWikiFile": "delete_wiki_pages", "createWikiFolder": "create_wiki_folder", "renameWikiPath": "move_wiki_pages", "restoreWikiFile": "restore_wiki_version",
	}
	outside := map[string]string{
		"getEvents": "continuous SSE", "getMedia": "binary", "headMedia": "use get_media_metadata",
		"importBundle": "binary upload", "downloadExport": "binary", "headExport": "use get_export", "downloadWikiSnapshotZip": "binary",
		"establishLocalOwner": "authentication", "beginOwnerLogin": "authentication", "completeOwnerLogin": "authentication", "logoutOwner": "authentication", "createAgent": "credential issuance",
	}
	mux := http.NewServeMux()
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if domain[op.OperationID] != "" || outside[op.OperationID] != "" {
				continue
			}
			name, _ := op.Extensions["x-mcp-tool"].(string)
			if name == "" {
				t.Errorf("%s %s lacks an MCP coverage decision", method, path)
				continue
			}
			mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != method || r.Pattern != method+" "+path {
					t.Errorf("misrouted %s to %s", name, r.Pattern)
				}
				write(w, map[string]string{"called": name}, nil)
			})
		}
	}
	actions := nodeActions(mux, mux)(httptest.NewRequest("POST", "/mcp", nil))
	seen := map[string]bool{}
	for _, tool := range actions.Tools {
		if seen[tool.Name] {
			t.Fatalf("duplicate %q", tool.Name)
		}
		seen[tool.Name] = true
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil || bytes.Contains(raw, []byte(`"$ref":`)) {
			t.Errorf("schema for %s must be standalone: %s %v", tool.Name, raw, err)
		}
		args := map[string]any{}
		for key := range tool.InputSchema["properties"].(map[string]any) {
			if key == "body" || key == "query" {
				args[key] = map[string]any{}
			} else {
				args[key] = "fixture"
			}
		}
		input, _ := json.Marshal(args)
		result, err := actions.Call(context.Background(), tool.Name, input)
		got, _ := json.Marshal(result)
		if err != nil || !bytes.Contains(got, []byte(tool.Name)) {
			t.Errorf("%s: %s %v", tool.Name, got, err)
		}
	}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if name, ok := op.Extensions["x-mcp-tool"].(string); ok && !seen[name] {
				t.Errorf("unreachable tool %s", name)
			}
		}
	}
	server := mcp.New(mcp.Config{Wiki: &wiki.Store{}, Sources: &processing.Sources{}})
	raw, err := server.HandleRaw(context.Background(), mcp.Principal{Owner: true, Node: actions}, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	var listing struct {
		Result struct {
			Tools []mcp.Tool `json:"tools"`
		} `json:"result"`
	}
	if err = json.Unmarshal(raw, &listing); err != nil {
		t.Fatal(err)
	}
	advertised := map[string]bool{}
	for _, tool := range listing.Result.Tools {
		if advertised[tool.Name] {
			t.Errorf("duplicate tool: %s", tool.Name)
		}
		advertised[tool.Name] = true
	}
	for op, name := range domain {
		if !advertised[name] {
			t.Errorf("%s mapped to unavailable tool %s", op, name)
		}
	}
	for name := range seen {
		if !advertised[name] {
			t.Errorf("missing owner action %s", name)
		}
	}
	t.Logf("%d distinct owner tools on a fully mounted node", len(advertised))
	t.Logf("%d HTTP actions, %d domain mappings, %d explicit protocol boundaries", len(seen), len(domain), len(outside))
}
