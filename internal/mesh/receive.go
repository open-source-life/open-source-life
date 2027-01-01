package mesh

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (n *Node) authorPublicKey(ctx context.Context, author string) (ed25519.PublicKey, error) {
	return authorPublicKeyFrom(ctx, n.db, author)
}

func authorPublicKeyFrom(ctx context.Context, q queryer, author string) (ed25519.PublicKey, error) {
	rows, err := q.QueryContext(ctx,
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
	return n.receiveBatch(ctx, ops, fromPeerURL, false)
}

// ReceiveLive verifies and applies priority live ops (timers, items, identities,
// wiki, preferences) ahead of bulk archive backfill. Public ops whose prev is
// already local are inserted into mesh_ops normally; validly Ed25519-signed
// item.put ops whose prev is still behind an author's archive backfill are
// projected immediately and cached in memory until sequential backfill lands
// them into mesh_ops in unbroken chain order.
func (n *Node) ReceiveLive(ctx context.Context, ops []Op, fromPeerURL string) (int, error) {
	return n.receiveBatch(ctx, ops, fromPeerURL, true)
}

func (n *Node) receiveBatch(ctx context.Context, ops []Op, fromPeerURL string, liveMode bool) (int, error) {
	n.receiveMu.Lock()
	defer n.receiveMu.Unlock()
	applied := 0
	var insertedCount, maxInsertedSeq int64
	projectedLive := false
	resetLocalHead := false

	// Cache verified author keys within the batch so 500-op backfill batches
	// do not re-query and re-parse the author's identity op 500 times.
	authorPubs := make(map[string]ed25519.PublicKey, 4)
	var tx *sql.Tx
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()
	ensureTx := func() error {
		if tx != nil {
			return nil
		}
		var err error
		tx, err = n.db.BeginTx(ctx, nil)
		return err
	}
	flushTx := func() error {
		if tx == nil {
			return nil
		}
		err := tx.Commit()
		tx = nil
		if err == nil && resetLocalHead {
			n.writeMu.Lock()
			n.headPublicOpResolved = false
			n.writeMu.Unlock()
			resetLocalHead = false
		}
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, op := range ops {
		if op.ID == "" {
			_ = flushTx()
			return applied, errors.New("missing operation id")
		}
		if err := ensureTx(); err != nil {
			return applied, err
		}
		var exists int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM mesh_ops WHERE id=?", op.ID).Scan(&exists) == nil && exists > 0 {
			n.clearPendingLiveOp(op.ID)
			continue
		}
		var pub ed25519.PublicKey
		if op.IsGenesisIdentity() {
			var existingGenesis string
			err := tx.QueryRowContext(ctx,
				"SELECT id FROM mesh_ops WHERE kind='identity' AND author=? AND prev='' LIMIT 1",
				op.Author,
			).Scan(&existingGenesis)
			if err == nil && existingGenesis != op.ID {
				_ = flushTx()
				return applied, fmt.Errorf("duplicate genesis identity for author %s", op.Author)
			}
		} else {
			if cached, ok := authorPubs[op.Author]; ok {
				pub = cached
			} else {
				var err error
				pub, err = authorPublicKeyFrom(ctx, tx, op.Author)
				if err != nil {
					if liveMode {
						// Author's genesis identity hasn't arrived yet; skip on the
						// opportunistic live lane and let backfill deliver it.
						continue
					}
					_ = flushTx()
					return applied, err
				}
				authorPubs[op.Author] = pub
			}
		}
		if err := VerifyOp(op, pub); err != nil {
			_ = flushTx()
			return applied, err
		}
		if op.Kind == KindIdentity && !op.IsGenesisIdentity() {
			var idp IdentityPayload
			if err := json.Unmarshal(op.Payload, &idp); err != nil {
				_ = flushTx()
				return applied, fmt.Errorf("invalid identity rebind payload: %w", err)
			}
			if _, err := ParsePublicKey(idp.PublicKey); err != nil {
				_ = flushTx()
				return applied, fmt.Errorf("invalid identity rebind public key: %w", err)
			}
		}
		// Enforce unbroken per-author hash chain and reject equivocation forks for public ops.
		if IsPublicKind(op.Kind) && !op.IsGenesisIdentity() {
			if op.Prev == "" {
				_ = flushTx()
				return applied, fmt.Errorf("non-genesis public op %s missing prev link", op.ID)
			}
			var parentExists int
			if err := tx.QueryRowContext(ctx,
				"SELECT count(*) FROM mesh_ops WHERE id=? AND author=? AND kind IN "+publicKindsSQL,
				op.Prev, op.Author,
			).Scan(&parentExists); err != nil {
				_ = flushTx()
				return applied, err
			}
			if parentExists == 0 {
				if !liveMode {
					_ = flushTx()
					return applied, fmt.Errorf("chain discontinuity for author %s: missing prev %s", op.Author, op.Prev)
				}
				// On the priority live lane, project validly Ed25519-signed item.put ops
				// (including running/stopped timers) immediately even if the author's
				// archive backfill hasn't delivered op.Prev into mesh_ops yet.
				if op.Kind == KindItemPut && !n.hasPendingLiveOp(op.ID) {
					if err := flushTx(); err != nil {
						return applied, err
					}
					if n.AllowsOp(op.Kind, op.EntityID, op.Payload) && n.applyOp != nil {
						if err := n.applyOp(ctx, op); err != nil {
							return applied, err
						}
					}
					n.recordPendingLiveOp(op)
					n.clock.Observe(op.HLC)
					applied++
					projectedLive = true
				}
				continue
			}
			var existingID string
			err := tx.QueryRowContext(ctx,
				"SELECT id FROM mesh_ops WHERE prev=? AND prev != '' AND author=? AND kind IN "+publicKindsSQL+" LIMIT 1",
				op.Prev, op.Author,
			).Scan(&existingID)
			if err == nil && existingID != op.ID {
				_ = flushTx()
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
		// Flush the SQLite transaction before any remote HTTP blob fetch.
		if allowed && op.Kind == KindWikiFile {
			if wantSHA, ok, err := extractWikiBlobSHA(op); err != nil {
				_ = flushTx()
				return applied, err
			} else if ok && (n.hasBlob == nil || !n.hasBlob(wantSHA)) {
				if err := flushTx(); err != nil {
					return applied, err
				}
				if err := n.maybePullBlob(ctx, op, fromPeerURL); err != nil {
					return applied, err
				}
				if err := ensureTx(); err != nil {
					return applied, err
				}
			}
		}
		pendingVal := 1
		if !allowed {
			// Preserve chained public ops in mesh_ops so hash-chain and Merkle proofs
			// stay valid, while holding projection (pending=2) until re-enabled.
			pendingVal = 2
		}
		res, err := tx.ExecContext(ctx,
			"INSERT OR IGNORE INTO mesh_ops(id, author, prev, hlc, node_id, kind, entity_id, payload, sig, received_at,pending) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
			op.ID, op.Author, op.Prev, op.HLC, op.NodeID, op.Kind, op.EntityID, encodeStoredPayload(op.Payload), op.Sig, now, pendingVal,
		)
		if err != nil {
			_ = flushTx()
			return applied, err
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			n.clearPendingLiveOp(op.ID)
			continue
		}
		if seq, serr := res.LastInsertId(); serr == nil && seq > maxInsertedSeq {
			maxInsertedSeq = seq
		}
		insertedCount++
		if op.Kind == KindIdentity {
			delete(authorPubs, op.Author)
		}
		if op.Author == n.authorID && IsPublicKind(op.Kind) {
			_, _ = tx.ExecContext(ctx, "DELETE FROM meta WHERE key=?", headPublicOpMetaKey(n.authorID))
			resetLocalHead = true
		}
		n.clearPendingLiveOp(op.ID)
		n.clock.Observe(op.HLC)
		applied++
	}
	if err := flushTx(); err != nil {
		return applied, err
	}
	if insertedCount > 0 && maxInsertedSeq > 0 {
		n.bumpOpCount(maxInsertedSeq, insertedCount)
	}
	if err := n.projectPending(ctx, fromPeerURL); err != nil {
		return applied, err
	}
	if projectedLive {
		n.notifySubscribers()
		n.triggerLivePush()
	}
	return applied, nil
}
