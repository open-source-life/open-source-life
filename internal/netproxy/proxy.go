// Package netproxy provides a zero-dependency OpenAI API outbound HTTP/HTTPS/SOCKS5h
// proxy transport with automatic pre-auth SOCKS5 greeting retry
// (matching ege.pw / np2-mini-app production proxy resilience).
// Non-OpenAI requests always bypass the proxy and connect directly.
package netproxy

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	socks5GreetingAttempts   = 16
	socks5FastGreetingWindow = 750 * time.Millisecond
	socks5LastGreetingWindow = 2000 * time.Millisecond
	defaultDialTimeout       = 15 * time.Second
)

// Status is the owner-visible proxy configuration status (never contains raw credentials).
type Status struct {
	Enabled    bool   `json:"enabled"`
	Configured bool   `json:"configured"`
	ProxyHint  string `json:"proxy_hint,omitempty"`
}

// UpdateRequest updates the OpenAI API proxy setting.
type UpdateRequest struct {
	Enabled    *bool   `json:"enabled,omitempty"`
	ProxyURL   *string `json:"proxy_url,omitempty"`
	ClearProxy bool    `json:"clear_proxy,omitempty"`
}

// Normalize validates and normalizes a proxy URL (http, https, socks5, socks5h).
func Normalize(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", errors.New("invalid proxy URL")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", errors.New("proxy URL must use http://, https://, socks5://, or socks5h://")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return "", errors.New("proxy URL must include a hostname")
	}
	u.Scheme = scheme
	return u.String(), nil
}

// MaskURL returns a display-safe version of a proxy URL with any credentials hidden.
func MaskURL(raw string) string {
	norm, err := Normalize(raw)
	if err != nil || norm == "" {
		return ""
	}
	u, err := url.Parse(norm)
	if err != nil {
		return ""
	}
	hostPort := u.Host
	if u.User != nil {
		return u.Scheme + "://•••@" + hostPort
	}
	return u.Scheme + "://" + hostPort
}

// IsOpenAIHost reports whether hostname belongs to the OpenAI API
// (api.openai.com or a subdomain such as us.api.openai.com / eu.api.openai.com).
func IsOpenAIHost(hostname string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.Trim(strings.TrimSpace(hostname), "[]"), "."))
	if h == "" {
		return false
	}
	return h == "api.openai.com" || strings.HasSuffix(h, ".api.openai.com")
}

// IsOpenAIRequest reports whether req targets an OpenAI API host.
func IsOpenAIRequest(req *http.Request) bool {
	if req == nil || req.URL == nil {
		return false
	}
	return IsOpenAIHost(req.URL.Hostname())
}

// IsLoopbackHost reports whether hostname refers to a local loopback interface.
func IsLoopbackHost(hostname string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(hostname), "[]"))
	if h == "" {
		return false
	}
	return h == "localhost" ||
		strings.HasSuffix(h, ".localhost") ||
		h == "127.0.0.1" ||
		strings.HasPrefix(h, "127.") ||
		h == "::1" ||
		h == "0.0.0.0"
}

// Transport is an http.RoundTripper that dynamically routes OpenAI API requests
// (api.openai.com and *.api.openai.com) through the configured proxy URL while
// sending all other requests directly without using the proxy.
type Transport struct {
	GetProxyURL func(ctx context.Context) string
	// ShouldProxy selects which requests may use the configured proxy.
	// When nil, it defaults to IsOpenAIRequest.
	ShouldProxy func(req *http.Request) bool

	// Test hooks for faster unit tests; zero values use production defaults.
	greetingFastTimeout time.Duration
	greetingLastTimeout time.Duration

	mu        sync.Mutex
	cachedURL string
	cachedTr  *http.Transport
	directTr  *http.Transport
}

// NewClient returns an *http.Client backed by a dynamic proxy-aware Transport
// that uses the configured proxy only for OpenAI API requests.
func NewClient(getProxyURL func(ctx context.Context) string, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &Transport{
			GetProxyURL: getProxyURL,
			ShouldProxy: IsOpenAIRequest,
		},
	}
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	shouldProxy := t.ShouldProxy
	if shouldProxy == nil {
		shouldProxy = IsOpenAIRequest
	}
	if req == nil || req.URL == nil || !shouldProxy(req) || IsLoopbackHost(req.URL.Hostname()) {
		return t.getDirectTransport().RoundTrip(req)
	}
	proxyURL := ""
	if t.GetProxyURL != nil {
		proxyURL = strings.TrimSpace(t.GetProxyURL(req.Context()))
	}
	if proxyURL == "" {
		return t.getDirectTransport().RoundTrip(req)
	}
	tr, err := t.getProxyTransport(proxyURL)
	if err != nil {
		return nil, err
	}
	return tr.RoundTrip(req)
}

