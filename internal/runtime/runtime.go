// Package runtime runs a universal Open Source Life node across Linux, macOS, Docker, and desktop.
package runtime

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/bundle"
	"github.com/open-source-life/open-source-life/internal/httpapi"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
	"github.com/open-source-life/open-source-life/internal/storage"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

type Config struct {
	DataDir, Listen, Mode, ArchivePath, WikiPath, PublicURL, OwnerEmail, GoogleClientID, GoogleClientSecret string
	Domain       string
	AutoTLS      bool
	HTTPListen   string
	HTTPSListen  string
	ACMEEmail    string
	Public       *bool
	ClusterKey   string
	NodeName     string
	Peers        []string
	Workers      bool
	ImportPath   string
	MediaMaxSize int64
}

type nodeInstance struct {
	vaultID         string
	dataDir         string
	archivePath     string
	collectorsDir   string
	cancel          context.CancelFunc
	app             *app.App
	wiki            *wiki.Store
	archive         *ingest.Archive
	archiveBridge   *ArchiveBridge
	collectorBridge *CollectorBridge
	embeddings      *embeddingsBridge
	processing      *processing.Runner
	sources         *processing.Sources
	process         *processing.Process
	processingDone  chan struct{}
	collectorsMu    sync.Mutex
	collectors      []processing.CollectorConfig
	workersEnabled  bool
	refreshWidget   func()
	handler         http.Handler
}

func (n *nodeInstance) close() {
	if n == nil {
		return
	}
	if n.cancel != nil {
		n.cancel()
	}
	if n.app != nil {
		n.app.Close()
	}
	if n.processingDone != nil {
		<-n.processingDone
	}
	if n.archive != nil {
		n.archive.Close()
	}
	if n.app != nil && n.app.Store != nil {
		_ = n.app.Store.Close()
	}
}

type vaultAPIAdapter struct {
	s *Service
}

func (v vaultAPIAdapter) List(ctx context.Context) (model.VaultsState, error) {
	return v.s.Vaults(ctx)
}
func (v vaultAPIAdapter) Create(ctx context.Context, name string, switchNow bool) (model.VaultsState, error) {
	return v.s.CreateVault(ctx, name, switchNow)
}
func (v vaultAPIAdapter) Switch(ctx context.Context, id string) (model.VaultsState, error) {
	return v.s.SwitchVault(ctx, id)
}
func (v vaultAPIAdapter) Rename(ctx context.Context, id, name string) (model.VaultsState, error) {
	return v.s.RenameVault(ctx, id, name)
}
func (v vaultAPIAdapter) Delete(ctx context.Context, id string) (model.VaultsState, error) {
	return v.s.DeleteVault(ctx, id)
}

type Service struct {
	URL, BootstrapURL string
	App               *app.App
	Wiki              *wiki.Store
	Processing        *processing.Runner
	Sources           *processing.Sources

	cfg           Config
	origin        string
	rootCtx       context.Context
	cancel        context.CancelFunc
	once          sync.Once
	lock          *os.File
	auth          *auth.Manager
	server        *http.Server
	httpServer    *http.Server
	vaultMu       sync.Mutex
	stateMu       sync.RWMutex
	current       *nodeInstance
	activeHandler atomic.Pointer[http.Handler]
}

