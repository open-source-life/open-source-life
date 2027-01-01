package mesh

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type httpStatusError struct {
	StatusCode int
	Message    string
}

func (e *httpStatusError) Error() string {
	if e.StatusCode == http.StatusUnauthorized {
		return "mesh HTTP 401: cluster key mismatch"
	}
	if e.Message != "" {
		return fmt.Sprintf("mesh HTTP %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("mesh HTTP %d", e.StatusCode)
}

func meshHTTPError(res *http.Response) error {
	msg := ""
	if res.Body != nil {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		var envelope struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &envelope) == nil && strings.TrimSpace(envelope.Error.Message) != "" {
			msg = strings.TrimSpace(envelope.Error.Message)
		}
	}
	return &httpStatusError{StatusCode: res.StatusCode, Message: msg}
}

func peerFailureStatus(err error) string {
	var herr *httpStatusError
	if errors.As(err, &herr) && herr.StatusCode >= 400 && herr.StatusCode < 500 && herr.StatusCode != http.StatusTooManyRequests {
		return "error"
	}
	return "offline"
}

// Start launches background real-time SSE + push workers for every configured peer.
func (n *Node) Start(ctx context.Context, seedPeers ...string) {
	n.mu.Lock()
	n.runCtx = ctx
	n.mu.Unlock()
	for _, raw := range seedPeers {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				_, _ = n.AddPeer(ctx, part, "", "")
			}
		}
	}
	peers, err := n.Peers(ctx)
	if err == nil {
		for _, p := range peers {
			n.ensurePeerWorker(p)
		}
	}
	go n.livePushLoop(ctx)
	go n.pushLoop(ctx)
	// Warm cached Merkle tree head, op count, and author head pointer asynchronously
	// after a brief pause so initial HTTP/UI boot requests hit zero SQLite contention
	// even on a first-time upgrade of a multi-million-row database.
	go func() {
		timer := time.NewTimer(1500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		n.writeMu.Lock()
		_ = n.resolveHeadPublicOpIDLocked(ctx)
		n.writeMu.Unlock()
		_, _, _ = n.OpCount(ctx)
		_, _ = n.TreeHead(ctx)
	}()
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			if err := n.ReplayPending(ctx); err != nil && ctx.Err() == nil {
				log.Printf("mesh projection: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (n *Node) peerMutex(peerID string) *sync.Mutex {
	n.mu.Lock()
	defer n.mu.Unlock()
	if mu, ok := n.peerSyncMu[peerID]; ok {
		return mu
	}
	mu := &sync.Mutex{}
	n.peerSyncMu[peerID] = mu
	return mu
}

func (n *Node) ensurePeerWorker(p Peer) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.runCtx == nil {
		return
	}
	if _, exists := n.peerCancel[p.ID]; exists {
		return
	}
	pctx, cancel := context.WithCancel(n.runCtx)
	n.peerCancel[p.ID] = cancel
	go n.runPeer(pctx, p.ID, p.URL)
}

func (n *Node) restartPeerWorker(p Peer) {
	n.mu.Lock()
	if n.runCtx == nil {
		n.mu.Unlock()
		return
	}
	if cancel, exists := n.peerCancel[p.ID]; exists {
		cancel()
	}
	pctx, cancel := context.WithCancel(n.runCtx)
	n.peerCancel[p.ID] = cancel
	n.mu.Unlock()
	go n.runPeer(pctx, p.ID, p.URL)
}

func (n *Node) restartAllPeerWorkers() {
	n.mu.RLock()
	ctx := n.runCtx
	n.mu.RUnlock()
	if ctx == nil {
		return
	}
	peers, err := n.Peers(ctx)
	if err != nil {
		return
	}
	for _, p := range peers {
		_, _ = n.db.ExecContext(ctx, "UPDATE mesh_peers SET status='connecting', last_error='' WHERE id=?", p.ID)
		n.restartPeerWorker(p)
	}
}

func (n *Node) closeIdleHTTP() {
	if n.http != nil {
		n.http.CloseIdleConnections()
	}
}

func (n *Node) hasOtherPeers(ctx context.Context, excludeURL string) bool {
	norm := normalizePeerURL(excludeURL)
	var count int
	if norm == "" {
		_ = n.db.QueryRowContext(ctx, "SELECT count(*) FROM mesh_peers").Scan(&count)
	} else {
		_ = n.db.QueryRowContext(ctx, "SELECT count(*) FROM mesh_peers WHERE url!=?", norm).Scan(&count)
	}
	return count > 0
}

// ReconnectPeers drops potentially stale pooled sockets and restarts peer SSE
// streams so wake-from-sleep and network transitions recover immediately.
func (n *Node) peerLivePushMutex(peerID string) *sync.Mutex {
	n.mu.Lock()
	defer n.mu.Unlock()
	if mu, ok := n.peerLivePushMu[peerID]; ok {
		return mu
	}
	mu := &sync.Mutex{}
	n.peerLivePushMu[peerID] = mu
	return mu
}

func (n *Node) setPeerLiveSync(peerID string, enabled bool) {
	n.mu.Lock()
	n.peerLiveSync[peerID] = enabled
	n.mu.Unlock()
}

func (n *Node) peerSupportsLiveSync(peerID string) bool {
	n.mu.RLock()
	ok := n.peerLiveSync[peerID]
	n.mu.RUnlock()
	return ok
}

func (n *Node) triggerLivePush() {
	select {
	case n.livePushWake <- struct{}{}:
	default:
	}
}

func (n *Node) livePushLoop(ctx context.Context) {
	backoff := n.pushRetryInitial
	var retryTimer *time.Timer
	var retryCh <-chan time.Time
	stopRetry := func() {
		if retryTimer != nil {
			if !retryTimer.Stop() {
				select {
				case <-retryTimer.C:
				default:
				}
			}
			retryTimer = nil
			retryCh = nil
		}
	}
	defer stopRetry()

	run := func() {
		if err := n.pushLiveAll(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			stopRetry()
			retryTimer = time.NewTimer(backoff)
			retryCh = retryTimer.C
			if backoff < n.pushRetryMax {
				backoff *= 2
				if backoff > n.pushRetryMax {
					backoff = n.pushRetryMax
				}
			}
			return
		}
		backoff = n.pushRetryInitial
		stopRetry()
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-n.livePushWake:
			backoff = n.pushRetryInitial
			run()
		case <-retryCh:
			retryTimer = nil
			retryCh = nil
			run()
		}
	}
}

