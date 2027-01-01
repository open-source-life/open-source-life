package app

import (
	"context"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func TestDevicePingLifecycleAndExpiry(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)

	// Missing options must be rejected.
	if _, err := a.CreateDevicePing(ctx, CreateDevicePingInput{
		Message: "No options",
	}, t0); err == nil {
		t.Fatal("expected error when options are missing")
	}

	ping, err := a.CreateDevicePing(ctx, CreateDevicePingInput{
		Message:         "Production deploy failed — roll back now?",
		Options:         []string{"Roll back", "roll back", "Wait 10m"},
		Caller:          "CI Agent",
		Mode:            "ring",
		Sound:           "alarm",
		DurationSeconds: 45,
		TargetDevices:   []string{"Pixel 9", "pixel 9", "Galaxy Tab"},
	}, t0)
	if err != nil {
		t.Fatalf("CreateDevicePing: %v", err)
	}
	if !ping.Active || ping.Status != DevicePingStatusRinging || !ping.Loud {
		t.Fatalf("unexpected created ping: %+v", ping)
	}
	if len(ping.Options) != 2 || ping.Options[0] != "Roll back" || ping.Options[1] != "Wait 10m" {
		t.Fatalf("expected deduplicated options, got %+v", ping.Options)
	}
	if len(ping.TargetDevices) != 2 {
		t.Fatalf("expected deduplicated targets, got %+v", ping.TargetDevices)
	}

	active, err := a.ListDevicePings(ctx, true, 10, t0.Add(30*time.Second))
	if err != nil || len(active) != 1 || active[0].ID != ping.ID {
		t.Fatalf("expected 1 active ping, got %+v err=%v", active, err)
	}

	// Expired pings must not appear in active list.
	expired, err := a.ListDevicePings(ctx, true, 10, t0.Add(20*time.Minute))
	if err != nil || len(expired) != 0 {
		t.Fatalf("expected 0 active pings after expiry, got %+v err=%v", expired, err)
	}

	acked, err := a.UpdateDevicePingStatus(ctx, ping.ID, DevicePingStatusAcknowledged, "Pixel 9", "Roll back", "On it", t0.Add(10*time.Second))
	if err != nil {
		t.Fatalf("UpdateDevicePingStatus: %v", err)
	}
	if acked.Active || acked.Status != DevicePingStatusAcknowledged || acked.HandledBy != "Pixel 9" || acked.SelectedOption != "Roll back" || acked.Note != "On it" {
		t.Fatalf("unexpected acked ping: %+v", acked)
	}

	activeAfter, err := a.ListDevicePings(ctx, true, 10, t0.Add(11*time.Second))
	if err != nil || len(activeAfter) != 0 {
		t.Fatalf("expected 0 active pings after ack, got %+v err=%v", activeAfter, err)
	}
}

func TestDevicePingMeshSyncIsClusterPrivate(t *testing.T) {
	if mesh.IsPublicKind(mesh.KindAlertPut) {
		t.Fatal("alert.put must remain cluster-private and never enter the public log")
	}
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
		NodeName:   "Server",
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
		NodeName:   "Pixel 9",
		ClusterKey: clusterKey,
		ApplyOp:    appB.ApplyMeshOp,
	})
	if err != nil {
		t.Fatal(err)
	}
	appB.Mesh = meshB

	t0 := time.Now().UTC()
	ping, err := appA.CreateDevicePing(ctx, CreateDevicePingInput{
		Message: "Your agent needs input — proceed with migration?",
		Options: []string{"Proceed", "Hold off"},
		Caller:  "Antigravity",
	}, t0)
	if err != nil {
		t.Fatal(err)
	}

	// Sync ops from A -> B.
	opsA, err := meshA.OpsAfter(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := meshB.Receive(ctx, opsA, ""); err != nil {
		t.Fatalf("meshB.Receive: %v", err)
	}
	gotB, err := appB.GetDevicePing(ctx, ping.ID, t0.Add(time.Second))
	if err != nil {
		t.Fatalf("appB.GetDevicePing: %v", err)
	}
	if gotB.Message != "Your agent needs input — proceed with migration?" || len(gotB.Options) != 2 || gotB.Status != DevicePingStatusRinging || !gotB.Active {
		t.Fatalf("unexpected synced ping on B: %+v", gotB)
	}

	// Public log on A must NOT contain alert.put.
	pubEntries, err := meshA.PublicOpsAfter(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range pubEntries {
		if entry.Kind == mesh.KindAlertPut {
			t.Fatalf("alert.put leaked into public log: %+v", entry)
		}
	}

	// Acknowledge with chosen option on B and sync back to A.
	if _, err := appB.UpdateDevicePingStatus(ctx, ping.ID, DevicePingStatusAcknowledged, "Pixel 9", "Proceed", "", t0.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	opsB, err := meshB.OpsAfter(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := meshA.Receive(ctx, opsB, ""); err != nil {
		t.Fatalf("meshA.Receive: %v", err)
	}
	gotA, err := appA.GetDevicePing(ctx, ping.ID, t0.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if gotA.Status != DevicePingStatusAcknowledged || gotA.HandledBy != "Pixel 9" || gotA.SelectedOption != "Proceed" || gotA.Active {
		t.Fatalf("expected acknowledged ping on A after sync, got %+v", gotA)
	}
}
