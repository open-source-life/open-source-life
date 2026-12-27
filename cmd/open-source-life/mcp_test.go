package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/auth"
)

func TestRunMCPDirectAndScopedAgent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	privateDir := filepath.Join(dir, "private")
	manager, err := auth.New(auth.Config{Mode: "local", DataDir: privateDir, PublicURL: "http://127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	capBefore, err := os.ReadFile(filepath.Join(privateDir, "local-capability"))
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := manager.CreateAgent(auth.Agent{
		Name:    "CLI MCP",
		Streams: []string{"time_entries"},
		Actions: []string{"item.create", "wiki:read", "wiki:write"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Direct mode with scoped agent token can create a time entry and Wiki memory, and does not mutate local-capability.
	in := strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_item","arguments":{"stream_id":"time_entries","fields":{"title":"Stdio Entry","start_time":"2026-12-27T08:00:00Z"}}}}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_item","arguments":{"stream_id":"hypotheses","fields":{"title":"Blocked","status":"Draft"}}}}` + "\n" +
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_wiki_pages","arguments":{"parent":"memory","title":"Stdio Memory","content":"Saved in direct stdio Wiki."}}}` + "\n",
	)
	var out bytes.Buffer
	if err := runMCP(ctx, mcpOptions{DataDir: dir, Mode: "local", Token: token, Direct: true}, in, &out); err != nil {
		t.Fatalf("runMCP direct agent: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 responses, got %s", out.String())
	}
	if strings.Contains(lines[0], `"isError":true`) {
		t.Fatalf("expected time entry creation to succeed, got %s", lines[0])
	}
	if !strings.Contains(lines[1], "source_owned") {
		t.Fatalf("expected hypothesis creation to fail with source_owned, got %s", lines[1])
	}
	if strings.Contains(lines[2], `"isError":true`) || !strings.Contains(lines[2], "Memories/Stdio Memory.md") {
		t.Fatalf("expected direct stdio wiki memory creation to succeed, got %s", lines[2])
	}
	capAfter, _ := os.ReadFile(filepath.Join(privateDir, "local-capability"))
	if !bytes.Equal(capBefore, capAfter) {
		t.Fatalf("direct mcp mode must not overwrite local-capability")
	}

	// Invalid token fails fast in direct mode.
	if err := runMCP(ctx, mcpOptions{DataDir: dir, Mode: "local", Token: "osl_agent_bad", Direct: true}, strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Fatalf("expected error for invalid token in direct mode")
	}
}

func TestRunMCPAutoDiscoversServiceURL(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	var gotToken string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/bootstrap" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if r.URL.Path == "/mcp" {
			gotToken = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result":  map[string]any{"bridged": true},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	if err := os.WriteFile(filepath.Join(dir, "service-url"), []byte(ts.URL+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	credFile := filepath.Join(dir, "creds.json")
	if err := os.WriteFile(credFile, []byte(`{"token":"osl_agent_from_file"}`), 0600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err := runMCP(ctx, mcpOptions{DataDir: dir, Mode: "local", Credentials: credFile}, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), &out)
	if err != nil {
		t.Fatalf("runMCP bridge: %v", err)
	}
	if gotToken != "Bearer osl_agent_from_file" {
		t.Fatalf("expected credentials token forwarded, got %q", gotToken)
	}
	if !strings.Contains(out.String(), `"bridged":true`) {
		t.Fatalf("unexpected bridge response: %s", out.String())
	}
}

func TestRunMCPContextHookCLI(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wikiDir := filepath.Join(dir, "wiki")
	if err := os.MkdirAll(filepath.Join(wikiDir, "Memories"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wikiDir, "Agent Operating Guide.md"), []byte("# Agent Operating Guide\nCheck Memories first.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wikiDir, "Memories", "About.md"), []byte("Local-first builder.\n"), 0644); err != nil {
		t.Fatal(err)
	}

	var mdOut bytes.Buffer
	if err := runMCP(ctx, mcpOptions{
		DataDir:     dir,
		Mode:        "local",
		Owner:       true,
		ContextMode: true,
		Format:      "markdown",
		MaxChars:    8000,
	}, strings.NewReader(""), &mdOut); err != nil {
		t.Fatalf("runMCP context markdown: %v", err)
	}
	if !strings.Contains(mdOut.String(), "# Open Source Life Session Context") || !strings.Contains(mdOut.String(), "Local-first builder.") {
		t.Fatalf("unexpected context markdown output: %s", mdOut.String())
	}

	var jsonOut bytes.Buffer
	if err := runMCP(ctx, mcpOptions{
		DataDir:     dir,
		Mode:        "local",
		Owner:       true,
		ContextMode: true,
		Format:      "json",
	}, strings.NewReader(""), &jsonOut); err != nil {
		t.Fatalf("runMCP context json: %v", err)
	}
	if !strings.Contains(jsonOut.String(), `"about"`) || !strings.Contains(jsonOut.String(), `"guide"`) {
		t.Fatalf("unexpected context json output: %s", jsonOut.String())
	}
}
