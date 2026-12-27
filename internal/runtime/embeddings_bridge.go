package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/embeddings"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/netproxy"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

const (
	openaiSecretID         = "_node:openai"
	openaiSecretKey        = "OPENAI_API_KEY"
	openaiPrefKey          = "openai"
	proxySecretID          = "_node:proxy"
	proxySecretKey         = "PROXY_URL"
	proxyPrefKey           = "proxy"
	embeddingsArchiveCap   = 5000
	embeddingsSyncDebounce = 2 * time.Second
)

type embeddingsBridge struct {
	app        *app.App
	wiki       *wiki.Store
	archive    *ingest.Archive
	collectors *CollectorBridge
	engine     *embeddings.Engine
	wake       chan struct{}
}

func newEmbeddingsBridge(a *app.App, w *wiki.Store, arch *ingest.Archive, collectors *CollectorBridge) *embeddingsBridge {
	b := &embeddingsBridge{
		app:        a,
		wiki:       w,
		archive:    arch,
		collectors: collectors,
		wake:       make(chan struct{}, 1),
	}
	b.engine = embeddings.New(embeddings.Options{
		DB:         a.Store.DB,
		GetAPIKey:  b.loadAPIKey,
		GetConfig:  b.loadConfig,
		HTTPClient: netproxy.NewClient(b.ActiveProxyURL, 60*time.Second),
	})
	return b
}

// APIKey returns the node's decrypted OpenAI API key for internal runtime features.
func (b *embeddingsBridge) APIKey(ctx context.Context) (string, error) {
	if b == nil || b.collectors == nil {
		return "", nil
	}
	secrets, err := b.collectors.LoadSecrets(ctx, openaiSecretID)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(secrets[openaiSecretKey]), nil
}

func (b *embeddingsBridge) loadAPIKey(ctx context.Context) (string, error) {
	return b.APIKey(ctx)
}

func (b *embeddingsBridge) loadConfig(ctx context.Context) embeddings.Config {
	cfg := embeddings.Config{Enabled: true}.Normalize()
	if b == nil || b.app == nil || b.app.Store == nil {
		return cfg
	}
	var raw string
	if err := b.app.Store.DB.QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", openaiPrefKey).Scan(&raw); err != nil {
		return cfg
	}
	var envelope struct {
		Value struct {
			Enabled    *bool  `json:"enabled"`
			Model      string `json:"model"`
			BaseURL    string `json:"base_url"`
			Dimensions int    `json:"dimensions"`
		} `json:"value"`
	}
	if json.Unmarshal([]byte(raw), &envelope) != nil {
		return cfg
	}
	saved := envelope.Value
	if saved.Enabled != nil {
		cfg.Enabled = *saved.Enabled
	}
	if strings.TrimSpace(saved.Model) != "" {
		cfg.Model = saved.Model
	}
	if strings.TrimSpace(saved.BaseURL) != "" {
		cfg.BaseURL = saved.BaseURL
	}
	if saved.Dimensions > 0 {
		cfg.Dimensions = saved.Dimensions
	}
	return cfg.Normalize()
}

// ActiveProxyURL returns the decrypted OpenAI API proxy URL when configured and enabled.
func (b *embeddingsBridge) ActiveProxyURL(ctx context.Context) string {
	if !b.proxyEnabled(ctx) {
		return ""
	}
	return b.rawProxyURL(ctx)
}

func (b *embeddingsBridge) rawProxyURL(ctx context.Context) string {
	if b == nil || b.collectors == nil {
		return ""
	}
	secrets, err := b.collectors.LoadSecrets(ctx, proxySecretID)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(secrets[proxySecretKey])
}

func (b *embeddingsBridge) proxyEnabled(ctx context.Context) bool {
	if b == nil || b.app == nil || b.app.Store == nil {
		return true
	}
	var raw string
	if err := b.app.Store.DB.QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", proxyPrefKey).Scan(&raw); err != nil {
		return true
	}
	var env struct {
		Value struct {
			Enabled *bool `json:"enabled"`
		} `json:"value"`
	}
	if json.Unmarshal([]byte(raw), &env) == nil && env.Value.Enabled != nil {
		return *env.Value.Enabled
	}
	return true
}

