// Package embeddings provides pure-Go OpenAI-backed vector embeddings, local
// SQLite int8-quantized vector storage, a compact in-memory flat-arena index,
// structure-aware Markdown chunking, and Reciprocal Rank Fusion (RRF) for
// hybrid semantic + FTS5 search across Wiki, authored streams, and archives.
package embeddings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultModel      = "text-embedding-3-small"
	DefaultBaseURL    = "https://api.openai.com/v1"
	DefaultDimensions = 512

	maxBatchItems     = 64
	maxBatchRunes     = 40000 // ~12k-16k tokens per request (safe for RU+EN & OpenAI 300k limit)
	chunkTargetRunes  = 3200  // ~800-1200 tokens per chunk
	chunkOverlapRunes = 320   // ~10% overlap for boundary continuity
	maxSingleDocRunes = 3600  // docs <= this stay as 1 vector with zero chunking overhead
	maxChunksPerDoc   = 128   // safety cap (~400k runes per single file)
	queryCacheCap     = 128
	defaultMinScore   = 0.20
	defaultRRFK       = 60.0
	maxErrorBodyBytes = 4096
	maxHTTPRetries    = 6
	parallelThreshold = 4096
)

// Config holds non-secret OpenAI embeddings configuration.
// The API key itself is stored separately in AES-256-GCM cluster-encrypted secrets.
type Config struct {
	Enabled    bool   `json:"enabled"`
	Model      string `json:"model"`
	BaseURL    string `json:"base_url,omitempty"`
	Dimensions int    `json:"dimensions,omitempty"`
}

// Normalize fills defaults and trims whitespace.
func (c Config) Normalize() Config {
	out := c
	out.Model = strings.TrimSpace(out.Model)
	if out.Model == "" {
		out.Model = DefaultModel
	}
	out.BaseURL = strings.TrimRight(strings.TrimSpace(out.BaseURL), "/")
	if out.BaseURL == "" {
		out.BaseURL = DefaultBaseURL
	}
	if out.Dimensions <= 0 {
		out.Dimensions = DefaultDimensions
	}
	if out.Dimensions > 3072 {
		out.Dimensions = 3072
	}
	return out
}

// Validate checks that non-secret config values are safe and well-formed.
func (c Config) Validate() error {
	n := c.Normalize()
	if n.Model == "" || len(n.Model) > 128 || strings.ContainsAny(n.Model, " \t\r\n") {
		return errors.New("invalid embeddings model")
	}
	u, err := url.Parse(n.BaseURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("base_url must be a valid http(s) URL")
	}
	if n.Dimensions < 64 || n.Dimensions > 3072 {
		return errors.New("dimensions must be between 64 and 3072")
	}
	return nil
}

// Status is the owner-visible status returned by Node Settings APIs.
// It never contains the raw OpenAI API key.
type Status struct {
	Enabled       bool   `json:"enabled"`
	Configured    bool   `json:"configured"`
	APIKeyHint    string `json:"api_key_hint,omitempty"`
	Model         string `json:"model"`
	BaseURL       string `json:"base_url"`
	Dimensions    int    `json:"dimensions"`
	IndexedTotal  int    `json:"indexed_total"`
	WikiCount     int    `json:"wiki_count"`
	ItemsCount    int    `json:"items_count"`
	ArchiveCount  int    `json:"archive_count"`
	Indexing      bool   `json:"indexing"`
	LastIndexedAt string `json:"last_indexed_at,omitempty"`
	LastError     string `json:"last_error,omitempty"`
}

// UpdateRequest updates OpenAI settings in Node Settings.
type UpdateRequest struct {
	Enabled     *bool   `json:"enabled,omitempty"`
	Model       *string `json:"model,omitempty"`
	BaseURL     *string `json:"base_url,omitempty"`
	Dimensions  *int    `json:"dimensions,omitempty"`
	APIKey      *string `json:"api_key,omitempty"`
	ClearAPIKey bool    `json:"clear_api_key,omitempty"`
}

