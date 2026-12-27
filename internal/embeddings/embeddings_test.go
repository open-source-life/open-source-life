package embeddings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/open-source-life/open-source-life/internal/storage"
)

// fakeVector maps conceptual topics to orthogonal 4-dim basis vectors so tests
// can verify pure semantic similarity with zero keyword overlap.
func fakeVector(text string) []float32 {
	low := strings.ToLower(text)
	v := []float32{0.05, 0.05, 0.05, 0.05}
	switch {
	case strings.Contains(low, "caffeine") || strings.Contains(low, "espresso") || strings.Contains(low, "coffee"):
		v[0] += 1.0
	case strings.Contains(low, "sleep") || strings.Contains(low, "insomnia") || strings.Contains(low, "rest"):
		v[1] += 1.0
	case strings.Contains(low, "running") || strings.Contains(low, "marathon") || strings.Contains(low, "cardio"):
		v[2] += 1.0
	default:
		v[3] += 1.0
	}
	return v
}

func newFakeOpenAI(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test-secret-1234" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "invalid api key"}})
			return
		}
		if calls != nil {
			calls.Add(1)
		}
		var req struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data := make([]map[string]any, len(req.Input))
		for i, txt := range req.Input {
			data[i] = map[string]any{
				"index":     i,
				"embedding": fakeVector(txt),
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSyncSearchCacheAndPrune(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var calls atomic.Int32
	srv := newFakeOpenAI(t, &calls)

	eng := New(Options{
		DB:        st.DB,
		GetAPIKey: func(context.Context) (string, error) { return "sk-test-secret-1234", nil },
		GetConfig: func(context.Context) Config {
			return Config{
				Enabled:    true,
				Model:      "text-embedding-3-small",
				BaseURL:    srv.URL + "/v1",
				Dimensions: 4,
			}
		},
		HTTPClient: srv.Client(),
	})

	docs := []Document{
		{Kind: "wiki", DocID: "Memories/Espresso.md", Text: "Morning espresso habit and daily caffeine timing"},
		{Kind: "wiki", DocID: "Memories/Sleep.md", Text: "Deep rest and nighttime insomnia recovery protocol"},
		{Kind: "item", DocID: "hyp-1", StreamID: "hypotheses", Text: "Running marathon cardio training block"},
	}

	res, err := eng.SyncDocuments(ctx, docs, []string{"wiki", "item"})
	if err != nil {
		t.Fatalf("SyncDocuments: %v", err)
	}
	if res.Embedded != 3 || res.Skipped != 0 || res.Deleted != 0 {
		t.Fatalf("unexpected sync result: %+v", res)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 batched OpenAI call, got %d", calls.Load())
	}

	// Second sync with identical docs must skip everything with 0 API calls.
	res2, err := eng.SyncDocuments(ctx, docs, []string{"wiki", "item"})
	if err != nil {
		t.Fatalf("second SyncDocuments: %v", err)
	}
	if res2.Embedded != 0 || res2.Skipped != 3 {
		t.Fatalf("expected all 3 skipped, got %+v", res2)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected no additional API calls on unchanged docs, got %d", calls.Load())
	}

	// Semantic query with zero keyword overlap ("coffee" -> matches "Espresso/caffeine").
	hits, err := eng.Search(ctx, "coffee", "wiki", nil, 5)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 || hits[0].DocID != "Memories/Espresso.md" {
		t.Fatalf("expected Espresso.md top hit, got %+v", hits)
	}
	if hits[0].Score < 0.9 {
		t.Fatalf("expected high cosine score, got %f", hits[0].Score)
	}

	// Repeated identical query should hit in-memory query cache.
	prevCalls := calls.Load()
	hits2, err := eng.Search(ctx, "coffee", "wiki", nil, 5)
	if err != nil || len(hits2) == 0 || hits2[0].DocID != "Memories/Espresso.md" {
		t.Fatalf("cached Search failed: hits=%+v err=%v", hits2, err)
	}
	if calls.Load() != prevCalls {
		t.Fatalf("expected query cache hit, calls went from %d to %d", prevCalls, calls.Load())
	}

	// Stream filter on items.
	itemHits, err := eng.Search(ctx, "cardio", "item", []string{"hypotheses"}, 5)
	if err != nil || len(itemHits) != 1 || itemHits[0].DocID != "hyp-1" {
		t.Fatalf("expected hyp-1 match, got %+v err=%v", itemHits, err)
	}
	emptyHits, err := eng.Search(ctx, "cardio", "item", []string{"notes"}, 5)
	if err != nil || len(emptyHits) != 0 {
		t.Fatalf("expected 0 matches for wrong stream, got %+v err=%v", emptyHits, err)
	}

	// Status counts & masked API key.
	status := eng.Status(ctx)
	if !status.Configured || !status.Enabled || status.APIKeyHint != "sk-•••1234" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.IndexedTotal != 3 || status.WikiCount != 2 || status.ItemsCount != 1 {
		t.Fatalf("unexpected status counts: %+v", status)
	}

	// Prune deleted wiki doc.
	res3, err := eng.SyncDocuments(ctx, docs[:1], []string{"wiki"})
	if err != nil {
		t.Fatalf("prune sync: %v", err)
	}
	if res3.Deleted != 1 {
		t.Fatalf("expected 1 deleted wiki embedding, got %+v", res3)
	}
}

func TestFuseRRF(t *testing.T) {
	fts := []string{"docA", "docB", "docC"}
	vec := []string{"docC", "docD", "docA"}
	got := FuseRRF(fts, vec, 60)
	if len(got) != 4 {
		t.Fatalf("expected 4 unique docs, got %v", got)
	}
	// docA (rank 1 + rank 3) and docC (rank 3 + rank 1) tie for top two, docA first by appearance.
	if got[0] != "docA" || got[1] != "docC" {
		t.Fatalf("expected docA, docC at top, got %v", got)
	}
}

func TestMaskAPIKey(t *testing.T) {
	if got := MaskAPIKey(""); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
	if got := MaskAPIKey("sk-proj-abcdef123456"); got != "sk-proj-•••3456" {
		t.Fatalf("unexpected mask: %q", got)
	}
	if got := MaskAPIKey("short"); got != "••••" {
		t.Fatalf("unexpected short mask: %q", got)
	}
}

func TestLongMarkdownChunkingInt8AndDedupe(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := newFakeOpenAI(t, nil)
	eng := New(Options{
		DB:        st.DB,
		GetAPIKey: func(context.Context) (string, error) { return "sk-test-secret-1234", nil },
		GetConfig: func(context.Context) Config {
			return Config{
				Enabled:    true,
				Model:      DefaultModel,
				BaseURL:    srv.URL + "/v1",
				Dimensions: 4,
			}
		},
		HTTPClient: srv.Client(),
	})

	// Build a long RU+EN markdown document (~7000 runes) where the target topic only appears at the end.
	filler := strings.Repeat("Обычная заметка про архитектуру распределённых систем и локальные файлы. ", 90)
	longDoc := "# Длинный документ\n\n" + filler + "\n\n## Финал\n\nУтренний espresso и кофеин влияют на продуктивность.\n"

	res, err := eng.SyncDocuments(ctx, []Document{
		{Kind: "wiki", DocID: "Documents/LongNote.md", Text: longDoc},
	}, []string{"wiki"})
	if err != nil {
		t.Fatalf("SyncDocuments long doc: %v", err)
	}
	if res.Embedded < 2 {
		t.Fatalf("expected long doc to be split into >=2 chunks, got %+v", res)
	}

	// Verify int8 blob size is 4 + dims = 8 bytes (not 16 bytes for float32).
	var blobLen int
	if err := st.DB.QueryRowContext(ctx, "SELECT length(vector) FROM embeddings LIMIT 1").Scan(&blobLen); err != nil {
		t.Fatal(err)
	}
	if blobLen != 4+4 {
		t.Fatalf("expected int8 quantized blob length 8, got %d", blobLen)
	}

	// Status should count 1 distinct document even though it has multiple chunks.
	status := eng.Status(ctx)
	if status.IndexedTotal != 1 || status.WikiCount != 1 {
		t.Fatalf("expected 1 distinct indexed wiki doc, got %+v", status)
	}

	// Query matching the tail chunk ("coffee" -> "espresso") must find the parent doc once (deduped).
	hits, err := eng.Search(ctx, "coffee", "wiki", nil, 5)
	if err != nil {
		t.Fatalf("Search tail chunk: %v", err)
	}
	if len(hits) != 1 || hits[0].DocID != "Documents/LongNote.md" {
		t.Fatalf("expected 1 deduped hit for LongNote.md, got %+v", hits)
	}

	// Shrinking the document to a short note should prune the old multi-chunk keys.
	res2, err := eng.SyncDocuments(ctx, []Document{
		{Kind: "wiki", DocID: "Documents/LongNote.md", Text: "Short sleep note"},
	}, []string{"wiki"})
	if err != nil {
		t.Fatalf("shrink sync: %v", err)
	}
	if res2.Deleted < 2 || res2.Embedded != 1 {
		t.Fatalf("expected old chunks pruned and 1 new chunk embedded, got %+v", res2)
	}
}

func TestRateLimit429Retry(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "0.01")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "rate limit"}})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": fakeVector("coffee")}},
		})
	}))
	defer srv.Close()

	eng := New(Options{
		DB:        st.DB,
		GetAPIKey: func(context.Context) (string, error) { return "sk-test-secret-1234", nil },
		GetConfig: func(context.Context) Config {
			return Config{Enabled: true, Model: DefaultModel, BaseURL: srv.URL + "/v1", Dimensions: 4}
		},
		HTTPClient: srv.Client(),
	})

	res, err := eng.SyncDocuments(ctx, []Document{{Kind: "wiki", DocID: "a.md", Text: "coffee"}}, []string{"wiki"})
	if err != nil {
		t.Fatalf("expected 429 retry to succeed, got %v", err)
	}
	if res.Embedded != 1 || attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts and 1 embedded, got attempts=%d res=%+v", attempts.Load(), res)
	}
}