func (n *Node) pushLiveAll(ctx context.Context) error {
	peers, err := n.Peers(ctx)
	if err != nil {
		return err
	}
	if len(peers) == 0 {
		return nil
	}
	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, p := range peers {
		if !n.peerSupportsLiveSync(p.ID) {
			continue
		}
		wg.Add(1)
		go func(peer Peer) {
			defer wg.Done()
			if err := n.pushLivePeerOnce(ctx, peer.ID, peer.URL); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
			}
		}(p)
	}
	wg.Wait()
	return firstErr
}

// pushLivePeerOnce delivers non-archive live ops (timers, items, wiki, prefs)
// to a peer immediately without acquiring peerSyncMu so live state never waits
// behind an in-flight historical archive backfill.
func (n *Node) pushLivePeerOnce(ctx context.Context, peerID, peerURL string) error {
	mu := n.peerLivePushMutex(peerID)
	mu.Lock()
	defer mu.Unlock()

	n.mu.RLock()
	livePushSeq, hasSeq := n.peerLivePushSeq[peerID]
	n.mu.RUnlock()
	if !hasSeq {
		_ = n.db.QueryRowContext(ctx, "SELECT pushed_seq FROM mesh_peers WHERE id=?", peerID).Scan(&livePushSeq)
	}

	fromURL := n.selfURL
	if isLoopbackURL(fromURL) && !isLoopbackURL(peerURL) {
		fromURL = ""
	}
	const batchSize = 500
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ops, nextSeq, err := n.SyncLiveOpsAfter(ctx, livePushSeq, batchSize, "")
		if err != nil {
			return err
		}
		if len(ops) == 0 {
			if nextSeq > livePushSeq {
				livePushSeq = nextSeq
			}
			break
		}
		if err := n.pushMissingBlobs(ctx, peerURL, ops); err != nil {
			return err
		}
		var ack struct {
			Applied int `json:"applied"`
		}
		if err := n.doJSON(ctx, http.MethodPost, peerURL+"/api/v1/mesh/ops?live=1", map[string]any{"ops": ops, "from_url": fromURL}, &ack); err != nil {
			return err
		}
		if nextSeq > livePushSeq {
			livePushSeq = nextSeq
		}
		if len(ops) < batchSize {
			break
		}
	}
	n.mu.Lock()
	if livePushSeq > n.peerLivePushSeq[peerID] {
		n.peerLivePushSeq[peerID] = livePushSeq
	}
	n.mu.Unlock()
	return nil
}

// syncLivePeerOnce pulls and pushes all non-archive live ops (timers, items,
// identities, wiki, prefs) ahead of archive backfill.
func (n *Node) syncLivePeerOnce(ctx context.Context, peerID, peerURL string) error {
	n.mu.RLock()
	liveLastSeq, hasLast := n.peerLiveLastSeq[peerID]
	n.mu.RUnlock()
	if !hasLast {
		_ = n.db.QueryRowContext(ctx, "SELECT last_seq FROM mesh_peers WHERE id=?", peerID).Scan(&liveLastSeq)
	}

	const batchSize = 500
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		pullURL := fmt.Sprintf("%s/api/v1/mesh/ops?after=%d&limit=%d&live=1&exclude_node=%s",
			peerURL, liveLastSeq, batchSize, url.QueryEscape(n.nodeID))
		var resp struct {
			Ops     []Op  `json:"ops"`
			NextSeq int64 `json:"next_seq"`
			Live    bool  `json:"live"`
		}
		if err := n.doJSON(ctx, http.MethodGet, pullURL, nil, &resp); err != nil {
			return err
		}
		if !resp.Live {
			// Remote peer is an older version without live-lane filtering.
			n.setPeerLiveSync(peerID, false)
			return nil
		}
		if len(resp.Ops) > 0 {
			if _, err := n.ReceiveLive(ctx, resp.Ops, peerURL); err != nil {
				return err
			}
			for _, op := range resp.Ops {
				if op.Seq > liveLastSeq {
					liveLastSeq = op.Seq
				}
			}
		}
		if resp.NextSeq > liveLastSeq {
			liveLastSeq = resp.NextSeq
		}
		if len(resp.Ops) < batchSize {
			break
		}
	}
	n.mu.Lock()
	if liveLastSeq > n.peerLiveLastSeq[peerID] {
		n.peerLiveLastSeq[peerID] = liveLastSeq
	}
	n.mu.Unlock()

	return n.pushLivePeerOnce(ctx, peerID, peerURL)
}

