package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/processing"
)

func (n *nodeInstance) currentCollectors() []processing.CollectorConfig {
	n.collectorsMu.Lock()
	defer n.collectorsMu.Unlock()
	out := make([]processing.CollectorConfig, len(n.collectors))
	copy(out, n.collectors)
	return out
}

// ReloadCollectors rescans the active vault's user collectors directory and updates sources and scheduled jobs live.
func (s *Service) ReloadCollectors(ctx context.Context) ([]processing.CollectorConfig, error) {
	s.stateMu.RLock()
	cur := s.current
	s.stateMu.RUnlock()
	if cur == nil {
		return nil, nil
	}
	return cur.reloadCollectors(ctx)
}

func (n *nodeInstance) reloadCollectors(ctx context.Context) ([]processing.CollectorConfig, error) {
	configs, err := processing.LoadCollectors(n.collectorsDir)
	if err != nil {
		return nil, err
	}
	if n.sources != nil {
		if err = n.sources.Sync(ctx, configs); err != nil {
			return nil, err
		}
	}
	if n.processing != nil && n.workersEnabled && n.archivePath != "" {
		defs := make([]processing.Definition, 0, len(configs))
		for _, cfg := range configs {
			if !cfg.IsRunnable() {
				continue
			}
			collectorID := cfg.ID
			payload := cfg.PayloadMap()
			defs = append(defs, processing.Definition{
				ID:       "collect:" + collectorID,
				Label:    cfg.Name,
				Kind:     "source",
				Group:    cfg.Group,
				Interval: time.Duration(cfg.Interval) * time.Second,
				Timeout:  time.Duration(cfg.EffectiveTimeout()) * time.Second,
				Run: func(ctx context.Context, checkpoint json.RawMessage) (processing.Result, error) {
					var secrets map[string]string
					if n.collectorBridge != nil {
						secrets, _ = n.collectorBridge.LoadSecrets(ctx, collectorID)
					}
					return n.process.CallWithEnv(ctx, "collect", checkpoint, payload, secrets)
				},
			})
		}
		if err = n.processing.SyncCollectors(ctx, defs); err != nil {
			return nil, err
		}
	}
	n.collectorsMu.Lock()
	n.collectors = configs
	n.collectorsMu.Unlock()
	return configs, nil
}