func (t *Transport) getDirectTransport() *http.Transport {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.directTr == nil {
		t.directTr = &http.Transport{
			DialContext:           (&net.Dialer{Timeout: defaultDialTimeout, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          32,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}
	return t.directTr
}

func (t *Transport) getProxyTransport(rawURL string) (*http.Transport, error) {
	norm, err := Normalize(rawURL)
	if err != nil {
		return nil, err
	}
	if norm == "" {
		return t.getDirectTransport(), nil
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cachedTr != nil && t.cachedURL == norm {
		return t.cachedTr, nil
	}

	parsed, err := url.Parse(norm)
	if err != nil {
		return nil, err
	}

	var next *http.Transport
	if parsed.Scheme == "socks5" || parsed.Scheme == "socks5h" {
		fastTimeout := t.greetingFastTimeout
		if fastTimeout <= 0 {
			fastTimeout = socks5FastGreetingWindow
		}
		lastTimeout := t.greetingLastTimeout
		if lastTimeout <= 0 {
			lastTimeout = socks5LastGreetingWindow
		}
		next = &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if network != "tcp" && network != "tcp4" && network != "tcp6" {
					return nil, fmt.Errorf("socks5 proxy does not support network %q", network)
				}
				return dialSOCKS5WithRetry(ctx, parsed, addr, fastTimeout, lastTimeout)
			},
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          16,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	} else {
		// HTTP/HTTPS proxy with resilient pre-tunnel dial retry on transient TCP resets.
		baseDialer := &net.Dialer{Timeout: defaultDialTimeout, KeepAlive: 30 * time.Second}
		next = &http.Transport{
			Proxy: http.ProxyURL(parsed),
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialTCPWithRetry(ctx, baseDialer, network, addr)
			},
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          16,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}

	if t.cachedTr != nil {
		t.cachedTr.CloseIdleConnections()
	}
	t.cachedURL = norm
	t.cachedTr = next
	return next, nil
}

func dialTCPWithRetry(ctx context.Context, d *net.Dialer, network, addr string) (net.Conn, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		conn, err := d.DialContext(ctx, network, addr)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if !isRetryableNetErr(err) || attempt == 3 {
			return nil, err
		}
		timer := time.NewTimer(time.Duration(150*(attempt+1)) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

type socksGreetingRetryErr struct{ err error }

func (e *socksGreetingRetryErr) Error() string { return e.err.Error() }
func (e *socksGreetingRetryErr) Unwrap() error { return e.err }

// dialSOCKS5WithRetry opens a SOCKS5h tunnel (remote DNS at proxy) with up to 16
// rapid pre-auth greeting retries for proxies that stall or return SOCKS4 0x00 0x5b.
// Stops immediately on context cancellation or rejected credentials.
func dialSOCKS5WithRetry(ctx context.Context, parsedProxy *url.URL, targetAddr string, fastTimeout, lastTimeout time.Duration) (net.Conn, error) {
	var lastErr error
	for attempt := 1; attempt <= socks5GreetingAttempts; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		greetingTimeout := fastTimeout
		if attempt == socks5GreetingAttempts {
			greetingTimeout = lastTimeout
		}
		conn, err := connectSOCKS5(ctx, parsedProxy, targetAddr, greetingTimeout)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		var retryErr *socksGreetingRetryErr
		if ctx.Err() != nil || attempt == socks5GreetingAttempts || !errors.As(err, &retryErr) {
			return nil, err
		}
	}
	return nil, lastErr
}

func connectSOCKS5(ctx context.Context, parsedProxy *url.URL, targetAddr string, greetingTimeout time.Duration) (net.Conn, error) {
	proxyHost := parsedProxy.Hostname()
	proxyPort := parsedProxy.Port()
	if proxyPort == "" {
		proxyPort = "1080"
	}
	proxyAddr := net.JoinHostPort(proxyHost, proxyPort)

	targetHost, targetPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid target address %q: %w", targetAddr, err)
	}
	targetPort, err := strconv.Atoi(targetPortStr)
	if err != nil || targetPort < 1 || targetPort > 65535 {
		return nil, fmt.Errorf("invalid target port %q", targetPortStr)
	}

	var username, password string
	hasAuth := false
	if parsedProxy.User != nil {
		username = parsedProxy.User.Username()
		password, _ = parsedProxy.User.Password()
		hasAuth = username != "" || password != ""
	}

	// Phase 1: Dial + SOCKS5 greeting under tight greeting deadline (retryable before auth).
	greetCtx, cancelGreet := context.WithTimeout(ctx, greetingTimeout)
	defer cancelGreet()

	conn, err := (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(greetCtx, "tcp", proxyAddr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if greetCtx.Err() != nil || isRetryableNetErr(err) {
			return nil, &socksGreetingRetryErr{err: fmt.Errorf("socks5 dial failed: %w", err)}
		}
		return nil, fmt.Errorf("socks5 dial failed: %w", err)
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = conn.Close()
		}
	}()

	// Respect parent ctx cancellation while performing handshake I/O.
	stopWatch := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopWatch()

	_ = conn.SetDeadline(time.Now().Add(greetingTimeout))
	var hello []byte
	if hasAuth {
		hello = []byte{0x05, 0x02, 0x00, 0x02}
	} else {
		hello = []byte{0x05, 0x01, 0x00}
	}
	if _, err := conn.Write(hello); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if isRetryableNetErr(err) {
			return nil, &socksGreetingRetryErr{err: fmt.Errorf("socks5 greeting write failed: %w", err)}
		}
		return nil, err
	}

	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if isRetryableNetErr(err) {
			return nil, &socksGreetingRetryErr{err: fmt.Errorf("socks5 greeting failed: %w", err)}
		}
		return nil, err
	}
	if greeting[0] == 0x00 && greeting[1] == 0x5b {
		return nil, &socksGreetingRetryErr{err: errors.New("socks4 rejection during socks5 greeting")}
	}
	if greeting[0] != 0x05 {
		return nil, fmt.Errorf("invalid socks5 version: %d", greeting[0])
	}
	if greeting[1] == 0xff {
		return nil, errors.New("socks5 proxy rejected authentication methods")
	}

	// Phase 2: Authentication + CONNECT under standard handshake deadline (never retry bad auth).
	handshakeDeadline := time.Now().Add(defaultDialTimeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(handshakeDeadline) {
		handshakeDeadline = dl
	}
	_ = conn.SetDeadline(handshakeDeadline)

	switch greeting[1] {
	case 0x00:
		// No authentication required.
	case 0x02:
		if !hasAuth {
			return nil, errors.New("socks5 proxy requires username/password authentication")
		}
		if len(username) > 255 || len(password) > 255 {
			return nil, errors.New("socks5 credentials exceed 255 bytes")
		}
		authReq := make([]byte, 0, 3+len(username)+len(password))
		authReq = append(authReq, 0x01, byte(len(username)))
		authReq = append(authReq, username...)
		authReq = append(authReq, byte(len(password)))
		authReq = append(authReq, password...)
		if _, err := conn.Write(authReq); err != nil {
			return nil, fmt.Errorf("socks5 auth write failed: %w", err)
		}
		var authReply [2]byte
		if _, err := io.ReadFull(conn, authReply[:]); err != nil {
			return nil, fmt.Errorf("socks5 auth reply failed: %w", err)
		}
		if authReply[0] != 0x01 || authReply[1] != 0x00 {
			return nil, errors.New("socks5 proxy authentication failed")
		}
	default:
		return nil, fmt.Errorf("unsupported socks5 auth method: 0x%02x", greeting[1])
	}

	// Phase 3: CONNECT command with remote hostname resolution (ATYP 0x03 for domains).
	cleanTarget := strings.Trim(targetHost, "[]")
	req := make([]byte, 0, 7+len(cleanTarget))
	req = append(req, 0x05, 0x01, 0x00)
	if ip := net.ParseIP(cleanTarget); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(cleanTarget) > 255 {
			return nil, errors.New("target hostname exceeds socks5 limit")
		}
		req = append(req, 0x03, byte(len(cleanTarget)))
		req = append(req, cleanTarget...)
	}
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(targetPort))
	req = append(req, portBuf[:]...)

	if _, err := conn.Write(req); err != nil {
		return nil, fmt.Errorf("socks5 connect write failed: %w", err)
	}

	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return nil, fmt.Errorf("socks5 connect reply failed: %w", err)
	}
	if head[0] != 0x05 {
		return nil, fmt.Errorf("invalid socks5 reply version: %d", head[0])
	}
	if head[1] != 0x00 {
		return nil, fmt.Errorf("socks5 connect failed (code 0x%02x)", head[1])
	}
	switch head[3] {
	case 0x01:
		var discard [6]byte
		if _, err := io.ReadFull(conn, discard[:]); err != nil {
			return nil, err
		}
	case 0x03:
		var n [1]byte
		if _, err := io.ReadFull(conn, n[:]); err != nil {
			return nil, err
		}
		discard := make([]byte, int(n[0])+2)
		if _, err := io.ReadFull(conn, discard); err != nil {
			return nil, err
		}
	case 0x04:
		var discard [18]byte
		if _, err := io.ReadFull(conn, discard[:]); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown socks5 address type: 0x%02x", head[3])
	}

	// Clear handshake deadline before handing the live tunneled socket to http.Transport.
	_ = conn.SetDeadline(time.Time{})
	cleanup = false
	return conn, nil
}

func isRetryableNetErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ETIMEDOUT) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return false
}