func (n *Node) runPeerLive(ctx context.Context, peerID, peerURL string) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		if !n.peerSupportsLiveSync(peerID) {
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				continue
			}
		}
		err := n.syncLivePeerOnce(ctx, peerID, peerURL)
		wait := backoff
		if err == nil {
			backoff = time.Second
			if n.streamLivePeerOnce(ctx, peerID, peerURL) {
				wait = n.streamReconnect
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if err != nil && backoff < 15*time.Second {
			backoff *= 2
			if backoff > 15*time.Second {
				backoff = 15 * time.Second
			}
		}
	}
}

func (n *Node) streamLivePeerOnce(ctx context.Context, peerID, peerURL string) bool {
	if !n.peerSupportsLiveSync(peerID) {
		return false
	}
	n.mu.RLock()
	liveLastSeq, hasLast := n.peerLiveLastSeq[peerID]
	n.mu.RUnlock()
	if !hasLast {
		_ = n.db.QueryRowContext(ctx, "SELECT last_seq FROM mesh_peers WHERE id=?", peerID).Scan(&liveLastSeq)
	}
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	streamURL := fmt.Sprintf("%s/api/v1/mesh/stream?after=%d&live=1&exclude_node=%s",
		peerURL, liveLastSeq, url.QueryEscape(n.nodeID))
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, streamURL, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+n.ClusterKey())
	req.Header.Set("Accept", "text/event-stream")
	streamClient := *n.http
	streamClient.Timeout = 0
	streamClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := streamClient.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false
	}

	idleTimeout := n.streamIdleTimeout
	var watchdog *time.Timer
	if idleTimeout > 0 {
		watchdog = time.AfterFunc(idleTimeout, func() {
			cancelStream()
			_ = res.Body.Close()
		})
		defer watchdog.Stop()
	}

	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	for scanner.Scan() {
		if watchdog != nil {
			watchdog.Reset(idleTimeout)
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "" {
			continue
		}
		var op Op
		if err := json.Unmarshal([]byte(raw), &op); err != nil || op.ID == "" {
			return true
		}
		if _, err := n.ReceiveLive(ctx, []Op{op}, peerURL); err != nil {
			return true
		}
		if op.Seq > liveLastSeq {
			liveLastSeq = op.Seq
			n.mu.Lock()
			if liveLastSeq > n.peerLiveLastSeq[peerID] {
				n.peerLiveLastSeq[peerID] = liveLastSeq
			}
			n.mu.Unlock()
		}
	}
	return true
}

func (n *Node) ReconnectPeers(ctx context.Context) {
	n.closeIdleHTTP()
	n.restartAllPeerWorkers()
	n.triggerLivePush()
	n.triggerPush()
}

func (n *Node) triggerPush() {
	select {
	case n.pushWake <- struct{}{}:
	default:
	}
}

func (n *Node) pushLoop(ctx context.Context) {
	backoff := n.pushRetryInitial
	var retryTimer *time.Timer
	var retryCh <-chan time.Time
	stopRetry := func() {
		if retryTimer != nil {
			if !retryTimer.Stop() {
				select {
				case <-retryTimer.C:
				default:
				}
			}
			retryTimer = nil
			retryCh = nil
		}
	}
	defer stopRetry()

	run := func() {
		if err := n.pushAll(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			stopRetry()
			retryTimer = time.NewTimer(backoff)
			retryCh = retryTimer.C
			if backoff < n.pushRetryMax {
				backoff *= 2
				if backoff > n.pushRetryMax {
					backoff = n.pushRetryMax
				}
			}
			return
		}
		backoff = n.pushRetryInitial
		stopRetry()
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-n.pushWake:
			backoff = n.pushRetryInitial
			run()
		case <-retryCh:
			retryTimer = nil
			retryCh = nil
			run()
		}
	}
}

func (n *Node) pushAll(ctx context.Context) error {
	peers, err := n.Peers(ctx)
	if err != nil {
		return err
	}
	if len(peers) == 0 {
		return nil
	}
	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, p := range peers {
		wg.Add(1)
		go func(peer Peer) {
			defer wg.Done()
			if err := n.pushPeerOnce(ctx, peer.ID, peer.URL); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
			}
		}(p)
	}
	wg.Wait()
	return firstErr
}

