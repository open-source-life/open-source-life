package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
	"github.com/open-source-life/open-source-life/internal/ingest"
	"github.com/open-source-life/open-source-life/internal/mcp"
	"github.com/open-source-life/open-source-life/internal/storage"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

type mcpOptions struct {
	DataDir     string
	Mode        string
	ArchivePath string
	WikiPath    string
	PublicURL   string
	EndpointURL string
	Token       string
	Credentials string
	Profile     string
	Owner       bool
	Direct      bool
	ReadOnly    bool
	ContextMode bool
	Query       string
	MaxChars    int
	Format      string
}

func runMCP(ctx context.Context, opts mcpOptions, in io.Reader, out io.Writer) error {
	token := strings.TrimSpace(opts.Token)
	endpointURL := strings.TrimSpace(opts.EndpointURL)

	if opts.Credentials != "" {
		raw, err := os.ReadFile(opts.Credentials)
		if err != nil {
			return fmt.Errorf("read credentials: %w", err)
		}
		var creds struct {
			Token string `json:"token"`
			URL   string `json:"url"`
		}
		if err := json.Unmarshal(raw, &creds); err != nil {
			return fmt.Errorf("parse credentials: %w", err)
		}
		if token == "" {
			token = strings.TrimSpace(creds.Token)
		}
		if endpointURL == "" {
			endpointURL = strings.TrimSpace(creds.URL)
		}
	}

	if opts.ReadOnly {
		token = ""
	}
	profile := strings.TrimSpace(opts.Profile)
	appendProfile := func(ep string) string {
		if profile == "" || profile == "full" {
			return ep
		}
		u, err := url.Parse(ep)
		if err != nil {
			return ep
		}
		q := u.Query()
		if q.Get("profile") == "" {
			q.Set("profile", profile)
			u.RawQuery = q.Encode()
		}
		return u.String()
	}

	// Single-call SessionStart hook mode: `open-source-life mcp context [--query ...]`
	if opts.ContextMode {
		return runMCPContext(ctx, opts, token, out)
	}

	// 1. Explicit remote/local URL bridge mode.
	if endpointURL != "" && !opts.Direct {
		target, err := normalizeMCPEndpoint(endpointURL)
		if err != nil {
			return err
		}
		return mcp.BridgeStdioToHTTP(ctx, in, out, appendProfile(target), token, nil)
	}

	// 2. Auto-discover running local service via <data-dir>/service-url (with seamless auto-reconnect on restart).
	if !opts.Direct {
		resolveLocal := func(rctx context.Context) (string, string, bool) {
			serviceURL, ok := discoverLocalService(rctx, opts.DataDir)
			if !ok {
				return "", "", false
			}
			tok := token
			if tok == "" && opts.Owner && !opts.ReadOnly {
				if raw, err := os.ReadFile(filepath.Join(opts.DataDir, "private", "widget-token")); err == nil {
					tok = strings.TrimSpace(string(raw))
				}
			}
			return appendProfile(strings.TrimRight(serviceURL, "/") + "/mcp"), tok, true
		}
		if target, tok, ok := resolveLocal(ctx); ok {
			return mcp.BridgeStdioToHTTPWithRediscover(ctx, in, out, target, tok, nil, resolveLocal)
		}
	}

	// 3. Direct in-process stdio mode against SQLite + optional archive.
	principal, err := resolveDirectPrincipal(opts.DataDir, token, opts.Owner, opts.ReadOnly)
	if err != nil {
		return err
	}
	principal.Profile = profile

	st, err := storage.Open(ctx, opts.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	application, err := app.New(ctx, st, opts.Mode)
	if err != nil {
		return err
	}

	archivePath := strings.TrimSpace(opts.ArchivePath)
	if archivePath == "" {
		if raw, err := os.ReadFile(filepath.Join(opts.DataDir, "archive-path")); err == nil {
			archivePath = strings.TrimSpace(string(raw))
		}
	}
	var archive *ingest.Archive
	if archivePath != "" {
		archive, err = ingest.Open(archivePath)
		if err != nil {
			return err
		}
		defer archive.Close()
		indexPath := filepath.Join(opts.DataDir, "archive-index.sqlite")
		if _, statErr := os.Stat(indexPath); statErr == nil {
			_ = archive.AttachSearchIndex(indexPath)
		}
		_, _ = archive.LoadMediaManifest(filepath.Join(opts.DataDir, "archive-media-manifest.json"))
	}

	wikiDir := strings.TrimSpace(opts.WikiPath)
	if wikiDir == "" {
		wikiDir = application.Meta(ctx, wiki.MetaWikiDirKey)
	}
	if wikiDir == "" {
		wikiDir = filepath.Join(opts.DataDir, "wiki")
	}
	wikiStore, err := wiki.New(wiki.Config{
		DB:       st.DB,
		RootDir:  wikiDir,
		BlobsDir: filepath.Join(opts.DataDir, "wiki-blobs"),
	})
	if err != nil {
		return err
	}

	server := mcp.New(mcp.Config{
		App:       application,
		Archive:   archive,
		Wiki:      wikiStore,
		PublicURL: opts.PublicURL,
	})
	return server.ServeStdio(ctx, in, out, principal)
}

func runMCPContext(ctx context.Context, opts mcpOptions, token string, out io.Writer) error {
	principal, err := resolveDirectPrincipal(opts.DataDir, token, opts.Owner, opts.ReadOnly)
	if err != nil {
		return err
	}
	st, err := storage.Open(ctx, opts.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	application, err := app.New(ctx, st, opts.Mode)
	if err != nil {
		return err
	}
	wikiDir := strings.TrimSpace(opts.WikiPath)
	if wikiDir == "" {
		wikiDir = application.Meta(ctx, wiki.MetaWikiDirKey)
	}
	if wikiDir == "" {
		wikiDir = filepath.Join(opts.DataDir, "wiki")
	}
	wikiStore, err := wiki.New(wiki.Config{
		DB:       st.DB,
		RootDir:  wikiDir,
		BlobsDir: filepath.Join(opts.DataDir, "wiki-blobs"),
	})
	if err != nil {
		return err
	}
	server := mcp.New(mcp.Config{
		App:       application,
		Wiki:      wikiStore,
		PublicURL: opts.PublicURL,
	})
	bundle, md, err := server.AssembleContext(ctx, principal, mcp.AssembleContextOptions{
		Query:    opts.Query,
		MaxChars: opts.MaxChars,
		Format:   opts.Format,
	})
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(opts.Format), "json") {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(bundle)
	}
	_, err = io.WriteString(out, md)
	return err
}

func normalizeMCPEndpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid MCP URL: %q", raw)
	}
	trimmed := strings.TrimRight(raw, "/")
	if !strings.HasSuffix(u.Path, "/mcp") {
		trimmed += "/mcp"
	}
	return trimmed, nil
}