func Start(parent context.Context, cfg Config) (*Service, error) {
	if cfg.Domain != "" {
		domain, err := NormalizeDomain(cfg.Domain)
		if err != nil {
			return nil, err
		}
		cfg.Domain = domain
		if cfg.Mode == "" {
			cfg.Mode = "hosted"
		}
		if cfg.Mode != "hosted" {
			return nil, fmt.Errorf("custom domain %q requires hosted mode", cfg.Domain)
		}
		if cfg.PublicURL == "" {
			cfg.PublicURL = "https://" + cfg.Domain
		}
	}
	if cfg.AutoTLS && cfg.Domain == "" {
		if cfg.PublicURL != "" {
			if u, err := url.Parse(cfg.PublicURL); err == nil && u.Scheme == "https" && u.Port() == "" {
				if domain, derr := NormalizeDomain(u.Hostname()); derr == nil {
					cfg.Domain = domain
				}
			}
		}
		if cfg.Domain == "" {
			return nil, fmt.Errorf("automatic HTTPS requires --domain (or OSL_DOMAIN)")
		}
	}
	if cfg.Mode == "" {
		cfg.Mode = "local"
	}
	if cfg.Mode != "local" && cfg.Mode != "hosted" {
		return nil, fmt.Errorf("mode must be local or hosted")
	}
	if cfg.Mode == "hosted" && cfg.PublicURL == "" {
		return nil, fmt.Errorf("hosted mode requires --domain your-domain.com (or OSL_DOMAIN / OSL_PUBLIC_URL)")
	}
	if cfg.DataDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		cfg.DataDir = filepath.Join(base, "open-source-life")
	}
	absolute, absErr := filepath.Abs(cfg.DataDir)
	if absErr != nil {
		return nil, absErr
	}
	cfg.DataDir = absolute
	if cfg.ArchivePath == "" {
		cfg.ArchivePath = filepath.Join(cfg.DataDir, "archive")
	}
	if !cfg.AutoTLS {
		if cfg.Listen == "" {
			cfg.Listen = "127.0.0.1:8080"
		}
		host, _, err := net.SplitHostPort(cfg.Listen)
		if err != nil {
			return nil, err
		}
		if cfg.Mode == "local" && (net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback()) {
			return nil, fmt.Errorf("local mode requires a loopback IP")
		}
	}
	lock, err := lockDataDir(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if importPath := strings.TrimSpace(cfg.ImportPath); importPath != "" {
		dbFile := filepath.Join(cfg.DataDir, "open-source-life.sqlite")
		if _, statErr := os.Stat(dbFile); os.IsNotExist(statErr) {
			if _, impErr := bundle.Import(parent, bundle.ImportOptions{
				BundlePath:    importPath,
				DataDir:       cfg.DataDir,
				ArchivePath:   cfg.ArchivePath,
				WikiDir:       cfg.WikiPath,
				CollectorsDir: processing.CollectorDir(cfg.DataDir),
				ClusterKey:    cfg.ClusterKey,
			}); impErr != nil {
				lock.Close()
				return nil, fmt.Errorf("auto-import bundle %s: %w", importPath, impErr)
			}
		}
	}

	ctx, cancel := context.WithCancel(parent)
	s := &Service{cfg: cfg, rootCtx: ctx, cancel: cancel, lock: lock}
	cleanup := func(err error) (*Service, error) { s.Close(context.Background()); return nil, err }

	manager, err := auth.New(auth.Config{
		Mode:               cfg.Mode,
		DataDir:            filepath.Join(cfg.DataDir, "private"),
		PublicURL:          cfg.PublicURL,
		OwnerEmail:         cfg.OwnerEmail,
		GoogleClientID:     cfg.GoogleClientID,
		GoogleClientSecret: cfg.GoogleClientSecret,
	})
	if err != nil {
		return cleanup(err)
	}
	s.auth = manager

	var (
		listener      net.Listener
		httpListener  net.Listener
		autoTLSConfig *tls.Config
		httpHandler   http.Handler
	)
	closeListeners := func() {
		if listener != nil {
			listener.Close()
		}
		if httpListener != nil {
			httpListener.Close()
		}
	}
	if cfg.AutoTLS {
		httpsAddr := cfg.HTTPSListen
		if httpsAddr == "" {
			httpsAddr = ":443"
		}
		httpAddr := cfg.HTTPListen
		if httpAddr == "" {
			httpAddr = ":80"
		}
		email := cfg.ACMEEmail
		if email == "" {
			email = cfg.OwnerEmail
		}
		_, tlsCfg, redirectHandler, tlsErr := newAutoTLS(cfg.Domain, filepath.Join(cfg.DataDir, "private", "certs"), email)
		if tlsErr != nil {
			return cleanup(tlsErr)
		}
		listener, err = net.Listen("tcp", httpsAddr)
		if err != nil {
			return cleanup(fmt.Errorf("listen HTTPS %s: %w", httpsAddr, err))
		}
		httpListener, err = net.Listen("tcp", httpAddr)
		if err != nil {
			listener.Close()
			return cleanup(fmt.Errorf("listen HTTP %s: %w", httpAddr, err))
		}
		autoTLSConfig = tlsCfg
		httpHandler = redirectHandler
		s.URL = cfg.PublicURL
	} else {
		listener, err = net.Listen("tcp", cfg.Listen)
		if err != nil {
			return cleanup(err)
		}
		s.URL = "http://" + listener.Addr().String()
	}
	origin := s.URL
	if cfg.Mode == "hosted" {
		origin = cfg.PublicURL
	}
	s.origin = origin
	if err = manager.SetOrigin(origin); err != nil {
		closeListeners()
		return cleanup(err)
	}
	s.BootstrapURL = manager.BootstrapURL(s.URL)
	if cfg.Mode == "local" {
		if err = os.WriteFile(filepath.Join(cfg.DataDir, "service-url"), []byte(s.URL+"\n"), 0600); err != nil {
			closeListeners()
			return cleanup(err)
		}
	}

	// Open the active vault from vaults.json (defaults to "default" at cfg.DataDir).
	reg, err := s.loadVaultRegistryLocked()
	if err != nil {
		closeListeners()
		return cleanup(err)
	}
	initial, err := s.openNode(reg.ActiveID)
	if err != nil {
		closeListeners()
		return cleanup(err)
	}
	s.installNode(initial)

	dynamicHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ptr := s.activeHandler.Load(); ptr != nil {
			(*ptr).ServeHTTP(w, r)
			return
		}
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	})

	s.server = &http.Server{
		Handler:           dynamicHandler,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	if cfg.AutoTLS {
		s.server.TLSConfig = autoTLSConfig
		s.httpServer = &http.Server{
			Handler:           httpHandler,
			BaseContext:       func(net.Listener) context.Context { return ctx },
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       90 * time.Second,
			MaxHeaderBytes:    32 << 10,
		}
		go func() { s.httpServer.Serve(httpListener) }()
		go func() { s.server.ServeTLS(listener, "", "") }()
	} else {
		go func() { s.server.Serve(listener) }()
	}

	go func() {
		<-ctx.Done()
		stop, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		s.Close(stop)
	}()
	return s, nil
}