// pushPeerOnce delivers new local ops to an already-verified connected peer in a
// single HTTP round-trip, falling back to full zero-trust SyncPeerOnce whenever
// the peer is unverified, disconnected, or rejects a push.
func (n *Node) pushPeerOnce(ctx context.Context, peerID, peerURL string) error {
	mu := n.peerMutex(peerID)
	mu.Lock()
	var status, remoteNode, remoteAuthor string
	var pushedSeq int64
	err := n.db.QueryRowContext(ctx,
		"SELECT status, remote_node_id, remote_author_id, pushed_seq FROM mesh_peers WHERE id=?",
		peerID,
	).Scan(&status, &remoteNode, &remoteAuthor, &pushedSeq)
	if err != nil || status != "connected" || remoteAuthor == "" {
		mu.Unlock()
		return n.SyncPeerOnce(ctx, peerID, peerURL)
	}

	const syncBatchSize = 500
	fromURL := n.selfURL
	if isLoopbackURL(fromURL) && !isLoopbackURL(peerURL) {
		fromURL = ""
	}
	pushedAny := false
	pushBatches := 0
	for {
		if err := ctx.Err(); err != nil {
			mu.Unlock()
			return err
		}
		localOps, nextSeq, err := n.SyncOpsAfter(ctx, pushedSeq, syncBatchSize)
		if err != nil {
			mu.Unlock()
			return err
		}
		if len(localOps) == 0 {
			if nextSeq > pushedSeq {
				pushedSeq = nextSeq
				pushedAny = true
			}
			break
		}
		if err := n.pushMissingBlobs(ctx, peerURL, localOps); err != nil {
			n.closeIdleHTTP()
			n.updatePeerState(ctx, peerID, remoteNode, nil, &pushedSeq, peerFailureStatus(err), err.Error())
			mu.Unlock()
			return err
		}
		var ack struct {
			Applied int `json:"applied"`
		}
		if err := n.doJSON(ctx, http.MethodPost, peerURL+"/api/v1/mesh/ops", map[string]any{"ops": localOps, "from_url": fromURL}, &ack); err != nil {
			var herr *httpStatusError
			if errors.As(err, &herr) && herr.StatusCode == http.StatusBadRequest {
				// Peer may have restarted fresh or missed an ancestor op; run full bidirectional sync.
				mu.Unlock()
				return n.SyncPeerOnce(ctx, peerID, peerURL)
			}
			n.closeIdleHTTP()
			n.updatePeerState(ctx, peerID, remoteNode, nil, &pushedSeq, peerFailureStatus(err), err.Error())
			mu.Unlock()
			return err
		}
		pushedSeq = nextSeq
		pushedAny = true
		pushBatches++
		if pushBatches == 1 || pushBatches%10 == 0 {
			n.updatePeerState(ctx, peerID, remoteNode, nil, &pushedSeq, "syncing", "")
		}
		if len(localOps) < syncBatchSize {
			break
		}
	}
	if pushedAny {
		n.updatePeerState(ctx, peerID, remoteNode, nil, &pushedSeq, "connected", "")
	}
	mu.Unlock()
	return nil
}

// SyncAll performs an immediate bidirectional catch-up with every known peer concurrently.
func (n *Node) SyncAll(ctx context.Context) error {
	peers, err := n.Peers(ctx)
	if err != nil {
		return err
	}
	if len(peers) == 0 {
		return nil
	}
	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, p := range peers {
		wg.Add(1)
		go func(peer Peer) {
			defer wg.Done()
			if err := n.SyncPeerOnce(ctx, peer.ID, peer.URL); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
			}
		}(p)
	}
	wg.Wait()
	return firstErr
}

func (n *Node) runPeer(ctx context.Context, peerID, peerURL string) {
	go n.runPeerLive(ctx, peerID, peerURL)
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := n.SyncPeerOnce(ctx, peerID, peerURL)
		wait := backoff
		if err == nil {
			backoff = time.Second
			if n.streamPeerOnce(ctx, peerID, peerURL) {
				wait = n.streamReconnect
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if err != nil && backoff < 15*time.Second {
			backoff *= 2
			if backoff > 15*time.Second {
				backoff = 15 * time.Second
			}
		}
	}
}

func (n *Node) updatePeerState(ctx context.Context, peerID, remoteNodeID string, lastSeq, pushedSeq *int64, status, lastErr string) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	updateSeen := lastSeq != nil || pushedSeq != nil || status == "connected"
	_, _ = n.db.ExecContext(ctx,
		`UPDATE mesh_peers SET
			remote_node_id=CASE WHEN ?!='' THEN ? ELSE remote_node_id END,
			last_seq=CASE WHEN ? IS NOT NULL AND ? > last_seq THEN ? ELSE last_seq END,
			pushed_seq=CASE WHEN ? IS NOT NULL AND ? > pushed_seq THEN ? ELSE pushed_seq END,
			last_seen=CASE WHEN ? THEN ? ELSE last_seen END,
			status=?, last_error=?
		WHERE id=?`,
		remoteNodeID, remoteNodeID, lastSeq, lastSeq, lastSeq, pushedSeq, pushedSeq, pushedSeq, updateSeen, now, status, lastErr, peerID,
	)
}