func discoverLocalService(ctx context.Context, dataDir string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "service-url"))
	if err != nil {
		return "", false
	}
	serviceURL := strings.TrimSpace(string(raw))
	u, err := url.Parse(serviceURL)
	if err != nil || u.Scheme != "http" {
		return "", false
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return "", false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, strings.TrimRight(serviceURL, "/")+"/api/v1/bootstrap", nil)
	if err != nil {
		return "", false
	}
	resp, err := (&http.Client{Timeout: 500 * time.Millisecond}).Do(req)
	if err != nil {
		return "", false
	}
	resp.Body.Close()
	return serviceURL, resp.StatusCode == http.StatusOK
}

func resolveDirectPrincipal(dataDir, token string, owner, readOnly bool) (mcp.Principal, error) {
	if readOnly {
		return mcp.Principal{}, nil
	}
	if token != "" {
		privateDir := filepath.Join(dataDir, "private")
		if raw, err := os.ReadFile(filepath.Join(privateDir, "widget-token")); err == nil {
			expected := strings.TrimSpace(string(raw))
			if expected != "" && len(token) == len(expected) && subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1 {
				return mcp.Principal{Owner: true}, nil
			}
		}
		if agent, ok := auth.LookupAgentToken(privateDir, token); ok {
			return mcp.Principal{Agent: &agent}, nil
		}
		return mcp.Principal{}, fmt.Errorf("invalid or revoked token")
	}
	if owner {
		return mcp.Principal{Owner: true}, nil
	}
	return mcp.Principal{}, nil
}
