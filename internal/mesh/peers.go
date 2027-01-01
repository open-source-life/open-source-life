package mesh

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
)

func (n *Node) Info(ctx context.Context) (Info, error) {
	info := Info{
		NodeID:    n.nodeID,
		NodeName:  n.NodeName(),
		Public:    n.nodeIsPublic(),
		AuthorID:  n.authorID,
		PublicKey: n.PublicKey(),
		LiveSync:  true,
	}
	_ = n.db.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0), count(*) FROM mesh_ops").Scan(&info.HeadSeq, &info.OpCount)
	if head, err := n.TreeHead(ctx); err == nil {
		info.Head = &head
	}
	peers, err := n.Peers(ctx)
	if err != nil {
		return info, err
	}
	for _, p := range peers {
		if isLoopbackURL(p.URL) && n.selfURL != "" && !isLoopbackURL(n.selfURL) {
			continue
		}
		info.PeerURLs = append(info.PeerURLs, p.URL)
	}
	return info, nil
}

func (n *Node) Status(ctx context.Context, includeSecret bool) (Status, error) {
	peers, err := n.Peers(ctx)
	if err != nil {
		return Status{}, err
	}
	var headSeq, opCount int64
	_ = n.db.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0), count(*) FROM mesh_ops").Scan(&headSeq, &opCount)
	var head *TreeHead
	if h, err := n.TreeHead(ctx); err == nil {
		head = &h
	}
	key := n.ClusterKey()
	st := Status{
		NodeID:             n.nodeID,
		NodeName:           n.NodeName(),
		Public:             n.nodeIsPublic(),
		AuthorID:           n.authorID,
		PublicKey:          n.PublicKey(),
		ClusterFingerprint: ClusterFingerprint(key),
		SelfURL:            n.selfURL,
		HeadSeq:            headSeq,
		OpCount:            opCount,
		TreeHead:           head,
		SyncExclude:        n.SyncExclude(),
		Peers:              peers,
	}
	if includeSecret {
		st.ClusterKey = key
	}
	return st, nil
}

func (n *Node) Peers(ctx context.Context) ([]Peer, error) {
	rows, err := n.db.QueryContext(ctx,
		"SELECT id, url, name, remote_node_id, remote_author_id, verified_tree_size, verified_root, last_seq, pushed_seq, last_seen, status, last_error FROM mesh_peers ORDER BY url ASC",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Peer{}
	n.mu.RLock()
	for rows.Next() {
		var p Peer
		if err := rows.Scan(&p.ID, &p.URL, &p.Name, &p.RemoteNodeID, &p.RemoteAuthorID, &p.VerifiedTreeSize, &p.VerifiedRoot, &p.LastSeq, &p.PushedSeq, &p.LastSeen, &p.Status, &p.LastError); err != nil {
			n.mu.RUnlock()
			return nil, err
		}
		if pub, ok := n.peerPublic[p.ID]; ok {
			val := pub
			p.Public = &val
		}
		out = append(out, p)
	}
	n.mu.RUnlock()
	return out, rows.Err()
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func normalizePeerURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
}

func (n *Node) AddPeer(ctx context.Context, rawURL, name, clusterKey string) (Peer, error) {
	norm := normalizePeerURL(rawURL)
	if norm == "" {
		return Peer{}, errors.New("peer URL must be a valid http:// or https:// address")
	}
	if n.selfURL != "" && norm == n.selfURL {
		return Peer{}, errors.New("cannot add self as a peer")
	}
	if strings.TrimSpace(clusterKey) != "" {
		if err := n.SetClusterKey(clusterKey); err != nil {
			return Peer{}, err
		}
	}
	id := strings.TrimPrefix(HashBytes([]byte(n.nodeID+"\x00peer\x00"+norm)), hashPrefixSHA256)[:16]
	_, err := n.db.ExecContext(ctx,
		"INSERT INTO mesh_peers(id, url, name, status) VALUES(?,?,?,'connecting') ON CONFLICT(url) DO UPDATE SET name=CASE WHEN excluded.name!='' THEN excluded.name ELSE mesh_peers.name END, status='connecting', last_error=''",
		id, norm, strings.TrimSpace(name),
	)
	if err != nil {
		return Peer{}, err
	}
	var p Peer
	err = n.db.QueryRowContext(ctx,
		"SELECT id, url, name, remote_node_id, remote_author_id, verified_tree_size, verified_root, last_seq, pushed_seq, last_seen, status, last_error FROM mesh_peers WHERE url=?", norm,
	).Scan(&p.ID, &p.URL, &p.Name, &p.RemoteNodeID, &p.RemoteAuthorID, &p.VerifiedTreeSize, &p.VerifiedRoot, &p.LastSeq, &p.PushedSeq, &p.LastSeen, &p.Status, &p.LastError)
	if err != nil {
		return Peer{}, err
	}
	n.restartPeerWorker(p)
	return p, nil
}

func (n *Node) RemovePeer(ctx context.Context, id string) error {
	n.mu.Lock()
	if cancel, ok := n.peerCancel[id]; ok {
		cancel()
		delete(n.peerCancel, id)
	}
	delete(n.peerSyncMu, id)
	n.mu.Unlock()
	_, err := n.db.ExecContext(ctx, "DELETE FROM mesh_peers WHERE id=?", id)
	return err
}