func (n *Node) updatePeerVerifiedHead(ctx context.Context, peerID, authorID, pubKey string, treeSize int64, root string) {
	_, _ = n.db.ExecContext(ctx,
		`UPDATE mesh_peers SET
			remote_author_id=CASE WHEN ?!='' THEN ? ELSE remote_author_id END,
			remote_pub_key=CASE WHEN ?!='' THEN ? ELSE remote_pub_key END,
			verified_tree_size=CASE WHEN ? > verified_tree_size THEN ? ELSE verified_tree_size END,
			verified_root=CASE WHEN ? >= verified_tree_size AND ?!='' THEN ? ELSE verified_root END
		WHERE id=?`,
		authorID, authorID, pubKey, pubKey, treeSize, treeSize, treeSize, root, root, peerID,
	)
}

// verifyRemoteHead runs zero-trust cryptographic checks on a peer's Signed Tree Head:
// valid Ed25519 signature (pinned to local verified identity when known), valid
// witness signatures, and monotonicity / anti-equivocation against previously
// verified heads from the same peer.
func (n *Node) verifyRemoteHead(ctx context.Context, head TreeHead, expectedAuthor string, requireLocalKey bool, prevSize int64, prevRoot string) error {
	if expectedAuthor != "" && head.Author != expectedAuthor {
		return fmt.Errorf("peer tree head author mismatch: got %s want %s", head.Author, expectedAuthor)
	}
	if head.TreeSize < 0 {
		return errors.New("peer tree head has negative tree_size")
	}
	if _, err := parseDigest(head.Root); err != nil {
		return fmt.Errorf("peer tree head has invalid root: %w", err)
	}
	var pinnedPub ed25519.PublicKey
	if known, err := n.authorPublicKey(ctx, head.Author); err == nil {
		pinnedPub = known
		if head.PublicKey != "" && head.PublicKey != FormatPublicKey(known) {
			return fmt.Errorf("peer tree head public key does not match verified identity %s", head.Author)
		}
	} else if requireLocalKey {
		return fmt.Errorf("peer identity %s not verified in local log: %w", head.Author, err)
	}
	if err := VerifyTreeHead(head, pinnedPub); err != nil {
		return fmt.Errorf("peer tree head signature invalid: %w", err)
	}
	for _, w := range head.Witnesses {
		if err := VerifyWitness(head.TreeSize, head.Root, w); err != nil {
			return fmt.Errorf("peer witness %s signature invalid: %w", w.Author, err)
		}
		if known, err := n.authorPublicKey(ctx, w.Author); err == nil && FormatPublicKey(known) != w.PublicKey {
			return fmt.Errorf("peer witness %s public key does not match verified identity", w.Author)
		}
	}
	if prevSize > 0 {
		if head.TreeSize < prevSize {
			return fmt.Errorf("peer tree rollback detected: size %d < previously verified %d", head.TreeSize, prevSize)
		}
		if head.TreeSize == prevSize && prevRoot != "" && head.Root != prevRoot {
			return fmt.Errorf("peer split-view equivocation detected at tree_size %d", head.TreeSize)
		}
	}
	return nil
}

func (n *Node) verifyAndExchangeWitness(ctx context.Context, peerURL, expectedAuthor string, prevSize int64, prevRoot string) (*TreeHead, error) {
	var remoteHead TreeHead
	if err := n.doJSON(ctx, http.MethodGet, peerURL+"/api/v1/log/head", nil, &remoteHead); err != nil {
		return nil, fmt.Errorf("verify peer log head: %w", err)
	}
	if err := n.verifyRemoteHead(ctx, remoteHead, expectedAuthor, true, prevSize, prevRoot); err != nil {
		return nil, err
	}
	localHead, err := n.TreeHead(ctx)
	if err != nil {
		return nil, err
	}
	if remoteHead.TreeSize == localHead.TreeSize && remoteHead.Root != localHead.Root {
		return nil, fmt.Errorf("peer log root mismatch at tree_size %d (remote=%s local=%s)", localHead.TreeSize, remoteHead.Root, localHead.Root)
	}
	if remoteHead.TreeSize == localHead.TreeSize && remoteHead.Root == localHead.Root {
		// Record peer's verified tree head signature as our local witness cosignature.
		_ = n.AddWitness(ctx, localHead.TreeSize, localHead.Root, WitnessSig{
			Author:    remoteHead.Author,
			PublicKey: remoteHead.PublicKey,
			Timestamp: remoteHead.Timestamp,
			Sig:       remoteHead.Sig,
		})
		for _, w := range remoteHead.Witnesses {
			_ = n.AddWitness(ctx, localHead.TreeSize, localHead.Root, w)
		}
		// Cosign the shared Merkle root for the peer as well.
		n.writeMu.Lock()
		w := SignWitness(n.privKey, n.pubKey, n.authorID, localHead.TreeSize, localHead.Root, time.Now().UTC().Format(time.RFC3339Nano))
		n.writeMu.Unlock()
		_ = n.doJSON(ctx, http.MethodPost, peerURL+"/api/v1/mesh/witness", map[string]any{
			"tree_size": localHead.TreeSize,
			"root":      localHead.Root,
			"witness":   w,
		}, nil)
	}
	return &remoteHead, nil
}