func (n *nodeInstance) startProcessing(ctx context.Context, cfg Config) error {
	p, err := processing.NewProcess(cfg.DataDir, cfg.ArchivePath)
	if err != nil {
		return err
	}
	n.process = p
	n.collectorsDir = p.CollectorsDir
	n.workersEnabled = cfg.Workers
	n.archivePath = cfg.ArchivePath

	n.sources = &processing.Sources{DB: n.app.Store.DB, Process: p, CollectorsDir: p.CollectorsDir}
	if err = n.sources.Seed(ctx); err != nil {
		log.Printf("collectors seed skipped: %v", err)
	}
	if n.archive != nil {
		names, e := n.archive.RawSourceNames(ctx)
		if e != nil {
			return e
		}
		configured, e := n.sources.List(ctx)
		if e != nil {
			return e
		}
		known := map[string]bool{}
		for _, source := range configured {
			known[source.Source] = true
		}
		for _, name := range names {
			if known[name] {
				continue
			}
			id := "agent-" + strings.TrimPrefix(ingest.StreamID(name), "archive.")
			if e = n.sources.Register(ctx, processing.Source{ID: id, Name: name, Source: name, Kind: "agent", Schema: "osl.raw.v2", Interval: 1800, MaxAge: 3600, Enabled: true}); e != nil {
				return e
			}
		}
	}
	runner := &processing.Runner{DB: n.app.Store.DB, Host: n.app.Meta(ctx, "node_id"), Settings: n.app.ProcessingSettings, Publish: n.app.PublishProcessingResult}
	runner.Settings = func(ctx context.Context, id string) processing.Settings {
		settings := n.app.ProcessingSettings(ctx, id)
		if strings.HasPrefix(id, "collect:") {
			cid := strings.TrimPrefix(id, "collect:")
			if source, e := n.sources.Get(ctx, cid); e == nil {
				settings.Interval = source.Interval
				settings.Paused = !source.Enabled
			}
			if settings.Host == "" {
				for _, c := range n.currentCollectors() {
					if c.ID == cid && c.Node != "" {
						settings.Host = c.Node
						break
					}
				}
			}
		}
		return settings
	}
	runner.Eligible = func(ctx context.Context, d processing.Definition, settings processing.Settings) (bool, string) {
		if settings.Host != "" && settings.Host != runner.Host {
			return false, "Assigned to another node"
		}
		return true, ""
	}
	register := func(id, label, kind, group string, interval, timeout time.Duration, handler processing.Handler) error {
		return runner.Register(ctx, processing.Definition{ID: id, Label: label, Kind: kind, Group: group, Interval: interval, Timeout: timeout, Run: handler})
	}
	recordsDBPath := ""
	if cfg.ArchivePath != "" {
		recordsDBPath = filepath.Join(cfg.ArchivePath, "Data", "Records.sqlite")
	}
	var lastCleanIndexSig string
	if n.archive != nil {
		if err = register("index", "Search and Timeline index", "local", "maintenance", 15*time.Second, 6*time.Hour, func(ctx context.Context, _ json.RawMessage) (processing.Result, error) {
			sig := sqliteFileSignature(recordsDBPath)
			if sig != "" && sig == lastCleanIndexSig {
				return processing.Result{Changed: 0, More: false, Detail: "Archive index updated"}, nil
			}
			if e := n.archive.RefreshSources(ctx); e != nil {
				return processing.Result{}, e
			}
			for _, d := range n.archive.Streams() {
				if e := n.app.StoreDefinition(ctx, d); e != nil {
					return processing.Result{}, e
				}
			}
			nChanged, e := n.archive.IndexStep(ctx)
			if e == nil && nChanged < 1000 {
				lastCleanIndexSig = sqliteFileSignature(recordsDBPath)
			}
			return processing.Result{Changed: nChanged, More: nChanged >= 1000, Detail: "Archive index updated"}, e
		}); err != nil {
			return err
		}
		if err = register("media", "Media availability", "local", "inventory", time.Minute, 10*time.Minute, func(ctx context.Context, _ json.RawMessage) (processing.Result, error) {
			path := filepath.Join(cfg.DataDir, "archive-media-manifest.json")
			_, e := n.archive.WriteMediaManifest(ctx, path, 0)
			if e != nil {
				return processing.Result{}, e
			}
			v, e := n.archive.LoadMediaManifest(path)
			return processing.Result{Detail: "Media catalog refreshed", Changed: v.Available}, e
		}); err != nil {
			return err
		}
	}

	if cfg.Workers && cfg.ArchivePath != "" {
		var lastCleanProjectSig string
		for _, v := range []struct {
			id, label, kind, group string
			interval, timeout      time.Duration
		}{
			{"project", "Timeline projection", "source", "derived", 15 * time.Second, 15 * time.Minute},
			{"import-results", "Existing transcripts and summaries", "local", "maintenance", time.Minute, 10 * time.Minute},
			{"discover", "Audio and video discovery", "local", "inventory", time.Minute, 10 * time.Minute},
			{"transcribe", "Transcription", "shared", "inference", time.Minute, 6 * time.Hour},
		} {
			operation := v.id
			if err = register(v.id, v.label, v.kind, v.group, v.interval, v.timeout, func(ctx context.Context, checkpoint json.RawMessage) (processing.Result, error) {
				if operation == "project" {
					sig := sqliteFileSignature(recordsDBPath)
					if sig != "" && sig == lastCleanProjectSig {
						return processing.Result{Checkpoint: checkpoint, Changed: 0, More: false, Detail: "0 records projected"}, nil
					}
					settings := n.app.ProcessingSettings(ctx, operation)
					res, err := p.Call(ctx, operation, checkpoint, settings)
					if err == nil && res.Changed == 0 && !res.More {
						lastCleanProjectSig = sqliteFileSignature(recordsDBPath)
					}
					return res, err
				}
				settings := n.app.ProcessingSettings(ctx, operation)
				return p.Call(ctx, operation, checkpoint, settings)
			}); err != nil {
				return err
			}
		}
	}
	runner.Completed = func(ctx context.Context, id string, result processing.Result) error {
		if strings.HasPrefix(id, "collect:") {
			if err := n.sources.Complete(ctx, strings.TrimPrefix(id, "collect:"), result); err != nil {
				return err
			}
			if result.Changed > 0 && n.archiveBridge != nil {
				_, _ = n.archiveBridge.PublishChanges(ctx)
			}
			return nil
		}
		if id == "project" && result.Changed > 0 && n.archiveBridge != nil {
			_, _ = n.archiveBridge.PublishChanges(ctx)
		}
		return nil
	}
	if err = register("source-health", "Source freshness", "local", "maintenance", time.Minute, time.Minute, func(ctx context.Context, _ json.RawMessage) (processing.Result, error) {
		for _, collector := range n.currentCollectors() {
			if collector.HeartbeatFile == "" {
				continue
			}
			root := cfg.ArchivePath
			if root == "" {
				continue
			}
			raw, e := os.ReadFile(filepath.Join(root, filepath.FromSlash(collector.HeartbeatFile)))
			if e != nil {
				continue
			}
			var status map[string]any
			if json.Unmarshal(raw, &status) != nil {
				continue
			}
			if heartbeat, ok := status["heartbeat"].(float64); ok && status["status"] == "ok" {
				detail := collector.HeartbeatDetail
				if detail == "" {
					detail = collector.Name + " connected"
				}
				_ = n.sources.Complete(ctx, collector.ID, processing.Result{
					CheckedAt: time.Unix(int64(heartbeat), 0).UTC().Format(time.RFC3339Nano),
					Detail:    detail,
				})
			}
		}
		sources, e := n.sources.List(ctx)
		if e != nil {
			return processing.Result{}, e
		}
		overdue := 0
		for _, source := range sources {
			if source.Freshness == "overdue" || source.Freshness == "awaiting-data" {
				overdue++
			}
		}
		return processing.Result{Detail: fmt.Sprintf("%d sources awaiting fresh evidence", overdue)}, nil
	}); err != nil {
		return err
	}

	n.processing = runner
	if _, err = n.reloadCollectors(ctx); err != nil {
		log.Printf("collectors reload skipped: %v", err)
	}
	n.processingDone = make(chan struct{})
	go func() { defer close(n.processingDone); runner.Run(ctx) }()
	return nil
}