// Document represents one indexable unit (Wiki file, authored item, or archive record).
type Document struct {
	Kind     string // "wiki", "item", "record"
	DocID    string
	StreamID string
	Text     string
}

// DocKey returns the base document key.
func (d Document) DocKey() string {
	return d.Kind + ":" + d.DocID
}

// Hit represents a deduplicated semantic search match for a document.
type Hit struct {
	DocKey   string
	Kind     string
	DocID    string
	StreamID string
	Score    float64
}

// SyncResult summarizes an incremental embedding sync pass.
type SyncResult struct {
	Embedded int
	Skipped  int
	Deleted  int
}

// Options configures an Engine.
type Options struct {
	DB         *sql.DB
	GetAPIKey  func(ctx context.Context) (string, error)
	GetConfig  func(ctx context.Context) Config
	HTTPClient *http.Client
	MinScore   float64
}

type indexMeta struct {
	docKey   string
	kind     string
	docID    string
	streamID string
}

// memIndex holds all int8-quantized vectors for one (model, dims) pair in flat
// contiguous slices so scanning 200k+ vectors has zero GC overhead and takes <20ms.
type memIndex struct {
	model   string
	dims    int
	entries []indexMeta
	scales  []float32
	vecs    []int8 // flat len(entries) * dims
}

// Engine manages OpenAI embedding requests, local SQLite int8 storage,
// an in-memory flat-arena index, and cosine search.
type Engine struct {
	db         *sql.DB
	getAPIKey  func(ctx context.Context) (string, error)
	getConfig  func(ctx context.Context) Config
	httpClient *http.Client
	minScore   float64

	cacheMu    sync.Mutex
	queryCache map[string][]float32
	cacheOrder []string

	idxMu  sync.RWMutex
	memIdx *memIndex

	syncMu        sync.Mutex
	stateMu       sync.RWMutex
	indexing      bool
	lastIndexedAt string
	lastError     string
}

// New creates a new embeddings Engine.
func New(opts Options) *Engine {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	minScore := opts.MinScore
	if minScore <= 0 {
		minScore = defaultMinScore
	}
	return &Engine{
		db:         opts.DB,
		getAPIKey:  opts.GetAPIKey,
		getConfig:  opts.GetConfig,
		httpClient: client,
		minScore:   minScore,
		queryCache: make(map[string][]float32, queryCacheCap),
	}
}

// MaskAPIKey returns a safe display hint without exposing secret material.
func MaskAPIKey(key string) string {
	k := strings.TrimSpace(key)
	if k == "" {
		return ""
	}
	if len(k) <= 8 {
		return "••••"
	}
	prefix := ""
	if strings.HasPrefix(k, "sk-proj-") {
		prefix = "sk-proj-"
	} else if strings.HasPrefix(k, "sk-") {
		prefix = "sk-"
	}
	return prefix + "•••" + k[len(k)-4:]
}

func (e *Engine) config(ctx context.Context) Config {
	if e == nil || e.getConfig == nil {
		return Config{}.Normalize()
	}
	return e.getConfig(ctx).Normalize()
}

func (e *Engine) apiKey(ctx context.Context) string {
	if e == nil || e.getAPIKey == nil {
		return ""
	}
	k, err := e.getAPIKey(ctx)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(k)
}

// Enabled reports whether semantic search is both enabled and backed by an API key.
func (e *Engine) Enabled(ctx context.Context) bool {
	if e == nil || e.db == nil {
		return false
	}
	cfg := e.config(ctx)
	if !cfg.Enabled {
		return false
	}
	return e.apiKey(ctx) != ""
}

