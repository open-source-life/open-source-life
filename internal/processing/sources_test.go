package processing

import (
	"context"
	"github.com/open-source-life/open-source-life/internal/storage"
	"testing"
	"time"
)

func TestSourceFreshnessUsesCompletedChecks(t *testing.T) {
	ctx := context.Background()
	db, e := storage.Open(ctx, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	sources := Sources{DB: db.DB}
	source := Source{ID: "fixture", Name: "Fixture", Source: "Fixture", Kind: "agent", Schema: "osl.raw.v2", Interval: 1800, MaxAge: 3600, Enabled: true}
	if e = sources.Register(ctx, source); e != nil {
		t.Fatal(e)
	}
	get := func() Source {
		v, e := sources.Get(ctx, "fixture")
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if get().Freshness != "awaiting-data" {
		t.Fatal("unchecked source reported fresh")
	}
	if e = sources.Complete(ctx, "fixture", Result{Changed: 2}); e != nil {
		t.Fatal(e)
	}
	if get().Freshness != "awaiting-data" {
		t.Fatal("partial delivery reported fresh")
	}
	changed := get().ChangedAt
	if changed == "" || get().ReceivedAt == "" {
		t.Fatal("partial delivery lost receipt and change times")
	}
	now := time.Now().UTC()
	if e = sources.Complete(ctx, "fixture", Result{CheckedAt: now.Format(time.RFC3339Nano)}); e != nil {
		t.Fatal(e)
	}
	fresh := get()
	if fresh.Freshness != "fresh" || fresh.ChangedAt != changed {
		t.Fatal("no-change check did not refresh coverage")
	}
	sources.Complete(ctx, "fixture", Result{CheckedAt: now.Add(-2 * time.Hour).Format(time.RFC3339Nano)})
	if get().CheckedAt != fresh.CheckedAt {
		t.Fatal("old receipt regressed coverage")
	}
	if fresh.Health(now.Add(61*time.Minute)) != "overdue" {
		t.Fatal("missed delivery not overdue")
	}
	enabled := false
	sources.Configure(ctx, "fixture", nil, &enabled)
	if get().Freshness != "paused" {
		t.Fatal("pause not applied")
	}
	source.ID = "earlier"
	if e = sources.Register(ctx, source); e != nil {
		t.Fatal(e)
	}
	listed, e := sources.List(ctx)
	if e != nil || len(listed) != 2 || listed[0].ID != "earlier" || listed[0].Freshness != "awaiting-data" || listed[1] != get() {
		t.Fatalf("list differs from source status: %+v %v", listed, e)
	}
}

func TestSeedAndSyncLoadsUserCollectorsAndPrunesRemoved(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	enabledTrue, enabledFalse, monitorFalse := true, false, false
	for _, cfg := range []CollectorConfig{
		{ID: "alpha", Name: "Alpha", Source: "Alpha", Interval: 600, Enabled: &enabledTrue},
		{ID: "beta", Name: "Beta", Source: "Beta", Interval: 1800, Enabled: &enabledFalse},
		{ID: "helper", Name: "Helper", Source: "Helper", Interval: 300, Monitor: &monitorFalse},
	} {
		if _, err := SaveCollector(dir, cfg, nil); err != nil {
			t.Fatal(err)
		}
	}
	sources := Sources{DB: db.DB, CollectorsDir: dir}
	if err := sources.Register(ctx, Source{ID: "my-agent", Name: "My Agent", Source: "Agent", Kind: "agent", Schema: "osl.raw.v2", Interval: 1800, MaxAge: 3600, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = sources.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	alpha, err := sources.Get(ctx, "alpha")
	if err != nil {
		t.Fatalf("alpha source missing: %v", err)
	}
	if !alpha.Enabled || alpha.Source != "Alpha" || alpha.Interval != 600 {
		t.Fatalf("unexpected alpha source config: %+v", alpha)
	}
	beta, err := sources.Get(ctx, "beta")
	if err != nil {
		t.Fatalf("beta source missing: %v", err)
	}
	if beta.Enabled || beta.Freshness != "paused" {
		t.Fatalf("expected beta paused by default: %+v", beta)
	}
	if _, err := sources.Get(ctx, "helper"); err == nil {
		t.Fatal("unmonitored collector should not be registered as a monitored source")
	}
	if _, err := sources.Get(ctx, "my-agent"); err != nil {
		t.Fatalf("agent source should be preserved: %v", err)
	}
	if err := DeleteCollector(dir, "beta"); err != nil {
		t.Fatal(err)
	}
	if err = sources.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := sources.Get(ctx, "beta"); err == nil {
		t.Fatal("deleted collector was not pruned from sources")
	}
	if _, err := sources.Get(ctx, "my-agent"); err != nil {
		t.Fatalf("agent source should survive collector pruning: %v", err)
	}
}

func TestSyncSkipsInvalidSchemaAndUpdatesExistingMetadata(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Simulate an existing DB row with a stale unsupported schema and custom runtime settings.
	if _, err := db.DB.ExecContext(ctx,
		`INSERT INTO collector_sources(id,config,checked_at) VALUES(?,?,?)`,
		"x-posts",
		`{"id":"x-posts","name":"Old X","source":"X","kind":"agent","schema":"osl.x-posts.v1","interval":900,"max_age":3600,"enabled":false,"username":"old"}`,
		"2026-12-27T10:00:00.000000000Z",
	); err != nil {
		t.Fatal(err)
	}

	sources := Sources{DB: db.DB}
	// Invalid collector config should be skipped without blocking valid ones.
	if err := sources.Sync(ctx, []CollectorConfig{
		{ID: "broken", Name: "Broken", Source: "Broken", Kind: "agent", Schema: "osl.x-posts.v1", Interval: 1800},
		{ID: "x-posts", Name: "X posts", Source: "X", Kind: "agent", Schema: "osl.raw.v2", Interval: 1800, Username: "opensourcelife"},
		{ID: "valid", Name: "Valid", Source: "Valid", Kind: "collector", Schema: "osl.raw.v2", Interval: 300},
	}); err != nil {
		t.Fatalf("Sync failed on invalid schema entry: %v", err)
	}
	if _, err := sources.Get(ctx, "broken"); err == nil {
		t.Fatal("broken collector should not have been registered")
	}
	if _, err := sources.Get(ctx, "valid"); err != nil {
		t.Fatalf("valid collector missing: %v", err)
	}
	x, err := sources.Get(ctx, "x-posts")
	if err != nil {
		t.Fatalf("x-posts missing: %v", err)
	}
	if x.Schema != "osl.raw.v2" || x.Name != "X posts" || x.Username != "opensourcelife" {
		t.Fatalf("expected updated metadata, got %+v", x)
	}
	if x.Interval != 900 || x.Enabled || x.CheckedAt != "2026-12-27T10:00:00.000000000Z" {
		t.Fatalf("expected runtime interval/enabled/checked_at preserved, got %+v", x)
	}
}
