package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const maxMessageBytes = 4 << 20 // 4 MiB line limit for stdio/bridge

// HTTPHandler returns a Streamable HTTP MCP handler (POST /mcp, DELETE /mcp).
// resolve authenticates the HTTP request and returns either a Principal or an
// HTTP status code and error code to reject the request with.
func (s *Server) HTTPHandler(resolve func(*http.Request) (Principal, int, string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodDelete:
			// Stateless server: session termination succeeds immediately.
			w.WriteHeader(http.StatusNoContent)
			return
		case http.MethodGet:
			// Stateless Streamable HTTP server does not push unsolicited SSE streams on GET.
			w.Header().Set("Allow", "POST, DELETE")
			writeHTTPError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Use POST /mcp for JSON-RPC requests")
			return
		case http.MethodPost:
		default:
			w.Header().Set("Allow", "POST, DELETE")
			writeHTTPError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Use POST /mcp for JSON-RPC requests")
			return
		}

		if protoVer := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version")); protoVer != "" {
			if !IsSupportedProtocolVersion(protoVer) {
				writeHTTPError(w, http.StatusBadRequest, "unsupported_protocol_version", fmt.Sprintf("Unsupported MCP-Protocol-Version %q; supported: 2025-11-25, 2025-06-18, 2025-03-26", protoVer))
				return
			}
			w.Header().Set("MCP-Protocol-Version", protoVer)
		} else {
			w.Header().Set("MCP-Protocol-Version", DefaultProtocolVersion)
		}

		principal, errStatus, errCode := resolve(r)
		if errStatus != 0 {
			if errStatus == http.StatusUnauthorized && s.wwwAuthenticate != "" {
				w.Header().Set("WWW-Authenticate", s.wwwAuthenticate)
			}
			writeHTTPError(w, errStatus, errCode, strings.ReplaceAll(errCode, "_", " "))
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			writeHTTPError(w, http.StatusRequestEntityTooLarge, "request_too_large", "MCP request exceeds 2 MiB limit")
			return
		}

		out, err := s.HandleRaw(r.Context(), principal, raw)
		if err != nil {
			writeHTTPError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)
		_, _ = w.Write([]byte("\n"))
	})
}

func writeHTTPError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

// ServeStdio serves newline-delimited JSON-RPC 2.0 MCP messages over r/w.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer, principal Principal) error {
	reader := bufio.NewReaderSize(r, 64*1024)
	var writeMu sync.Mutex

	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		line, err := readLineLimited(reader, maxMessageBytes)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		out, handleErr := s.HandleRaw(ctx, principal, trimmed)
		if handleErr != nil {
			return handleErr
		}
		if len(out) == 0 {
			continue
		}
		writeMu.Lock()
		_, wErr := w.Write(append(compactJSON(out), '\n'))
		writeMu.Unlock()
		if wErr != nil {
			return wErr
		}
	}
}

// BridgeStdioToHTTP proxies newline-delimited JSON-RPC messages from stdio to a
// Streamable HTTP MCP endpoint (for example http://127.0.0.1:<port>/mcp).
func BridgeStdioToHTTP(ctx context.Context, r io.Reader, w io.Writer, endpointURL, bearerToken string, client *http.Client) error {
	return BridgeStdioToHTTPWithRediscover(ctx, r, w, endpointURL, bearerToken, client, nil)
}

// BridgeStdioToHTTPWithRediscover proxies stdio JSON-RPC messages to a Streamable
// HTTP MCP endpoint and, on transient connection errors, optionally rediscovers
// a restarted local service endpoint (e.g. a new loopback port) and retries once.
func BridgeStdioToHTTPWithRediscover(ctx context.Context, r io.Reader, w io.Writer, endpointURL, bearerToken string, client *http.Client, rediscover func(context.Context) (url, token string, ok bool)) error {
	if client == nil {
		client = &http.Client{Timeout: 130 * time.Second}
	}
	reader := bufio.NewReaderSize(r, 64*1024)
	var sessionID string

	doPost := func(payload []byte) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", DefaultProtocolVersion)
		if bearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+bearerToken)
		}
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}
		return client.Do(req)
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		line, err := readLineLimited(reader, maxMessageBytes)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}

		resp, err := doPost(trimmed)
		if err != nil && rediscover != nil {
			if newURL, newTok, ok := rediscover(ctx); ok && newURL != "" {
				endpointURL = newURL
				if newTok != "" {
					bearerToken = newTok
				}
				sessionID = ""
				resp, err = doPost(trimmed)
			}
		}
		if err != nil {
			if errOut := bridgeErrorResponse(trimmed, fmt.Sprintf("MCP endpoint unreachable: %v", err)); len(errOut) > 0 {
				if _, wErr := w.Write(append(errOut, '\n')); wErr != nil {
					return wErr
				}
			}
			continue
		}

		if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
			sessionID = sid
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxMessageBytes))
		resp.Body.Close()
		if readErr != nil {
			if errOut := bridgeErrorResponse(trimmed, fmt.Sprintf("Failed reading MCP response: %v", readErr)); len(errOut) > 0 {
				if _, wErr := w.Write(append(errOut, '\n')); wErr != nil {
					return wErr
				}
			}
			continue
		}

		if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			msg := strings.TrimSpace(string(body))
			if msg == "" {
				msg = resp.Status
			}
			if errOut := bridgeErrorResponse(trimmed, fmt.Sprintf("MCP HTTP %d: %s", resp.StatusCode, msg)); len(errOut) > 0 {
				if _, wErr := w.Write(append(errOut, '\n')); wErr != nil {
					return wErr
				}
			}
			continue
		}

		ct := resp.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "text/event-stream") {
			for _, msg := range extractSSEData(body) {
				if _, wErr := w.Write(append(compactJSON(msg), '\n')); wErr != nil {
					return wErr
				}
			}
			continue
		}

		out := compactJSON(bytes.TrimSpace(body))
		if len(out) == 0 {
			continue
		}
		if _, wErr := w.Write(append(out, '\n')); wErr != nil {
			return wErr
		}
	}
}

func readLineLimited(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) && len(buf) > 0 {
				return buf, nil
			}
			return nil, err
		}
		if len(buf)+len(chunk) > max {
			return nil, fmt.Errorf("MCP message exceeds %d bytes", max)
		}
		buf = append(buf, chunk...)
		if !isPrefix {
			return buf, nil
		}
	}
}

func compactJSON(raw []byte) []byte {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return bytes.TrimSpace(raw)
	}
	return buf.Bytes()
}

func bridgeErrorResponse(reqRaw []byte, message string) []byte {
	var req rpcRequest
	if err := json.Unmarshal(reqRaw, &req); err != nil || isNotification(req) {
		return nil
	}
	b, _ := json.Marshal(rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Error:   &rpcError{Code: ErrCodeInternal, Message: message},
	})
	return b
}

func extractSSEData(body []byte) [][]byte {
	var out [][]byte
	var dataLines [][]byte
	flush := func() {
		if len(dataLines) > 0 {
			joined := bytes.TrimSpace(bytes.Join(dataLines, []byte("\n")))
			if len(joined) > 0 {
				out = append(out, joined)
			}
			dataLines = nil
		}
	}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			flush()
			continue
		}
		if bytes.HasPrefix(line, []byte("data:")) {
			dataLines = append(dataLines, bytes.TrimSpace(line[5:]))
		}
	}
	flush()
	return out
}