// Status returns non-secret configuration, distinct indexed document counts, and live indexing state.
func (e *Engine) Status(ctx context.Context) Status {
	cfg := e.config(ctx)
	key := e.apiKey(ctx)
	st := Status{
		Enabled:    cfg.Enabled,
		Configured: key != "",
		APIKeyHint: MaskAPIKey(key),
		Model:      cfg.Model,
		BaseURL:    cfg.BaseURL,
		Dimensions: cfg.Dimensions,
	}
	e.stateMu.RLock()
	st.Indexing = e.indexing
	st.LastIndexedAt = e.lastIndexedAt
	st.LastError = e.lastError
	e.stateMu.RUnlock()

	if e == nil || e.db == nil {
		return st
	}
	rows, err := e.db.QueryContext(ctx, "SELECT kind, count(DISTINCT doc_id) FROM embeddings WHERE model=? GROUP BY kind", cfg.Model)
	if err != nil {
		return st
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var n int
		if rows.Scan(&kind, &n) == nil {
			st.IndexedTotal += n
			switch kind {
			case "wiki":
				st.WikiCount = n
			case "item":
				st.ItemsCount = n
			case "record":
				st.ArchiveCount = n
			}
		}
	}
	return st
}

// Clear removes all cached embeddings, query vectors, and the in-memory vector arena.
func (e *Engine) Clear(ctx context.Context) error {
	if e == nil || e.db == nil {
		return nil
	}
	e.ClearQueryCache()
	e.invalidateIndex()
	_, err := e.db.ExecContext(ctx, "DELETE FROM embeddings")
	return err
}

// ClearQueryCache evicts all cached query vectors.
func (e *Engine) ClearQueryCache() {
	if e == nil {
		return
	}
	e.cacheMu.Lock()
	e.queryCache = make(map[string][]float32, queryCacheCap)
	e.cacheOrder = nil
	e.cacheMu.Unlock()
}

func (e *Engine) invalidateIndex() {
	if e == nil {
		return
	}
	e.idxMu.Lock()
	e.memIdx = nil
	e.idxMu.Unlock()
}

// SetSyncError records the latest indexing error (or clears it when empty).
func (e *Engine) SetSyncError(msg string) {
	if e == nil {
		return
	}
	e.stateMu.Lock()
	e.lastError = strings.TrimSpace(msg)
	e.stateMu.Unlock()
}