func (s *Service) openNode(vaultID string) (*nodeInstance, error) {
	dataDir, archivePath, wikiPath, keyDir := s.vaultPaths(vaultID)
	nodeCtx, nodeCancel := context.WithCancel(s.rootCtx)
	n := &nodeInstance{
		vaultID:     vaultID,
		dataDir:     dataDir,
		archivePath: archivePath,
		cancel:      nodeCancel,
	}
	fail := func(err error) (*nodeInstance, error) {
		n.close()
		return nil, err
	}

	st, err := storage.Open(nodeCtx, dataDir)
	if err != nil {
		return fail(err)
	}
	n.app, err = app.New(nodeCtx, st, s.cfg.Mode)
	if err != nil {
		st.Close()
		return fail(err)
	}
	if s.cfg.Public != nil {
		if err = n.app.SetPublic(nodeCtx, *s.cfg.Public); err != nil {
			return fail(err)
		}
	}

	recordsDBPath, err := ensureRecordsDB(archivePath)
	if err != nil {
		return fail(err)
	}
	n.archive, err = ingest.Open(archivePath)
	if err != nil {
		return fail(err)
	}
	if err = n.archive.AttachSearchIndex(filepath.Join(dataDir, "archive-index.sqlite")); err != nil {
		return fail(err)
	}
	if _, err = n.archive.LoadMediaManifest(filepath.Join(dataDir, "archive-media-manifest.json")); err != nil && !os.IsNotExist(err) {
		return fail(fmt.Errorf("load archive media manifest: %w", err))
	}
	for _, d := range n.archive.Streams() {
		if err = n.app.StoreDefinition(nodeCtx, d); err != nil {
			return fail(err)
		}
	}
	n.archiveBridge = newArchiveBridge(n.app, n.archive, recordsDBPath)

	wikiDir := wikiPath
	if wikiDir == "" {
		wikiDir = n.app.Meta(nodeCtx, wiki.MetaWikiDirKey)
	}
	if wikiDir == "" {
		wikiDir = filepath.Join(dataDir, "wiki")
	}
	n.wiki, err = wiki.New(wiki.Config{
		DB:       n.app.Store.DB,
		RootDir:  wikiDir,
		BlobsDir: filepath.Join(dataDir, "wiki-blobs"),
		OnChange: n.app.NotifyWikiChanged,
	})
	if err != nil {
		return fail(err)
	}

	if n.archive != nil {
		n.app.SourceExport = func(ctx context.Context, selection model.Object, current, history io.Writer) (model.Object, error) {
			q := ingest.Query{Undated: selection["scope"] == "undated", DatedOnly: selection["scope"] == "dated"}
			if include, ok := selection["include_history"].(bool); ok && !include {
				q.NoHistory = true
			}
			if start, ok := selection["start"].(string); ok {
				parsed, e := time.Parse(time.RFC3339Nano, start)
				if e != nil {
					return nil, e
				}
				q.Start = parsed
			}
			if end, ok := selection["end"].(string); ok {
				parsed, e := time.Parse(time.RFC3339Nano, end)
				if e != nil {
					return nil, e
				}
				q.End = parsed
			}
			if streams, ok := selection["streams"]; ok {
				raw, _ := json.Marshal(streams)
				json.Unmarshal(raw, &q.Streams)
			}
			checkpoints, e := n.archive.ExportSnapshot(ctx, q, current, history)
			return model.Object{"included": true, "source_checkpoints": checkpoints, "row_grain": "archive.jsonl grain distinguishes current record versus retained revision", "media_included": false}, e
		}
	}

	collectorsDir := processing.CollectorDir(dataDir)
	n.collectorsDir = collectorsDir
	n.collectorBridge = newCollectorBridge(n.app, collectorsDir, func(ctx context.Context) error {
		_, err := n.reloadCollectors(ctx)
		return err
	})
	n.embeddings = newEmbeddingsBridge(n.app, n.wiki, n.archive, n.collectorBridge)
	n.app.Embeddings = n.embeddings.engine

	clusterKey := ""
	peers := []string(nil)
	if vaultID == defaultVaultID {
		clusterKey = s.cfg.ClusterKey
		peers = s.cfg.Peers
	}
	meshNode, err := mesh.New(mesh.Config{
		DB:         n.app.Store.DB,
		KeyDir:     keyDir,
		NodeID:     n.app.Meta(nodeCtx, "node_id"),
		NodeName:   s.cfg.NodeName,
		ClusterKey: clusterKey,
		SelfURL:    s.origin,
		IsPublic:   n.app.IsPublic,
		SetPublic:  n.app.SetPublic,
		ApplyOp: func(ctx context.Context, op mesh.Op) error {
			switch op.Kind {
			case mesh.KindArchivePut:
				return n.archiveBridge.ApplyOp(ctx, op)
			case mesh.KindCollectorFile:
				return n.collectorBridge.ApplyFileOp(ctx, op)
			case mesh.KindCollectorSecret:
				err := n.collectorBridge.ApplySecretOp(ctx, op)
				if err == nil && (op.EntityID == openaiSecretID || op.EntityID == proxySecretID) && n.embeddings != nil {
					n.embeddings.engine.ClearQueryCache()
					n.embeddings.Trigger()
				}
				return err
			case mesh.KindWikiFile:
				return n.wiki.ApplyMeshOp(ctx, op)
			default:
				return n.app.ApplyMeshOp(ctx, op)
			}
		},
		HasBlob:  n.wiki.HasBlob,
		SaveBlob: n.wiki.SaveBlob,
		OpenBlob: func(_ context.Context, sha string) (io.ReadCloser, error) {
			f, _, err := n.wiki.OpenBlob(sha)
			return f, err
		},
	})
	if err != nil {
		return fail(err)
	}
	n.app.Mesh = meshNode
	n.wiki.SetMeshHooks(meshNode.NextHLC, func(ctx context.Context, hlc, entityID string, payload wiki.FilePayload) {
		_, _ = meshNode.RecordLocalWithHLC(ctx, hlc, mesh.KindWikiFile, entityID, payload)
	})

	vaultCfg := s.cfg
	vaultCfg.DataDir = dataDir
	vaultCfg.ArchivePath = archivePath
	vaultCfg.WikiPath = wikiDir
	if err = n.startProcessing(nodeCtx, vaultCfg); err != nil {
		return fail(err)
	}

	n.app.NodeExport = func(ctx context.Context, id, created, outputPath string) (model.Object, error) {
		m, err := bundle.Export(ctx, bundle.ExportOptions{
			ExportID:      id,
			CreatedAt:     created,
			DB:            n.app.Store.DB,
			DataDir:       dataDir,
			ArchivePath:   archivePath,
			CollectorsDir: n.collectorsDir,
			OutputPath:    outputPath,
			Prepare: func(ctx context.Context) error {
				if n.wiki != nil {
					_, _ = n.wiki.Scan(ctx)
				}
				if n.archiveBridge != nil {
					_, _ = n.archiveBridge.PublishChanges(ctx)
				}
				if n.collectorBridge != nil {
					_, _ = n.collectorBridge.PublishFiles(ctx)
				}
				return nil
			},
		})
		if err != nil {
			return nil, err
		}
		var out model.Object
		raw, _ := json.Marshal(m)
		_ = json.Unmarshal(raw, &out)
		return out, nil
	}

	api := &httpapi.API{
		Processing:                n.processing,
		Sources:                   n.sources,
		CollectorsDir:             n.collectorsDir,
		ReloadCollectors:          n.reloadCollectors,
		PublishCollectors:         func(ctx context.Context) error { _, err := n.collectorBridge.PublishFiles(ctx); return err },
		CollectorSecretKeys:       n.collectorBridge.SecretKeys,
		SuggestedCollectorSecrets: n.collectorBridge.SuggestedSecrets,
		SaveCollectorSecrets:      n.collectorBridge.SaveSecrets,
		ImportBundle: func(ctx context.Context, path string) (bundle.ImportResult, error) {
			wikiRoot := ""
			if n.wiki != nil {
				wikiRoot = n.wiki.RootDir()
			}
			return bundle.Import(ctx, bundle.ImportOptions{
				BundlePath:    path,
				DataDir:       dataDir,
				ArchivePath:   archivePath,
				WikiDir:       wikiRoot,
				CollectorsDir: n.collectorsDir,
				DB:            n.app.Store.DB,
				AfterImport: func(ctx context.Context) error {
					if n.archive != nil {
						_ = n.archive.RefreshSources(ctx)
						for _, d := range n.archive.Streams() {
							_ = n.app.StoreDefinition(ctx, d)
						}
						if gen, err := n.archive.Generation(ctx); err == nil && gen != "" {
							_ = n.app.ObserveSource(ctx, gen)
						}
					}
					_, _ = n.reloadCollectors(ctx)
					if n.app.Mesh != nil {
						n.app.Mesh.ObserveDB(ctx)
					}
					n.app.Notify()
					return nil
				},
			})
		},
		Vaults:       vaultAPIAdapter{s: s},
		Embeddings:   n.embeddings,
		App:          n.app,
		Auth:         s.auth,
		Archive:      n.archive,
		Wiki:         n.wiki,
		MediaMaxSize: s.cfg.MediaMaxSize,
		PublicURL:    s.cfg.PublicURL,
	}
	n.handler = api.Handler()

	go observeArchive(nodeCtx, n.app, n.archive, n.archiveBridge)
	go n.wiki.Observe(nodeCtx)
	go n.collectorBridge.Observe(nodeCtx)
	go n.embeddings.Observe(nodeCtx)
	meshNode.Start(nodeCtx, peers...)
	n.refreshWidget = startWidgetSync(nodeCtx, s.cfg, n.app, n.archive, s.auth, s.URL)
	return n, nil
}

