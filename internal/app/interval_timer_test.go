package app

import (
	"context"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func saveIntervalTimerPref(t *testing.T, a *App, cfg IntervalTimer, at time.Time) {
	t.Helper()
	_, err := a.Apply(context.Background(), model.Operation{
		ID:            "op-" + ID(),
		DeviceID:      "dev-test",
		SchemaVersion: 1,
		Kind:          "preferences.update",
		ItemID:        IntervalTimerPrefKey,
		EditedAt:      at.UTC().Format(time.RFC3339Nano),
		Payload: model.Object{
			"id":               cfg.ID,
			"enabled":          cfg.Enabled,
			"interval_minutes": cfg.IntervalMinutes,
			"actions":          cfg.Actions,
			"started_at":       cfg.StartedAt,
		},
	})
	if err != nil {
		t.Fatalf("save interval timer pref: %v", err)
	}
}

func TestIntervalTimerEvaluateAndCaptureOrdering(t *testing.T) {
	t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	cfg := IntervalTimer{
		ID:              "it_1",
		Enabled:         true,
		IntervalMinutes: 5,
		Actions:         []string{"mood", "note", "audio", "audio"},
		StartedAt:       t0.Format(time.RFC3339Nano),
	}

	// Before first 5m boundary -> should not fire, next fire at t0+5m.
	cycle, _, nextFire, shouldFire := cfg.Evaluate(t0.Add(4*time.Minute + 59*time.Second))
	if shouldFire || cycle != 0 || !nextFire.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("before first cycle: cycle=%d next=%v fire=%v", cycle, nextFire, shouldFire)
	}

	// Right at t0+5m -> cycle 1 fires, next fire is t0+10m.
	var cycleAt time.Time
	cycle, cycleAt, nextFire, shouldFire = cfg.Evaluate(t0.Add(5*time.Minute + 2*time.Second))
	if !shouldFire || cycle != 1 || !cycleAt.Equal(t0.Add(5*time.Minute)) || !nextFire.Equal(t0.Add(10*time.Minute)) {
		t.Fatalf("cycle 1: cycle=%d cycleAt=%v next=%v fire=%v", cycle, cycleAt, nextFire, shouldFire)
	}

	// Past grace window (t0+7m) -> does not retroactively fire stale cycle 1, waits for t0+10m.
	cycle, _, nextFire, shouldFire = cfg.Evaluate(t0.Add(7 * time.Minute))
	if shouldFire || cycle != 1 || !nextFire.Equal(t0.Add(10*time.Minute)) {
		t.Fatalf("past grace window: cycle=%d next=%v fire=%v", cycle, nextFire, shouldFire)
	}

	// Capture path places note last so audio -> mood -> note chain smoothly.
	spec := IntervalPingSpec(cfg, 1)
	if spec.ActionPath != "/?capture=audio,mood,note" {
		t.Fatalf("unexpected capture path: %q", spec.ActionPath)
	}
	if spec.Caller != "Every 5 min" {
		t.Fatalf("unexpected caller: %q", spec.Caller)
	}
	if spec.Message != "Audio · Note · Mood" {
		t.Fatalf("unexpected message: %q", spec.Message)
	}
	if len(spec.Options) != 3 || spec.Options[0] != "Start" || spec.Options[1] != "Skip" || spec.Options[2] != "Stop timer" {
		t.Fatalf("unexpected options: %+v", spec.Options)
	}

	// Single action uses direct verb button label.
	single := IntervalPingSpec(IntervalTimer{
		ID:              "it_2",
		Enabled:         true,
		IntervalMinutes: 5,
		Actions:         []string{"audio"},
		StartedAt:       t0.Format(time.RFC3339Nano),
	}, 2)
	if single.ActionPath != "/?capture=audio" || single.Message != "Audio note" || single.Options[0] != "Record audio" {
		t.Fatalf("unexpected single-action spec: %+v", single)
	}
}

