package processing

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCollectorsMissingDirReturnsEmpty(t *testing.T) {
	configs, err := LoadCollectors(filepath.Join(t.TempDir(), "does-not-exist"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(configs) != 0 {
		t.Fatalf("expected empty slice, got %+v", configs)
	}
}

func TestLoadCollectorsSupportsBulkDropInAndSubdir(t *testing.T) {
	dir := t.TempDir()
	// Bulk sources.json
	if err := os.WriteFile(filepath.Join(dir, "sources.json"), []byte(`[
		{"id":"bulk-one","name":"Bulk One","module":"collectors.bulk_one","interval":120}
	]`), 0600); err != nil {
		t.Fatal(err)
	}
	// Drop-in <id>.json + auto-detected <id>.py
	if err := os.WriteFile(filepath.Join(dir, "drop-in.json"), []byte(`{"name":"Drop In","interval":300}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "drop-in.py"), []byte("def collect(state): return {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Subdirectory <id>/manifest.json + script
	sub := filepath.Join(dir, "sub-tool")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "manifest.json"), []byte(`{"name":"Sub Tool","script":"run.py","interval":600}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "run.py"), []byte("def collect(state): return {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// auth.json should be ignored as a collector manifest
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"demo":{"mode":"static"}}`), 0600); err != nil {
		t.Fatal(err)
	}

	configs, err := LoadCollectors(dir)
	if err != nil {
		t.Fatalf("LoadCollectors failed: %v", err)
	}
	if len(configs) != 3 {
		t.Fatalf("expected 3 collectors, got %d: %+v", len(configs), configs)
	}
	byID := map[string]CollectorConfig{}
	for _, cfg := range configs {
		byID[cfg.ID] = cfg
	}
	if byID["bulk-one"].Module != "collectors.bulk_one" {
		t.Fatalf("unexpected bulk-one: %+v", byID["bulk-one"])
	}
	if byID["drop-in"].Script != "drop-in.py" {
		t.Fatalf("expected auto-detected drop-in.py, got %+v", byID["drop-in"])
	}
	if byID["sub-tool"].Script != "sub-tool/run.py" {
		t.Fatalf("expected resolved subdir script, got %+v", byID["sub-tool"])
	}
}

func TestLoadCollectorsRejectsTraversalAndDuplicates(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{"id":"bad","name":"Bad","script":"../escape.py"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCollectors(dir); err == nil {
		t.Fatal("expected traversal path error")
	}

	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "sources.json"), []byte(`[{"id":"dup","name":"Dup"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "dup.json"), []byte(`{"id":"dup","name":"Dup 2"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCollectors(dir2); err == nil {
		t.Fatal("expected duplicate ID error")
	}
}

func TestSaveAndDeleteCollector(t *testing.T) {
	dir := t.TempDir()
	script := "def collect(state):\n    return {'records': 0, 'changed': 0}\n"
	saved, err := SaveCollector(dir, CollectorConfig{ID: "my-feed", Name: "My Feed", Interval: 120}, &script)
	if err != nil {
		t.Fatalf("SaveCollector: %v", err)
	}
	if saved.Script != "my-feed.py" {
		t.Fatalf("unexpected script path: %+v", saved)
	}
	if _, err := os.Stat(filepath.Join(dir, "my-feed.py")); err != nil {
		t.Fatalf("script file not created: %v", err)
	}
	loaded, err := LoadCollectors(dir)
	if err != nil || len(loaded) != 1 || loaded[0].ID != "my-feed" {
		t.Fatalf("unexpected loaded collectors: %+v %v", loaded, err)
	}
	if err := DeleteCollector(dir, "my-feed"); err != nil {
		t.Fatalf("DeleteCollector: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "my-feed.py")); !os.IsNotExist(err) {
		t.Fatal("expected drop-in script to be deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "my-feed.json")); !os.IsNotExist(err) {
		t.Fatal("expected drop-in manifest to be deleted")
	}

	// Updating and deleting an entry inside sources.json
	if err := os.WriteFile(filepath.Join(dir, "sources.json"), []byte(`[{"id":"bulk","name":"Bulk","interval":300}]`), 0600); err != nil {
		t.Fatal(err)
	}
	disabled := false
	if _, err := SaveCollector(dir, CollectorConfig{ID: "bulk", Name: "Bulk Updated", Interval: 600, Enabled: &disabled}, nil); err != nil {
		t.Fatalf("SaveCollector bulk update: %v", err)
	}
	loaded, err = LoadCollectors(dir)
	if err != nil || len(loaded) != 1 || loaded[0].Name != "Bulk Updated" || loaded[0].IsEnabled() {
		t.Fatalf("unexpected bulk update: %+v %v", loaded, err)
	}
	if err := DeleteCollector(dir, "bulk"); err != nil {
		t.Fatalf("DeleteCollector bulk: %v", err)
	}
	loaded, err = LoadCollectors(dir)
	if err != nil || len(loaded) != 0 {
		t.Fatalf("expected empty list after bulk delete: %+v %v", loaded, err)
	}
	if _, err := SaveCollector(dir, CollectorConfig{ID: "bad-schema", Name: "Bad", Schema: "osl.x-posts.v1", Interval: 300}, nil); err == nil {
		t.Fatal("expected SaveCollector to reject unsupported schema")
	}
}

func TestDiscoverScriptSecrets(t *testing.T) {
	dir := t.TempDir()

	// 1. Explicit ENV_VARS list declaration takes precedence
	if err := os.WriteFile(filepath.Join(dir, "explicit.py"), []byte(`
ENV_VARS = [
    "TODOIST_TOKEN",
    "WORKSPACE_ID",
]
import os
x = os.getenv("IGNORED_WHEN_EXPLICIT")
`), 0600); err != nil {
		t.Fatal(err)
	}
	got := DiscoverScriptSecrets(dir, CollectorConfig{ID: "explicit", Script: "explicit.py"})
	if len(got) != 2 || got[0] != "TODOIST_TOKEN" || got[1] != "WORKSPACE_ID" {
		t.Fatalf("explicit ENV_VARS = %v, want [TODOIST_TOKEN WORKSPACE_ID]", got)
	}

	// 2. Comment header declaration
	if err := os.WriteFile(filepath.Join(dir, "comment.sh"), []byte("#!/bin/sh\n# ENV: API_KEY, API_SECRET\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got = DiscoverScriptSecrets(dir, CollectorConfig{ID: "comment", Script: "comment.sh"})
	if len(got) != 2 || got[0] != "API_KEY" || got[1] != "API_SECRET" {
		t.Fatalf("comment ENV = %v, want [API_KEY API_SECRET]", got)
	}

	// 3. Fallback inference from os.getenv / os.environ in module path, excluding OSL_* and PATH
	if err := os.MkdirAll(filepath.Join(dir, "collectors"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collectors", "todoist.py"), []byte(`
import os
tok = os.environ["TODOIST_API_TOKEN"]
opt = os.getenv("TODOIST_PROJECT")
_ = os.getenv("OSL_DATA_DIR")
_ = os.getenv("PATH")
`), 0600); err != nil {
		t.Fatal(err)
	}
	got = DiscoverScriptSecrets(dir, CollectorConfig{ID: "todoist", Module: "collectors.todoist"})
	if len(got) != 2 || got[0] != "TODOIST_API_TOKEN" || got[1] != "TODOIST_PROJECT" {
		t.Fatalf("inferred module env vars = %v, want [TODOIST_API_TOKEN TODOIST_PROJECT]", got)
	}
}
