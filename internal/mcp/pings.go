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
			Description: "Call or ping the user's Android devices with a quote/question and tappable answer options. Audio begins completely silent for 3 seconds, then softly introduces a simple harmonic chime that grows very slowly up to loud alarm volume, synced in real time across mesh nodes. Always provide the question in 'message' and 2–6 concise answer choices in 'options'; the user's tapped choice is returned in 'selected_option'.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"message": map[string]any{
						"type":        "string",
						"description": "Required quote or question from the agent shown prominently on the call screen (e.g. 'Production deploy is ready — ship it now?').",
					},
					"options": map[string]any{
						"type":        "array",
						"minItems":    2,
						"maxItems":    6,
						"items":       map[string]any{"type": "string"},
						"description": "Required list of 2–6 concise answer options shown as tappable buttons on the call screen (e.g. ['Ship now', 'Wait 30 min', 'Cancel']).",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Optional short headline for logs/notifications (defaults from message if omitted).",
					},
					"caller": map[string]any{
						"type":        "string",
						"description": "Optional caller/agent name shown on screen (defaults to connected agent name).",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"ring", "ping"},
						"description": "'ring' (default): continuous call/alarm until answered or duration expires. 'ping': shorter alert burst.",
					},
					"sound": map[string]any{
						"type":        "string",
						"enum":        []string{"alarm", "ringtone", "notification"},
						"description": "Sound type to play (default 'alarm').",
					},
					"loud": map[string]any{
						"type":        "boolean",
						"description": "Play loudly on the alarm audio stream with a slow crescendo from silence (default true). Set false for a normal-volume alert.",
					},
					"duration_seconds": map[string]any{
						"type":        "integer",
						"minimum":     3,
						"maximum":     300,
						"description": "How long to ring before auto-stopping (default 120s for 'ring', 30s for 'ping').",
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
						"description": "Optional seconds (0–30) to wait for the user to pick an answer option before returning.",
					},
				},
				"required":             []string{"message", "options"},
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
		Options         []string `json:"options"`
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
	if strings.TrimSpace(in.Message) == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "message is required"})
	}
	if len(in.Options) < 2 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "options must contain between 2 and 6 distinct answer choices"})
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
		Options:         in.Options,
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
	ping, err := s.app.UpdateDevicePingStatus(ctx, in.ID, app.DevicePingStatusCancelled, handledBy, "", in.Note, time.Now())
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(model.Object{"ping": ping})
}
