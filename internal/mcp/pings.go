package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
)

func pingTools(p Principal) []Tool {
	if normalizedProfile(p.Profile) == "wiki" || !p.AllowsDevicePing() {
		return nil
	}
	return []Tool{
		{
			Name:        "ping_devices",
			Description: "Call or ping the user's Android devices with a simple harmonic chime ringtone whose volume smoothly increases from 0 up to loud alarm volume, plus vibration and a full-screen alert synced in real time across mesh nodes. Use when the user asks to be called, woken up, or urgently notified.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title": map[string]any{
						"type":        "string",
						"description": "Short alert headline shown on the incoming call/ping screen (e.g. 'Build finished', 'Urgent check-in').",
					},
					"message": map[string]any{
						"type":        "string",
						"description": "Optional detailed message shown on the alert screen.",
					},
					"caller": map[string]any{
						"type":        "string",
						"description": "Optional caller/agent name shown on screen (defaults to connected agent name).",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"ring", "ping"},
						"description": "'ring' (default): loud continuous call/alarm until acknowledged, dismissed, or duration expires. 'ping': shorter loud alert burst.",
					},
					"sound": map[string]any{
						"type":        "string",
						"enum":        []string{"alarm", "ringtone", "notification"},
						"description": "Sound type to play (default 'alarm').",
					},
					"loud": map[string]any{
						"type":        "boolean",
						"description": "Play loudly on the alarm audio stream and temporarily boost volume (default true). Set false for a normal-volume alert.",
					},
					"duration_seconds": map[string]any{
						"type":        "integer",
						"minimum":     3,
						"maximum":     300,
						"description": "How long to ring before auto-stopping (default 60s for 'ring', 10s for 'ping').",
					},
					"target_devices": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional device names or node IDs to ring (omit to ring all connected Android devices).",
					},
					"wait_seconds": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"maximum":     30,
						"description": "Optional seconds (0–30) to wait for the user to acknowledge or dismiss the alert before returning.",
					},
				},
				"required":             []string{"title"},
				"additionalProperties": false,
			},
			Annotations: writeAnnot("Call / Ping Android Devices"),
		},
		{
			Name:        "get_device_pings",
			Description: "Inspect active or recent device calls/pings to see whether the user acknowledged, dismissed, or missed them (and on which device).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "Optional specific ping ID to inspect.",
					},
					"active_only": map[string]any{
						"type":        "boolean",
						"description": "Only return currently active ringing pings.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     50,
						"description": "Max recent pings to return (default 10).",
					},
				},
				"additionalProperties": false,
			},
			Annotations: roAnnot("Get Device Pings"),
		},
		{
			Name:        "cancel_device_ping",
			Description: "Stop and silence an active ringing call/ping across all connected Android devices.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "Ping ID to cancel.",
					},
					"note": map[string]any{
						"type":        "string",
						"description": "Optional reason for cancelling.",
					},
				},
				"required":             []string{"id"},
				"additionalProperties": false,
			},
			Annotations: idempAnnot("Cancel Device Ping"),
		},
	}
}

func (s *Server) toolPingDevices(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if !principal.AllowsDevicePing() {
		return errorResult(&model.Error{
			Code:    "permission_required",
			Message: "Calling/pinging devices requires owner authorization or the 'devices:ping' permission.",
		})
	}
	var in struct {
		Title           string   `json:"title"`
		Message         string   `json:"message"`
		Caller          string   `json:"caller"`
		Mode            string   `json:"mode"`
		Sound           string   `json:"sound"`
		Loud            *bool    `json:"loud"`
		DurationSeconds int      `json:"duration_seconds"`
		TargetDevices   []string `json:"target_devices"`
		WaitSeconds     int      `json:"wait_seconds"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if strings.TrimSpace(in.Title) == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "title is required"})
	}
	if in.WaitSeconds < 0 {
		in.WaitSeconds = 0
	}
	if in.WaitSeconds > 30 {
		in.WaitSeconds = 30
	}

	caller := strings.TrimSpace(in.Caller)
	if caller == "" {
		if principal.Agent != nil && strings.TrimSpace(principal.Agent.Name) != "" {
			caller = strings.TrimPrefix(strings.TrimSpace(principal.Agent.Name), "MCP: ")
		} else {
			caller = "AI Agent"
		}
	}

	ping, err := s.app.CreateDevicePing(ctx, app.CreateDevicePingInput{
		Title:           in.Title,
		Message:         in.Message,
		Caller:          caller,
		Mode:            in.Mode,
		Sound:           in.Sound,
		Loud:            in.Loud,
		DurationSeconds: in.DurationSeconds,
		TargetDevices:   in.TargetDevices,
	}, time.Now())
	if err != nil {
		return errorResult(err)
	}

	if in.WaitSeconds > 0 {
		updates, unsubscribe := s.app.Subscribe()
		defer unsubscribe()
		deadline := time.NewTimer(time.Duration(in.WaitSeconds) * time.Second)
		defer deadline.Stop()
		for {
			latest, gerr := s.app.GetDevicePing(ctx, ping.ID, time.Now())
			if gerr == nil {
				ping = latest
				if ping.Status != app.DevicePingStatusRinging {
					break
				}
			}
			select {
			case <-ctx.Done():
				goto doneWait
			case <-deadline.C:
				goto doneWait
			case <-updates:
			}
		}
	}
doneWait:
	sync := s.app.SyncStatus(ctx)
	return jsonResult(model.Object{
		"ping":            ping,
		"connected_peers": sync.ConnectedPeers,
		"total_peers":     sync.Peers,
	})
}

func (s *Server) toolGetDevicePings(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if !principal.AllowsDevicePing() {
		return errorResult(&model.Error{
			Code:    "permission_required",
			Message: "Reading device pings requires owner authorization or the 'devices:ping' permission.",
		})
	}
	var in struct {
		ID         string `json:"id"`
		ActiveOnly bool   `json:"active_only"`
		Limit      int    `json:"limit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if id := strings.TrimSpace(in.ID); id != "" {
		ping, err := s.app.GetDevicePing(ctx, id, time.Now())
		if err != nil {
			return errorResult(err)
		}
		return jsonResult(model.Object{"ping": ping})
	}
	if in.Limit <= 0 {
		in.Limit = 10
	}
	if in.Limit > 50 {
		in.Limit = 50
	}
	items, err := s.app.ListDevicePings(ctx, in.ActiveOnly, in.Limit, time.Now())
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(model.Object{"items": items, "count": len(items)})
}

func (s *Server) toolCancelDevicePing(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if !principal.AllowsDevicePing() {
		return errorResult(&model.Error{
			Code:    "permission_required",
			Message: "Cancelling device pings requires owner authorization or the 'devices:ping' permission.",
		})
	}
	var in struct {
		ID   string `json:"id"`
		Note string `json:"note"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if strings.TrimSpace(in.ID) == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "id is required"})
	}
	handledBy := "AI Agent"
	if principal.Agent != nil && strings.TrimSpace(principal.Agent.Name) != "" {
		handledBy = strings.TrimPrefix(strings.TrimSpace(principal.Agent.Name), "MCP: ")
	} else if principal.IsOwner() {
		handledBy = "Owner"
	}
	ping, err := s.app.UpdateDevicePingStatus(ctx, in.ID, app.DevicePingStatusCancelled, handledBy, in.Note, time.Now())
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(model.Object{"ping": ping})
}
