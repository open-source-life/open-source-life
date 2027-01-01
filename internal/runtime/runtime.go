// Package runtime runs a universal Open Source Life node across Linux, macOS, Docker, and desktop.
package runtime

import (
	"context"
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
	dataDir         string
	archivePath     string
	collectorsDir   string
	ctx             context.Context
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
	if n.archiveBridge != nil {
		n.archiveBridge.Close()
	}
	if n.archive != nil {
		n.archive.Close()
	}
	if n.app != nil && n.app.Store != nil {
		_ = n.app.Store.Close()
	}
}

type Service struct {
	URL, BootstrapURL string
	App               *app.App
	Wiki              *wiki.Store
	Processing        *processing.Runner
	Sources           *processing.Sources

	cfg        Config
	origin     string
	rootCtx    context.Context
	cancel     context.CancelFunc
	once       sync.Once
	lock       *os.File
	auth       *auth.Manager
	server     *http.Server
	httpServer *http.Server
	current    *nodeInstance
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

	node, err := s.openNode()
	if err != nil {
		closeListeners()
		return cleanup(err)
	}
	s.current = node
	s.App = node.app
	s.Wiki = node.wiki
	s.Processing = node.processing
	s.Sources = node.sources
	s.auth.SetOwnerKeyCheck(func(candidate string) bool {
		return node.app != nil && node.app.Mesh != nil && node.app.Mesh.CheckClusterKey(candidate)
	})

	s.server = &http.Server{
		Handler:           node.handler,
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

	// Publish service-url atomically only after the HTTP server is wired and
	// serving, so local clients never race against an unready socket.
	if cfg.Mode == "local" {
		if err = writeServiceURLAtomic(cfg.DataDir, s.URL); err != nil {
			return cleanup(err)
		}
	}

	// Start background observers, collectors, and mesh workers after HTTP is live
	// so initial UI and readiness requests hit zero startup SQLite contention.
	node.startBackground(s.cfg, s.auth, s.URL)

	go func() {
		<-ctx.Done()
		stop, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		s.Close(stop)
	}()
	return s, nil
}

func (s *Service) openNode() (*nodeInstance, error) {
	dataDir := s.cfg.DataDir
	archivePath := s.cfg.ArchivePath
	wikiPath := s.cfg.WikiPath
	keyDir := filepath.Join(dataDir, "private")
	nodeCtx, nodeCancel := context.WithCancel(s.rootCtx)
	n := &nodeInstance{
		dataDir:     dataDir,
		archivePath: archivePath,
		ctx:         nodeCtx,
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

	collectorsDir := processing.CollectorDir(dataDir)
	n.collectorsDir = collectorsDir
	n.collectorBridge = newCollectorBridge(n.app, collectorsDir, func(ctx context.Context) error {
		_, err := n.reloadCollectors(ctx)
		return err
	})
	n.embeddings = newEmbeddingsBridge(n.app, n.wiki, n.archive, n.collectorBridge)
	n.app.Embeddings = n.embeddings.engine

	applyOneOp := func(ctx context.Context, op mesh.Op) error {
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
	}

	meshNode, err := mesh.New(mesh.Config{
		DB:         n.app.Store.DB,
		KeyDir:     keyDir,
		NodeID:     n.app.Meta(nodeCtx, "node_id"),
		NodeName:   s.cfg.NodeName,
		ClusterKey: s.cfg.ClusterKey,
		SelfURL:    s.origin,
		IsPublic:  n.app.IsPublic,
		SetPublic: n.app.SetPublic,
		OnSyncPolicyChanged: func(ctx context.Context, reenabled []string) {
			if len(reenabled) == 0 {
				return
			}
			_, _ = n.app.PublishUnpublished(ctx, reenabled)
			var hasArchive, hasWiki, hasCollectors, hasPrefs bool
			for _, scope := range reenabled {
				switch {
				case scope == mesh.ScopeWiki:
					hasWiki = true
				case scope == mesh.ScopeCollectors:
					hasCollectors = true
				case scope == mesh.ScopePreferences:
					hasPrefs = true
				case strings.HasPrefix(scope, "archive."):
					hasArchive = true
				}
			}
			if hasArchive && n.archiveBridge != nil {
				n.archiveBridge.ResetSignature()
				_, _ = n.archiveBridge.PublishChanges(ctx)
			}
			if hasWiki && n.wiki != nil {
				_, _ = n.wiki.PublishUnpublished(ctx)
			}
			if hasCollectors && n.collectorBridge != nil {
				_, _ = n.collectorBridge.PublishFiles(ctx)
			}
			if (hasCollectors || hasPrefs) && n.collectorBridge != nil {
				_, _ = n.collectorBridge.PublishSecrets(ctx)
			}
		},
		ApplyOp: applyOneOp,
		ApplyOpsBatch: func(ctx context.Context, ops []mesh.Op) error {
			var archiveBatch []mesh.Op
			flushArchive := func() error {
				if len(archiveBatch) == 0 {
					return nil
				}
				err := n.archiveBridge.ApplyOps(ctx, archiveBatch)
				archiveBatch = archiveBatch[:0]
				return err
			}
			for _, op := range ops {
				if op.Kind == mesh.KindArchivePut {
					archiveBatch = append(archiveBatch, op)
					continue
				}
				if err := flushArchive(); err != nil {
					return err
				}
				if err := applyOneOp(ctx, op); err != nil {
					return err
				}
			}
			return flushArchive()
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

	nodeCfg := s.cfg
	nodeCfg.WikiPath = wikiDir
	if err = n.startProcessing(nodeCtx, nodeCfg); err != nil {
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
		Embeddings:   n.embeddings,
		App:          n.app,
		Auth:         s.auth,
		Archive:      n.archive,
		Wiki:         n.wiki,
		MediaMaxSize: s.cfg.MediaMaxSize,
		PublicURL:    s.cfg.PublicURL,
	}
	n.handler = api.Handler()
	return n, nil
}

func (n *nodeInstance) startBackground(cfg Config, authMgr *auth.Manager, serviceURL string) {
	if n == nil {
		return
	}
	if n.processing != nil {
		n.processingDone = make(chan struct{})
		go func() { defer close(n.processingDone); n.processing.Run(n.ctx) }()
	}
	go observeArchive(n.ctx, n.app, n.archive, n.archiveBridge)
	go n.wiki.Observe(n.ctx)
	go n.collectorBridge.Observe(n.ctx)
	go n.embeddings.Observe(n.ctx)
	go n.app.RunIntervalTimer(n.ctx)
	if n.app != nil && n.app.Mesh != nil {
		n.app.Mesh.Start(n.ctx, cfg.Peers...)
	}
	n.refreshWidget = startWidgetSync(n.ctx, cfg, n.app, n.archive, authMgr, serviceURL)
}

func writeServiceURLAtomic(dataDir, rawURL string) error {
	tmp, err := os.CreateTemp(dataDir, ".service-url-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err = tmp.WriteString(rawURL + "\n"); err == nil {
		err = tmp.Chmod(0600)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmpPath, filepath.Join(dataDir, "service-url"))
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
		if s.current != nil {
			s.current.close()
			s.current = nil
		}
		if s.lock != nil {
			s.lock.Close()
		}
	})
	return err
}
