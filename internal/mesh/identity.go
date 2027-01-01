package mesh

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

func headPublicOpMetaKey(author string) string {
	return "mesh_head_public_op:" + author
}

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func persistHeadPublicOp(ctx context.Context, q sqlExecer, author, opID string) {
	if author == "" || opID == "" {
		return
	}
	_, _ = q.ExecContext(ctx, "INSERT OR REPLACE INTO meta(key, value) VALUES(?, ?)", headPublicOpMetaKey(author), opID)
}

func (n *Node) loadPersistedHeadPublicOp(ctx context.Context, author string) (string, bool) {
	if author == "" {
		return "", false
	}
	var cachedID string
	if err := n.db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", headPublicOpMetaKey(author)).Scan(&cachedID); err != nil || cachedID == "" {
		return "", false
	}
	// Verify via O(1) unique index on mesh_ops(id) that the persisted head exists for this author.
	var exists int
	if err := n.db.QueryRowContext(ctx,
		"SELECT 1 FROM mesh_ops WHERE id=? AND author=? AND kind IN "+publicKindsSQL+" LIMIT 1",
		cachedID, author,
	).Scan(&exists); err == nil && exists == 1 {
		return cachedID, true
	}
	return "", false
}

// resolveHeadPublicOpIDLocked ensures n.headPublicOpID is loaded before signing
// any new local public op. Caller must hold n.writeMu.
func (n *Node) resolveHeadPublicOpIDLocked(ctx context.Context) error {
	if n.headPublicOpResolved || n.authorID == "" {
		return nil
	}
	if cachedID, ok := n.loadPersistedHeadPublicOp(ctx, n.authorID); ok {
		n.headPublicOpID = cachedID
		n.headPublicOpResolved = true
		return nil
	}
	var latestID, latestAuthor, latestKind string
	if err := n.db.QueryRowContext(ctx, "SELECT id, author, kind FROM mesh_ops ORDER BY seq DESC LIMIT 1").Scan(&latestID, &latestAuthor, &latestKind); err == nil && latestAuthor == n.authorID && IsPublicKind(latestKind) {
		n.headPublicOpID = latestID
		n.headPublicOpResolved = true
		persistHeadPublicOp(ctx, n.db, n.authorID, latestID)
		return nil
	}
	var headID string
	if err := n.db.QueryRowContext(ctx,
		"SELECT id FROM mesh_ops WHERE author=? AND kind IN "+publicKindsSQL+" ORDER BY seq DESC LIMIT 1",
		n.authorID,
	).Scan(&headID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	n.headPublicOpID = headID
	n.headPublicOpResolved = true
	persistHeadPublicOp(ctx, n.db, n.authorID, headID)
	return nil
}

func (n *Node) ensureGenesisIdentity(ctx context.Context) error {
	wantPub := FormatPublicKey(n.pubKey)
	rows, err := n.db.QueryContext(ctx, "SELECT author, payload FROM mesh_ops WHERE kind='identity' ORDER BY seq DESC")
	if err != nil {
		return err
	}
	var foundAuthor string
	for rows.Next() {
		var author string
		var rawPayload []byte
		if err := rows.Scan(&author, &rawPayload); err != nil {
			rows.Close()
			return err
		}
		payload, err := decodeStoredPayload(rawPayload)
		if err != nil {
			continue
		}
		var idp IdentityPayload
		if json.Unmarshal(payload, &idp) == nil && idp.PublicKey == wantPub {
			foundAuthor = author
			break
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if foundAuthor != "" {
		n.authorID = foundAuthor
		// Fast O(1) lookup from meta or the latest seq row. If this is a first-time
		// upgrade on a multi-million-row DB without the meta pointer yet, defer the
		// one-time backwards scan until background warm-up or first local write so
		// node startup never blocks HTTP serving.
		if cachedID, ok := n.loadPersistedHeadPublicOp(ctx, foundAuthor); ok {
			n.headPublicOpID = cachedID
			n.headPublicOpResolved = true
			return nil
		}
		var latestID, latestAuthor, latestKind string
		if err := n.db.QueryRowContext(ctx, "SELECT id, author, kind FROM mesh_ops ORDER BY seq DESC LIMIT 1").Scan(&latestID, &latestAuthor, &latestKind); err == nil && latestAuthor == foundAuthor && IsPublicKind(latestKind) {
			n.headPublicOpID = latestID
			n.headPublicOpResolved = true
			persistHeadPublicOp(ctx, n.db, foundAuthor, latestID)
			return nil
		}
		return nil
	}

	raw, err := json.Marshal(IdentityPayload{
		PublicKey: wantPub,
		NodeID:    n.nodeID,
		NodeName:  n.nodeName,
	})
	if err != nil {
		return err
	}
	genesis, err := Finalize(Op{
		HLC:      n.clock.Next(),
		NodeID:   n.nodeID,
		Kind:     KindIdentity,
		EntityID: n.nodeID,
		Payload:  raw,
	}, n.privKey)
	if err != nil {
		return err
	}
	res, err := n.db.ExecContext(ctx,
		"INSERT OR IGNORE INTO mesh_ops(id, author, prev, hlc, node_id, kind, entity_id, payload, sig, received_at) VALUES(?,?,?,?,?,?,?,?,?,?)",
		genesis.ID, genesis.Author, genesis.Prev, genesis.HLC, genesis.NodeID, genesis.Kind, genesis.EntityID, encodeStoredPayload(genesis.Payload), genesis.Sig, time.Now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected > 0 {
		if seq, serr := res.LastInsertId(); serr == nil {
			n.bumpOpCount(seq, 1)
		}
	}
	n.authorID = genesis.Author
	n.headPublicOpID = genesis.ID
	n.headPublicOpResolved = true
	persistHeadPublicOp(ctx, n.db, genesis.Author, genesis.ID)
	return nil
}

// RebindIdentity rotates the node's Ed25519 keypair by publishing a signed
// identity rebind entry chained from the current key (crypto-agile key rotation).
func (n *Node) RebindIdentity(ctx context.Context) (Op, error) {
	n.writeMu.Lock()
	defer n.writeMu.Unlock()
	if err := n.resolveHeadPublicOpIDLocked(ctx); err != nil {
		return Op{}, err
	}
	newPub, newPriv, err := GenerateIdentityKey()
	if err != nil {
		return Op{}, err
	}
	raw, err := json.Marshal(IdentityPayload{
		PublicKey: FormatPublicKey(newPub),
		NodeID:    n.nodeID,
		NodeName:  n.nodeName,
	})
	if err != nil {
		return Op{}, err
	}
	// Sign the rebind with the OLD private key while it is still sound.
	op, err := Finalize(Op{
		Author:   n.authorID,
		Prev:     n.headPublicOpID,
		HLC:      n.clock.Next(),
		NodeID:   n.nodeID,
		Kind:     KindIdentity,
		EntityID: n.nodeID,
		Payload:  raw,
	}, n.privKey)
	if err != nil {
		return Op{}, err
	}
	res, err := n.db.ExecContext(ctx,
		"INSERT OR IGNORE INTO mesh_ops(id, author, prev, hlc, node_id, kind, entity_id, payload, sig, received_at) VALUES(?,?,?,?,?,?,?,?,?,?)",
		op.ID, op.Author, op.Prev, op.HLC, op.NodeID, op.Kind, op.EntityID, encodeStoredPayload(op.Payload), op.Sig, time.Now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return Op{}, err
	}
	if seq, err := res.LastInsertId(); err == nil {
		op.Seq = seq
		if affected, _ := res.RowsAffected(); affected > 0 {
			n.bumpOpCount(seq, 1)
		}
	}
	if n.identityKey != "" {
		if err := os.WriteFile(n.identityKey, []byte("ed25519-seed:"+hex.EncodeToString(newPriv.Seed())+"\n"), 0600); err != nil {
			return Op{}, err
		}
	}
	n.mu.Lock()
	n.pubKey = newPub
	n.privKey = newPriv
	n.mu.Unlock()
	n.headPublicOpID = op.ID
	n.headPublicOpResolved = true
	persistHeadPublicOp(ctx, n.db, n.authorID, op.ID)
	n.notifySubscribers()
	n.triggerPush()
	return op, nil
}

func (n *Node) NodeID() string { return n.nodeID }
func (n *Node) NodeName() string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.nodeName
}
func (n *Node) SetNodeName(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return errors.New("node name must be 1–120 characters")
	}
	if _, err := n.db.ExecContext(ctx, "INSERT OR REPLACE INTO meta(key, value) VALUES('node_name', ?)", name); err != nil {
		return err
	}
	n.mu.Lock()
	n.nodeName = name
	n.mu.Unlock()
	return nil
}
func (n *Node) nodeIsPublic() bool {
	if n.isPublic == nil {
		return true
	}
	return n.isPublic()
}
func (n *Node) AuthorID() string  { return n.authorID }
func (n *Node) PublicKey() string {
	n.mu.RLock()
	pub := n.pubKey
	n.mu.RUnlock()
	return FormatPublicKey(pub)
}

func (n *Node) CheckClusterKey(candidate string) bool {
	key := n.ClusterKey()
	return len(candidate) > 0 && len(candidate) == len(key) && subtle.ConstantTimeCompare([]byte(candidate), []byte(key)) == 1
}

func (n *Node) ClusterKey() string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.clusterKey
}

func (n *Node) SetClusterKey(key string) error {
	key = strings.TrimSpace(key)
	if len(key) < 16 {
		return errors.New("cluster key must be at least 16 characters")
	}
	if n.keyPath != "" {
		if err := os.WriteFile(n.keyPath, []byte(key+"\n"), 0600); err != nil {
			return err
		}
	}
	n.mu.Lock()
	changed := n.clusterKey != key
	n.clusterKey = key
	n.mu.Unlock()
	if changed {
		n.restartAllPeerWorkers()
	}
	return nil
}
