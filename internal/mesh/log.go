package mesh

import (
	"context"
	"database/sql"
)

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
