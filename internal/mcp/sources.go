package mcp

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
)

func (s *Server) toolListSources(ctx context.Context, principal Principal) CallToolResult {
	if !principal.IsAuthenticated() {
		return errorResult(&model.Error{Code: "owner_required", Message: "Authentication required to list sources"})
	}
	if s.sources == nil {
		return errorResult(&model.Error{Code: "unavailable", Message: "Sources are unavailable in direct mode; connect to the running Open Source Life service"})
	}
	items, err := s.sources.List(ctx)
	if err != nil {
		return errorResult(err)
	}
	if !principal.IsOwner() {
		filtered := []processing.Source{}
		for _, src := range items {
			if principal.AllowsSource(src.ID, "sources:read") {
				filtered = append(filtered, src)
			}
		}
		items = filtered
	}
	return jsonResult(map[string]any{"items": items})
}

func (s *Server) toolConfigureSource(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		SourceID string `json:"source_id"`
		Interval *int   `json:"interval"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if in.SourceID == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "source_id is required"})
	}
	if !principal.IsAuthenticated() {
		return errorResult(&model.Error{Code: "owner_required", Message: "Authentication required to configure sources"})
	}
	if !principal.AllowsSource(in.SourceID, "sources:configure") {
		return errorResult(&model.Error{Code: "source_owned", Message: "Agent does not have 'sources:configure' permission for this source"})
	}
	if s.sources == nil {
		return errorResult(&model.Error{Code: "unavailable", Message: "Sources are unavailable in direct mode; connect to the running Open Source Life service"})
	}
	src, err := s.sources.Configure(ctx, in.SourceID, in.Interval, in.Enabled)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(src)
}

func (s *Server) toolPushSourceBatch(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		SourceID  string          `json:"source_id"`
		BatchID   string          `json:"batch_id"`
		CheckedAt string          `json:"checked_at"`
		Complete  bool            `json:"complete"`
		Payload   json.RawMessage `json:"payload"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if in.SourceID == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "source_id is required"})
	}
	if !principal.IsAuthenticated() {
		return errorResult(&model.Error{Code: "owner_required", Message: "Authentication required to push source batches"})
	}
	if !principal.AllowsSource(in.SourceID, "sources:write") {
		return errorResult(&model.Error{Code: "source_owned", Message: "Agent does not have 'sources:write' permission for this source"})
	}
	if s.sources == nil {
		return errorResult(&model.Error{Code: "unavailable", Message: "Source ingestion is unavailable in direct mode; connect to the running Open Source Life service"})
	}
	var payloadCheck any
	d := json.NewDecoder(bytes.NewReader(in.Payload))
	d.UseNumber()
	if err := d.Decode(&payloadCheck); err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: "payload must be valid JSON"})
	}
	if err := app.CheckJSONNumbers(payloadCheck); err != nil {
		return errorResult(err)
	}
	agentID := "owner"
	if principal.Agent != nil {
		agentID = principal.Agent.ID
	}
	receipt, err := s.sources.Ingest(ctx, in.SourceID, agentID, processing.Batch{
		BatchID:   in.BatchID,
		CheckedAt: in.CheckedAt,
		Complete:  in.Complete,
		Payload:   in.Payload,
	})
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(receipt)
}

func (s *Server) toolGetMeshStatus(ctx context.Context, principal Principal) CallToolResult {
	if !principal.IsOwner() {
		return errorResult(&model.Error{Code: "owner_required", Message: "Owner authorization required to inspect mesh status"})
	}
	if s.app.Mesh != nil {
		status, err := s.app.Mesh.Status(ctx, false)
		if err != nil {
			return errorResult(err)
		}
		return jsonResult(status)
	}
	return jsonResult(s.app.SyncStatus(ctx))
}
