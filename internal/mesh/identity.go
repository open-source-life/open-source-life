package mesh

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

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
		_ = n.db.QueryRowContext(ctx,
			"SELECT id FROM mesh_ops WHERE author=? AND kind IN "+publicKindsSQL+" ORDER BY seq DESC LIMIT 1",
			foundAuthor,
		).Scan(&n.headPublicOpID)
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
	if _, err := n.db.ExecContext(ctx,
		"INSERT OR IGNORE INTO mesh_ops(id, author, prev, hlc, node_id, kind, entity_id, payload, sig, received_at) VALUES(?,?,?,?,?,?,?,?,?,?)",
		genesis.ID, genesis.Author, genesis.Prev, genesis.HLC, genesis.NodeID, genesis.Kind, genesis.EntityID, encodeStoredPayload(genesis.Payload), genesis.Sig, time.Now().UTC().Format(time.RFC3339Nano),
	); err != nil {
		return err
	}
	n.authorID = genesis.Author
	n.headPublicOpID = genesis.ID
	return nil
}

// RebindIdentity rotates the node's Ed25519 keypair by publishing a signed
// identity rebind entry chained from the current key (crypto-agile key rotation).
func (n *Node) RebindIdentity(ctx context.Context) (Op, error) {
	n.writeMu.Lock()
	defer n.writeMu.Unlock()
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
