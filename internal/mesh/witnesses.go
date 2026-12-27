package mesh

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (n *Node) witnessesFor(ctx context.Context, root string, treeSize int64) []WitnessSig {
	rows, err := n.db.QueryContext(ctx,
		"SELECT witness_author, witness_pub, timestamp, sig FROM mesh_witnesses WHERE root=? AND tree_size=? ORDER BY witness_author ASC",
		root, treeSize,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []WitnessSig
	for rows.Next() {
		var w WitnessSig
		if err := rows.Scan(&w.Author, &w.PublicKey, &w.Timestamp, &w.Sig); err == nil {
			out = append(out, w)
		}
	}
	return out
}

// TreeHead computes and signs the current RFC 6962 Merkle tree head over all
// public entries, caching the computed (root, tree_size) in memory by head seq
// so /api/v1/mesh/info, /api/v1/mesh/status, and /api/v1/log/head stay O(1).
func (n *Node) TreeHead(ctx context.Context) (TreeHead, error) {
	var headSeq int64
	if err := n.db.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0) FROM mesh_ops").Scan(&headSeq); err != nil {
		return TreeHead{}, err
	}
	n.mu.RLock()
	if n.treeCacheValid && n.treeCacheHeadSeq == headSeq {
		root, size := n.treeCacheRoot, n.treeCacheSize
		n.mu.RUnlock()
		return n.signCurrentHead(ctx, root, size), nil
	}
	n.mu.RUnlock()

	rows, err := n.db.QueryContext(ctx,
		"SELECT id FROM mesh_ops WHERE kind IN "+publicKindsSQL+" ORDER BY hlc ASC, id ASC",
	)
	if err != nil {
		return TreeHead{}, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return TreeHead{}, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return TreeHead{}, err
	}
	root := MerkleRoot(ids)
	size := int64(len(ids))

	n.mu.Lock()
	n.treeCacheValid = true
	n.treeCacheHeadSeq = headSeq
	n.treeCacheRoot = root
	n.treeCacheSize = size
	n.mu.Unlock()
	return n.signCurrentHead(ctx, root, size), nil
}

func (n *Node) signCurrentHead(ctx context.Context, root string, size int64) TreeHead {
	n.writeMu.Lock()
	pub, priv, author := n.pubKey, n.privKey, n.authorID
	n.writeMu.Unlock()
	return SignTreeHead(priv, TreeHead{
		TreeSize:  size,
		Root:      root,
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		Author:    author,
		PublicKey: FormatPublicKey(pub),
		Witnesses: n.witnessesFor(ctx, root, size),
	})
}

// EntryProof returns a single public entry together with its O(log N) RFC 6962
// Merkle inclusion proof and the Signed Tree Head committing to it.
func (n *Node) EntryProof(ctx context.Context, entryID string) (EntryProof, error) {
	ops, err := n.AllPublicOps(ctx)
	if err != nil {
		return EntryProof{}, err
	}
	ids := make([]string, len(ops))
	idx := -1
	for i, op := range ops {
		ids[i] = op.ID
		if op.ID == entryID {
			idx = i
		}
	}
	if idx < 0 {
		return EntryProof{}, sql.ErrNoRows
	}
	proof, root, err := MerkleProof(ids, idx)
	if err != nil {
		return EntryProof{}, err
	}
	size := int64(len(ops))
	return EntryProof{
		Entry:    ops[idx],
		Index:    idx,
		TreeSize: size,
		Proof:    proof,
		Head:     n.signCurrentHead(ctx, root, size),
	}, nil
}

// Verify runs all four protocol verification checks over this node's public log.
func (n *Node) Verify(ctx context.Context) (VerificationReport, error) {
	entries, err := n.AllPublicOps(ctx)
	if err != nil {
		return VerificationReport{}, err
	}
	ids := make([]string, len(entries))
	for i, op := range entries {
		ids[i] = op.ID
	}
	head := n.signCurrentHead(ctx, MerkleRoot(ids), int64(len(ids)))
	return VerifyLog(entries, &head), nil
}

// AddWitness verifies and persists a peer witness cosignature for a tree head,
// rejecting forged keys and conflicting roots signed at the same tree_size.
func (n *Node) AddWitness(ctx context.Context, treeSize int64, root string, w WitnessSig) error {
	if w.Author == "" || w.Author == n.authorID {
		return nil
	}
	if treeSize <= 0 {
		return errors.New("witness tree_size must be positive")
	}
	if _, err := parseDigest(root); err != nil {
		return fmt.Errorf("invalid witness root: %w", err)
	}
	if err := VerifyWitness(treeSize, root, w); err != nil {
		return err
	}
	if knownPub, err := n.authorPublicKey(ctx, w.Author); err == nil && FormatPublicKey(knownPub) != w.PublicKey {
		return errors.New("witness public key does not match author identity")
	}
	var existingRoot string
	if err := n.db.QueryRowContext(ctx,
		"SELECT root FROM mesh_witnesses WHERE witness_author=? AND tree_size=? AND root!=? LIMIT 1",
		w.Author, treeSize, root,
	).Scan(&existingRoot); err == nil && existingRoot != "" {
		return fmt.Errorf("witness equivocation detected for %s at tree_size %d", w.Author, treeSize)
	}
	_, err := n.db.ExecContext(ctx,
		`INSERT INTO mesh_witnesses(root, tree_size, witness_author, witness_pub, timestamp, sig)
		 VALUES(?,?,?,?,?,?)
		 ON CONFLICT(root, witness_author) DO UPDATE SET timestamp=excluded.timestamp, sig=excluded.sig, witness_pub=excluded.witness_pub`,
		root, treeSize, w.Author, w.PublicKey, w.Timestamp, w.Sig,
	)
	return err
}
