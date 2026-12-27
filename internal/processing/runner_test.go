package processing

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/open-source-life/open-source-life/internal/storage"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckpointWaitsForPublishedResults(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	runner := Runner{DB: db.DB, Publish: func(context.Context, Artifact) error { return errors.New("peer result unavailable") }}
	definition := Definition{ID: "test", Label: "Test", Interval: time.Minute, Timeout: time.Second, Run: func(context.Context, json.RawMessage) (Result, error) {
		return Result{Status: "ok", Checkpoint: json.RawMessage(`{"after":7}`), Artifacts: []Artifact{{ID: "result"}}}, nil
	}}
	if err = runner.Register(ctx, definition); err != nil {
		t.Fatal(err)
	}
	runner.execute(ctx, definition, json.RawMessage(`{}`))
	var checkpoint, state string
	db.DB.QueryRow("SELECT checkpoint,state FROM processing_jobs WHERE id='test'").Scan(&checkpoint, &state)
	if checkpoint != "{}" || state != "error" {
		t.Fatalf("advanced before publication: %s %s", checkpoint, state)
	}
	runner.Publish = func(context.Context, Artifact) error { return nil }
	runner.execute(ctx, definition, json.RawMessage(`{}`))
	db.DB.QueryRow("SELECT checkpoint,state FROM processing_jobs WHERE id='test'").Scan(&checkpoint, &state)
	if checkpoint != `{"after":7}` || state != "idle" {
		t.Fatalf("did not commit progress: %s %s", checkpoint, state)
	}
}

func TestCloudHistoryDoesNotBlockLocalInventory(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := Runner{DB: db.DB, running: map[string]string{"collect:remote-history": "history"}}
	var completed atomic.Bool
	if err := r.Register(ctx, Definition{ID: "collect:local-files", Group: "inventory", Run: func(context.Context, json.RawMessage) (Result, error) {
		completed.Store(true)
		return Result{Status: "ok"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait()
	if !completed.Load() {
		t.Fatal("local scans waited on remote history")
	}
}

func TestSyncCollectorsUpdatesAndPrunesJobs(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := Runner{DB: db.DB}
	noop := func(context.Context, json.RawMessage) (Result, error) { return Result{Status: "ok"}, nil }
	if err := r.Register(ctx, Definition{ID: "project", Label: "Timeline index", Interval: time.Minute, Run: noop}); err != nil {
		t.Fatal(err)
	}
	if err := r.SyncCollectors(ctx, []Definition{
		{ID: "collect:one", Label: "One", Group: "live", Interval: time.Minute, Run: noop},
		{ID: "collect:two", Label: "Two", Group: "live", Interval: time.Minute, Run: noop},
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Definition("collect:one"); !ok {
		t.Fatal("collect:one missing after initial sync")
	}
	if err := r.SyncCollectors(ctx, []Definition{
		{ID: "collect:one", Label: "One Renamed", Group: "live", Interval: 2 * time.Minute, Run: noop},
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Definition("collect:two"); ok {
		t.Fatal("removed collector remained in definitions")
	}
	if def, ok := r.Definition("collect:one"); !ok || def.Label != "One Renamed" {
		t.Fatalf("collector definition not updated: %+v %v", def, ok)
	}
	jobs, err := r.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, j := range jobs {
		ids[j.ID] = true
	}
	if !ids["project"] || !ids["collect:one"] || ids["collect:two"] {
		t.Fatalf("unexpected jobs after prune: %+v", ids)
	}
}

func TestBusyAndRemoteJobsSkipRepeatedAdmissionChecks(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checks := 0
	r := Runner{DB: db.DB, running: map[string]string{"another": "inventory"}}
	r.Settings = func(context.Context, string) Settings {
		checks++
		return Settings{}
	}
	r.Eligible = func(context.Context, Definition, Settings) (bool, string) {
		return false, "Assigned to another host"
	}
	err = r.Register(ctx, Definition{ID: "collect:test", Group: "inventory", Run: func(context.Context, json.RawMessage) (Result, error) {
		t.Error("ineligible collector ran")
		return Result{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	if checks != 0 {
		t.Fatal("looked up settings despite a full group")
	}
	delete(r.running, "another")
	r.tick(ctx)
	r.tick(ctx)
	r.Wait()
	if checks != 1 {
		t.Fatalf("admission checks: %d", checks)
	}
	jobs, err := r.List(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].State != "waiting" || jobs[0].NextAttempt <= time.Now().Unix() {
		t.Fatalf("expected a deferred ownership check: %+v %v", jobs, err)
	}
}

func TestOnlySuccessfulChecksAdvanceFreshness(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var completed []Result
	r := Runner{DB: db.DB, Completed: func(_ context.Context, _ string, result Result) error {
		completed = append(completed, result)
		return nil
	}}
	status := "waiting"
	d := Definition{ID: "collect:test", Timeout: time.Second, Run: func(context.Context, json.RawMessage) (Result, error) {
		return Result{Status: status, CheckedAt: "2026-12-15T00:00:00Z", Changed: 2}, nil
	}}
	if err = r.Register(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, status = range []string{"waiting", "error", "partial", "ok"} {
		r.execute(ctx, d, json.RawMessage(`{}`))
	}
	if len(completed) != 2 || completed[0].CheckedAt != "" || completed[0].Changed != 2 || completed[1].CheckedAt == "" {
		t.Fatalf("unexpected completions: %+v", completed)
	}
}

func TestAdmissionPauseAndProviderCooldown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var calls atomic.Int32
	paused := true
	r := Runner{DB: db.DB, running: map[string]string{}, Settings: func(context.Context, string) Settings { return Settings{Paused: paused} }}
	r.Register(ctx, Definition{ID: "collect:test", Interval: time.Hour, Timeout: time.Second, Run: func(context.Context, json.RawMessage) (Result, error) { calls.Add(1); return Result{}, nil }})
	r.tick(ctx)
	r.Wait()
	if calls.Load() != 0 {
		t.Fatal("paused job ran")
	}
	paused = false
	db.DB.Exec("UPDATE processing_jobs SET state='waiting',due=?", time.Now().Add(time.Hour).Unix())
	r.Retry(ctx, "collect:test")
	r.tick(ctx)
	r.Wait()
	if calls.Load() != 0 {
		t.Fatal("manual retry bypassed provider cooldown")
	}
	db.DB.Exec("UPDATE processing_jobs SET due=0")
	r.tick(ctx)
	r.tick(ctx)
	r.Wait()
	if calls.Load() != 1 {
		t.Fatalf("duplicate concurrent claim: %d", calls.Load())
	}
}
