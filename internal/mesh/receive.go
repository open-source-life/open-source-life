package mesh

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

func (n *Node) authorPublicKey(ctx context.Context, author string) (ed25519.PublicKey, error) {
	rows, err := n.db.QueryContext(ctx,
		"SELECT payload FROM mesh_ops WHERE kind='identity' AND author=? ORDER BY seq ASC",
		author,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pub ed25519.PublicKey
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		payload, err := decodeStoredPayload(raw)
		if err != nil {
			return nil, err
		}
		var idp IdentityPayload
		if err := json.Unmarshal(payload, &idp); err != nil {
			return nil, err
		}
		nextPub, err := ParsePublicKey(idp.PublicKey)
		if err != nil {
			return nil, err
		}
		pub = nextPub
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(pub) == 0 {
		return nil, fmt.Errorf("unknown author identity %s", author)
	}
	return pub, nil
}

// Receive verifies Ed25519 signatures, content-addressed IDs, unbroken per-author
// hash chain continuity (rejecting orphans, gaps, duplicate genesis, and
// equivocation forks), and content-addressed blobs before applying ops.
func (n *Node) Receive(ctx context.Context, ops []Op, fromPeerURL string) (int, error) {
	n.receiveMu.Lock()
	defer n.receiveMu.Unlock()
	applied := 0
	for _, op := range ops {
		if op.ID == "" {
			return applied, errors.New("missing operation id")
		}
		var exists int
		if n.db.QueryRowContext(ctx, "SELECT count(*) FROM mesh_ops WHERE id=?", op.ID).Scan(&exists) == nil && exists > 0 {
			continue
		}
		var pub ed25519.PublicKey
		if op.IsGenesisIdentity() {
			var existingGenesis string
			err := n.db.QueryRowContext(ctx,
				"SELECT id FROM mesh_ops WHERE kind='identity' AND author=? AND prev='' LIMIT 1",
				op.Author,
			).Scan(&existingGenesis)
			if err == nil && existingGenesis != op.ID {
				return applied, fmt.Errorf("duplicate genesis identity for author %s", op.Author)
			}
		} else {
			var err error
			pub, err = n.authorPublicKey(ctx, op.Author)
			if err != nil {
				return applied, err
			}
		}
		if err := VerifyOp(op, pub); err != nil {
			return applied, err
		}
		if op.Kind == KindIdentity && !op.IsGenesisIdentity() {
			var idp IdentityPayload
			if err := json.Unmarshal(op.Payload, &idp); err != nil {
				return applied, fmt.Errorf("invalid identity rebind payload: %w", err)
			}
			if _, err := ParsePublicKey(idp.PublicKey); err != nil {
				return applied, fmt.Errorf("invalid identity rebind public key: %w", err)
			}
		}
		// Enforce unbroken per-author hash chain and reject equivocation forks for public ops.
		if IsPublicKind(op.Kind) && !op.IsGenesisIdentity() {
			if op.Prev == "" {
				return applied, fmt.Errorf("non-genesis public op %s missing prev link", op.ID)
			}
			var parentExists int
			if err := n.db.QueryRowContext(ctx,
				"SELECT count(*) FROM mesh_ops WHERE id=? AND author=? AND kind IN "+publicKindsSQL,
				op.Prev, op.Author,
			).Scan(&parentExists); err != nil {
				return applied, err
			}
			if parentExists == 0 {
				return applied, fmt.Errorf("chain discontinuity for author %s: missing prev %s", op.Author, op.Prev)
			}
			var existingID string
			err := n.db.QueryRowContext(ctx,
				"SELECT id FROM mesh_ops WHERE prev=? AND prev != '' AND author=? AND kind IN "+publicKindsSQL+" LIMIT 1",
				op.Prev, op.Author,
			).Scan(&existingID)
			if err == nil && existingID != op.ID {
				return applied, fmt.Errorf("equivocation detected for author %s at prev %s", op.Author, op.Prev)
			}
		}
		allowed := n.AllowsOp(op.Kind, op.EntityID, op.Payload)
		if !allowed && !IsPublicKind(op.Kind) {
			// Excluded unchained operational ops (wiki, collectors, preferences) stay off
			// this node completely without downloading blobs or writing local state.
			continue
		}
		// A failed transfer must leave the operation eligible for re-delivery.
		if allowed && op.Kind == KindWikiFile {
			if err := n.maybePullBlob(ctx, op, fromPeerURL); err != nil {
				return applied, err
			}
		}
		pendingVal := 1
		if !allowed {
			// Preserve chained public ops in mesh_ops so hash-chain and Merkle proofs
			// stay valid, while holding projection (pending=2) until re-enabled.
			pendingVal = 2
		}
		res, err := n.db.ExecContext(ctx,
			"INSERT OR IGNORE INTO mesh_ops(id, author, prev, hlc, node_id, kind, entity_id, payload, sig, received_at,pending) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
			op.ID, op.Author, op.Prev, op.HLC, op.NodeID, op.Kind, op.EntityID, encodeStoredPayload(op.Payload), op.Sig, time.Now().UTC().Format(time.RFC3339Nano), pendingVal,
		)
		if err != nil {
			return applied, err
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			continue
		}
		n.clock.Observe(op.HLC)
		applied++
	}
	return applied, n.projectPending(ctx, fromPeerURL)
}
