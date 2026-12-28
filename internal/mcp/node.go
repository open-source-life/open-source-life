package mcp

import (
	"context"
	"encoding/json"
)

// NodeActions binds only operations available on the authenticated live node.
type NodeActions struct {
	Tools []Tool
	Call  func(context.Context, string, json.RawMessage) (any, error)
}

func (s *Server) nodeTool(ctx context.Context, p Principal, name string, args json.RawMessage) (CallToolResult, bool) {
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
	return CallToolResult{}, false
}
