package runtime

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"golang.org/x/crypto/acme/autocert"
)

// NormalizeDomain cleans and validates a custom domain name (e.g. "life.example.com")
// used for hosted server deployments and automatic Let's Encrypt HTTPS.
func NormalizeDomain(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("domain is empty")
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return "", fmt.Errorf("invalid domain %q", raw)
		}
		if u.Port() != "" {
			return "", fmt.Errorf("domain %q must not include a port", raw)
		}
		s = u.Hostname()
	}
	s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), "/")
	if s == "" || strings.ContainsAny(s, "/:?#@ \t\r\n") {
		return "", fmt.Errorf("invalid domain %q", raw)
	}
	if net.ParseIP(s) != nil || s == "localhost" || !strings.Contains(s, ".") {
		return "", fmt.Errorf("domain %q must be a public DNS name (for example life.example.com)", raw)
	}
	if strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") {
		return "", fmt.Errorf("invalid domain %q", raw)
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", fmt.Errorf("invalid domain %q", raw)
		}
		for _, r := range label {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
				return "", fmt.Errorf("invalid domain %q", raw)
			}
		}
	}
	return s, nil
}

func httpsRedirectHandler(domain string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !strings.EqualFold(host, domain) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusMisdirectedRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "unrecognized_host", "message": "unrecognized host"}})
			return
		}
		target := "https://" + domain + r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
	})
}

func newAutoTLS(domain, cacheDir, email string) (*autocert.Manager, *tls.Config, http.Handler, error) {
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return nil, nil, nil, fmt.Errorf("create TLS cert cache: %w", err)
	}
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		HostPolicy: autocert.HostWhitelist(domain),
		Cache:      autocert.DirCache(cacheDir),
		Email:      strings.TrimSpace(email),
	}
	tlsCfg := m.TLSConfig()
	tlsCfg.MinVersion = tls.VersionTLS12
	return m, tlsCfg, m.HTTPHandler(httpsRedirectHandler(domain)), nil
}