func (n *Node) SyncPeerOnce(ctx context.Context, peerID, peerURL string) error {
	mu := n.peerMutex(peerID)
	mu.Lock()
	defer mu.Unlock()

	var info Info
	if err := n.doJSON(ctx, http.MethodGet, peerURL+"/api/v1/mesh/info", nil, &info); err != nil {
		n.updatePeerState(ctx, peerID, "", nil, nil, peerFailureStatus(err), err.Error())
		return err
	}
	if info.NodeID == n.nodeID {
		n.updatePeerState(ctx, peerID, info.NodeID, nil, nil, "self", "points to this node")
		return nil
	}
	if info.NodeID == "" || info.AuthorID == "" || info.PublicKey == "" || info.Head == nil {
		err := errors.New("peer info missing required cryptographic identity or signed tree head")
		n.updatePeerState(ctx, peerID, info.NodeID, nil, nil, "error", err.Error())
		return err
	}
	if info.Head.Author != info.AuthorID || (info.Head.PublicKey != "" && info.Head.PublicKey != info.PublicKey) {
		err := errors.New("peer info identity does not match signed tree head")
		n.updatePeerState(ctx, peerID, info.NodeID, nil, nil, "error", err.Error())
		return err
	}

	var lastSeq, pushedSeq, prevVerifiedSize int64
	var prevRemoteNode, prevRemoteAuthor, prevRemotePub, prevVerifiedRoot string
	_ = n.db.QueryRowContext(ctx,
		"SELECT last_seq, pushed_seq, remote_node_id, remote_author_id, remote_pub_key, verified_tree_size, verified_root FROM mesh_peers WHERE id=?",
		peerID,
	).Scan(&lastSeq, &pushedSeq, &prevRemoteNode, &prevRemoteAuthor, &prevRemotePub, &prevVerifiedSize, &prevVerifiedRoot)

	// Zero-trust identity pinning: once a peer URL is bound to an Ed25519 author identity,
	// reject unexpected identity replacement (prevents silent MITM / server swap).
	if prevRemoteAuthor != "" && prevRemoteAuthor != info.AuthorID {
		err := fmt.Errorf("peer identity changed unexpectedly (pinned %s, got %s)", prevRemoteAuthor, info.AuthorID)
		n.updatePeerState(ctx, peerID, info.NodeID, nil, nil, "error", err.Error())
		return err
	}
	if err := n.verifyRemoteHead(ctx, *info.Head, info.AuthorID, false, prevVerifiedSize, prevVerifiedRoot); err != nil {
		n.updatePeerState(ctx, peerID, info.NodeID, nil, nil, "error", err.Error())
		return err
	}

	if info.NodeName != "" {
		_, _ = n.db.ExecContext(ctx, "UPDATE mesh_peers SET name=? WHERE id=? AND name=''", info.NodeName, peerID)
	}
	n.mu.Lock()
	n.peerPublic[peerID] = info.Public
	n.peerLiveSync[peerID] = info.LiveSync
	n.mu.Unlock()
	// Auto-discover peers gossiped by this verified cluster member.
	for _, gossipURL := range info.PeerURLs {
		norm := normalizePeerURL(gossipURL)
		if norm == "" || norm == peerURL || (n.selfURL != "" && norm == n.selfURL) {
			continue
		}
		var exists int
		if n.db.QueryRowContext(ctx, "SELECT count(*) FROM mesh_peers WHERE url=?", norm).Scan(&exists) == nil && exists == 0 {
			_, _ = n.AddPeer(ctx, norm, "", "")
		}
	}

	if info.HeadSeq < lastSeq || (prevRemoteNode != "" && prevRemoteNode != info.NodeID) {
		lastSeq = 0
		_, _ = n.db.ExecContext(ctx, "UPDATE mesh_peers SET last_seq=0 WHERE id=?", peerID)
		n.mu.Lock()
		n.peerLiveLastSeq[peerID] = 0
		n.mu.Unlock()
	}
	// If the peer started fresh (only its own genesis identity), backfill from 0.
	if info.OpCount <= 1 || (prevRemoteNode != "" && prevRemoteNode != info.NodeID) {
		pushedSeq = 0
		_, _ = n.db.ExecContext(ctx, "UPDATE mesh_peers SET pushed_seq=0 WHERE id=?", peerID)
		n.mu.Lock()
		n.peerLivePushSeq[peerID] = 0
		n.mu.Unlock()
	}

	// Clear any previous transient error as soon as /api/v1/mesh/info and head
	// signature checks succeed so the UI immediately reflects active syncing.
	n.updatePeerState(ctx, peerID, info.NodeID, nil, nil, "syncing", "")

	// Priority #1: deliver and fetch all live non-archive ops (timers, items,
	// identities, wiki, prefs) BEFORE touching historical archive backfill so
	// running/stopped timers are always actual within <1s on every device.
	if info.LiveSync {
		_ = n.syncLivePeerOnce(ctx, peerID, peerURL)
	}

	const syncBatchSize = 500
	const pullEveryNPushBatches = 5
	fromURL := n.selfURL
	if isLoopbackURL(fromURL) && !isLoopbackURL(peerURL) {
		fromURL = ""
	}

	verifyPinnedIdentity := func() error {
		verifiedPub, err := n.authorPublicKey(ctx, info.AuthorID)
		if err != nil {
			return fmt.Errorf("peer failed to provide verifiable genesis identity %s: %w", info.AuthorID, err)
		}
		if FormatPublicKey(verifiedPub) != info.PublicKey {
			return fmt.Errorf("peer public key mismatch after sync for author %s", info.AuthorID)
		}
		if err := VerifyTreeHead(*info.Head, verifiedPub); err != nil {
			return fmt.Errorf("peer info head failed pinned key verification: %w", err)
		}
		return nil
	}

	// Interleave bounded pull and push batches so live operations (e.g. running
	// timers or edits) propagate within seconds in both directions even during
	// multi-hundred-thousand-op historical archive backfills.
	identityVerified := verifyPinnedIdentity() == nil
	initialPullDone := false
	skipSelfOnPull := false
	pullDone := false
	pushDone := false
	pushBatches := 0
	batchesSincePull := 0
	var recentPulled map[string]struct{}

	for !pullDone || !pushDone {
		if err := ctx.Err(); err != nil {
			return err
		}

		pullFastForward := false
		if !pullDone || batchesSincePull >= pullEveryNPushBatches {
			pullURL := fmt.Sprintf("%s/api/v1/mesh/ops?after=%d&limit=%d", peerURL, lastSeq, syncBatchSize)
			skipSelf := skipSelfOnPull || (initialPullDone && batchesSincePull >= pullEveryNPushBatches)
			if skipSelf {
				pullURL += "&exclude_node=" + url.QueryEscape(n.nodeID)
			}
			var resp struct {
				Ops     []Op  `json:"ops"`
				NextSeq int64 `json:"next_seq"`
			}
			prevLastSeq := lastSeq
			if err := n.doJSON(ctx, http.MethodGet, pullURL, nil, &resp); err != nil {
				n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, peerFailureStatus(err), err.Error())
				return err
			}
			batchesSincePull = 0
			applied := 0
			allOwnOps := len(resp.Ops) > 0
			if len(resp.Ops) > 0 {
				var err error
				applied, err = n.Receive(ctx, resp.Ops, peerURL)
				if err != nil {
					n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, "error", err.Error())
					return err
				}
				recentPulled = make(map[string]struct{}, len(resp.Ops))
				for _, op := range resp.Ops {
					recentPulled[op.ID] = struct{}{}
					if op.NodeID != n.nodeID {
						allOwnOps = false
					}
					if op.Seq > lastSeq {
						lastSeq = op.Seq
					}
				}
				if resp.NextSeq > lastSeq {
					lastSeq = resp.NextSeq
				}
				n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, "syncing", "")
			} else if resp.NextSeq > lastSeq {
				lastSeq = resp.NextSeq
				n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, "syncing", "")
			}
			scannedCapHit := skipSelf && len(resp.Ops) == 0 && (resp.NextSeq-prevLastSeq) >= 10000
			if len(resp.Ops) < syncBatchSize && !scannedCapHit {
				pullDone = true
				initialPullDone = true
				skipSelfOnPull = false
			} else {
				pullDone = false
				// If every pulled op was already present locally (e.g. catching up past
				// ops this node itself pushed earlier), keep pulling immediately without
				// pausing to push so lastSeq overtakes the server head instead of staying
				// at a constant offset behind live ops from other peers.
				if applied == 0 {
					pullFastForward = true
					if allOwnOps {
						skipSelfOnPull = true
					}
				}
			}
			if !identityVerified && verifyPinnedIdentity() == nil {
				identityVerified = true
			}
		}

		if pullFastForward {
			continue
		}

		if identityVerified {
			// Drain past ops we just pulled from this exact peer without echoing
			// them back over HTTP, while immediately pushing any local ops.
			var toPush []Op
			hitEOF := false
			for len(toPush) == 0 {
				localOps, nextSeq, err := n.SyncOpsAfter(ctx, pushedSeq, syncBatchSize)
				if err != nil {
					return err
				}
				if len(localOps) == 0 {
					if nextSeq > pushedSeq {
						pushedSeq = nextSeq
					}
					hitEOF = true
					break
				}
				for _, op := range localOps {
					if _, echoed := recentPulled[op.ID]; echoed {
						continue
					}
					toPush = append(toPush, op)
				}
				if len(toPush) == 0 {
					pushedSeq = nextSeq
					if len(localOps) < syncBatchSize {
						hitEOF = true
						break
					}
					continue
				}
				if err := n.pushMissingBlobs(ctx, peerURL, toPush); err != nil {
					n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, peerFailureStatus(err), err.Error())
					return err
				}
				var ack struct {
					Applied int `json:"applied"`
				}
				if err := n.doJSON(ctx, http.MethodPost, peerURL+"/api/v1/mesh/ops", map[string]any{"ops": toPush, "from_url": fromURL}, &ack); err != nil {
					n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, peerFailureStatus(err), err.Error())
					return err
				}
				pushedSeq = nextSeq
				pushBatches++
				batchesSincePull++
				if pushBatches == 1 || pushBatches%10 == 0 {
					n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, "syncing", "")
				}
				if len(localOps) < syncBatchSize {
					hitEOF = true
				}
				break
			}
			pushDone = hitEOF
		} else if pullDone {
			break
		}
	}

	// Post-sync zero-trust identity pin check: the peer's advertised author & public key
	// must match its cryptographically verified genesis/rebind chain in our local log.
	if err := verifyPinnedIdentity(); err != nil {
		n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, "error", err.Error())
		return err
	}

	// Zero-trust convergence & witness check against peer's current /api/v1/log/head.
	finalHead, err := n.verifyAndExchangeWitness(ctx, peerURL, info.AuthorID, prevVerifiedSize, prevVerifiedRoot)
	if err != nil {
		n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, "error", err.Error())
		return err
	}
	n.updatePeerVerifiedHead(ctx, peerID, info.AuthorID, info.PublicKey, finalHead.TreeSize, finalHead.Root)
	n.updatePeerState(ctx, peerID, info.NodeID, &lastSeq, &pushedSeq, "connected", "")
	return nil
}

