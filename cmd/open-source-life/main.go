package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/bundle"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
	run "github.com/open-source-life/open-source-life/internal/runtime"
	"github.com/open-source-life/open-source-life/internal/storage"
	"github.com/open-source-life/open-source-life/internal/wiki"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := mainRun(); err != nil {
		log.Fatal(err)
	}
}
func mainRun() error {
	command := "serve"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		command = args[0]
		args = args[1:]
	}
	mcpContextMode := false
	if command == "mcp" && len(args) > 0 && args[0] == "context" {
		mcpContextMode = true
		args = args[1:]
	}
	flags := flag.NewFlagSet("open-source-life "+command, flag.ContinueOnError)
	base, _ := os.UserConfigDir()
	dir := flags.String("data-dir", filepath.Join(base, "open-source-life"), "Application data directory")
	listen := flags.String("listen", os.Getenv("OSL_LISTEN"), "Listen address for plain HTTP (default 127.0.0.1:8080)")
	mode := flags.String("mode", os.Getenv("OSL_MODE"), "local or hosted (auto-detected when --domain is set)")
	domain := flags.String("domain", os.Getenv("OSL_DOMAIN"), "Custom domain for hosted server deployment with automatic HTTPS (e.g. life.example.com)")
	publicURL := flags.String("public-url", os.Getenv("OSL_PUBLIC_URL"), "Explicit public HTTPS origin URL (derived from --domain if omitted)")
	publicFlag := flags.Bool("public", false, "Allow anonymous read-only public access on this node (true/false; env OSL_PUBLIC)")
	autoTLSFlag := flags.Bool("auto-tls", false, "Enable automatic Let's Encrypt HTTPS for --domain (default true when --domain is set without --listen; env OSL_AUTO_TLS)")
	httpListen := flags.String("http-listen", os.Getenv("OSL_HTTP_LISTEN"), "HTTP listen address for ACME challenge and HTTPS redirect (default :80)")
	httpsListen := flags.String("https-listen", os.Getenv("OSL_HTTPS_LISTEN"), "HTTPS listen address for automatic TLS (default :443)")
	acmeEmail := flags.String("acme-email", os.Getenv("OSL_ACME_EMAIL"), "Optional contact email for Let's Encrypt certificates")
	archive := flags.String("archive", os.Getenv("OSL_ARCHIVE_PATH"), "Archive root")
	wikiDir := flags.String("wiki", os.Getenv("OSL_WIKI_PATH"), "Wiki folder (Obsidian-compatible directory)")
	clusterKey := flags.String("cluster-key", os.Getenv("OSL_CLUSTER_KEY"), "Shared mesh cluster key")
	nodeName := flags.String("node-name", os.Getenv("OSL_NODE_NAME"), "Human-friendly name for this node")
	peers := flags.String("peers", os.Getenv("OSL_PEERS"), "Comma-separated mesh peer URLs")
	workers := flags.Bool("workers", os.Getenv("OSL_WORKERS") == "1", "Run configured collectors and background workers")
	file := flags.String("file", "", "Operation/definition JSON, backup, or node bundle ZIP path")
	importFile := flags.String("import", os.Getenv("OSL_IMPORT"), "Auto-import node bundle ZIP on first boot into an empty data directory (env OSL_IMPORT)")
	exportFormat := flags.String("format", "node", "Export format: node (full deployable bundle) or data (public JSONL/CSV)")
	force := flags.Bool("force", false, "Overwrite an existing data directory during import")
	mcpURL := flags.String("url", os.Getenv("OSL_URL"), "Server URL for mcp bridge mode (defaults to local service-url if running)")
	mcpToken := flags.String("token", os.Getenv("OSL_AGENT_TOKEN"), "Agent or owner Bearer token for mcp")
	mcpCredentials := flags.String("credentials", "", "Private JSON credentials file containing token (and optional url) for mcp")
	mcpOwner := flags.Bool("owner", false, "Authenticate mcp as local owner (reads private widget-token when bridging locally)")
	mcpDirect := flags.Bool("direct", false, "Run mcp directly against local SQLite/archive without bridging to service-url")
	mcpReadOnly := flags.Bool("read-only", false, "Restrict mcp session to public read-only access")
	mcpProfile := flags.String("profile", os.Getenv("OSL_MCP_PROFILE"), "MCP tool profile: full (default), wiki, or metrics")
	mcpQuery := flags.String("query", "", "Optional focus query for `mcp context`")
	mcpMaxChars := flags.Int("max-chars", 12000, "Max character budget for `mcp context`")
	if err := flags.Parse(args); err != nil {
		return err
	}
	seenFlags := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { seenFlags[f.Name] = true })

	resolvedMode := strings.TrimSpace(*mode)
	if resolvedMode == "" {
		if strings.TrimSpace(*domain) != "" || strings.HasPrefix(strings.TrimSpace(*publicURL), "https://") {
			resolvedMode = "hosted"
		} else {
			resolvedMode = "local"
		}
	}
	resolvedListen := strings.TrimSpace(*listen)
	if resolvedListen == "" {
		resolvedListen = "127.0.0.1:8080"
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if command == "serve" {
		var publicOpt *bool
		if seenFlags["public"] {
			v := *publicFlag
			publicOpt = &v
		} else if envPub, err := parseOptionalBool(os.Getenv("OSL_PUBLIC")); err != nil {
			return fmt.Errorf("OSL_PUBLIC: %w", err)
		} else {
			publicOpt = envPub
		}
		autoTLS := false
		if seenFlags["auto-tls"] {
			autoTLS = *autoTLSFlag
		} else if envTLS, err := parseOptionalBool(os.Getenv("OSL_AUTO_TLS")); err != nil {
			return fmt.Errorf("OSL_AUTO_TLS: %w", err)
		} else if envTLS != nil {
			autoTLS = *envTLS
		} else if strings.TrimSpace(*domain) != "" && !seenFlags["listen"] && strings.TrimSpace(os.Getenv("OSL_LISTEN")) == "" {
			autoTLS = true
		}
		var peerList []string
		if *peers != "" {
			peerList = []string{*peers}
		}
		s, err := run.Start(ctx, run.Config{
			Workers:            *workers,
			DataDir:            *dir,
			Listen:             resolvedListen,
			Mode:               resolvedMode,
			Domain:             strings.TrimSpace(*domain),
			AutoTLS:            autoTLS,
			HTTPListen:         strings.TrimSpace(*httpListen),
			HTTPSListen:        strings.TrimSpace(*httpsListen),
			ACMEEmail:          strings.TrimSpace(*acmeEmail),
			Public:             publicOpt,
			ArchivePath:        *archive,
			WikiPath:      strings.TrimSpace(*wikiDir),
			PublicURL:          strings.TrimSpace(*publicURL),
			OwnerEmail:         os.Getenv("OSL_OWNER_EMAIL"),
			GoogleClientID:     os.Getenv("OSL_GOOGLE_CLIENT_ID"),
			GoogleClientSecret: os.Getenv("OSL_GOOGLE_CLIENT_SECRET"),
			ClusterKey:         *clusterKey,
			NodeName:           *nodeName,
			Peers:              peerList,
			ImportPath:         strings.TrimSpace(*importFile),
		})
		if err != nil {
			return err
		}
		fmt.Println("open-source-life:", s.URL)
		if s.App.Mesh != nil {
			fmt.Println("Node ID:", s.App.Mesh.NodeID())
		}
		visibility := "private"
		if s.App.IsPublic() {
			visibility = "public"
		}
		fmt.Println("Visibility:", visibility)
		if resolvedMode == "local" {
			fmt.Println("Owner access:", s.BootstrapURL)
		} else if os.Getenv("OSL_GOOGLE_CLIENT_ID") == "" {
			fmt.Println("Owner sign-in key:", filepath.Join(*dir, "private", "cluster-key"))
		}
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return s.Close(shutdown)
	}
	if command == "import" {
		path := strings.TrimSpace(*file)
		if path == "" {
			path = strings.TrimSpace(*importFile)
		}
		if path == "" && flags.NArg() > 0 {
			path = strings.TrimSpace(flags.Arg(0))
		}
		if path == "" {
			return fmt.Errorf("--file required (path to node bundle .zip)")
		}
		res, err := bundle.Import(ctx, bundle.ImportOptions{
			BundlePath:    path,
			DataDir:       *dir,
			ArchivePath:   *archive,
			WikiDir:       strings.TrimSpace(*wikiDir),
			CollectorsDir: processing.CollectorDir(*dir),
			ClusterKey:    *clusterKey,
			Force:         *force,
		})
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(res)
	}
	if command == "compact" {
		s, err := storage.Open(ctx, *dir)
		if err != nil {
			return err
		}
		defer s.Close()
		a, err := app.New(ctx, s, resolvedMode)
		if err != nil {
			return err
		}
		node, err := mesh.New(mesh.Config{
			DB:         s.DB,
			KeyDir:     filepath.Join(*dir, "private"),
			NodeID:     a.Meta(ctx, "node_id"),
			NodeName:   *nodeName,
			ClusterKey: *clusterKey,
		})
		if err != nil {
			return err
		}
		report, err := node.CompactStorage(ctx, filepath.Join(s.Dir, "open-source-life.sqlite"))
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	if command == "verify" {
		if *mcpURL != "" {
			report, err := mesh.VerifyRemoteLog(ctx, &http.Client{Timeout: 30 * time.Second}, *mcpURL)
			if err != nil {
				return err
			}
			_ = json.NewEncoder(os.Stdout).Encode(report)
			if !report.OK {
				return fmt.Errorf("log verification failed (%d errors)", len(report.Errors))
			}
			return nil
		}
		s, err := storage.Open(ctx, *dir)
		if err != nil {
			return err
		}
		defer s.Close()
		a, err := app.New(ctx, s, resolvedMode)
		if err != nil {
			return err
		}
		node, err := mesh.New(mesh.Config{
			DB:         s.DB,
			KeyDir:     filepath.Join(*dir, "private"),
			NodeID:     a.Meta(ctx, "node_id"),
			NodeName:   *nodeName,
			ClusterKey: *clusterKey,
		})
		if err != nil {
			return err
		}
		report, err := node.Verify(ctx)
		if err != nil {
			return err
		}
		_ = json.NewEncoder(os.Stdout).Encode(report)
		if !report.OK {
			return fmt.Errorf("log verification failed (%d errors)", len(report.Errors))
		}
		return nil
	}
	if command == "mcp" {
		ctxFormat := "markdown"
		if seenFlags["format"] {
			ctxFormat = *exportFormat
		}
		return runMCP(ctx, mcpOptions{
			DataDir:     *dir,
			Mode:        resolvedMode,
			ArchivePath: *archive,
			WikiPath:    strings.TrimSpace(*wikiDir),
			PublicURL:   strings.TrimSpace(*publicURL),
			EndpointURL: *mcpURL,
			Token:       *mcpToken,
			Credentials: *mcpCredentials,
			Profile:     strings.TrimSpace(*mcpProfile),
			Owner:       *mcpOwner,
			Direct:      *mcpDirect,
			ReadOnly:    *mcpReadOnly,
			ContextMode: mcpContextMode,
			Query:       *mcpQuery,
			MaxChars:    *mcpMaxChars,
			Format:      ctxFormat,
		}, os.Stdin, os.Stdout)
	}
	if command == "index" || command == "media-manifest" {
		a, err := ingest.Open(*archive)
		if err != nil {
			return err
		}
		defer a.Close()
		if command == "media-manifest" {
			path := *file
			if path == "" {
				path = filepath.Join(*dir, "archive-media-manifest.json")
			}
			summary, err := a.WriteMediaManifest(ctx, path, 32<<20)
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(model.Object{"records": summary})
		}
		if err = a.AttachSearchIndex(filepath.Join(*dir, "archive-index.sqlite")); err != nil {
			return err
		}
		if err = a.BuildSearchIndex(ctx, func(p ingest.IndexProgress) { fmt.Println(app.JSON(p)) }); err == nil {
			err = a.BuildOverviewCache(ctx, func(count int64) { fmt.Printf("Overview: %d indexed\n", count) })
		}
		return err
	}
	s, err := storage.Open(ctx, *dir)
	if err != nil {
		return err
	}
	defer s.Close()
	a, err := app.New(ctx, s, resolvedMode)
	if err != nil {
		return err
	}
	switch command {
	case "backup":
		if *file == "" {
			return fmt.Errorf("--file required")
		}
		return s.Backup(ctx, *file)
	case "definitions":
		r, err := a.Registry(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(r)
	case "operation":
		raw, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		var op model.Operation
		if err = json.Unmarshal(raw, &op); err != nil {
			return err
		}
		r, err := a.Apply(ctx, op)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(r)
	case "export":
		format := strings.ToLower(strings.TrimSpace(*exportFormat))
		if format == "data" {
			r, err := a.CreateExport(ctx, model.Object{"kind": "data"})
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(r)
		}
		prepare := func(ctx context.Context) error {
			wDir := strings.TrimSpace(*wikiDir)
			if wDir == "" {
				wDir = a.Meta(ctx, wiki.MetaWikiDirKey)
			}
			if wDir == "" {
				wDir = filepath.Join(s.Dir, "wiki")
			}
			if ws, err := wiki.New(wiki.Config{
				DB:       s.DB,
				RootDir:  wDir,
				BlobsDir: filepath.Join(s.Dir, "wiki-blobs"),
			}); err == nil {
				_, _ = ws.Scan(ctx)
			}
			return nil
		}
		if outFile := strings.TrimSpace(*file); outFile != "" {
			m, err := bundle.Export(ctx, bundle.ExportOptions{
				ExportID:      app.ID(),
				CreatedAt:     app.Now(),
				DB:            s.DB,
				DataDir:       s.Dir,
				ArchivePath:   *archive,
				CollectorsDir: processing.CollectorDir(s.Dir),
				OutputPath:    outFile,
				Prepare:       prepare,
			})
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(m)
		}
		a.NodeExport = func(ctx context.Context, id, created, outputPath string) (model.Object, error) {
			m, err := bundle.Export(ctx, bundle.ExportOptions{
				ExportID:      id,
				CreatedAt:     created,
				DB:            s.DB,
				DataDir:       s.Dir,
				ArchivePath:   *archive,
				CollectorsDir: processing.CollectorDir(s.Dir),
				OutputPath:    outputPath,
				Prepare:       prepare,
			})
			if err != nil {
				return nil, err
			}
			var out model.Object
			raw, _ := json.Marshal(m)
			_ = json.Unmarshal(raw, &out)
			return out, nil
		}
		r, err := a.CreateExport(ctx, model.Object{"kind": "node"})
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(r)
	default:
		return fmt.Errorf("commands: serve, verify, mcp, index, media-manifest, backup, definitions, operation, export, import")
	}
}

func parseOptionalBool(raw string) (*bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return nil, nil
	case "1", "true", "yes", "on":
		v := true
		return &v, nil
	case "0", "false", "no", "off":
		v := false
		return &v, nil
	default:
		return nil, fmt.Errorf("expected true or false, got %q", raw)
	}
}
