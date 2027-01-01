package mesh

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

func (n *Node) NextHLC() string { return n.clock.Next() }

// ObserveDB advances the local HLC past any newly imported mesh_ops and schedules peer push.
func (n *Node) ObserveDB(ctx context.Context) {
	n.invalidateTreeCache()
	n.invalidateOpCount()
	n.writeMu.Lock()
	n.headPublicOpResolved = false
	if n.authorID != "" {
		_, _ = n.db.ExecContext(ctx, "DELETE FROM meta WHERE key=?", headPublicOpMetaKey(n.authorID))
	}
	n.writeMu.Unlock()
	var maxHLC string
	_ = n.db.QueryRowContext(ctx, "SELECT coalesce(max(hlc), '') FROM mesh_ops").Scan(&maxHLC)
	if maxHLC != "" {
		n.clock.Observe(maxHLC)
	}
	n.triggerPush()
}

// RecordLocal signs and appends a locally originated mutation to mesh_ops,
// chaining public entries onto this node's per-author hash chain.
func (n *Node) RecordLocal(ctx context.Context, kind, entityID string, payload any) (Op, error) {
	return n.RecordLocalWithHLC(ctx, n.clock.Next(), kind, entityID, payload)
}

func (n *Node) RecordLocalWithHLC(ctx context.Context, hlc, kind, entityID string, payload any) (Op, error) {
	ops, err := n.recordLocal(ctx, []LocalOp{{HLC: hlc, Kind: kind, EntityID: entityID, Payload: payload}})
	if err != nil {
		return Op{}, err
	}
	if len(ops) == 0 {
		return Op{}, nil
	}
	return ops[0], nil
}

// RecordLocalBatch signs and appends multiple local ops in one transaction.
func (n *Node) RecordLocalBatch(ctx context.Context, inputs []LocalOp) (int, error) {
	ops, err := n.recordLocal(ctx, inputs)
	return len(ops), err
}

func (n *Node) recordLocal(ctx context.Context, inputs []LocalOp) ([]Op, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	return n.CommitLocal(ctx, func(*sql.Tx) ([]LocalOp, error) { return inputs, nil })
}

// CommitLocal writes a domain edit and its signed operations in one transaction.
// Take the author lock before opening SQLite so every writer has the same lock order.
func (n *Node) CommitLocal(ctx context.Context, edit func(*sql.Tx) ([]LocalOp, error)) ([]Op, error) {
	n.writeMu.Lock()
	defer n.writeMu.Unlock()
	if !n.headPublicOpResolved {
		if err := n.resolveHeadPublicOpIDLocked(ctx); err != nil {
			return nil, err
		}
	}
	tx, err := n.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	inputs, err := edit(tx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	emitted := make([]Op, 0, len(inputs))
	curPrev := n.headPublicOpID
	var lastSeq int64
	for _, in := range inputs {
		raw, err := json.Marshal(in.Payload)
		if err != nil {
			return nil, err
		}
		if !n.AllowsOp(in.Kind, in.EntityID, raw) {
			continue
		}
		hlc := in.HLC
		if hlc == "" {
			hlc = n.clock.Next()
		}
		prev := ""
		if IsPublicKind(in.Kind) {
			prev = curPrev
		}
		op, err := Finalize(Op{
			Author:   n.authorID,
			Prev:     prev,
			HLC:      hlc,
			NodeID:   n.nodeID,
			Kind:     in.Kind,
			EntityID: in.EntityID,
			Payload:  raw,
		}, n.privKey)
		if err != nil {
			return nil, err
		}
		res, err := tx.ExecContext(ctx,
			"INSERT OR IGNORE INTO mesh_ops(id, author, prev, hlc, node_id, kind, entity_id, payload, sig, received_at) VALUES(?,?,?,?,?,?,?,?,?,?)",
			op.ID, op.Author, op.Prev, op.HLC, op.NodeID, op.Kind, op.EntityID, encodeStoredPayload(op.Payload), op.Sig, now,
		)
		if err != nil {
			return nil, err
		}
		if affected, _ := res.RowsAffected(); affected > 0 {
			if seq, err := res.LastInsertId(); err == nil {
				op.Seq = seq
				if seq > lastSeq {
					lastSeq = seq
				}
			}
			if IsPublicKind(in.Kind) {
				curPrev = op.ID
			}
			emitted = append(emitted, op)
		}
	}
	if curPrev != n.headPublicOpID {
		persistHeadPublicOp(ctx, tx, n.authorID, curPrev)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	n.headPublicOpID = curPrev
	n.headPublicOpResolved = true
	if len(emitted) > 0 && lastSeq > 0 {
		n.bumpOpCount(lastSeq, int64(len(emitted)))
	}

	if len(emitted) > 0 {
		hasLive := false
		for _, op := range emitted {
			if op.Kind != KindArchivePut {
				hasLive = true
				break
			}
		}
		n.notifySubscribers()
		if hasLive {
			n.triggerLivePush()
		}
		n.triggerPush()
	}
	return emitted, nil
}