func (n *Node) streamPeerOnce(ctx context.Context, peerID, peerURL string) bool {
	var lastSeq int64
	_ = n.db.QueryRowContext(ctx, "SELECT last_seq FROM mesh_peers WHERE id=?", peerID).Scan(&lastSeq)
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, fmt.Sprintf("%s/api/v1/mesh/stream?after=%d", peerURL, lastSeq), nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+n.ClusterKey())
	req.Header.Set("Accept", "text/event-stream")
	streamClient := *n.http
	streamClient.Timeout = 0
	streamClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := streamClient.Do(req)
	if err != nil {
		n.closeIdleHTTP()
		n.updatePeerState(ctx, peerID, "", nil, nil, "offline", err.Error())
		return false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		err := meshHTTPError(res)
		n.updatePeerState(ctx, peerID, "", nil, nil, peerFailureStatus(err), err.Error())
		return false
	}
	n.updatePeerState(ctx, peerID, "", nil, nil, "connected", "")

	var timedOut atomic.Bool
	idleTimeout := n.streamIdleTimeout
	var watchdog *time.Timer
	if idleTimeout > 0 {
		watchdog = time.AfterFunc(idleTimeout, func() {
			timedOut.Store(true)
			cancelStream()
			_ = res.Body.Close()
		})
		defer watchdog.Stop()
	}

	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	for scanner.Scan() {
		if watchdog != nil {
			watchdog.Reset(idleTimeout)
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "" {
			continue
		}
		var op Op
		if err := json.Unmarshal([]byte(raw), &op); err != nil || op.ID == "" {
			n.updatePeerState(ctx, peerID, "", nil, nil, "error", "malformed op frame on peer SSE stream")
			return true
		}
		if _, err := n.Receive(ctx, []Op{op}, peerURL); err != nil {
			n.updatePeerState(ctx, peerID, "", nil, nil, "error", err.Error())
			return true
		}
		if op.Seq > lastSeq {
			lastSeq = op.Seq
			n.updatePeerState(ctx, peerID, "", &lastSeq, nil, "connected", "")
		}
	}
	if timedOut.Load() && ctx.Err() == nil {
		n.closeIdleHTTP()
		n.updatePeerState(ctx, peerID, "", nil, nil, "offline", "peer event stream timed out")
	}
	return true
}

