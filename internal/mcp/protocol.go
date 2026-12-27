// Package mcp implements a Model Context Protocol (MCP) 2025-11-25 server for
// Open Source Life supporting Streamable HTTP and stdio transports.
package mcp

import (
	"encoding/json"

	"github.com/open-source-life/open-source-life/internal/model"
)

const (
	DefaultProtocolVersion = "2025-11-25"
	ServerName             = "open-source-life"
	DefaultVersion         = "0.2.0"
)

var supportedProtocolVersions = map[string]bool{
	"2025-11-25": true,
	"2025-06-18": true,
	"2025-03-26": true,
}

// IsSupportedProtocolVersion reports whether v is a supported MCP revision.
func IsSupportedProtocolVersion(v string) bool {
	return supportedProtocolVersions[v]
}

// Standard JSON-RPC 2.0 error codes.
const (
	ErrCodeParse          = -32700
	ErrCodeInvalidRequest = -32600
	ErrCodeMethodNotFound = -32601
	ErrCodeInvalidParams  = -32602
	ErrCodeInternal       = -32603
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type initializeResult struct {
	ProtocolVersion string             `json:"protocolVersion"`
	Capabilities    serverCapabilities `json:"capabilities"`
	ServerInfo      serverInfo         `json:"serverInfo"`
	Instructions    string             `json:"instructions,omitempty"`
}

type serverCapabilities struct {
	Tools     *struct{} `json:"tools,omitempty"`
	Resources *struct{} `json:"resources,omitempty"`
	Prompts   *struct{} `json:"prompts,omitempty"`
}

type ToolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`
}

type Tool struct {
	Name         string           `json:"name"`
	Description  string           `json:"description"`
	InputSchema  map[string]any   `json:"inputSchema"`
	OutputSchema map[string]any   `json:"outputSchema,omitempty"`
	Annotations  *ToolAnnotations `json:"annotations,omitempty"`
}

type EmbeddedResource struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

type Content struct {
	Type     string            `json:"type"`
	Text     string            `json:"text,omitempty"`
	Data     string            `json:"data,omitempty"`
	MimeType string            `json:"mimeType,omitempty"`
	Resource *EmbeddedResource `json:"resource,omitempty"`
}

type CallToolResult struct {
	Content           []Content `json:"content"`
	StructuredContent any       `json:"structuredContent,omitempty"`
	IsError           bool      `json:"isError,omitempty"`
}

type Resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type ResourceTemplate struct {
	URITemplate string `json:"uriTemplate"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type ResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

type ReadResourceResult struct {
	Contents []ResourceContent `json:"contents"`
}

type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type Prompt struct {
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

type PromptMessage struct {
	Role    string  `json:"role"`
	Content Content `json:"content"`
}

type GetPromptResult struct {
	Description string          `json:"description,omitempty"`
	Messages    []PromptMessage `json:"messages"`
}

func boolPtr(v bool) *bool { return &v }

func isNotification(req rpcRequest) bool {
	return len(req.ID) == 0
}

func jsonResult(v any) CallToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return errorResult(&model.Error{Code: "internal_error", Message: err.Error()})
	}
	res := CallToolResult{
		Content: []Content{{Type: "text", Text: string(b)}},
	}
	// Populate MCP structuredContent when payload encodes as a JSON object.
	if len(b) > 0 && b[0] == '{' {
		res.StructuredContent = v
	}
	return res
}

func textResult(text string) CallToolResult {
	return CallToolResult{
		Content: []Content{{Type: "text", Text: text}},
	}
}

func errorResult(err error) CallToolResult {
	problem := &model.Error{Code: "error", Message: err.Error()}
	if e, ok := err.(*model.Error); ok {
		problem = e
	}
	payload := map[string]any{"error": problem}
	b, _ := json.Marshal(payload)
	return CallToolResult{
		Content: []Content{{Type: "text", Text: string(b)}},
		IsError: true,
	}
}

func rateLimitErrorResult(retryAfterSeconds int, reason string) CallToolResult {
	if retryAfterSeconds < 1 {
		retryAfterSeconds = 1
	}
	payload := map[string]any{
		"error": map[string]any{
			"code":                "rate_limited",
			"message":             "Rate limit exceeded; retry after waiting",
			"retry_after_seconds": retryAfterSeconds,
			"rate_limit_reason":   reason,
		},
	}
	b, _ := json.Marshal(payload)
	return CallToolResult{
		Content: []Content{{Type: "text", Text: string(b)}},
		IsError: true,
	}
}
