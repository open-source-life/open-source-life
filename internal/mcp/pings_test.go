package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/auth"
)

func TestMCPDevicePingToolsPermissionsAndWait(t *testing.T) {
	srv, a := newTestServer(t)
	ctx := context.Background()

	// Unprivileged agent cannot see or call ping_devices.
	restricted := Principal{Agent: &auth.Agent{ID: "ag1", Name: "WikiBot", Actions: []string{"wiki:read"}}}
	for _, tool := range srv.listToolsFor(restricted) {
		if tool.Name == "ping_devices" {
			t.Fatal("restricted agent should not see ping_devices")
		}
	}
	deniedRes, rpcErr := srv.callTool(ctx, restricted, "ping_devices", json.RawMessage(`{"message":"Hey?","options":["Yes","No"]}`))
	if rpcErr != nil {
		t.Fatalf("unexpected rpc error: %+v", rpcErr)
	}
	if !deniedRes.(CallToolResult).IsError {
		t.Fatal("expected permission error for restricted agent")
	}

	// Authorized agent with devices:ping can ping, inspect, and cancel.
	permitted := Principal{Agent: &auth.Agent{ID: "ag2", Name: "MCP: Claude", Actions: []string{"wiki:read", "devices:ping"}}}
	foundPing := false
	for _, tool := range srv.listToolsFor(permitted) {
		if tool.Name == "ping_devices" {
			foundPing = true
		}
	}
	if !foundPing {
		t.Fatal("permitted agent missing ping_devices tool")
	}

	// Calling ping_devices without options must be rejected.
	noOptsRes, rpcErr := srv.callTool(ctx, permitted, "ping_devices", json.RawMessage(`{"message":"Migration ready?"}`))
	if rpcErr != nil {
		t.Fatalf("unexpected rpc error: %+v", rpcErr)
	}
	if !noOptsRes.(CallToolResult).IsError {
		t.Fatal("expected error when options are omitted")
	}

	raw, err := srv.HandleRaw(ctx, permitted, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ping_devices","arguments":{"message":"Migration is ready — apply it now?","options":["Apply now","Wait 30m","Cancel"],"mode":"ring","sound":"alarm","loud":true,"duration_seconds":90}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var createResp struct {
		Result struct {
			IsError           bool `json:"isError"`
			StructuredContent struct {
				Ping app.DevicePing `json:"ping"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &createResp); err != nil {
		t.Fatal(err)
	}
	if createResp.Result.IsError {
		t.Fatalf("ping_devices failed: %s", raw)
	}
	ping := createResp.Result.StructuredContent.Ping
	if ping.ID == "" || ping.Message != "Migration is ready — apply it now?" || len(ping.Options) != 3 || ping.Caller != "Claude" || !ping.Loud || !ping.Active {
		t.Fatalf("unexpected ping payload: %+v", ping)
	}

	// get_device_pings returns the active ping.
	listRaw, err := srv.HandleRaw(ctx, permitted, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_device_pings","arguments":{"active_only":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(listRaw), ping.ID) {
		t.Fatalf("expected active ping in list: %s", listRaw)
	}

	// cancel_device_ping stops it.
	cancelRaw, err := srv.HandleRaw(ctx, permitted, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"cancel_device_ping","arguments":{"id":"`+ping.ID+`","note":"Handled in chat"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cancelRaw), `"status":"cancelled"`) {
		t.Fatalf("expected cancelled status: %s", cancelRaw)
	}

	// wait_seconds wakes up immediately when the device acknowledges.
	doneAck := make(chan struct{})
	go func() {
		defer close(doneAck)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			items, _ := a.ListDevicePings(ctx, true, 5, time.Now())
			for _, item := range items {
				if item.Message == "Ship release now?" {
					_, _ = a.UpdateDevicePingStatus(ctx, item.ID, app.DevicePingStatusAcknowledged, "Pixel 9", "Ship now", "", time.Now())
					return
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
	}()

	start := time.Now()
	waitRaw, err := srv.HandleRaw(ctx, Principal{Owner: true}, []byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"ping_devices","arguments":{"message":"Ship release now?","options":["Ship now","Wait"],"wait_seconds":5}}}`))
	if err != nil {
		t.Fatal(err)
	}
	<-doneAck
	if time.Since(start) > 3*time.Second {
		t.Fatalf("wait_seconds did not wake immediately on acknowledgement (took %v)", time.Since(start))
	}
	if !strings.Contains(string(waitRaw), `"status":"acknowledged"`) || !strings.Contains(string(waitRaw), `"handled_by":"Pixel 9"`) || !strings.Contains(string(waitRaw), `"selected_option":"Ship now"`) {
		t.Fatalf("expected acknowledged response with selected_option from wait_seconds, got: %s", waitRaw)
	}
}
