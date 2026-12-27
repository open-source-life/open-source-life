package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"

	"github.com/open-source-life/open-source-life/internal/mcp"
	"github.com/open-source-life/open-source-life/internal/model"
)

// Only named JSON operations are exposed. A tool cannot choose a URL, method,
// credentials, headers, or a peer transport. Re-enter the normal middleware.
func nodeActions(handler http.Handler, mux *http.ServeMux) func(*http.Request) *mcp.NodeActions {
	spec, err := LoadSwaggerSpec()
	if err != nil {
		panic(err)
	}
	routes := map[string]string{}
	bodies := map[string]any{}
	requiredBodies := map[string]bool{}
	queries := map[string][]string{}
	descriptions := map[string]string{}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			name, _ := op.Extensions["x-mcp-tool"].(string)
			if name == "" {
				continue
			}
			if _, exists := routes[name]; exists {
				panic("duplicate MCP action " + name)
			}
			for _, p := range op.Parameters {
				if p.Value != nil && p.Value.In == "query" {
					queries[name] = append(queries[name], p.Value.Name)
				}
			}
			routes[name] = method + " " + path
			descriptions[name] = op.Summary + " " + op.Description
			if op.RequestBody != nil && op.RequestBody.Value != nil {
				if mt := op.RequestBody.Value.Content.Get("application/json"); mt != nil && mt.Schema != nil {
					bodies[name] = mt.Schema.Value
					requiredBodies[name] = op.RequestBody.Value.Required
				}
			}
		}
	}
	var tools []mcp.Tool
	for name, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		probe, _ := http.NewRequest(method, strings.NewReplacer("{id}", "sample", "{rev}", "rev", "{revision}", "rev").Replace(path), nil)
		if _, pattern := mux.Handler(probe); pattern == "/" || pattern == "" {
			continue
		}
		read := method == "GET"
		destructive := !read
		props := map[string]any{}
		var required []string
		for _, part := range strings.Split(path, "/") {
			if strings.HasPrefix(part, "{") {
				key := strings.Trim(part, "{}")
				props[key] = map[string]any{"type": "string", "minLength": 1}
				required = append(required, key)
			}
		}
		if read {
			props["query"] = map[string]any{"type": "object", "description": "Optional query parameters: " + strings.Join(queries[name], ", "), "additionalProperties": map[string]any{"type": "string"}}
		} else if body, ok := bodies[name]; ok {
			props["body"] = body
			if requiredBodies[name] {
				required = append(required, "body")
			}
		}
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if len(required) > 0 {
			schema["required"] = required
		}
		tools = append(tools, mcp.Tool{Name: name, Description: strings.TrimSpace("Owner only. " + route + ". " + descriptions[name]), InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: &read, DestructiveHint: &destructive}})
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	return func(original *http.Request) *mcp.NodeActions {
		return &mcp.NodeActions{Tools: tools, Call: func(ctx context.Context, name string, args json.RawMessage) (any, error) {
			method, path, ok := strings.Cut(routes[name], " ")
			if !ok {
				return nil, fmt.Errorf("unknown operation")
			}
			var input struct {
				ID       string            `json:"id"`
				Rev      string            `json:"rev"`
				Revision string            `json:"revision"`
				Query    map[string]string `json:"query"`
				Body     json.RawMessage   `json:"body"`
			}
			if len(args) > 0 {
				dec := json.NewDecoder(bytes.NewReader(args))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&input); err != nil {
					return nil, &model.Error{Code: "invalid_request", Message: err.Error()}
				}
			}
			for key, value := range map[string]string{"{id}": input.ID, "{rev}": input.Rev, "{revision}": input.Revision} {
				if !strings.Contains(path, key) {
					continue
				}
				if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\{}") {
					return nil, &model.Error{Code: "invalid_request", Message: "Invalid " + key}
				}
				path = strings.ReplaceAll(path, key, url.PathEscape(value))
			}
			q := url.Values{}
			for k, v := range input.Query {
				q.Set(k, v)
			}
			if requiredBodies[name] && len(input.Body) == 0 {
				return nil, &model.Error{Code: "invalid_request", Message: "Request body is required"}
			}
			if len(input.Body) == 0 && method != "GET" {
				input.Body = json.RawMessage("{}")
			}
			req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(input.Body))
			if err != nil {
				return nil, err
			}
			req.Host = original.Host
			req.URL.RawQuery = q.Encode()
			for _, key := range []string{"Authorization", "Cookie", "Origin", "X-CSRF-Token"} {
				if v := original.Header.Get(key); v != "" {
					req.Header.Set(key, v)
				}
			}
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code >= 300 {
				var problem struct {
					Error *model.Error `json:"error"`
				}
				if json.Unmarshal(w.Body.Bytes(), &problem) == nil && problem.Error != nil {
					return nil, problem.Error
				}
				return nil, fmt.Errorf("%s failed (%d)", name, w.Code)
			}
			if w.Body.Len() == 0 {
				return model.Object{"status": "ok"}, nil
			}
			if !json.Valid(w.Body.Bytes()) {
				return nil, fmt.Errorf("expected JSON response")
			}
			if name == "update_node" {
				var status map[string]json.RawMessage
				if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
					return nil, err
				}
				delete(status, "cluster_key")
				return status, nil
			}
			return json.RawMessage(w.Body.Bytes()), nil
		}}
	}
}