func (b *embeddingsBridge) ProxyStatus(ctx context.Context) netproxy.Status {
	raw := b.rawProxyURL(ctx)
	return netproxy.Status{
		Enabled:    b.proxyEnabled(ctx),
		Configured: raw != "",
		ProxyHint:  netproxy.MaskURL(raw),
	}
}

func (b *embeddingsBridge) UpdateProxy(ctx context.Context, req netproxy.UpdateRequest) (netproxy.Status, error) {
	enabled := b.proxyEnabled(ctx)
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if req.ClearProxy {
		if _, err := b.collectors.SaveSecrets(ctx, proxySecretID, nil, []string{proxySecretKey}); err != nil {
			return netproxy.Status{}, err
		}
	} else if req.ProxyURL != nil {
		raw := strings.TrimSpace(*req.ProxyURL)
		if raw != "" {
			norm, err := netproxy.Normalize(raw)
			if err != nil {
				return netproxy.Status{}, &model.Error{Code: "invalid_request", Message: err.Error()}
			}
			if _, err := b.collectors.SaveSecrets(ctx, proxySecretID, map[string]string{proxySecretKey: norm}, nil); err != nil {
				return netproxy.Status{}, err
			}
			if req.Enabled == nil {
				enabled = true
			}
		}
	}
	if err := b.savePref(ctx, proxyPrefKey, model.Object{"enabled": enabled}); err != nil {
		return netproxy.Status{}, err
	}
	b.engine.ClearQueryCache()
	b.engine.SetSyncError("")
	if b.engine.Enabled(ctx) {
		b.Trigger()
	}
	return b.ProxyStatus(ctx), nil
}

func (b *embeddingsBridge) savePref(ctx context.Context, key string, payload model.Object) error {
	var raw string
	var prev struct {
		Revision string `json:"revision"`
	}
	if b.app.Store.DB.QueryRowContext(ctx, "SELECT json FROM preferences WHERE key=?", key).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &prev)
	}
	_, err := b.app.Apply(ctx, model.Operation{
		ID:            app.ID(),
		DeviceID:      b.app.Meta(ctx, "device_id"),
		Kind:          "preferences.update",
		ItemID:        key,
		BaseRevision:  prev.Revision,
		SchemaVersion: 1,
		EditedAt:      app.Now(),
		Payload:       payload,
	})
	return err
}

func (b *embeddingsBridge) saveConfig(ctx context.Context, cfg embeddings.Config) error {
	return b.savePref(ctx, openaiPrefKey, model.Object{
		"enabled":    cfg.Enabled,
		"model":      cfg.Model,
		"base_url":   cfg.BaseURL,
		"dimensions": cfg.Dimensions,
	})
}

func (b *embeddingsBridge) Status(ctx context.Context) embeddings.Status {
	return b.engine.Status(ctx)
}

func (b *embeddingsBridge) Update(ctx context.Context, req embeddings.UpdateRequest) (embeddings.Status, error) {
	cfg := b.loadConfig(ctx)
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if req.Model != nil {
		cfg.Model = strings.TrimSpace(*req.Model)
	}
	if req.BaseURL != nil {
		cfg.BaseURL = strings.TrimSpace(*req.BaseURL)
	}
	if req.Dimensions != nil {
		cfg.Dimensions = *req.Dimensions
	}
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return embeddings.Status{}, &model.Error{Code: "invalid_request", Message: err.Error()}
	}

	if req.ClearAPIKey {
		if _, err := b.collectors.SaveSecrets(ctx, openaiSecretID, nil, []string{openaiSecretKey}); err != nil {
			return embeddings.Status{}, err
		}
		b.engine.SetSyncError("")
	} else if req.APIKey != nil {
		key := strings.TrimSpace(*req.APIKey)
		if key != "" {
			if _, err := b.collectors.SaveSecrets(ctx, openaiSecretID, map[string]string{openaiSecretKey: key}, nil); err != nil {
				return embeddings.Status{}, err
			}
			// Auto-enable when user saves a new key unless they explicitly passed enabled: false.
			if req.Enabled == nil {
				cfg.Enabled = true
			}
			b.engine.SetSyncError("")
		}
	}

	if err := b.saveConfig(ctx, cfg); err != nil {
		return embeddings.Status{}, err
	}
	b.engine.ClearQueryCache()
	if b.engine.Enabled(ctx) {
		b.Trigger()
	}
	return b.engine.Status(ctx), nil
}