func TestIntervalTimerTickFiresDeduplicatesAndStopsFromCall(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	saveIntervalTimerPref(t, a, IntervalTimer{
		ID:              "it_abc",
		Enabled:         true,
		IntervalMinutes: 5,
		Actions:         []string{"audio", "mood"},
		StartedAt:       t0.Format(time.RFC3339Nano),
	}, t0)

	// Preference must remain owner-only and never leak to public Preferences().
	if _, leaked := a.Preferences(ctx)[IntervalTimerPrefKey]; leaked {
		t.Fatal("interval_timer preference leaked to public preferences")
	}
	if _, ok := a.OwnerPreferences(ctx)[IntervalTimerPrefKey]; !ok {
		t.Fatal("interval_timer missing from owner preferences")
	}

	// Before 5m: does not fire.
	wait, fired, err := a.TickIntervalTimer(ctx, t0.Add(3*time.Minute))
	if err != nil || fired || wait != 2*time.Minute {
		t.Fatalf("before due: wait=%v fired=%v err=%v", wait, fired, err)
	}

	// At 5m: fires deterministic ping once.
	_, fired, err = a.TickIntervalTimer(ctx, t0.Add(5*time.Minute+1*time.Second))
	if err != nil || !fired {
		t.Fatalf("expected cycle 1 fire: fired=%v err=%v", fired, err)
	}

	// Repeating tick in same cycle is idempotent (no duplicate ring).
	_, firedAgain, err := a.TickIntervalTimer(ctx, t0.Add(5*time.Minute+10*time.Second))
	if err != nil || firedAgain {
		t.Fatalf("expected deduplicated tick: firedAgain=%v err=%v", firedAgain, err)
	}

	active, err := a.ListDevicePings(ctx, true, 10, t0.Add(5*time.Minute+12*time.Second))
	if err != nil || len(active) != 1 {
		t.Fatalf("expected 1 active ping, got %+v err=%v", active, err)
	}
	if active[0].ID != "interval_it_abc_1" || active[0].ActionPath != "/?capture=audio,mood" || active[0].TimerID != "it_abc" {
		t.Fatalf("unexpected ping: %+v", active[0])
	}

	// Answering "Skip" acknowledges cycle 1 while keeping the infinity timer running for cycle 2.
	if _, err := a.UpdateDevicePingStatus(ctx, active[0].ID, DevicePingStatusAcknowledged, "Pixel 9", IntervalTimerSkipOption, "", t0.Add(5*time.Minute+15*time.Second)); err != nil {
		t.Fatal(err)
	}
	if !a.ReadIntervalTimer(ctx).Enabled {
		t.Fatal("expected interval timer to remain enabled after Skip")
	}

	// At 10m: cycle 2 fires automatically!
	_, fired2, err := a.TickIntervalTimer(ctx, t0.Add(10*time.Minute))
	if err != nil || !fired2 {
		t.Fatalf("expected cycle 2 fire: fired=%v err=%v", fired2, err)
	}

	// Answering "Stop timer" on cycle 2 automatically disables the interval timer!
	if _, err := a.UpdateDevicePingStatus(ctx, "interval_it_abc_2", DevicePingStatusAcknowledged, "Pixel 9", IntervalTimerStopOption, "", t0.Add(10*time.Minute+5*time.Second)); err != nil {
		t.Fatal(err)
	}
	if a.ReadIntervalTimer(ctx).Enabled {
		t.Fatal("expected interval timer to stop after selecting 'Stop timer'")
	}

	// Cycle 3 must not fire once stopped.
	wait3, fired3, err := a.TickIntervalTimer(ctx, t0.Add(15*time.Minute))
	if err != nil || fired3 || wait3 != 0 {
		t.Fatalf("expected stopped timer not to fire: wait=%v fired=%v err=%v", wait3, fired3, err)
	}
}

func TestIntervalTimerMeshDeduplicationAndCancelOnStop(t *testing.T) {
	ctx := context.Background()
	stA, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stA.Close()
	appA, err := New(ctx, stA, "local")
	if err != nil {
		t.Fatal(err)
	}
	stB, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stB.Close()
	appB, err := New(ctx, stB, "local")
	if err != nil {
		t.Fatal(err)
	}

	clusterKey := mesh.GenerateKey()
	meshA, err := mesh.New(mesh.Config{
		DB:         stA.DB,
		KeyDir:     t.TempDir(),
		NodeID:     appA.Meta(ctx, "node_id"),
		NodeName:   "Mac",
		ClusterKey: clusterKey,
		ApplyOp:    appA.ApplyMeshOp,
	})
	if err != nil {
		t.Fatal(err)
	}
	appA.Mesh = meshA
	meshB, err := mesh.New(mesh.Config{
		DB:         stB.DB,
		KeyDir:     t.TempDir(),
		NodeID:     appB.Meta(ctx, "node_id"),
		NodeName:   "Phone",
		ClusterKey: clusterKey,
		ApplyOp:    appB.ApplyMeshOp,
	})
	if err != nil {
		t.Fatal(err)
	}
	appB.Mesh = meshB

	t0 := time.Now().UTC().Truncate(time.Second)
	saveIntervalTimerPref(t, appA, IntervalTimer{
		ID:              "it_mesh",
		Enabled:         true,
		IntervalMinutes: 5,
		Actions:         []string{"video"},
		StartedAt:       t0.Format(time.RFC3339Nano),
	}, t0)

	// Node A fires cycle 1 and syncs ops to Node B.
	if _, fired, err := appA.TickIntervalTimer(ctx, t0.Add(5*time.Minute)); err != nil || !fired {
		t.Fatalf("node A fire: fired=%v err=%v", fired, err)
	}
	opsA, err := meshA.OpsAfter(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := meshB.Receive(ctx, opsA, ""); err != nil {
		t.Fatal(err)
	}

	// Node B sees both the synced timer AND the already-fired ping, so it does NOT fire a duplicate!
	if _, firedB, err := appB.TickIntervalTimer(ctx, t0.Add(5*time.Minute+5*time.Second)); err != nil || firedB {
		t.Fatalf("node B must not duplicate cycle 1: fired=%v err=%v", firedB, err)
	}

	// Stopping the timer on Node A cancels the active ringing ping too.
	if err := appA.StopIntervalTimer(ctx, "it_mesh", t0.Add(5*time.Minute+10*time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := appA.GetDevicePing(ctx, "interval_it_mesh_1", t0.Add(5*time.Minute+11*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != DevicePingStatusCancelled || got.Active {
		t.Fatalf("expected active ping cancelled when timer stopped, got %+v", got)
	}
}
