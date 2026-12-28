//go:build linux

package runtime

import (
	"context"
	"net"
	"os"
	"strings"
	"time"
)

// On Android, /etc/resolv.conf does not exist, so Go's pure-Go resolver
// would otherwise dial 127.0.0.1:53 and fail all external mesh peer lookups.
// When /etc/resolv.conf is absent (or OSL_DNS / OSL_DNS_FILE is configured),
// install a lightweight resolver dialer that reads live DNS servers refreshed
// by the host app and falls back to public resolvers.
func init() {
	_, resolvErr := os.Stat("/etc/resolv.conf")
	if resolvErr == nil && strings.TrimSpace(os.Getenv("OSL_DNS")) == "" && strings.TrimSpace(os.Getenv("OSL_DNS_FILE")) == "" {
		return
	}
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			servers := configuredDNSServers()
			var lastErr error
			for _, addr := range servers {
				conn, err := dialer.DialContext(ctx, network, addr)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}

func configuredDNSServers() []string {
	var raw []string
	if path := strings.TrimSpace(os.Getenv("OSL_DNS_FILE")); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			raw = append(raw, strings.FieldsFunc(string(b), func(r rune) bool {
				return r == ',' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
			})...)
		}
	}
	if env := strings.TrimSpace(os.Getenv("OSL_DNS")); env != "" {
		raw = append(raw, strings.Split(env, ",")...)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw)+2)
	add := func(host string) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		if _, _, err := net.SplitHostPort(host); err != nil {
			host = net.JoinHostPort(host, "53")
		}
		if !seen[host] {
			seen[host] = true
			out = append(out, host)
		}
	}
	for _, s := range raw {
		add(s)
	}
	add("1.1.1.1:53")
	add("8.8.8.8:53")
	return out
}