func (b *embeddingsBridge) Reindex(ctx context.Context, force bool) (embeddings.Status, error) {
	if force {
		if err := b.engine.Clear(ctx); err != nil {
			return embeddings.Status{}, err
		}
	}
	b.engine.SetSyncError("")
	if !b.engine.Enabled(ctx) {
		return b.engine.Status(ctx), nil
	}
	b.Trigger()
	return b.engine.Status(ctx), nil
}

func (b *embeddingsBridge) Trigger() {
	if b == nil {
		return
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *embeddingsBridge) SyncNow(ctx context.Context) (embeddings.SyncResult, error) {
	if b == nil || !b.engine.Enabled(ctx) {
		return embeddings.SyncResult{}, nil
	}
	docs, pruneKinds := b.collectDocuments(ctx)
	return b.engine.SyncDocuments(ctx, docs, pruneKinds)
}

func (b *embeddingsBridge) collectDocuments(ctx context.Context) ([]embeddings.Document, []string) {
	var docs []embeddings.Document
	var pruneKinds []string

	// 1. Wiki documents (from wiki_search FTS projection).
	if b.wiki != nil {
		if wdocs, err := b.wiki.SearchableDocuments(ctx); err == nil {
			pruneKinds = append(pruneKinds, "wiki")
			for _, d := range wdocs {
				docs = append(docs, embeddings.Document{
					Kind:  "wiki",
					DocID: d.Path,
					Text:  d.Text,
				})
			}
		}
	}

	// 2. Authored items (from active items joined with FTS search text).
	if b.app != nil && b.app.Store != nil {
		rows, err := b.app.Store.DB.QueryContext(ctx, `
			SELECT i.id, i.stream_id, coalesce(s.text, '')
			FROM items i
			LEFT JOIN search s ON s.id = i.id
			WHERE i.deleted = 0`)
		if err == nil {
			pruneKinds = append(pruneKinds, "item")
			for rows.Next() {
				var id, streamID, text string
				if rows.Scan(&id, &streamID, &text) == nil && strings.TrimSpace(text) != "" {
					docs = append(docs, embeddings.Document{
						Kind:     "item",
						DocID:    id,
						StreamID: streamID,
						Text:     text,
					})
				}
			}
			rows.Close()
		}
	}

	// 3. Archive records (recent searchable archive documents).
	if b.archive != nil {
		if adocs, err := b.archive.SearchDocuments(ctx, embeddingsArchiveCap); err == nil {
			pruneKinds = append(pruneKinds, "record")
			for _, d := range adocs {
				docs = append(docs, embeddings.Document{
					Kind:     "record",
					DocID:    d.Key,
					StreamID: d.StreamID,
					Text:     d.Text,
				})
			}
		}
	}

	return docs, pruneKinds
}

func (b *embeddingsBridge) Observe(ctx context.Context) {
	if b == nil || b.app == nil {
		return
	}
	ch, unsub := b.app.Subscribe()
	defer unsub()

	// Initial pass shortly after startup if configured.
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	pending := true

	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			if !pending {
				timer.Reset(embeddingsSyncDebounce)
				pending = true
			}
		case <-b.wake:
			timer.Reset(100 * time.Millisecond)
			pending = true
		case <-timer.C:
			pending = false
			if b.engine.Enabled(ctx) {
				_, _ = b.SyncNow(ctx)
			}
		}
	}
}
