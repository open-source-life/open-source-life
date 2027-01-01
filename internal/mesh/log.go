package mesh

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

const metaOpCountKey = "mesh_op_count"

func (n *Node) invalidateOpCount() {
	n.opCountMu.Lock()
	n.opCountValid = false
	n.opCountSeq = 0
	n.opCountVal = 0
	n.opCountMu.Unlock()
	_, _ = n.db.Exec("DELETE FROM meta WHERE key=?", metaOpCountKey)
}

func (n *Node) bumpOpCount(maxSeq, delta int64) {
	if delta <= 0 || maxSeq <= 0 {
		return
	}
	n.opCountMu.Lock()
	if n.opCountValid && maxSeq > n.opCountSeq {
		n.opCountSeq = maxSeq
		n.opCountVal += delta
	}
	n.opCountMu.Unlock()
}

// OpCount returns the exact (max(seq), count(*)) of mesh_ops in O(1) time by
// maintaining a persisted checkpoint in meta and counting only seq > checkpoint.
func (n *Node) OpCount(ctx context.Context) (int64, int64, error) {
	var headSeq int64
	if err := n.db.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0) FROM mesh_ops").Scan(&headSeq); err != nil {
		return 0, 0, err
	}
	n.opCountMu.Lock()
	defer n.opCountMu.Unlock()
	if headSeq == 0 {
		n.opCountValid = true
		n.opCountSeq = 0
		n.opCountVal = 0
		return 0, 0, nil
	}
	if n.opCountValid && n.opCountSeq == headSeq {
		return headSeq, n.opCountVal, nil
	}
	if !n.opCountValid {
		var raw string
		if err := n.db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", metaOpCountKey).Scan(&raw); err == nil {
			if seqStr, cntStr, ok := strings.Cut(raw, "|"); ok {
				s, err1 := strconv.ParseInt(seqStr, 10, 64)
				c, err2 := strconv.ParseInt(cntStr, 10, 64)
				if err1 == nil && err2 == nil && s >= 0 && c >= 0 && s <= headSeq {
					n.opCountValid = true
					n.opCountSeq = s
					n.opCountVal = c
				}
			}
		}
	}
	if n.opCountValid && n.opCountSeq == headSeq {
		return headSeq, n.opCountVal, nil
	}
	var count int64
	if n.opCountValid && n.opCountSeq > 0 && headSeq > n.opCountSeq {
		var delta int64
		if err := n.db.QueryRowContext(ctx, "SELECT count(*) FROM mesh_ops WHERE seq > ? AND seq <= ?", n.opCountSeq, headSeq).Scan(&delta); err != nil {
			return 0, 0, err
		}
		count = n.opCountVal + delta
	} else {
		if err := n.db.QueryRowContext(ctx, "SELECT count(*) FROM mesh_ops WHERE seq <= ?", headSeq).Scan(&count); err != nil {
			return 0, 0, err
		}
	}
	n.opCountValid = true
	n.opCountSeq = headSeq
	n.opCountVal = count
	_, _ = n.db.ExecContext(ctx,
		"INSERT OR REPLACE INTO meta(key, value) VALUES(?, ?)",
		metaOpCountKey, strconv.FormatInt(headSeq, 10)+"|"+strconv.FormatInt(count, 10),
	)
	return headSeq, count, nil
}

func scanOps(rows *sql.Rows) ([]Op, error) {
	out := []Op{}
	for rows.Next() {
		var op Op
		var rawPayload []byte
		if err := rows.Scan(&op.Seq, &op.ID, &op.Author, &op.Prev, &op.HLC, &op.NodeID, &op.Kind, &op.EntityID, &rawPayload, &op.Sig); err != nil {
			return nil, err
		}
		payload, err := decodeStoredPayload(rawPayload)
		if err != nil {
			return nil, err
		}
		op.Payload = payload
		out = append(out, op)
	}
	return out, rows.Err()
}

func (n *Node) OpsAfter(ctx context.Context, afterSeq int64, limit int) ([]Op, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := n.db.QueryContext(ctx,
		"SELECT seq, id, author, prev, hlc, node_id, kind, entity_id, payload, sig FROM mesh_ops WHERE seq > ? ORDER BY seq ASC LIMIT ?",
		afterSeq, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOps(rows)
}

// LiveOpsAfter returns non-archive operations (timers, items, identities,
// definitions, wiki, preferences, alerts) after afterSeq using the partial
// mesh_ops_live index so live state never waits behind historical archive backfill.
func (n *Node) LiveOpsAfter(ctx context.Context, afterSeq int64, limit int) ([]Op, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := n.db.QueryContext(ctx,
		"SELECT seq, id, author, prev, hlc, node_id, kind, entity_id, payload, sig FROM mesh_ops WHERE seq > ? AND kind != 'archive.put' ORDER BY seq ASC LIMIT ?",
		afterSeq, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOps(rows)
}

// PublicOpsAfter returns publicly verifiable log entries after afterSeq.
func (n *Node) PublicOpsAfter(ctx context.Context, afterSeq int64, limit int) ([]Op, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := n.db.QueryContext(ctx,
		"SELECT seq, id, author, prev, hlc, node_id, kind, entity_id, payload, sig FROM mesh_ops WHERE seq > ? AND kind IN "+publicKindsSQL+" ORDER BY seq ASC LIMIT ?",
		afterSeq, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOps(rows)
}

// AllPublicOps returns all public entries in canonical Merkle order (hlc ASC, id ASC).
func (n *Node) AllPublicOps(ctx context.Context) ([]Op, error) {
	rows, err := n.db.QueryContext(ctx,
		"SELECT seq, id, author, prev, hlc, node_id, kind, entity_id, payload, sig FROM mesh_ops WHERE kind IN "+publicKindsSQL+" ORDER BY hlc ASC, id ASC",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOps(rows)
}