func (n *Node) boundedHTTP() *http.Client {
	c := *n.http
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if c.Timeout == 0 {
		c.Timeout = 60 * time.Second
	}
	return &c
}

func (n *Node) doJSON(ctx context.Context, method, endpoint string, in, out any) error {
	var body io.Reader
	compressedReq := false
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		if len(b) >= 1024 {
			var zbuf bytes.Buffer
			gw := gzip.NewWriter(&zbuf)
			if _, werr := gw.Write(b); werr == nil && gw.Close() == nil && zbuf.Len() < len(b) {
				body = bytes.NewReader(zbuf.Bytes())
				compressedReq = true
			}
		}
		if body == nil {
			body = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+n.ClusterKey())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")
	if compressedReq {
		req.Header.Set("Content-Encoding", "gzip")
	}
	res, err := n.boundedHTTP().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return meshHTTPError(res)
	}
	if out == nil {
		return nil
	}
	var reader io.Reader = io.LimitReader(res.Body, 32<<20)
	if strings.EqualFold(res.Header.Get("Content-Encoding"), "gzip") {
		gr, err := gzip.NewReader(reader)
		if err != nil {
			return err
		}
		defer gr.Close()
		reader = io.LimitReader(gr, 32<<20)
	}
	return json.NewDecoder(reader).Decode(out)
}
