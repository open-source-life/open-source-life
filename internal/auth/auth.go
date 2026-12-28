// Package auth owns transport authorization. Sessions and bootstrap capabilities
// are operational state and must never be included in public exports.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type Config struct {
	Mode, DataDir, PublicURL, OwnerEmail, GoogleClientID, GoogleClientSecret string
}
type session struct {
	CSRF    string    `json:"csrf"`
	Expires time.Time `json:"expires"`
}
type loginAttempt struct {
	Nonce, Verifier, ReturnTo string
	Expires                   time.Time
}
type agentUsageState struct {
	LastUsedAt    string
	ToolCalls     int64
	LastPersisted time.Time
}
type refreshGraceEntry struct {
	AgentID      string
	AccessToken  string
	RefreshToken string
	Expires      time.Time
}
type Manager struct {
	cfg           Config
	mu            sync.Mutex
	oidcMu        sync.Mutex
	origin        string
	bootstrap     string
	widgetToken   string
	ownerKeyCheck func(string) bool
	keyFailures   []time.Time
	sessions      map[string]session
	attempts      map[string]loginAttempt
	oauthClients  map[string]oauthClient
	oauthCodes    map[string]oauthCode
	agentUsage    map[string]agentUsageState
	refreshGrace  map[string]refreshGraceEntry
	oauth         *oauth2.Config
	verifier      *oidc.IDTokenVerifier
	client        *http.Client
}

func randomToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func digest(s string) string { v := sha256.Sum256([]byte(s)); return hex.EncodeToString(v[:]) }
func equal(a, b string) bool {
	return len(a) > 0 && len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func New(cfg Config) (*Manager, error) {
	if cfg.Mode != "local" && cfg.Mode != "hosted" {
		return nil, errors.New("auth mode must be local or hosted")
	}
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return nil, err
	}
	m := &Manager{cfg: cfg, sessions: map[string]session{}, attempts: map[string]loginAttempt{}, oauthClients: map[string]oauthClient{}, oauthCodes: map[string]oauthCode{}, agentUsage: map[string]agentUsageState{}, refreshGrace: map[string]refreshGraceEntry{}, client: &http.Client{Timeout: 20 * time.Second}}
	if cfg.PublicURL != "" {
		if err := m.SetOrigin(cfg.PublicURL); err != nil {
			return nil, err
		}
	}
	b, err := os.ReadFile(filepath.Join(cfg.DataDir, "sessions.json"))
	if err == nil {
		if err = json.Unmarshal(b, &m.sessions); err != nil {
			return nil, fmt.Errorf("read auth sessions: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if b, err := os.ReadFile(filepath.Join(cfg.DataDir, "oauth-clients.json")); err == nil {
		_ = json.Unmarshal(b, &m.oauthClients)
	}
	if cfg.Mode == "local" {
		m.bootstrap = randomToken()
		if err := os.WriteFile(filepath.Join(cfg.DataDir, "local-capability"), []byte(m.bootstrap+"\n"), 0600); err != nil {
			return nil, err
		}
		if err := os.Chmod(filepath.Join(cfg.DataDir, "local-capability"), 0600); err != nil {
			return nil, err
		}
		wtPath := filepath.Join(cfg.DataDir, "widget-token")
		if raw, err := os.ReadFile(wtPath); err == nil && strings.TrimSpace(string(raw)) != "" {
			m.widgetToken = strings.TrimSpace(string(raw))
		} else {
			m.widgetToken = randomToken()
			if err := os.WriteFile(wtPath, []byte(m.widgetToken+"\n"), 0600); err != nil {
				return nil, err
			}
		}
		if err := os.Chmod(wtPath, 0600); err != nil {
			return nil, err
		}
	}
	return m, nil
}
func (m *Manager) SetOrigin(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid public origin")
	}
	if m.cfg.Mode == "hosted" && u.Scheme != "https" {
		return errors.New("hosted public origin must use HTTPS")
	}
	if m.cfg.Mode == "local" && u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1" {
		return errors.New("local origin must be loopback")
	}
	m.mu.Lock()
	m.origin = u.Scheme + "://" + u.Host
	m.mu.Unlock()
	return nil
}
func (m *Manager) Origin() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.origin
}
func (m *Manager) MCPAuthenticateHeader() string {
	origin := m.Origin()
	if origin == "" {
		return `Bearer realm="OAuth"`
	}
	return fmt.Sprintf(`Bearer realm="OAuth", resource_metadata="%s/.well-known/oauth-protected-resource/mcp", scope="default"`, origin)
}
func (m *Manager) BootstrapURL(base string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.Mode != "local" {
		return strings.TrimRight(base, "/") + "/auth/login"
	}
	return strings.TrimRight(base, "/") + "/auth/local?capability=" + url.QueryEscape(m.bootstrap)
}
func (m *Manager) cookieName() string {
	if m.cfg.Mode == "hosted" {
		return "__Host-osl_session"
	}
	return "osl_session"
}
func (m *Manager) current(r *http.Request) (session, bool) {
	c, err := r.Cookie(m.cookieName())
	if err != nil {
		return session{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[digest(c.Value)]
	return s, ok && time.Now().Before(s.Expires)
}
func (m *Manager) IsOwner(r *http.Request) bool {
	if m.bearer(r) {
		return true
	}
	_, ok := m.current(r)
	return ok
}
func (m *Manager) CSRFToken(r *http.Request) string {
	s, ok := m.current(r)
	if ok {
		return s.CSRF
	}
	return ""
}
func (m *Manager) LocalWidgetToken() string {
	if m.cfg.Mode != "local" {
		return ""
	}
	return m.widgetToken
}
func (m *Manager) SetOwnerKeyCheck(fn func(string) bool) {
	m.mu.Lock()
	m.ownerKeyCheck = fn
	m.mu.Unlock()
}
func (m *Manager) GoogleAuthConfigured() bool {
	return m.cfg.Mode == "hosted" && m.cfg.OwnerEmail != "" && m.cfg.GoogleClientID != "" && m.cfg.GoogleClientSecret != ""
}
func (m *Manager) KeyAuthConfigured() bool {
	m.mu.Lock()
	hasCheck := m.ownerKeyCheck != nil
	m.mu.Unlock()
	return m.cfg.Mode == "hosted" && hasCheck
}
// AuthenticateMCP resolves the caller principal for /mcp requests after Host
// and Origin checks in Middleware. Invalid/revoked Authorization headers fail
// with 401; browser cookies only elevate to owner when X-CSRF-Token matches.
func (m *Manager) AuthenticateMCP(r *http.Request) (owner bool, agent *Agent, status int, errCode string) {
	if r.Header.Get("Authorization") != "" {
		if r.Header.Get("Origin") != "" {
			return false, nil, http.StatusForbidden, "untrusted_origin"
		}
		if m.bearer(r) {
			return true, nil, 0, ""
		}
		if a, ok := m.Agent(r); ok {
			m.RecordAgentUsage(a.ID)
			return false, &a, 0, ""
		}
		return false, nil, http.StatusUnauthorized, "invalid_token"
	}
	if s, ok := m.current(r); ok {
		csrf := r.Header.Get("X-CSRF-Token")
		if equal(csrf, s.CSRF) {
			return true, nil, 0, ""
		}
		if csrf != "" {
			return false, nil, http.StatusForbidden, "csrf_required"
		}
	}
	return false, nil, 0, ""
}
func (m *Manager) bearer(r *http.Request) bool {
	v := r.Header.Get("Authorization")
	if !strings.HasPrefix(v, "Bearer ") {
		return false
	}
	token := strings.TrimPrefix(v, "Bearer ")
	if m.cfg.Mode == "local" && equal(token, m.widgetToken) {
		return true
	}
	m.mu.Lock()
	check := m.ownerKeyCheck
	m.mu.Unlock()
	return check != nil && token != "" && check(token)
}
func failure(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": strings.ReplaceAll(code, "_", " ")}})
}
func (m *Manager) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		origin := m.origin
		m.mu.Unlock()
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || !strings.EqualFold(r.Host, u.Host) {
			failure(w, 421, "unrecognized_host")
			return
		}
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path == "/widget" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			w.Header().Set("Content-Security-Policy", "frame-ancestors *")
		} else {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		if m.cfg.Mode == "hosted" {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		// No cross-origin CORS permission is emitted, including for public reads.
		reqOrigin := r.Header.Get("Origin")
		if reqOrigin != "" && reqOrigin != origin {
			// Same-origin HTML form POSTs to /oauth/authorize can arrive with Origin: null
			// when an upstream reverse proxy or strict browser setting sends Referrer-Policy: no-referrer.
			// oauthAuthorizePost still enforces owner session + synchronizer CSRF token.
			secFetchSite := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))
			allowNullOAuthForm := r.Method == http.MethodPost &&
				r.URL.Path == "/oauth/authorize" &&
				reqOrigin == "null" &&
				(secFetchSite == "" || strings.EqualFold(secFetchSite, "same-origin"))
			if !allowNullOAuthForm {
				failure(w, 403, "untrusted_origin")
				return
			}
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			// Browser owner sign-in with cluster key is protected by Host, Origin, Content-Type, and rate limits.
			if r.Method == http.MethodPost && r.URL.Path == "/auth/key" {
				next.ServeHTTP(w, r)
				return
			}
			// MCP handles public reads, owner/agent bearer tokens, and same-origin
			// CSRF-verified owner sessions inside its handler after Host/Origin checks.
			if r.URL.Path == "/mcp" {
				next.ServeHTTP(w, r)
				return
			}
			// OAuth 2.1 endpoints for MCP clients enforce their own PKCE / owner session + form CSRF checks.
			if r.Method == http.MethodPost && (r.URL.Path == "/oauth/register" || r.URL.Path == "/oauth/token" || r.URL.Path == "/oauth/authorize") {
				next.ServeHTTP(w, r)
				return
			}
			// Mesh peer-to-peer op push, blob upload, and witness cosigning authenticate via cluster key inside the mesh handler.
			if (r.URL.Path == "/api/v1/mesh/ops" || r.URL.Path == "/api/v1/mesh/witness" || strings.HasPrefix(r.URL.Path, "/api/v1/mesh/blobs/")) && r.Header.Get("Origin") == "" {
				next.ServeHTTP(w, r)
				return
			}
			// A bearer credential is machine-to-machine only; browser cookies require CSRF.
			if m.bearer(r) && r.Header.Get("Origin") == "" {
				next.ServeHTTP(w, r)
				return
			}
			// Agent transport admission does not grant owner privileges. Each handler
			// separately checks the exact source or authored operation grant.
			if _, ok := m.Agent(r); ok && (strings.HasPrefix(r.URL.Path, "/api/v1/sources") || r.URL.Path == "/api/v1/operations") {
				next.ServeHTTP(w, r)
				return
			}
			s, ok := m.current(r)
			if !ok {
				failure(w, 401, "owner_required")
				return
			}
			if !equal(r.Header.Get("X-CSRF-Token"), s.CSRF) {
				failure(w, 403, "csrf_required")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (m *Manager) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/local", m.local)
	mux.HandleFunc("GET /auth/login", m.login)
	mux.HandleFunc("GET /auth/callback", m.callback)
	mux.HandleFunc("POST /auth/key", m.loginKey)
	mux.HandleFunc("POST /auth/logout", m.logout)
	m.registerMCPOAuth(mux)
}
func writeFileAtomic(dir, prefix, target string, data []byte) error {
	f, err := os.CreateTemp(dir, prefix)
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, filepath.Join(dir, target))
}
func (m *Manager) persistLocked() error {
	b, err := json.Marshal(m.sessions)
	if err != nil {
		return err
	}
	return writeFileAtomic(m.cfg.DataDir, ".sessions-*", "sessions.json", b)
}
func (m *Manager) createSession(w http.ResponseWriter) error {
	token := randomToken()
	ttl := 12 * time.Hour
	if m.cfg.Mode == "local" {
		ttl = 30 * 24 * time.Hour
	}
	s := session{CSRF: randomToken(), Expires: time.Now().Add(ttl)}
	m.mu.Lock()
	for k, v := range m.sessions {
		if time.Now().After(v.Expires) {
			delete(m.sessions, k)
		}
	}
	m.sessions[digest(token)] = s
	err := m.persistLocked()
	if err != nil {
		delete(m.sessions, digest(token))
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: m.cookieName(), Value: token, Path: "/", HttpOnly: true, Secure: m.cfg.Mode == "hosted", SameSite: http.SameSiteLaxMode, Expires: s.Expires, MaxAge: int(ttl.Seconds())})
	return nil
}
func safeReturnTo(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") || strings.ContainsAny(trimmed, "\r\n") {
		return "/"
	}
	return trimmed
}
func (m *Manager) local(w http.ResponseWriter, r *http.Request) {
	if m.cfg.Mode != "local" {
		failure(w, 404, "not_found")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// Identify the process that owns the current capability before the
	// desktop window navigates to this origin. A probe never opens a session.
	if r.Method == http.MethodHead {
		w.Header().Set("X-OSL-Instance", digest(m.bootstrap))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	m.mu.Lock()
	valid := equal(r.URL.Query().Get("capability"), m.bootstrap)
	m.mu.Unlock()
	if !valid {
		failure(w, 401, "invalid_capability")
		return
	}
	if err := m.createSession(w); err != nil {
		failure(w, 500, "session_unavailable")
		return
	}
	http.Redirect(w, r, safeReturnTo(r.URL.Query().Get("return_to")), http.StatusSeeOther)
}
func (m *Manager) initOIDC(ctx context.Context) error {
	m.oidcMu.Lock()
	defer m.oidcMu.Unlock()
	if m.oauth != nil {
		return nil
	}
	if m.cfg.Mode != "hosted" || m.cfg.OwnerEmail == "" || m.cfg.GoogleClientID == "" || m.cfg.GoogleClientSecret == "" {
		return errors.New("Google owner authentication is not configured")
	}
	ctx = oidc.ClientContext(ctx, m.client)
	p, err := oidc.NewProvider(ctx, "https://accounts.google.com")
	if err != nil {
		return err
	}
	m.mu.Lock()
	origin := m.origin
	m.mu.Unlock()
	m.oauth = &oauth2.Config{ClientID: m.cfg.GoogleClientID, ClientSecret: m.cfg.GoogleClientSecret, Endpoint: p.Endpoint(), RedirectURL: origin + "/auth/callback", Scopes: []string{oidc.ScopeOpenID, "email"}}
	m.verifier = p.Verifier(&oidc.Config{ClientID: m.cfg.GoogleClientID})
	return nil
}
func (m *Manager) login(w http.ResponseWriter, r *http.Request) {
	if err := m.initOIDC(r.Context()); err != nil {
		failure(w, 503, "authentication_unavailable")
		return
	}
	state, nonce, verifier := randomToken(), randomToken(), oauth2.GenerateVerifier()
	m.mu.Lock()
	for k, v := range m.attempts {
		if time.Now().After(v.Expires) {
			delete(m.attempts, k)
		}
	}
	if len(m.attempts) >= 1000 {
		m.mu.Unlock()
		failure(w, 429, "too_many_login_attempts")
		return
	}
	m.attempts[state] = loginAttempt{Nonce: nonce, Verifier: verifier, ReturnTo: safeReturnTo(r.URL.Query().Get("return_to")), Expires: time.Now().Add(10 * time.Minute)}
	m.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "__Host-osl_login", Value: state, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	w.Header().Set("Cache-Control", "no-store")
	m.oidcMu.Lock()
	oauthConfig := m.oauth
	m.oidcMu.Unlock()
	http.Redirect(w, r, oauthConfig.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusSeeOther)
}
func (m *Manager) callback(w http.ResponseWriter, r *http.Request) {
	if m.cfg.Mode != "hosted" {
		failure(w, 404, "not_found")
		return
	}
	state := r.URL.Query().Get("state")
	c, err := r.Cookie("__Host-osl_login")
	if err != nil || !equal(state, c.Value) {
		failure(w, 400, "invalid_login_state")
		return
	}
	m.mu.Lock()
	attempt, ok := m.attempts[state]
	delete(m.attempts, state)
	m.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "__Host-osl_login", Value: "", Path: "/", Secure: true, HttpOnly: true, MaxAge: -1})
	m.oidcMu.Lock()
	oauthConfig, tokenVerifier := m.oauth, m.verifier
	m.oidcMu.Unlock()
	if !ok || time.Now().After(attempt.Expires) || oauthConfig == nil {
		failure(w, 400, "expired_login")
		return
	}
	ctx := context.WithValue(r.Context(), oauth2.HTTPClient, m.client)
	token, err := oauthConfig.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(attempt.Verifier))
	if err != nil {
		failure(w, 401, "login_failed")
		return
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		failure(w, 401, "missing_identity")
		return
	}
	verified, err := tokenVerifier.Verify(ctx, raw)
	if err != nil {
		failure(w, 401, "invalid_identity")
		return
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Nonce         string `json:"nonce"`
	}
	if verified.Claims(&claims) != nil || !equal(claims.Nonce, attempt.Nonce) || !claims.EmailVerified || !strings.EqualFold(claims.Email, m.cfg.OwnerEmail) {
		failure(w, 403, "owner_required")
		return
	}
	if m.createSession(w) != nil {
		failure(w, 500, "session_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, safeReturnTo(attempt.ReturnTo), http.StatusSeeOther)
}
func (m *Manager) loginKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if m.cfg.Mode != "hosted" {
		failure(w, 404, "not_found")
		return
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if ct != "application/json" {
		failure(w, 415, "unsupported_media_type")
		return
	}
	now := time.Now()
	m.mu.Lock()
	cutoff := now.Add(-time.Minute)
	recent := m.keyFailures[:0]
	for _, ts := range m.keyFailures {
		if ts.After(cutoff) {
			recent = append(recent, ts)
		}
	}
	m.keyFailures = recent
	if len(m.keyFailures) >= 10 {
		m.mu.Unlock()
		failure(w, 429, "too_many_login_attempts")
		return
	}
	check := m.ownerKeyCheck
	m.mu.Unlock()

	var req struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		failure(w, 400, "invalid_request")
		return
	}
	key := strings.TrimSpace(req.Key)
	valid := check != nil && key != "" && check(key)
	if !valid {
		m.mu.Lock()
		m.keyFailures = append(m.keyFailures, time.Now())
		m.mu.Unlock()
		failure(w, 401, "invalid_key")
		return
	}
	if err := m.createSession(w); err != nil {
		failure(w, 500, "session_unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}
func (m *Manager) logout(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(m.cookieName())
	if err == nil {
		m.mu.Lock()
		delete(m.sessions, digest(c.Value))
		err = m.persistLocked()
		m.mu.Unlock()
		if err != nil {
			failure(w, 500, "session_unavailable")
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: m.cookieName(), Value: "", Path: "/", HttpOnly: true, Secure: m.cfg.Mode == "hosted", MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}