// SyncDocuments incrementally chunks and embeds new or changed documents and prunes deleted ones.
// Each committed batch is immediately persisted to SQLite so large (1 GB+) indexes resume cleanly.
func (e *Engine) SyncDocuments(ctx context.Context, docs []Document, pruneKinds []string) (SyncResult, error) {
	var res SyncResult
	if e == nil || e.db == nil {
		return res, nil
	}
	cfg := e.config(ctx)
	key := e.apiKey(ctx)
	if !cfg.Enabled || key == "" {
		return res, nil
	}

	e.syncMu.Lock()
	defer e.syncMu.Unlock()

	e.stateMu.Lock()
	e.indexing = true
	e.stateMu.Unlock()
	defer func() {
		e.stateMu.Lock()
		e.indexing = false
		e.stateMu.Unlock()
	}()

	type existingMeta struct {
		hash  string
		model string
		dims  int
		bytes int
	}
	existing := make(map[string]existingMeta, len(docs))
	rows, err := e.db.QueryContext(ctx, "SELECT doc_key, content_hash, model, dims, length(vector) FROM embeddings")
	if err != nil {
		e.recordError(err)
		return res, err
	}
	for rows.Next() {
		var dk, h, m string
		var d, blen int
		if rows.Scan(&dk, &h, &m, &d, &blen) == nil {
			existing[dk] = existingMeta{hash: h, model: m, dims: d, bytes: blen}
		}
	}
	rows.Close()

	type pendingChunk struct {
		kind     string
		docID    string
		streamID string
		key      string
		text     string
		hash     string
		runes    int
	}
	seenKeys := make(map[string]bool, len(docs))
	seenDocs := make(map[string]bool, len(docs))
	var pending []pendingChunk

	for _, doc := range docs {
		if doc.Kind == "" || doc.DocID == "" {
			continue
		}
		baseKey := doc.DocKey()
		if seenDocs[baseKey] {
			continue
		}
		trimmed := strings.TrimSpace(doc.Text)
		if trimmed == "" {
			continue
		}
		seenDocs[baseKey] = true

		chunks := chunkDocument(trimmed)
		for ci, chunkText := range chunks {
			dk := baseKey
			if len(chunks) > 1 {
				dk = fmt.Sprintf("%s#%d", baseKey, ci)
			}
			seenKeys[dk] = true
			h := hashText(chunkText)
			if cur, ok := existing[dk]; ok &&
				cur.hash == h &&
				cur.model == cfg.Model &&
				cur.bytes == quantizedBlobLen(cur.dims) &&
				(cur.dims == cfg.Dimensions || !supportsDimensionsParam(cfg.Model)) {
				res.Skipped++
				continue
			}
			pending = append(pending, pendingChunk{
				kind:     doc.Kind,
				docID:    doc.DocID,
				streamID: doc.StreamID,
				key:      dk,
				text:     chunkText,
				hash:     h,
				runes:    len([]rune(chunkText)),
			})
		}
	}

	mutated := false

	// Prune deleted docs or obsolete chunk keys for requested kinds.
	if len(pruneKinds) > 0 {
		pruneSet := make(map[string]bool, len(pruneKinds))
		for _, k := range pruneKinds {
			pruneSet[k] = true
		}
		var staleKeys []string
		for dk := range existing {
			kind, _, ok := strings.Cut(dk, ":")
			if ok && pruneSet[kind] && !seenKeys[dk] {
				staleKeys = append(staleKeys, dk)
			}
		}
		if len(staleKeys) > 0 {
			tx, txErr := e.db.BeginTx(ctx, nil)
			if txErr == nil {
				stmt, prepErr := tx.PrepareContext(ctx, "DELETE FROM embeddings WHERE doc_key=?")
				if prepErr == nil {
					for _, dk := range staleKeys {
						if _, delErr := stmt.ExecContext(ctx, dk); delErr == nil {
							res.Deleted++
							mutated = true
						}
					}
					stmt.Close()
				}
				_ = tx.Commit()
			}
		}
	}

	// Pack pending chunks into token-budgeted batches and commit each batch immediately.
	for start := 0; start < len(pending); {
		if err := ctx.Err(); err != nil {
			if mutated {
				e.invalidateIndex()
			}
			return res, err
		}
		end := start
		batchRunes := 0
		for end < len(pending) && (end-start) < maxBatchItems {
			nextRunes := pending[end].runes
			if end > start && batchRunes+nextRunes > maxBatchRunes {
				break
			}
			batchRunes += nextRunes
			end++
		}
		batch := pending[start:end]
		start = end

		inputs := make([]string, len(batch))
		for i, item := range batch {
			inputs[i] = item.text
		}
		vecs, err := e.callOpenAIWithRetry(ctx, cfg, key, inputs)
		if err != nil {
			if mutated {
				e.invalidateIndex()
			}
			e.recordError(err)
			return res, err
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		tx, err := e.db.BeginTx(ctx, nil)
		if err != nil {
			e.recordError(err)
			return res, err
		}
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO embeddings(doc_key, kind, doc_id, stream_id, model, dims, content_hash, vector, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)
			ON CONFLICT(doc_key) DO UPDATE SET
				kind=excluded.kind,
				doc_id=excluded.doc_id,
				stream_id=excluded.stream_id,
				model=excluded.model,
				dims=excluded.dims,
				content_hash=excluded.content_hash,
				vector=excluded.vector,
				updated_at=excluded.updated_at`)
		if err != nil {
			tx.Rollback()
			e.recordError(err)
			return res, err
		}
		for i, item := range batch {
			blob := encodeQuantizedVector(vecs[i])
			if _, execErr := stmt.ExecContext(ctx,
				item.key, item.kind, item.docID, item.streamID,
				cfg.Model, len(vecs[i]), item.hash, blob, now,
			); execErr != nil {
				stmt.Close()
				tx.Rollback()
				e.recordError(execErr)
				return res, execErr
			}
			res.Embedded++
			mutated = true
		}
		stmt.Close()
		if err := tx.Commit(); err != nil {
			e.recordError(err)
			return res, err
		}
	}

	if mutated {
		e.invalidateIndex()
	}

	e.stateMu.Lock()
	e.lastIndexedAt = time.Now().UTC().Format(time.RFC3339Nano)
	e.lastError = ""
	e.stateMu.Unlock()
	return res, nil
}

func (e *Engine) recordError(err error) {
	if e == nil || err == nil || errors.Is(err, context.Canceled) {
		return
	}
	e.stateMu.Lock()
	e.lastError = err.Error()
	e.stateMu.Unlock()
}

func (e *Engine) loadMemIndex(ctx context.Context, model string, dims int) (*memIndex, error) {
	e.idxMu.RLock()
	if e.memIdx != nil && e.memIdx.model == model && e.memIdx.dims == dims {
		idx := e.memIdx
		e.idxMu.RUnlock()
		return idx, nil
	}
	e.idxMu.RUnlock()

	e.idxMu.Lock()
	defer e.idxMu.Unlock()
	if e.memIdx != nil && e.memIdx.model == model && e.memIdx.dims == dims {
		return e.memIdx, nil
	}

	var count int
	_ = e.db.QueryRowContext(ctx, "SELECT count(*) FROM embeddings WHERE model=? AND dims=?", model, dims).Scan(&count)

	idx := &memIndex{
		model:   model,
		dims:    dims,
		entries: make([]indexMeta, 0, count),
		scales:  make([]float32, 0, count),
		vecs:    make([]int8, 0, count*dims),
	}

	rows, err := e.db.QueryContext(ctx,
		"SELECT doc_key, kind, doc_id, stream_id, vector FROM embeddings WHERE model=? AND dims=?",
		model, dims,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	wantLen := quantizedBlobLen(dims)
	for rows.Next() {
		var meta indexMeta
		var blob []byte
		if rows.Scan(&meta.docKey, &meta.kind, &meta.docID, &meta.streamID, &blob) != nil {
			continue
		}
		if len(blob) != wantLen {
			continue
		}
		scale := math.Float32frombits(binary.LittleEndian.Uint32(blob[:4]))
		idx.entries = append(idx.entries, meta)
		idx.scales = append(idx.scales, scale)
		for _, b := range blob[4:] {
			idx.vecs = append(idx.vecs, int8(b))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	e.memIdx = idx
	return idx, nil
}

// Search embeds query (with short in-memory caching), scans the compact int8
// flat-arena index (parallelized on large vaults), and returns deduplicated
// top document matches (max score across chunks) for kind and optional streams.
func (e *Engine) Search(ctx context.Context, query string, kind string, streams []string, limit int) ([]Hit, error) {
	if e == nil || e.db == nil {
		return nil, nil
	}
	cleanQuery := strings.TrimSpace(query)
	if cleanQuery == "" {
		return nil, nil
	}
	if len(cleanQuery) > chunkTargetRunes {
		runes := []rune(cleanQuery)
		if len(runes) > chunkTargetRunes {
			cleanQuery = string(runes[:chunkTargetRunes])
		}
	}
	cfg := e.config(ctx)
	key := e.apiKey(ctx)
	if !cfg.Enabled || key == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 25
	}
	if limit > 500 {
		limit = 500
	}

	qVec, err := e.embedQuery(ctx, cfg, key, cleanQuery)
	if err != nil {
		return nil, err
	}
	if len(qVec) == 0 {
		return nil, nil
	}

	idx, err := e.loadMemIndex(ctx, cfg.Model, len(qVec))
	if err != nil {
		return nil, err
	}
	n := len(idx.entries)
	if n == 0 {
		return nil, nil
	}

	qQ, qScale := quantizeInt8(qVec)
	var streamSet map[string]bool
	if len(streams) > 0 {
		streamSet = make(map[string]bool, len(streams))
		for _, st := range streams {
			streamSet[st] = true
		}
	}

	dims := idx.dims
	scanRange := func(lo, hi int) map[string]Hit {
		localBest := make(map[string]Hit)
		for i := lo; i < hi; i++ {
			meta := idx.entries[i]
			if kind != "" && meta.kind != kind {
				continue
			}
			if streamSet != nil && !streamSet[meta.streamID] {
				continue
			}
			off := i * dims
			score := dotInt8(qQ, idx.vecs[off:off+dims]) * float64(qScale*idx.scales[i])
			if score < e.minScore {
				continue
			}
			dedupeKey := meta.kind + ":" + meta.docID
			if cur, ok := localBest[dedupeKey]; !ok || score > cur.Score {
				localBest[dedupeKey] = Hit{
					DocKey:   dedupeKey,
					Kind:     meta.kind,
					DocID:    meta.docID,
					StreamID: meta.streamID,
					Score:    score,
				}
			}
		}
		return localBest
	}

	var merged map[string]Hit
	workers := runtime.GOMAXPROCS(0)
	if n < parallelThreshold || workers <= 1 {
		merged = scanRange(0, n)
	} else {
		if workers > 8 {
			workers = 8
		}
		partials := make([]map[string]Hit, workers)
		var wg sync.WaitGroup
		chunk := (n + workers - 1) / workers
		for w := 0; w < workers; w++ {
			lo := w * chunk
			if lo >= n {
				break
			}
			hi := min(lo+chunk, n)
			wg.Add(1)
			go func(slot, lo, hi int) {
				defer wg.Done()
				partials[slot] = scanRange(lo, hi)
			}(w, lo, hi)
		}
		wg.Wait()
		merged = make(map[string]Hit)
		for _, p := range partials {
			for k, h := range p {
				if cur, ok := merged[k]; !ok || h.Score > cur.Score {
					merged[k] = h
				}
			}
		}
	}

	hits := make([]Hit, 0, len(merged))
	for _, h := range merged {
		hits = append(hits, h)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].DocKey < hits[j].DocKey
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (e *Engine) embedQuery(ctx context.Context, cfg Config, key, query string) ([]float32, error) {
	cacheKey := fmt.Sprintf("%s|%s|%d|%s", cfg.BaseURL, cfg.Model, cfg.Dimensions, query)
	e.cacheMu.Lock()
	if vec, ok := e.queryCache[cacheKey]; ok {
		e.cacheMu.Unlock()
		return vec, nil
	}
	e.cacheMu.Unlock()

	vecs, err := e.callOpenAIWithRetry(ctx, cfg, key, []string{query})
	if err != nil {
		return nil, err
	}
	if len(vecs) == 0 {
		return nil, errors.New("empty embedding response")
	}
	vec := vecs[0]

	e.cacheMu.Lock()
	if _, exists := e.queryCache[cacheKey]; !exists {
		if len(e.cacheOrder) >= queryCacheCap {
			evict := e.cacheOrder[0]
			e.cacheOrder = e.cacheOrder[1:]
			delete(e.queryCache, evict)
		}
		e.cacheOrder = append(e.cacheOrder, cacheKey)
		e.queryCache[cacheKey] = vec
	}
	e.cacheMu.Unlock()
	return vec, nil
}

type openAIEmbedRequest struct {
	Model          string   `json:"model"`
	Input          []string `json:"input"`
	EncodingFormat string   `json:"encoding_format,omitempty"`
	Dimensions     int      `json:"dimensions,omitempty"`
}

type openAIEmbedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error,omitempty"`
}

func supportsDimensionsParam(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "text-embedding-3-")
}

type retryableHTTPError struct {
	err        error
	retryAfter time.Duration
}

func (r *retryableHTTPError) Error() string { return r.err.Error() }
func (r *retryableHTTPError) Unwrap() error { return r.err }

func (e *Engine) callOpenAIWithRetry(ctx context.Context, cfg Config, apiKey string, inputs []string) ([][]float32, error) {
	backoff := 500 * time.Millisecond
	var lastErr error
	for attempt := 0; attempt < maxHTTPRetries; attempt++ {
		vecs, err := e.callOpenAI(ctx, cfg, apiKey, inputs)
		if err == nil {
			return vecs, nil
		}
		lastErr = err
		var re *retryableHTTPError
		if !errors.As(err, &re) || attempt == maxHTTPRetries-1 {
			return nil, err
		}
		wait := backoff
		if re.retryAfter > 0 && re.retryAfter <= 30*time.Second {
			wait = re.retryAfter
		}
		backoff *= 2
		if backoff > 16*time.Second {
			backoff = 16 * time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

func parseRetryAfter(h string) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if secs, err := strconv.ParseFloat(h, 64); err == nil && secs > 0 {
		return time.Duration(secs * float64(time.Second))
	}
	if t, err := http.ParseTime(h); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func (e *Engine) callOpenAI(ctx context.Context, cfg Config, apiKey string, inputs []string) ([][]float32, error) {
	reqBody := openAIEmbedRequest{
		Model:          cfg.Model,
		Input:          inputs,
		EncodingFormat: "float",
	}
	if supportsDimensionsParam(cfg.Model) && cfg.Dimensions > 0 {
		reqBody.Dimensions = cfg.Dimensions
	}
	rawBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/embeddings"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := e.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &retryableHTTPError{err: fmt.Errorf("openai embeddings request failed: %w", err)}
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		var apiErr openAIEmbedResponse
		msg := fmt.Errorf("openai embeddings returned HTTP %d", resp.StatusCode)
		if json.Unmarshal(errBody, &apiErr) == nil && apiErr.Error != nil && apiErr.Error.Message != "" {
			msg = fmt.Errorf("openai embeddings (%d): %s", resp.StatusCode, apiErr.Error.Message)
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			return nil, &retryableHTTPError{err: msg, retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
		}
		return nil, msg
	}

	var parsed openAIEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode openai embeddings response: %w", err)
	}
	if len(parsed.Data) != len(inputs) {
		return nil, fmt.Errorf("openai embeddings returned %d vectors for %d inputs", len(parsed.Data), len(inputs))
	}

	out := make([][]float32, len(inputs))
	for _, item := range parsed.Data {
		if item.Index < 0 || item.Index >= len(inputs) {
			return nil, fmt.Errorf("invalid embedding index %d", item.Index)
		}
		out[item.Index] = normalizeL2(item.Embedding)
	}
	for i, v := range out {
		if len(v) == 0 {
			return nil, fmt.Errorf("missing embedding vector at index %d", i)
		}
	}
	return out, nil
}

// chunkDocument splits long Markdown/text documents along headings, paragraphs,
// and line boundaries with overlap while leaving short documents untouched.
func chunkDocument(text string) []string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 {
		return nil
	}
	if len(runes) <= maxSingleDocRunes {
		return []string{string(runes)}
	}

	// Preserve the first line (typically title/heading) as lightweight context for later chunks.
	header := ""
	if nl := strings.IndexByte(text, '\n'); nl > 0 && nl <= 200 {
		h := strings.TrimSpace(text[:nl])
		if h != "" {
			header = h + "\n"
		}
	}

	chunks := make([]string, 0, (len(runes)/chunkTargetRunes)+1)
	start := 0
	for start < len(runes) && len(chunks) < maxChunksPerDoc {
		end := start + chunkTargetRunes
		if end >= len(runes) {
			end = len(runes)
		} else {
			// Prefer splitting cleanly on paragraph, heading, newline, or space in the last 25% of the window.
			minSplit := start + (chunkTargetRunes * 3 / 4)
			if pos := findSplitBoundary(runes, minSplit, end); pos > start {
				end = pos
			}
		}
		part := strings.TrimSpace(string(runes[start:end]))
		if part != "" {
			if len(chunks) > 0 && header != "" && !strings.HasPrefix(part, header) {
				part = header + part
			}
			chunks = append(chunks, part)
		}
		if end >= len(runes) {
			break
		}
		nextStart := end - chunkOverlapRunes
		if nextStart <= start {
			nextStart = end
		}
		start = nextStart
	}
	return chunks
}

func findSplitBoundary(runes []rune, minPos, maxPos int) int {
	// 1. Double newline (paragraph / Markdown section boundary).
	for i := maxPos - 1; i > minPos; i-- {
		if runes[i] == '\n' && runes[i-1] == '\n' {
			return i + 1
		}
	}
	// 2. Single newline.
	for i := maxPos - 1; i > minPos; i-- {
		if runes[i] == '\n' {
			return i + 1
		}
	}
	// 3. Space.
	for i := maxPos - 1; i > minPos; i-- {
		if runes[i] == ' ' {
			return i + 1
		}
	}
	return maxPos
}

// FuseRRF merges ordered FTS5 IDs and ordered semantic vector IDs using
// deterministic Reciprocal Rank Fusion (1/(k + rank_fts) + 1/(k + rank_vec)).
func FuseRRF(ftsIDs []string, vecIDs []string, k float64) []string {
	if len(vecIDs) == 0 {
		return ftsIDs
	}
	if len(ftsIDs) == 0 {
		return vecIDs
	}
	if k <= 0 {
		k = defaultRRFK
	}
	scores := make(map[string]float64, len(ftsIDs)+len(vecIDs))
	firstPos := make(map[string]int, len(ftsIDs)+len(vecIDs))
	pos := 0
	for rank, id := range ftsIDs {
		if id == "" {
			continue
		}
		scores[id] += 1.0 / (k + float64(rank+1))
		if _, seen := firstPos[id]; !seen {
			firstPos[id] = pos
			pos++
		}
	}
	for rank, id := range vecIDs {
		if id == "" {
			continue
		}
		scores[id] += 1.0 / (k + float64(rank+1))
		if _, seen := firstPos[id]; !seen {
			firstPos[id] = pos
			pos++
		}
	}
	merged := make([]string, 0, len(scores))
	for id := range scores {
		merged = append(merged, id)
	}
	sort.Slice(merged, func(i, j int) bool {
		si, sj := scores[merged[i]], scores[merged[j]]
		if math.Abs(si-sj) > 1e-12 {
			return si > sj
		}
		return firstPos[merged[i]] < firstPos[merged[j]]
	})
	return merged
}

func hashText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func normalizeL2(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	norm := math.Sqrt(sum)
	out := make([]float32, len(v))
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return out
	}
	inv := float32(1.0 / norm)
	for i, x := range v {
		out[i] = x * inv
	}
	return out
}

func quantizedBlobLen(dims int) int {
	return 4 + dims
}

func quantizeInt8(v []float32) ([]int8, float32) {
	var maxAbs float32
	for _, x := range v {
		if x < 0 {
			x = -x
		}
		if x > maxAbs {
			maxAbs = x
		}
	}
	q := make([]int8, len(v))
	if maxAbs == 0 {
		return q, 0
	}
	scale := maxAbs / 127.0
	inv := 127.0 / maxAbs
	for i, x := range v {
		r := int(math.Round(float64(x * inv)))
		if r > 127 {
			r = 127
		} else if r < -127 {
			r = -127
		}
		q[i] = int8(r)
	}
	return q, scale
}

func encodeQuantizedVector(v []float32) []byte {
	q, scale := quantizeInt8(v)
	b := make([]byte, 4+len(q))
	binary.LittleEndian.PutUint32(b[:4], math.Float32bits(scale))
	for i, x := range q {
		b[4+i] = byte(x)
	}
	return b
}

func dotInt8(a, b []int8) float64 {
	var sum int32
	// Unrolled 4x for tight pure-Go throughput on large vector arenas.
	n := len(a)
	i := 0
	for ; i+3 < n; i += 4 {
		sum += int32(a[i])*int32(b[i]) +
			int32(a[i+1])*int32(b[i+1]) +
			int32(a[i+2])*int32(b[i+2]) +
			int32(a[i+3])*int32(b[i+3])
	}
	for ; i < n; i++ {
		sum += int32(a[i]) * int32(b[i])
	}
	return float64(sum)
}
