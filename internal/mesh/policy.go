package mesh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const (
	// Reserved workspace sync scopes (in addition to stream IDs like "hypotheses",
	// "time_entries", and "archive.<16hex>").
	ScopeWiki        = "wiki"
	ScopeCollectors  = "collectors"
	ScopePreferences = "preferences"

	metaSyncExcludeKey = "sync_exclude"
	maxSyncExclude     = 500
	maxScopeLength     = 200
)

// ArchiveStreamID matches ingest.StreamID so archive sync scopes use the exact
// same stream identifiers exposed in the registry and timeline columns.
func ArchiveStreamID(source string) string {
	sum := sha256.Sum256([]byte(source))
	return "archive." + hex.EncodeToString(sum[:8])
}

// OpScope returns the sync scope identifier for an operation, or "" for
// protocol-level operations (such as node identity) that always sync.
func OpScope(kind, entityID string, payload []byte) string {
	switch kind {
	case KindIdentity:
		return ""
	case KindWikiFile:
		return ScopeWiki
	case KindCollectorFile:
		return ScopeCollectors
	case KindCollectorSecret:
		if strings.HasPrefix(entityID, "_node:") {
			return ScopePreferences
		}
		return ScopeCollectors
	case KindPrefPut:
		return ScopePreferences
	case KindDefinitionPut:
		return strings.TrimSpace(entityID)
	case KindItemPut:
		var meta struct {
			StreamID string `json:"stream_id"`
		}
		if json.Unmarshal(payload, &meta) == nil {
			return strings.TrimSpace(meta.StreamID)
		}
		return ""
	case KindArchivePut:
		var meta struct {
			Source string `json:"source"`
			Index  *struct {
				Data *string `json:"data"`
			} `json:"index"`
		}
		if json.Unmarshal(payload, &meta) != nil {
			return ""
		}
		source := meta.Source
		if meta.Index != nil && meta.Index.Data != nil && *meta.Index.Data != "" {
			var projected struct {
				Source string `json:"source"`
			}
			if json.Unmarshal([]byte(*meta.Index.Data), &projected) == nil && projected.Source != "" {
				source = projected.Source
			}
		}
		if source == "" {
			return ""
		}
		return ArchiveStreamID(source)
	default:
		return ""
	}
}

