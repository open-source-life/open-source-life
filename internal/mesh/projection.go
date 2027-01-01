package mesh

import (
	"context"
)

// ReplayPending retries remote operations interrupted between ingestion and projection.
// Domain writers must tolerate a retry after a crash between apply and acknowledgement.
func (n *Node) ReplayPending(ctx context.Context) error {
	n.receiveMu.Lock()
	defer n.receiveMu.Unlock()
	return n.projectPending(ctx, "")
}

func (n *Node) projectPending(ctx context.Context, fromPeerURL string) error {
	projected := false
	for {
		rows, err := n.db.QueryContext(ctx, "SELECT seq,id,author,prev,hlc,node_id,kind,entity_id,payload,sig FROM mesh_ops WHERE pending=1 ORDER BY seq LIMIT 200")
		if err != nil {
			return err
		}
		ops, err := scanOps(rows)
		rows.Close()
		if err != nil || len(ops) == 0 {
			if err == nil && projected && (fromPeerURL == "" || n.hasOtherPeers(ctx, fromPeerURL)) {
				n.triggerPush()
			}
			return err
		}
		var batch []Op
		var applyOps []Op
		var heldOps []Op
		for _, op := range ops {
			if op.Kind == KindIdentity {
				applyOps = append(applyOps, op)
				continue
			}
			if !n.AllowsOp(op.Kind, op.EntityID, op.Payload) {
				heldOps = append(heldOps, op)
				continue
			}
			applyOps = append(applyOps, op)
			batch = append(batch, op)
		}
		for _, op := range heldOps {
			if _, err := n.db.ExecContext(ctx, "UPDATE mesh_ops SET pending=2 WHERE seq=?", op.Seq); err != nil {
				return err
			}
		}
		if len(batch) > 0 && n.applyOpsBatch != nil {
			if err := n.applyOpsBatch(ctx, batch); err != nil {
				return err
			}
		}
		if n.applyOpsBatch == nil && n.applyOp != nil {
			for _, op := range applyOps {
				if op.Kind != KindIdentity {
					if err := n.applyOp(ctx, op); err != nil {
						return err
					}
				}
				if _, err := n.db.ExecContext(ctx, "UPDATE mesh_ops SET pending=0 WHERE seq=?", op.Seq); err != nil {
					return err
				}
				projected = true
			}
			if len(applyOps) > 0 {
				n.notifySubscribers()
			}
		} else if len(applyOps) > 0 {
			tx, err := n.db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			for _, op := range applyOps {
				if _, err := tx.ExecContext(ctx, "UPDATE mesh_ops SET pending=0 WHERE seq=?", op.Seq); err != nil {
					_ = tx.Rollback()
					return err
				}
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			projected = true
			n.notifySubscribers()
		}
	}
}
