package netproxy

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeAndMaskURL(t *testing.T) {
	got, err := Normalize("  socks5://alice:s3cr3t@proxy.example.com:1080  ")
	if err != nil || got != "socks5://alice:s3cr3t@proxy.example.com:1080" {
		t.Fatalf("Normalize failed: got=%q err=%v", got, err)
	}
	if masked := MaskURL(got); masked != "socks5://•••@proxy.example.com:1080" {
		t.Fatalf("unexpected MaskURL: %q", masked)
	}
	if strings.Contains(MaskURL(got), "s3cr3t") || strings.Contains(MaskURL(got), "alice") {
		t.Fatalf("MaskURL leaked credentials: %q", MaskURL(got))
	}
	if masked := MaskURL("http://proxy.example.com:8080"); masked != "http://proxy.example.com:8080" {
		t.Fatalf("unexpected no-auth MaskURL: %q", masked)
	}
	for _, bad := range []string{"ftp://proxy:21", "not a url", "socks5://", "http:///path"} {
		if _, err := Normalize(bad); err == nil {
			t.Fatalf("expected error for invalid proxy URL %q", bad)
		}
	}
}

func TestSOCKS5GreetingRetryAndRemoteDNS(t *testing.T) {
	// Target HTTP server that we'll reach through our fake SOCKS5 proxy using a synthetic domain
	// to prove remote DNS (ATYP 0x03) is sent to the proxy instead of resolving locally.
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok-via-socks5"))
	}))
	defer target.Close()
	targetAddr := target.Listener.Addr().String()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var attempts atomic.Int32
	var seenDomain atomic.Value

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				n := attempts.Add(1)
				var hello [4]byte
				if _, err := io.ReadFull(conn, hello[:3]); err != nil {
					return
				}
				if hello[1] == 2 {
					_, _ = io.ReadFull(conn, hello[3:4])
				}
				switch n {
				case 1:
					// Simulate SOCKS4 rejection (0x00 0x5b) during greeting.
					_, _ = conn.Write([]byte{0x00, 0x5b})
					return
				case 2:
					// Simulate stalled greeting timeout.
					time.Sleep(300 * time.Millisecond)
					return
				case 3:
					// Simulate sudden reset/EOF.
					return
				}
				// Attempt 4 succeeds with username/password auth.
				_, _ = conn.Write([]byte{0x05, 0x02})
				var hdr [2]byte
				if _, err := io.ReadFull(conn, hdr[:]); err != nil {
					return
				}
				uBuf := make([]byte, hdr[1])
				if _, err := io.ReadFull(conn, uBuf); err != nil {
					return
				}
				var pLen [1]byte
				if _, err := io.ReadFull(conn, pLen[:]); err != nil {
					return
				}
				pBuf := make([]byte, pLen[0])
				if _, err := io.ReadFull(conn, pBuf); err != nil {
					return
				}
				if string(uBuf) != "user1" || string(pBuf) != "pass1" {
					_, _ = conn.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = conn.Write([]byte{0x01, 0x00})

				var reqHead [4]byte
				if _, err := io.ReadFull(conn, reqHead[:]); err != nil {
					return
				}
				if reqHead[3] != 0x03 {
					return // expect domain ATYP 0x03
				}
				var dLen [1]byte
				_, _ = io.ReadFull(conn, dLen[:])
				dom := make([]byte, dLen[0])
				_, _ = io.ReadFull(conn, dom)
				seenDomain.Store(string(dom))
				var port [2]byte
				_, _ = io.ReadFull(conn, port[:])

				up, err := net.Dial("tcp", targetAddr)
				if err != nil {
					return
				}
				defer up.Close()
				reply := []byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0}
				binary.BigEndian.PutUint16(reply[8:10], 80)
				_, _ = conn.Write(reply)
				go io.Copy(up, conn)
				_, _ = io.Copy(conn, up)
			}(c)
		}
	}()

	proxyURL := "socks5://user1:pass1@" + ln.Addr().String()
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &Transport{
			GetProxyURL:         func(context.Context) string { return proxyURL },
			greetingFastTimeout: 100 * time.Millisecond,
			greetingLastTimeout: 300 * time.Millisecond,
		},
	}

	resp, err := client.Get("http://api.openai.com/v1/embeddings")
	if err != nil {
		t.Fatalf("GET via retrying SOCKS5 failed: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok-via-socks5" {
		t.Fatalf("unexpected body: %q", string(body))
	}
	if attempts.Load() != 4 {
		t.Fatalf("expected 4 attempts (3 retries + 1 success), got %d", attempts.Load())
	}
	if got, _ := seenDomain.Load().(string); got != "api.openai.com" {
		t.Fatalf("expected remote DNS domain api.openai.com, got %q", got)
	}
}

func TestSOCKS5StopsImmediatelyOnBadAuth(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var attempts atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				attempts.Add(1)
				var hello [4]byte
				_, _ = io.ReadFull(conn, hello[:4])
				_, _ = conn.Write([]byte{0x05, 0x02})
				r := bufio.NewReader(conn)
				_, _ = r.ReadByte()
				uLen, _ := r.ReadByte()
				_, _ = r.Discard(int(uLen))
				pLen, _ := r.ReadByte()
				_, _ = r.Discard(int(pLen))
				_, _ = conn.Write([]byte{0x01, 0x01}) // auth rejected
			}(c)
		}
	}()

	proxyURL := "socks5://bad:creds@" + ln.Addr().String()
	client := NewClient(func(context.Context) string { return proxyURL }, 5*time.Second)
	_, err = client.Get("http://api.openai.com/v1/embeddings")
	if err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("expected authentication failed error, got %v", err)
	}
	if attempts.Load() != 1 {
		t.Fatalf("expected immediate stop after 1 attempt on bad auth, got %d", attempts.Load())
	}
}