func normalizeSyncScopes(scopes []string) ([]string, error) {
	if len(scopes) > maxSyncExclude {
		return nil, fmt.Errorf("sync_exclude cannot exceed %d entries", maxSyncExclude)
	}
	seen := make(map[string]bool, len(scopes))
	out := make([]string, 0, len(scopes))
	for _, raw := range scopes {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if len(s) > maxScopeLength {
			return nil, errors.New("sync scope identifier is too long")
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (n *Node) loadSyncExclude() {
	var raw string
	if err := n.db.QueryRow("SELECT value FROM meta WHERE key=?", metaSyncExcludeKey).Scan(&raw); err != nil || strings.TrimSpace(raw) == "" {
		return
	}
	var scopes []string
	if json.Unmarshal([]byte(raw), &scopes) != nil {
		return
	}
	normalized, err := normalizeSyncScopes(scopes)
	if err != nil {
		return
	}
	m := make(map[string]bool, len(normalized))
	for _, s := range normalized {
		m[s] = true
	}
	n.mu.Lock()
	n.syncExclude = m
	n.mu.Unlock()
}

// SyncExclude returns the sorted list of scopes kept local-only on this node.
func (n *Node) SyncExclude() []string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if len(n.syncExclude) == 0 {
		return nil
	}
	out := make([]string, 0, len(n.syncExclude))
	for s := range n.syncExclude {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// AllowsScope reports whether data belonging to scope syncs with peers on this node.
func (n *Node) AllowsScope(scope string) bool {
	if scope == "" {
		return true
	}
	n.mu.RLock()
	excluded := n.syncExclude[scope]
	n.mu.RUnlock()
	return !excluded
}

// AllowsOp reports whether op should sync on this node under the local sync policy.
func (n *Node) AllowsOp(kind, entityID string, payload []byte) bool {
	return n.AllowsScope(OpScope(kind, entityID, payload))
}

// SetSyncExclude persists this node's local-only sync exclusions. Re-enabled
// scopes immediately promote held remote ops, backfill local data, and trigger sync.
func (n *Node) SetSyncExclude(ctx context.Context, scopes []string) ([]string, error) {
	normalized, err := normalizeSyncScopes(scopes)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, err
	}
	if _, err := n.db.ExecContext(ctx, "INSERT OR REPLACE INTO meta(key, value) VALUES(?, ?)", metaSyncExcludeKey, string(encoded)); err != nil {
		return nil, err
	}

	next := make(map[string]bool, len(normalized))
	for _, s := range normalized {
		next[s] = true
	}
	n.mu.Lock()
	prev := n.syncExclude
	n.syncExclude = next
	cb := n.onSyncPolicyChanged
	n.mu.Unlock()

	var reenabled []string
	for s := range prev {
		if !next[s] {
			reenabled = append(reenabled, s)
		}
	}
	sort.Strings(reenabled)

	if len(reenabled) > 0 {
		if promoted, err := n.promoteHeldOps(ctx); err == nil && promoted > 0 {
			_ = n.ReplayPending(ctx)
		}
		// Reset peer cursors so unchained ops skipped while excluded can be re-exchanged.
		_, _ = n.db.ExecContext(ctx, "UPDATE mesh_peers SET last_seq=0, pushed_seq=0")
		if cb != nil {
			cb(ctx, reenabled)
		}
		n.notifySubscribers()
		n.triggerPush()
		n.restartAllPeerWorkers()
	}

	return normalized, nil
}

// promoteHeldOps moves previously held remote ops (pending=2) back to pending=1
// once their scope is allowed again.
func (n *Node) promoteHeldOps(ctx context.Context) (int, error) {
	rows, err := n.db.QueryContext(ctx, "SELECT seq, kind, entity_id, payload FROM mesh_ops WHERE pending=2 ORDER BY seq ASC")
	if err != nil {
		return 0, err
	}
	var seqs []int64
	for rows.Next() {
		var seq int64
		var kind, entityID string
		var rawPayload []byte
		if err := rows.Scan(&seq, &kind, &entityID, &rawPayload); err != nil {
			rows.Close()
			return 0, err
		}
		payload, err := decodeStoredPayload(rawPayload)
		if err != nil {
			continue
		}
		if n.AllowsOp(kind, entityID, payload) {
			seqs = append(seqs, seq)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(seqs) == 0 {
		return 0, nil
	}
	tx, err := n.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, seq := range seqs {
		if _, err := tx.ExecContext(ctx, "UPDATE mesh_ops SET pending=1 WHERE seq=? AND pending=2", seq); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(seqs), nil
}

// SyncOpsAfter returns up to limit ops after afterSeq eligible to send to peers,
// filtering out excluded unchained operational ops while preserving chained public
// ops (whose hash chain must remain unbroken). Also returns the highest scanned seq.
func (n *Node) SyncOpsAfter(ctx context.Context, afterSeq int64, limit int) ([]Op, int64, error) {
	return n.SyncOpsAfterExcluding(ctx, afterSeq, limit, "")
}

// SyncOpsAfterExcluding behaves like SyncOpsAfter, optionally skipping ops
// originated by excludeNodeID (used during mid-push periodic pulls so a peer
// skips ops it just uploaded and receives live ops from other peers promptly).
func (n *Node) SyncOpsAfterExcluding(ctx context.Context, afterSeq int64, limit int, excludeNodeID string) ([]Op, int64, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	const maxScanned = 10000
	out := make([]Op, 0, limit)
	cursor := afterSeq
	scanned := 0
	for len(out) < limit && scanned < maxScanned {
		batch, err := n.OpsAfter(ctx, cursor, limit)
		if err != nil {
			return nil, cursor, err
		}
		if len(batch) == 0 {
			break
		}
		for _, op := range batch {
			scanned++
			if op.Seq > cursor {
				cursor = op.Seq
			}
			if excludeNodeID != "" && op.NodeID == excludeNodeID {
				continue
			}
			if !IsPublicKind(op.Kind) && !n.AllowsOp(op.Kind, op.EntityID, op.Payload) {
				continue
			}
			out = append(out, op)
			if len(out) >= limit {
				break
			}
		}
		if len(batch) < limit {
			break
		}
	}
	return out, cursor, nil
}

const maxPendingLiveOps = 500

func (n *Node) hasPendingLiveOp(id string) bool {
	n.mu.RLock()
	_, ok := n.pendingLiveOps[id]
	n.mu.RUnlock()
	return ok
}

func (n *Node) recordPendingLiveOp(op Op) {
	op.Seq = 0
	n.mu.Lock()
	defer n.mu.Unlock()
	n.pendingLiveOps[op.ID] = op
	if len(n.pendingLiveOps) > maxPendingLiveOps {
		var oldestID, oldestHLC string
		for id, cur := range n.pendingLiveOps {
			if oldestID == "" || cur.HLC < oldestHLC {
				oldestID = id
				oldestHLC = cur.HLC
			}
		}
		if oldestID != "" {
			delete(n.pendingLiveOps, oldestID)
		}
	}
}

func (n *Node) clearPendingLiveOp(id string) {
	n.mu.Lock()
	delete(n.pendingLiveOps, id)
	n.mu.Unlock()
}

func (n *Node) pendingLiveOpsSnapshot(excludeNodeID string) []Op {
	n.mu.RLock()
	if len(n.pendingLiveOps) == 0 {
		n.mu.RUnlock()
		return nil
	}
	out := make([]Op, 0, len(n.pendingLiveOps))
	for _, op := range n.pendingLiveOps {
		if excludeNodeID != "" && op.NodeID == excludeNodeID {
			continue
		}
		out = append(out, op)
	}
	n.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].HLC != out[j].HLC {
			return out[i].HLC < out[j].HLC
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// SyncLiveOpsAfter returns up to limit non-archive ops after afterSeq using the
// partial mesh_ops_live index, plus any signature-verified pending live timer
// ops awaiting their author's archive backfill, so timers sync immediately.
func (n *Node) SyncLiveOpsAfter(ctx context.Context, afterSeq int64, limit int, excludeNodeID string) ([]Op, int64, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	out := make([]Op, 0, limit)
	cursor := afterSeq
	reachedEnd := false
	for len(out) < limit {
		batch, err := n.LiveOpsAfter(ctx, cursor, limit)
		if err != nil {
			return nil, cursor, err
		}
		if len(batch) == 0 {
			reachedEnd = true
			break
		}
		for _, op := range batch {
			if op.Seq > cursor {
				cursor = op.Seq
			}
			if excludeNodeID != "" && op.NodeID == excludeNodeID {
				continue
			}
			if !IsPublicKind(op.Kind) && !n.AllowsOp(op.Kind, op.EntityID, op.Payload) {
				continue
			}
			out = append(out, op)
			if len(out) >= limit {
				break
			}
		}
		if len(batch) < limit {
			reachedEnd = true
			break
		}
	}
	if reachedEnd && len(out) < limit {
		for _, op := range n.pendingLiveOpsSnapshot(excludeNodeID) {
			out = append(out, op)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, cursor, nil
}