func (s *Service) installNode(n *nodeInstance) {
	s.stateMu.Lock()
	s.current = n
	s.App = n.app
	s.Wiki = n.wiki
	s.Processing = n.processing
	s.Sources = n.sources
	s.stateMu.Unlock()

	h := n.handler
	s.activeHandler.Store(&h)

	// Accept either the active vault's cluster key or the root cluster key for owner sign-in.
	rootKeyPath := filepath.Join(s.cfg.DataDir, "private", "cluster-key")
	s.auth.SetOwnerKeyCheck(func(candidate string) bool {
		if n.app != nil && n.app.Mesh != nil && n.app.Mesh.CheckClusterKey(candidate) {
			return true
		}
		if raw, err := os.ReadFile(rootKeyPath); err == nil {
			key := strings.TrimSpace(string(raw))
			return len(candidate) > 0 && len(candidate) == len(key) && subtle.ConstantTimeCompare([]byte(candidate), []byte(key)) == 1
		}
		return false
	})
}

func (s *Service) Close(ctx context.Context) error {
	var err error
	s.once.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		if s.server != nil {
			err = s.server.Shutdown(ctx)
		}
		if s.httpServer != nil {
			if httpErr := s.httpServer.Shutdown(ctx); err == nil {
				err = httpErr
			}
		}
		s.vaultMu.Lock()
		cur := s.current
		s.current = nil
		s.vaultMu.Unlock()
		if cur != nil {
			cur.close()
		}
		if s.lock != nil {
			s.lock.Close()
		}
	})
	return err
}
