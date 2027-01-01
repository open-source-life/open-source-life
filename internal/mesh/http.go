package mesh

import (
	"bytes"
	"compress/gzip"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AuthorizePeer returns true if the request carries the node's cluster key.
func (n *Node) AuthorizePeer(r *http.Request) bool {
	authz := r.Header.Get("Authorization")
	if !strings.HasPrefix(authz, "Bearer ") {
		return false
	}
	token := strings.TrimPrefix(authz, "Bearer ")
	key := n.ClusterKey()
	return len(token) > 0 && subtle.ConstantTimeCompare([]byte(token), []byte(key)) == 1
}

// RegisterHTTP mounts cluster peer endpoints, owner management endpoints, and
// public read-only verifiable transparency log endpoints (/api/v1/log/*).
func (n *Node) RegisterHTTP(mux *http.ServeMux, isOwner func(*http.Request) bool) {
	writeJSON := func(w http.ResponseWriter, r *http.Request, status int, v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			http.Error(w, "encode error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if len(raw) >= 1024 && r != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			var zbuf bytes.Buffer
			gw := gzip.NewWriter(&zbuf)
			if _, werr := gw.Write(raw); werr == nil && gw.Close() == nil && zbuf.Len() < len(raw) {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Vary", "Accept-Encoding")
				w.WriteHeader(status)
				_, _ = w.Write(zbuf.Bytes())
				return
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write(raw)
	}
	writeErr := func(w http.ResponseWriter, status int, code, msg string) {
		writeJSON(w, nil, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
	}
	requirePeer := func(w http.ResponseWriter, r *http.Request) bool {
		if !n.AuthorizePeer(r) {
			writeErr(w, http.StatusUnauthorized, "mesh_auth_required", "Valid cluster key required")
			return false
		}
		return true
	}
	requireOwner := func(w http.ResponseWriter, r *http.Request) bool {
		if isOwner == nil || !isOwner(r) {
			writeErr(w, http.StatusUnauthorized, "owner_required", "Owner authorization required")
			return false
		}
		return true
	}
	requirePublicLogAccess := func(w http.ResponseWriter, r *http.Request) bool {
		if n.nodeIsPublic() || (isOwner != nil && isOwner(r)) || n.AuthorizePeer(r) {
			return true
		}
		writeErr(w, http.StatusUnauthorized, "private_node", "This node is private")
		return false
	}

	// Public read-only verifiable transparency log (zero trust required when node is public).
	mux.HandleFunc("GET /api/v1/log/head", func(w http.ResponseWriter, r *http.Request) {
		if !requirePublicLogAccess(w, r) {
			return
		}
		head, err := n.TreeHead(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "log_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, head)
	})
	mux.HandleFunc("GET /api/v1/log/entries", func(w http.ResponseWriter, r *http.Request) {
		if !requirePublicLogAccess(w, r) {
			return
		}
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		entries, err := n.PublicOpsAfter(r.Context(), after, limit)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "log_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"entries": entries})
	})
	mux.HandleFunc("GET /api/v1/log/proof/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requirePublicLogAccess(w, r) {
			return
		}
		ep, err := n.EntryProof(r.Context(), r.PathValue("id"))
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "not_found", "Public log entry not found")
			return
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "log_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, ep)
	})
	mux.HandleFunc("GET /api/v1/log/verify", func(w http.ResponseWriter, r *http.Request) {
		if !requirePublicLogAccess(w, r) {
			return
		}
		report, err := n.Verify(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "log_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, report)
	})
	serveSSE := func(w http.ResponseWriter, r *http.Request, eventName string, publicOnly, liveOnly bool) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeErr(w, http.StatusInternalServerError, "stream_unsupported", "Streaming unsupported")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		excludeNode := strings.TrimSpace(r.URL.Query().Get("exclude_node"))
		sentPending := map[string]struct{}{}
		ch, unsub := n.subscribe()
		defer unsub()
		// Emit an immediate SSE comment frame so reverse proxies (nginx, CDN, HTTP/2)
		// flush response headers immediately even when there is no backlog.
		if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
			return
		}
		flusher.Flush()

		drain := func() error {
			for {
				var batch []Op
				var nextAfter int64
				var err error
				if publicOnly {
					batch, err = n.PublicOpsAfter(r.Context(), after, 500)
				} else if liveOnly {
					batch, nextAfter, err = n.SyncLiveOpsAfter(r.Context(), after, 500, excludeNode)
				} else {
					batch, nextAfter, err = n.SyncOpsAfterExcluding(r.Context(), after, 500, excludeNode)
				}
				if err != nil {
					return err
				}
				if nextAfter > after {
					after = nextAfter
				}
				if len(batch) == 0 {
					return nil
				}
				emittedCount := 0
				for _, op := range batch {
					if op.Seq == 0 {
						if _, dup := sentPending[op.ID]; dup {
							continue
						}
						sentPending[op.ID] = struct{}{}
					}
					raw, _ := json.Marshal(op)
					if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", op.Seq, eventName, raw); err != nil {
						return err
					}
					emittedCount++
					if op.Seq > after {
						after = op.Seq
					}
				}
				if emittedCount > 0 {
					flusher.Flush()
				}
				if len(batch) < 500 {
					return nil
				}
			}
		}

		if err := drain(); err != nil {
			return
		}
		ping := time.NewTicker(n.ssePingInterval)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ch:
				if err := drain(); err != nil {
					return
				}
			case <-ping.C:
				if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	}
	mux.HandleFunc("GET /api/v1/log/stream", func(w http.ResponseWriter, r *http.Request) {
		if !requirePublicLogAccess(w, r) {
			return
		}
		serveSSE(w, r, "entry", true, false)
	})

	// Cluster peer-to-peer endpoints
	mux.HandleFunc("GET /api/v1/mesh/info", func(w http.ResponseWriter, r *http.Request) {
		if !requirePeer(w, r) {
			return
		}
		info, err := n.Info(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "mesh_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, info)
	})
	mux.HandleFunc("GET /api/v1/mesh/ops", func(w http.ResponseWriter, r *http.Request) {
		if !requirePeer(w, r) {
			return
		}
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		excludeNode := strings.TrimSpace(r.URL.Query().Get("exclude_node"))
		liveOnly := r.URL.Query().Get("live") == "1"
		var (
			ops     []Op
			nextSeq int64
			err     error
		)
		if liveOnly {
			ops, nextSeq, err = n.SyncLiveOpsAfter(r.Context(), after, limit, excludeNode)
		} else {
			ops, nextSeq, err = n.SyncOpsAfterExcluding(r.Context(), after, limit, excludeNode)
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "mesh_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"ops": ops, "next_seq": nextSeq, "live": liveOnly})
	})
	mux.HandleFunc("POST /api/v1/mesh/ops", func(w http.ResponseWriter, r *http.Request) {
		if !requirePeer(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
		var bodyReader io.Reader = r.Body
		if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
			gr, err := gzip.NewReader(r.Body)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "invalid_request", "Invalid gzip mesh ops payload")
				return
			}
			defer gr.Close()
			bodyReader = io.LimitReader(gr, 32<<20)
		}
		var req struct {
			Ops     []Op   `json:"ops"`
			FromURL string `json:"from_url,omitempty"`
		}
		if err := json.NewDecoder(bodyReader).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_request", "Invalid mesh ops payload")
			return
		}
		liveMode := r.URL.Query().Get("live") == "1"
		var (
			applied int
			err     error
		)
		if liveMode {
			applied, err = n.ReceiveLive(r.Context(), req.Ops, normalizePeerURL(req.FromURL))
		} else {
			applied, err = n.Receive(r.Context(), req.Ops, normalizePeerURL(req.FromURL))
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "mesh_verify_failed", err.Error())
			return
		}
		if applied > 0 {
			for _, op := range req.Ops {
				if op.Kind != KindArchivePut {
					n.triggerLivePush()
					break
				}
			}
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"applied": applied})
	})
	mux.HandleFunc("POST /api/v1/mesh/witness", func(w http.ResponseWriter, r *http.Request) {
		if !requirePeer(w, r) {
			return
		}
		var req struct {
			TreeSize int64      `json:"tree_size"`
			Root     string     `json:"root"`
			Witness  WitnessSig `json:"witness"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_request", "Invalid witness payload")
			return
		}
		if err := n.AddWitness(r.Context(), req.TreeSize, req.Root, req.Witness); err != nil {
			writeErr(w, http.StatusBadRequest, "witness_verify_failed", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"status": "recorded"})
	})
	mux.HandleFunc("GET /api/v1/mesh/stream", func(w http.ResponseWriter, r *http.Request) {
		if !requirePeer(w, r) {
			return
		}
		serveSSE(w, r, "op", false, r.URL.Query().Get("live") == "1")
	})
	mux.HandleFunc("HEAD /api/v1/mesh/blobs/{sha256}", func(w http.ResponseWriter, r *http.Request) {
		if !requirePeer(w, r) {
			return
		}
		sha, err := validateBlobSHA(r.PathValue("sha256"))
		if err != nil || n.hasBlob == nil || !n.hasBlob(sha) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("PUT /api/v1/mesh/blobs/{sha256}", func(w http.ResponseWriter, r *http.Request) {
		if !requirePeer(w, r) {
			return
		}
		if n.saveBlob == nil {
			writeErr(w, http.StatusNotFound, "not_found", "Blob store unavailable")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBlobBytes)
		if err := n.ReceiveBlob(r.Context(), r.PathValue("sha256"), r.Body); err != nil {
			writeErr(w, http.StatusBadRequest, "blob_verify_failed", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"status": "stored"})
	})
	mux.HandleFunc("GET /api/v1/mesh/blobs/{sha256}", func(w http.ResponseWriter, r *http.Request) {
		if !requirePeer(w, r) {
			return
		}
		if n.openBlob == nil {
			writeErr(w, http.StatusNotFound, "not_found", "Blob store unavailable")
			return
		}
		rc, err := n.openBlob(r.Context(), r.PathValue("sha256"))
		if err != nil {
			writeErr(w, http.StatusNotFound, "not_found", "Blob not found")
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "private, immutable")
		_, _ = io.Copy(w, rc)
	})

	// Owner management endpoints
	mux.HandleFunc("GET /api/v1/mesh/status", func(w http.ResponseWriter, r *http.Request) {
		if !requireOwner(w, r) {
			return
		}
		st, err := n.Status(r.Context(), true)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "mesh_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, st)
	})
	mux.HandleFunc("PATCH /api/v1/mesh/node", func(w http.ResponseWriter, r *http.Request) {
		if !requireOwner(w, r) {
			return
		}
		var req struct {
			Public      *bool     `json:"public,omitempty"`
			NodeName    *string   `json:"node_name,omitempty"`
			SyncExclude *[]string `json:"sync_exclude,omitempty"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_request", "Invalid node settings payload")
			return
		}
		if req.Public != nil {
			if n.setPublic == nil {
				writeErr(w, http.StatusNotImplemented, "unsupported", "Node visibility setting unavailable")
				return
			}
			if err := n.setPublic(r.Context(), *req.Public); err != nil {
				writeErr(w, http.StatusInternalServerError, "mesh_error", err.Error())
				return
			}
		}
		if req.NodeName != nil {
			if err := n.SetNodeName(r.Context(), *req.NodeName); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid_request", err.Error())
				return
			}
		}
		if req.SyncExclude != nil {
			if _, err := n.SetSyncExclude(r.Context(), *req.SyncExclude); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid_request", err.Error())
				return
			}
		}
		st, err := n.Status(r.Context(), true)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "mesh_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, st)
	})
	mux.HandleFunc("POST /api/v1/mesh/peers", func(w http.ResponseWriter, r *http.Request) {
		if !requireOwner(w, r) {
			return
		}
		var req struct {
			URL        string `json:"url"`
			Name       string `json:"name"`
			ClusterKey string `json:"cluster_key"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_request", "Invalid peer payload")
			return
		}
		peer, err := n.AddPeer(r.Context(), req.URL, req.Name, req.ClusterKey)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, peer)
	})
	mux.HandleFunc("DELETE /api/v1/mesh/peers/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireOwner(w, r) {
			return
		}
		if err := n.RemovePeer(r.Context(), r.PathValue("id")); err != nil {
			writeErr(w, http.StatusInternalServerError, "mesh_error", err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"status": "removed"})
	})
	mux.HandleFunc("POST /api/v1/mesh/sync", func(w http.ResponseWriter, r *http.Request) {
		if !requireOwner(w, r) {
			return
		}
		if r.URL.Query().Get("reconnect") == "1" {
			n.ReconnectPeers(r.Context())
		}
		err := n.SyncAll(r.Context())
		st, _ := n.Status(r.Context(), false)
		if err != nil {
			writeJSON(w, r, http.StatusOK, map[string]any{"status": st, "warning": err.Error()})
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"status": st})
	})
}
