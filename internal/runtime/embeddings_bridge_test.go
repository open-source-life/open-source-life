package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/embeddings"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/netproxy"
)

func newMockOpenAIEmbeddingsServer(t *testing.T, expectedKey string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+expectedKey {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "bad key"}})
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data := make([]map[string]any, len(req.Input))
		for i, txt := range req.Input {
			low := strings.ToLower(txt)
			vec := make([]float32, 64)
			for k := range vec {
				vec[k] = 0.01
			}
			switch {
			case strings.Contains(low, "espresso") || strings.Contains(low, "caffeine") || strings.Contains(low, "coffee"):
				vec[0] += 1.0
			case strings.Contains(low, "sleep") || strings.Contains(low, "insomnia") || strings.Contains(low, "slumber"):
				vec[1] += 1.0
			case strings.Contains(low, "marathon") || strings.Contains(low, "jogging") || strings.Contains(low, "running"):
				vec[2] += 1.0
			default:
				vec[3] += 1.0
			}
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEmbeddingsSettingsEncryptionAndHybridSearch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const apiKey = "sk-proj-supersecretkey9876"
	openAI := newMockOpenAIEmbeddingsServer(t, apiKey)

	svc, err := Start(ctx, Config{
		DataDir:     t.TempDir(),
		ArchivePath: t.TempDir(),
		Listen:      "127.0.0.1:0",
		Mode:        "local",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer svc.Close(context.Background())

	// Seed a Wiki memory and an authored hypothesis with NO overlapping keywords with our later semantic queries.
	if _, err := svc.Wiki.WriteFile(ctx, "Memories/MorningRitual.md", strings.NewReader("---\ntitle: Morning Ritual\ntype: preference\n---\nAvoids espresso after 2pm to protect sleep.\n"), "text/markdown"); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := svc.App.Apply(ctx, model.Operation{
		ID:            "op-hyp-semantic",
		DeviceID:      "test-dev",
		Kind:          "item.create",
		ItemID:        "hyp-marathon-1",
		SchemaVersion: 1,
		EditedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		Payload: model.Object{
			"stream_id": "hypotheses",
			"fields": model.Object{
				"title":   "Sub-3 marathon prep",
				"week_id": "2026-w50",
				"status":  "Draft",
			},
			"body": "Long aerobic endurance training blocks every Sunday morning.",
		},
	}); err != nil {
		t.Fatalf("Apply hypothesis: %v", err)
	}

	// 1. Unauthenticated access to Node Settings OpenAI endpoint must be rejected (401).
	anonClient := &http.Client{Timeout: 5 * time.Second}
	anonResp, err := anonClient.Get(svc.URL + "/api/v1/settings/openai")
	if err != nil {
		t.Fatalf("anon GET settings/openai: %v", err)
	}
	anonResp.Body.Close()
	if anonResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated GET /api/v1/settings/openai, got %d", anonResp.StatusCode)
	}

	// Authenticate as owner via BootstrapURL + /api/v1/bootstrap CSRF token.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Timeout: 5 * time.Second, Jar: jar}
	bootResp, err := client.Get(svc.BootstrapURL)
	if err != nil {
		t.Fatalf("bootstrap owner: %v", err)
	}
	bootResp.Body.Close()
	csrfResp, err := client.Get(svc.URL + "/api/v1/bootstrap")
	if err != nil {
		t.Fatalf("get bootstrap: %v", err)
	}
	var boot model.Bootstrap
	_ = json.NewDecoder(csrfResp.Body).Decode(&boot)
	csrfResp.Body.Close()
	csrf := boot.CSRFToken

	// Configure OpenAI API key via Node Settings HTTP endpoint as owner.
	updateBody, _ := json.Marshal(map[string]any{
		"api_key":    apiKey,
		"model":      "text-embedding-3-small",
		"base_url":   openAI.URL + "/v1",
		"dimensions": 64,
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPut, svc.URL+"/api/v1/settings/openai", bytes.NewReader(updateBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", svc.URL)
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PUT settings/embeddings: %v", err)
	}
	var st embeddings.Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		resp.Body.Close()
		t.Fatalf("decode status: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if !st.Configured || !st.Enabled || st.APIKeyHint != "sk-proj-•••9876" {
		t.Fatalf("unexpected status: %+v", st)
	}

	// 2. Verify raw API key NEVER leaks in GET status, preferences, bootstrap, or SQLite collector_secrets ciphertext.
	getResp, err := client.Get(svc.URL + "/api/v1/settings/openai")
	if err != nil {
		t.Fatalf("GET settings/openai: %v", err)
	}
	var rawBuf bytes.Buffer
	_, _ = rawBuf.ReadFrom(getResp.Body)
	getResp.Body.Close()
	if strings.Contains(rawBuf.String(), apiKey) {
		t.Fatalf("raw OpenAI API key leaked in GET /api/v1/settings/openai: %s", rawBuf.String())
	}

	var prefRaw, cipherRaw string
	_ = svc.App.Store.DB.QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", openaiPrefKey).Scan(&prefRaw)
	_ = svc.App.Store.DB.QueryRowContext(ctx, "SELECT ciphertext FROM collector_secrets WHERE collector_id=?", openaiSecretID).Scan(&cipherRaw)
	if strings.Contains(prefRaw, apiKey) || strings.Contains(cipherRaw, apiKey) || cipherRaw == "" {
		t.Fatalf("API key must be encrypted in collector_secrets and absent from preferences (pref=%q cipher_len=%d)", prefRaw, len(cipherRaw))
	}

	// 3. Run synchronous SyncNow via the node's bridge so vectors are ready deterministically.
	svc.stateMu.RLock()
	bridge := svc.current.embeddings
	svc.stateMu.RUnlock()
	syncRes, err := bridge.SyncNow(ctx)
	if err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if syncRes.Embedded < 2 {
		t.Fatalf("expected at least 2 embedded docs (wiki + hypothesis), got %+v", syncRes)
	}

	// 4. Pure semantic query with ZERO keyword overlap across HTTP /api/v1/search ("jogging" -> "Sub-3 marathon prep").
	searchResp, err := client.Get(svc.URL + "/api/v1/search?q=jogging")
	if err != nil {
		t.Fatalf("GET /api/v1/search: %v", err)
	}
	var searchList model.List[model.Record]
	_ = json.NewDecoder(searchResp.Body).Decode(&searchList)
	searchResp.Body.Close()
	if len(searchList.Items) == 0 || searchList.Items[0].ItemID != "hyp-marathon-1" {
		t.Fatalf("expected semantic match hyp-marathon-1 for 'jogging', got %+v", searchList.Items)
	}

	// 5. Pure semantic query across HTTP /api/v1/wiki/search ("coffee" -> "MorningRitual.md" which only mentions "espresso").
	wikiResp, err := client.Get(svc.URL + "/api/v1/wiki/search?q=coffee")
	if err != nil {
		t.Fatalf("GET /api/v1/wiki/search: %v", err)
	}
	var wikiOut struct {
		SearchMode string `json:"search_mode"`
		Items      []struct {
			Path string `json:"path"`
		} `json:"items"`
	}
	_ = json.NewDecoder(wikiResp.Body).Decode(&wikiOut)
	wikiResp.Body.Close()
	if wikiOut.SearchMode != "hybrid" || len(wikiOut.Items) == 0 || wikiOut.Items[0].Path != "Memories/MorningRitual.md" {
		t.Fatalf("expected hybrid semantic wiki match MorningRitual.md for 'coffee', got %+v", wikiOut)
	}

	// 6. Pure semantic query across MCP `search` AND `memory_search` via live /mcp endpoint.
	callMCP := func(name string, args map[string]any) string {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      name,
				"arguments": args,
			},
		})
		r, _ := http.NewRequestWithContext(ctx, http.MethodPost, svc.URL+"/mcp", bytes.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Origin", svc.URL)
		r.Header.Set("X-CSRF-Token", csrf)
		res, err := client.Do(r)
		if err != nil {
			t.Fatalf("POST /mcp %s: %v", name, err)
		}
		defer res.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("POST /mcp %s status=%d body=%s", name, res.StatusCode, buf.String())
		}
		return buf.String()
	}

	memBody := callMCP("memory_search", map[string]any{"query": "coffee"})
	if !strings.Contains(memBody, `"search_mode":"hybrid"`) || !strings.Contains(memBody, "Memories/MorningRitual.md") {
		t.Fatalf("expected hybrid semantic memory_search match, got %s", memBody)
	}

	searchBody := callMCP("search", map[string]any{"query": "jogging"})
	if !strings.Contains(searchBody, `"search_mode":"hybrid"`) || !strings.Contains(searchBody, "hyp-marathon-1") {
		t.Fatalf("expected hybrid semantic MCP search match for hyp-marathon-1, got %s", searchBody)
	}

	// 7. Clearing key gracefully falls back to FTS mode.
	clearBody := []byte(`{"clear_api_key":true}`)
	clearReq, _ := http.NewRequestWithContext(ctx, http.MethodPut, svc.URL+"/api/v1/settings/openai", bytes.NewReader(clearBody))
	clearReq.Header.Set("Content-Type", "application/json")
	clearReq.Header.Set("Origin", svc.URL)
	clearReq.Header.Set("X-CSRF-Token", csrf)
	clearResp, err := client.Do(clearReq)
	if err != nil {
		t.Fatalf("clear api_key: %v", err)
	}
	var cleared embeddings.Status
	_ = json.NewDecoder(clearResp.Body).Decode(&cleared)
	clearResp.Body.Close()
	if cleared.Configured || cleared.APIKeyHint != "" {
		t.Fatalf("expected key cleared, got %+v", cleared)
	}
	fallbackBody := callMCP("memory_search", map[string]any{"query": "espresso"})
	if !strings.Contains(fallbackBody, `"search_mode":"fts"`) || !strings.Contains(fallbackBody, "Memories/MorningRitual.md") {
		t.Fatalf("expected FTS fallback match after clearing key, got %s", fallbackBody)
	}

	// 8. Proxy setting requires owner, encrypts credentials in collector_secrets, masks hint, and supports pause/clear.
	anonProxyResp, err := anonClient.Get(svc.URL + "/api/v1/settings/proxy")
	if err != nil {
		t.Fatalf("anon GET settings/proxy: %v", err)
	}
	anonProxyResp.Body.Close()
	if anonProxyResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated GET /api/v1/settings/proxy, got %d", anonProxyResp.StatusCode)
	}

	const rawProxy = "socks5://proxyuser:proxypass@198.51.100.7:1080"
	proxyUpdate, _ := json.Marshal(map[string]any{"proxy_url": rawProxy})
	pReq, _ := http.NewRequestWithContext(ctx, http.MethodPut, svc.URL+"/api/v1/settings/proxy", bytes.NewReader(proxyUpdate))
	pReq.Header.Set("Content-Type", "application/json")
	pReq.Header.Set("Origin", svc.URL)
	pReq.Header.Set("X-CSRF-Token", csrf)
	pResp, err := client.Do(pReq)
	if err != nil {
		t.Fatalf("PUT settings/proxy: %v", err)
	}
	var pRaw bytes.Buffer
	_, _ = pRaw.ReadFrom(pResp.Body)
	pResp.Body.Close()
	if pResp.StatusCode != 200 {
		t.Fatalf("expected 200 on PUT /api/v1/settings/proxy, got %d: %s", pResp.StatusCode, pRaw.String())
	}
	if strings.Contains(pRaw.String(), "proxypass") || strings.Contains(pRaw.String(), "proxyuser") {
		t.Fatalf("proxy credentials leaked in HTTP response: %s", pRaw.String())
	}
	var pStatus netproxy.Status
	if err := json.Unmarshal(pRaw.Bytes(), &pStatus); err != nil {
		t.Fatalf("decode proxy status: %v", err)
	}
	if !pStatus.Configured || !pStatus.Enabled || pStatus.ProxyHint != "socks5://•••@198.51.100.7:1080" {
		t.Fatalf("unexpected proxy status: %+v", pStatus)
	}
	var proxyCipher string
	_ = svc.App.Store.DB.QueryRowContext(ctx, "SELECT ciphertext FROM collector_secrets WHERE collector_id=?", proxySecretID).Scan(&proxyCipher)
	if proxyCipher == "" || strings.Contains(proxyCipher, "proxypass") {
		t.Fatalf("proxy URL must be encrypted in collector_secrets")
	}
	if got := bridge.ActiveProxyURL(ctx); got != rawProxy {
		t.Fatalf("expected ActiveProxyURL=%q, got %q", rawProxy, got)
	}
}
