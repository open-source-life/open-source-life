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

type treeLeaf struct {
	hlc  string
	id   string
	hash [32]byte
}

func treeLeafLess(a, b treeLeaf) bool {
	if a.hlc != b.hlc {
		return a.hlc < b.hlc
	}
	return a.id < b.id
}

func mergeSortedTreeLeaves(existing, delta []treeLeaf) []treeLeaf {
	merged := make([]treeLeaf, 0, len(existing)+len(delta))
	i, j := 0, 0
	for i < len(existing) && j < len(delta) {
		if existing[i].id == delta[j].id {
			merged = append(merged, existing[i])
			i++
			j++
		} else if treeLeafLess(existing[i], delta[j]) {
			merged = append(merged, existing[i])
			i++
		} else {
			merged = append(merged, delta[j])
			j++
		}
	}
	merged = append(merged, existing[i:]...)
	merged = append(merged, delta[j:]...)
	return merged
}

func (n *Node) invalidateTreeCache() {
	n.treeMu.Lock()
	n.treeLeaves = nil
	n.treePeaks = nil
	n.mu.Lock()
	n.treeCacheValid = false
	n.treeCacheHeadSeq = 0
	n.treeCacheRoot = ""
	n.treeCacheSize = 0
	n.mu.Unlock()
	n.treeMu.Unlock()
}

// TreeHead computes and signs the current RFC 6962 Merkle tree head over all
// public entries, incrementally updating the cached Merkle peaks by head seq
// under treeMu so /api/v1/mesh/info, /api/v1/mesh/status, and /api/v1/log/head
// stay fast and never stampede or lock SQLite during large backfills.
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

	n.treeMu.Lock()
	defer n.treeMu.Unlock()

	// Re-check after acquiring treeMu in case another caller just updated the cache.
	if err := n.db.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0) FROM mesh_ops").Scan(&headSeq); err != nil {
		return TreeHead{}, err
	}
	n.mu.RLock()
	valid := n.treeCacheValid
	cachedSeq := n.treeCacheHeadSeq
	cachedRoot := n.treeCacheRoot
	cachedSize := n.treeCacheSize
	n.mu.RUnlock()
	if valid && cachedSeq == headSeq {
		return n.signCurrentHead(ctx, cachedRoot, cachedSize), nil
	}

	if !valid || headSeq < cachedSeq {
		rows, err := n.db.QueryContext(ctx,
			"SELECT hlc, id FROM mesh_ops WHERE seq <= ? AND kind IN "+publicKindsSQL+" ORDER BY hlc ASC, id ASC",
			headSeq,
		)
		if err != nil {
			return TreeHead{}, err
		}
		leaves := make([]treeLeaf, 0, 256)
		peaks := make([]merklePeak, 0, 32)
		for rows.Next() {
			var hlc, id string
			if err := rows.Scan(&hlc, &id); err != nil {
				rows.Close()
				return TreeHead{}, err
			}
			h := hashLeaf(id)
			leaves = append(leaves, treeLeaf{hlc: hlc, id: id, hash: h})
			peaks = pushMerklePeak(peaks, h)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return TreeHead{}, err
		}
		n.treeLeaves = leaves
		n.treePeaks = peaks
	} else {
		rows, err := n.db.QueryContext(ctx,
			"SELECT hlc, id FROM mesh_ops WHERE seq > ? AND seq <= ? AND kind IN "+publicKindsSQL+" ORDER BY hlc ASC, id ASC",
			cachedSeq, headSeq,
		)
		if err != nil {
			return TreeHead{}, err
		}
		delta := make([]treeLeaf, 0, 64)
		for rows.Next() {
			var hlc, id string
			if err := rows.Scan(&hlc, &id); err != nil {
				rows.Close()
				return TreeHead{}, err
			}
			delta = append(delta, treeLeaf{hlc: hlc, id: id, hash: hashLeaf(id)})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return TreeHead{}, err
		}
		if len(delta) > 0 {
			if len(n.treeLeaves) == 0 || treeLeafLess(n.treeLeaves[len(n.treeLeaves)-1], delta[0]) {
				n.treeLeaves = append(n.treeLeaves, delta...)
				for _, d := range delta {
					n.treePeaks = pushMerklePeak(n.treePeaks, d.hash)
				}
			} else {
				n.treeLeaves = mergeSortedTreeLeaves(n.treeLeaves, delta)
				peaks := make([]merklePeak, 0, 32)
				for _, leaf := range n.treeLeaves {
					peaks = pushMerklePeak(peaks, leaf.hash)
				}
				n.treePeaks = peaks
			}
		}
	}

	root := formatDigest(rootFromMerklePeaks(n.treePeaks))
	size := int64(len(n.treeLeaves))

	n.mu.Lock()
	n.treeCacheValid = true
	n.treeCacheHeadSeq = headSeq
	n.treeCacheRoot = root
	n.treeCacheSize = size
	n.mu.Unlock()
	return n.signCurrentHead(ctx, root, size), nil
}

func (n *Node) signCurrentHead(ctx context.Context, root string, size int64) TreeHead {
	n.mu.RLock()
	pub, priv, author := n.pubKey, n.privKey, n.authorID
	n.mu.RUnlock()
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