func TestIsOpenAIHost(t *testing.T) {
	allowed := []string{
		"api.openai.com",
		"API.OPENAI.COM",
		"api.openai.com.",
		"us.api.openai.com",
		"eu.api.openai.com",
	}
	for _, h := range allowed {
		if !IsOpenAIHost(h) {
			t.Fatalf("expected %q to be recognized as OpenAI API host", h)
		}
	}

	denied := []string{
		"",
		"openai.com",
		"platform.openai.com",
		"evil-api.openai.com",
		"api.openai.com.evil.com",
		"api.openai.test",
		"openrouter.ai",
		"example.com",
		"localhost",
		"127.0.0.1",
		"::1",
	}
	for _, h := range denied {
		if IsOpenAIHost(h) {
			t.Fatalf("expected %q NOT to be recognized as OpenAI API host", h)
		}
	}
}

func TestProxyUsedOnlyForOpenAIRequests(t *testing.T) {
	// Start a proxy listener that counts any connection attempt.
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()

	var proxyConns atomic.Int32
	go func() {
		for {
			c, err := proxyLn.Accept()
			if err != nil {
				return
			}
			proxyConns.Add(1)
			_ = c.Close()
		}
	}()

	// Local direct server that returns OK when reached directly.
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("direct-ok"))
	}))
	defer directSrv.Close()
	directAddr := directSrv.Listener.Addr().String()

	var proxyLookups atomic.Int32
	tr := &Transport{
		GetProxyURL: func(context.Context) string {
			proxyLookups.Add(1)
			return "http://" + proxyLn.Addr().String()
		},
	}
	// Route direct transport dials to our local httptest server so non-OpenAI domains
	// (like example.com / openrouter.ai) resolve cleanly without external network access.
	tr.directTr = &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, directAddr)
		},
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: tr}

	for _, nonOpenAI := range []string{
		directSrv.URL,
		"http://example.com/v1/embeddings",
		"http://openrouter.ai/api/v1/embeddings",
		"http://evil-api.openai.com/v1/embeddings",
		"http://api.openai.com.evil.com/v1/embeddings",
		"http://platform.openai.com/docs",
	} {
		resp, err := client.Get(nonOpenAI)
		if err != nil {
			t.Fatalf("expected non-OpenAI request %s to connect directly, got %v", nonOpenAI, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != "direct-ok" {
			t.Fatalf("unexpected direct response for %s: %q", nonOpenAI, string(body))
		}
	}
	if proxyLookups.Load() != 0 {
		t.Fatalf("expected 0 proxy lookups for non-OpenAI requests, got %d", proxyLookups.Load())
	}
	if proxyConns.Load() != 0 {
		t.Fatalf("expected 0 proxy connections for non-OpenAI requests, got %d", proxyConns.Load())
	}

	// OpenAI API hosts MUST attempt to use the configured proxy.
	for _, openAIURL := range []string{
		"http://api.openai.com/v1/embeddings",
		"http://eu.api.openai.com/v1/embeddings",
	} {
		before := proxyConns.Load()
		_, _ = client.Get(openAIURL)
		if proxyConns.Load() <= before {
			t.Fatalf("expected OpenAI request %s to route through proxy", openAIURL)
		}
	}
}
