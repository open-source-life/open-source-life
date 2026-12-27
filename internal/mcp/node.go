package mcp

import (
	"context"
	"encoding/json"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
)

// NodeActions binds only operations available on the authenticated live node.
type NodeActions struct {
	Tools []Tool
	Call  func(context.Context, string, json.RawMessage) (any, error)
}

func timerTools(p Principal) []Tool {
	if normalizedProfile(p.Profile) == "kb" {
		return nil
	}
	var tools []Tool
	if p.IsOwner() || p.AllowsContent("time_entries", "item.update") {
		tools = append(tools, Tool{Name: "get_timer", Description: "Read active and recent timers and today's completed seconds.", InputSchema: map[string]any{"type": "object"}, Annotations: roAnnot("Read timer")})
		for _, action := range []string{"start", "stop"} {
			fields := []string{"id", "revision", "end_time"}
			description := "Stop the running timer. Supply id and revision for a conditional stop. Times use RFC3339."
			if action == "start" {
				if !p.AllowsContent("time_entries", "item.create") {
					continue
				}
				fields = []string{"title", "project", "project_color", "body", "start_time"}
				description = "Stop active timers and start one new timer atomically. Optional start_time uses RFC3339."
			}
			props := map[string]any{}
			for _, field := range fields {
				props[field] = map[string]any{"type": "string"}
			}
			tools = append(tools, Tool{Name: action + "_timer", Description: description, InputSchema: map[string]any{"type": "object", "properties": props, "additionalProperties": false}, Annotations: writeAnnot(action + " timer")})
		}
	}
	return tools
}

func (s *Server) nodeTool(ctx context.Context, p Principal, name string, args json.RawMessage) (CallToolResult, bool) {
	for _, tool := range timerTools(p) {
		if name != tool.Name {
			continue
		}
		var command app.TimerCommand
		if err := decodeArgs(args, &command); err != nil {
			return errorResult(err), true
		}
		if name == "get_timer" {
			v, err := s.app.TimerState(ctx, time.Now())
			if err != nil {
				return errorResult(err), true
			}
			return jsonResult(v), true
		}
		v, err := s.app.ChangeTimer(ctx, name == "start_timer", command, time.Now())
		if err != nil {
			return errorResult(err), true
		}
		return jsonResult(v), true
	}
	if p.IsOwner() && normalizedProfile(p.Profile) == "full" && p.Node != nil {
		for _, tool := range p.Node.Tools {
			if tool.Name != name {
				continue
			}
			v, err := p.Node.Call(ctx, name, args)
			if err != nil {
				return errorResult(err), true
			}
			return jsonResult(v), true
		}
	}
	if name == "start_timer" || name == "stop_timer" || name == "get_timer" {
		return errorResult(&model.Error{Code: "permission_required", Message: "Timer access not granted"}), true
	}
	return CallToolResult{}, false
}
