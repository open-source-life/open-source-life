package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/model"
)

func (s *Server) authorizeOperation(ctx context.Context, principal Principal, op model.Operation) error {
	if principal.IsOwner() {
		return nil
	}
	if principal.Agent == nil {
		return &model.Error{Code: "owner_required", Message: "Authentication required for write operations"}
	}
	stream, _ := op.Payload["stream_id"].(string)
	if op.Kind != "item.create" {
		item, err := s.app.Item(ctx, op.ItemID, "")
		if err != nil {
			return err
		}
		stream = item.StreamID
	}
	if !principal.Agent.AllowsContent(stream, op.Kind) {
		return &model.Error{Code: "source_owned", Message: fmt.Sprintf("Agent does not have '%s' permission on stream '%s'", op.Kind, stream)}
	}
	return nil
}

func stripItemPrefix(id string) string {
	return strings.TrimPrefix(id, "item:")
}

func (s *Server) toolCreateItem(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		StreamID    string       `json:"stream_id"`
		Fields      model.Object `json:"fields"`
		Body        *string      `json:"body"`
		ItemID      string       `json:"item_id"`
		OperationID string       `json:"operation_id"`
		EditedAt    string       `json:"edited_at"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if in.StreamID == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "stream_id is required"})
	}
	if in.Fields == nil {
		in.Fields = model.Object{}
	}
	if err := app.CheckJSONNumbers(in.Fields); err != nil {
		return errorResult(err)
	}
	itemID := stripItemPrefix(in.ItemID)
	if itemID == "" {
		itemID = app.ID()
	}
	opID := in.OperationID
	if opID == "" {
		opID = app.ID()
	}
	editedAt := in.EditedAt
	if editedAt == "" {
		editedAt = app.Now()
	}
	payload := model.Object{
		"stream_id": in.StreamID,
		"fields":    in.Fields,
	}
	if in.Body != nil {
		payload["body"] = *in.Body
	}
	op := model.Operation{
		ID:            opID,
		DeviceID:      principal.DeviceID(),
		Kind:          "item.create",
		ItemID:        itemID,
		BaseRevision:  "",
		SchemaVersion: 1,
		EditedAt:      editedAt,
		Dependencies:  []string{},
		Payload:       payload,
	}
	if err := s.authorizeOperation(ctx, principal, op); err != nil {
		return errorResult(err)
	}
	res, err := s.app.Apply(ctx, op)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}

func (s *Server) toolUpdateItem(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		ItemID       string       `json:"item_id"`
		BaseRevision string       `json:"base_revision"`
		Fields       model.Object `json:"fields"`
		Body         *string      `json:"body"`
		Status       *string      `json:"status"`
		OperationID  string       `json:"operation_id"`
		EditedAt     string       `json:"edited_at"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	itemID := stripItemPrefix(in.ItemID)
	if itemID == "" || in.BaseRevision == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "item_id and base_revision are required"})
	}
	if err := app.CheckJSONNumbers(in.Fields); err != nil {
		return errorResult(err)
	}
	payload := model.Object{}
	if in.Fields != nil {
		payload["fields"] = in.Fields
	}
	if in.Body != nil {
		payload["body"] = *in.Body
	}
	if in.Status != nil {
		payload["status"] = *in.Status
	}
	if len(payload) == 0 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "Provide at least one of fields, body, or status"})
	}
	kind := "item.update"
	if in.Status != nil && in.Fields == nil && in.Body == nil {
		kind = "status.change"
	}
	opID := in.OperationID
	if opID == "" {
		opID = app.ID()
	}
	editedAt := in.EditedAt
	if editedAt == "" {
		editedAt = app.Now()
	}
	op := model.Operation{
		ID:            opID,
		DeviceID:      principal.DeviceID(),
		Kind:          kind,
		ItemID:        itemID,
		BaseRevision:  in.BaseRevision,
		SchemaVersion: 1,
		EditedAt:      editedAt,
		Dependencies:  []string{},
		Payload:       payload,
	}
	if err := s.authorizeOperation(ctx, principal, op); err != nil {
		return errorResult(err)
	}
	res, err := s.app.Apply(ctx, op)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}

func (s *Server) toolDeleteItem(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		ItemID       string `json:"item_id"`
		BaseRevision string `json:"base_revision"`
		Confirmed    bool   `json:"confirmed"`
		OperationID  string `json:"operation_id"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	itemID := stripItemPrefix(in.ItemID)
	if itemID == "" || in.BaseRevision == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "item_id and base_revision are required"})
	}
	opID := in.OperationID
	if opID == "" {
		opID = app.ID()
	}
	op := model.Operation{
		ID:            opID,
		DeviceID:      principal.DeviceID(),
		Kind:          "item.delete",
		ItemID:        itemID,
		BaseRevision:  in.BaseRevision,
		SchemaVersion: 1,
		EditedAt:      app.Now(),
		Dependencies:  []string{},
		Payload:       model.Object{"confirmed": in.Confirmed},
	}
	if err := s.authorizeOperation(ctx, principal, op); err != nil {
		return errorResult(err)
	}
	res, err := s.app.Apply(ctx, op)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}

func (s *Server) toolApplyOperation(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	var in struct {
		ID           string       `json:"id"`
		DeviceID     string       `json:"device_id"`
		Kind         string       `json:"kind"`
		ItemID       string       `json:"item_id"`
		BaseRevision string       `json:"base_revision"`
		EditedAt     string       `json:"edited_at"`
		Dependencies []string     `json:"dependencies"`
		Payload      model.Object `json:"payload"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	if in.ID == "" || in.Kind == "" || in.ItemID == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "id, kind, and item_id are required"})
	}
	if in.Payload == nil {
		in.Payload = model.Object{}
	}
	if err := app.CheckJSONNumbers(in.Payload); err != nil {
		return errorResult(err)
	}
	deviceID := in.DeviceID
	if deviceID == "" {
		deviceID = principal.DeviceID()
	}
	editedAt := in.EditedAt
	if editedAt == "" {
		editedAt = app.Now()
	}
	deps := in.Dependencies
	if deps == nil {
		deps = []string{}
	}
	op := model.Operation{
		ID:            in.ID,
		DeviceID:      deviceID,
		Kind:          in.Kind,
		ItemID:        in.ItemID,
		BaseRevision:  in.BaseRevision,
		SchemaVersion: 1,
		EditedAt:      editedAt,
		Dependencies:  deps,
		Payload:       in.Payload,
	}
	if err := s.authorizeOperation(ctx, principal, op); err != nil {
		return errorResult(err)
	}
	res, err := s.app.Apply(ctx, op)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(res)
}
