package mesh

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/storage"
)

type testState struct {
	mu    sync.Mutex
	items map[string]struct {
		hlc  string
		body string
	}
	blobs map[string][]byte
}

func newTestNode(t *testing.T, id, clusterKey string) (*Node, *httptest.Server, *testState) {
	t.Helper()
	store, err := storage.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	st := &testState{
		items: map[string]struct {
			hlc  string
			body string
		}{},
		blobs: map[string][]byte{},
	}
	node, err := New(Config{
		DB:         store.DB,
		KeyDir:     t.TempDir(),
		NodeID:     id,
		ClusterKey: clusterKey,
		ApplyOp: func(ctx context.Context, op Op) error {
			if op.Kind != KindItemPut {
				return nil
			}
			var doc struct {
				Body string `json:"body"`
			}
			if err := json.Unmarshal(op.Payload, &doc); err != nil {
				return err
			}
			st.mu.Lock()
			defer st.mu.Unlock()
			cur := st.items[op.EntityID]
			if op.HLC > cur.hlc {
				st.items[op.EntityID] = struct {
					hlc  string
					body string
				}{hlc: op.HLC, body: doc.Body}
			}
			return nil
		},
		HasBlob: func(sha string) bool {
			st.mu.Lock()
			defer st.mu.Unlock()
			_, ok := st.blobs[sha]
			return ok
		},
		SaveBlob: func(ctx context.Context, sha string, body io.Reader) error {
			b, err := io.ReadAll(body)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			if sha != "" && hex.EncodeToString(sum[:]) != sha {
				t.Fatalf("blob hash mismatch")
			}
			st.mu.Lock()
			st.blobs[sha] = b
			st.mu.Unlock()
			return nil
		},
		OpenBlob: func(ctx context.Context, sha string) (io.ReadCloser, error) {
			st.mu.Lock()
			b, ok := st.blobs[sha]
			st.mu.Unlock()
			if !ok {
				return nil, io.EOF
			}
			return io.NopCloser(strings.NewReader(string(b))), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	node.RegisterHTTP(mux, func(r *http.Request) bool { return true })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	node.selfURL = srv.URL
	return node, srv, st
}

func TestOpSignatureAndTamperRejection(t *testing.T) {
	pub, priv, err := GenerateIdentityKey()
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := GenerateIdentityKey()
	if err != nil {
		t.Fatal(err)
	}
	c := NewClock("node-a")
	genesis, err := Finalize(Op{
		HLC:      c.Next(),
		NodeID:   "node-a",
		Kind:     KindIdentity,
		EntityID: "node-a",
		Payload:  json.RawMessage(`{"node_id":"node-a","public_key":"` + FormatPublicKey(pub) + `"}`),
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(genesis.ID, "sha256:") || !strings.HasPrefix(genesis.Sig, "ed25519:") {
		t.Fatalf("expected tagged sha256 id and ed25519 sig, got id=%q sig=%q", genesis.ID, genesis.Sig)
	}
	if err := VerifyOp(genesis, nil); err != nil {
		t.Fatalf("expected valid genesis op: %v", err)
	}

	op, err := Finalize(Op{
		Author:   genesis.Author,
		Prev:     genesis.ID,
		HLC:      c.Next(),
		NodeID:   "node-a",
		Kind:     KindItemPut,
		EntityID: "note-1",
		Payload:  json.RawMessage(`{"b":2,"a":1}`),
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if string(op.Payload) != `{"a":1,"b":2}` {
		t.Fatalf("expected canonical sorted JSON payload, got %s", op.Payload)
	}
	if err := VerifyOp(op, pub); err != nil {
		t.Fatalf("expected valid op: %v", err)
	}
	if err := VerifyOp(op, otherPub); err == nil {
		t.Fatal("expected wrong public key to fail")
	}
	tampered := op
	tampered.Payload = json.RawMessage(`{"a":1,"b":999}`)
	if err := VerifyOp(tampered, pub); err == nil {
		t.Fatal("expected tampered payload to fail")
	}
}

func TestThreeNodeRealTimeMeshConvergenceAndMediaPull(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	key := GenerateKey()

	nodeA, srvA, stateA := newTestNode(t, "node-a", key)
	nodeB, srvB, stateB := newTestNode(t, "node-b", key)
	nodeC, _, stateC := newTestNode(t, "node-c", key)

	// Topology: A <-> B <-> C (multi-hop mesh without direct A<->C link)
	nodeA.Start(ctx)
	nodeB.Start(ctx, srvA.URL)
	nodeC.Start(ctx, srvB.URL)

	// Seed a wiki blob on node A and record its wiki.file + item.put ops.
	blob := []byte("mesh-wiki-content")
	sum := sha256.Sum256(blob)
	shaHex := hex.EncodeToString(sum[:])
	stateA.mu.Lock()
	stateA.blobs[shaHex] = blob
	stateA.mu.Unlock()
	if _, err := nodeA.RecordLocal(ctx, KindWikiFile, "media/clip.bin", map[string]any{
		"path": "media/clip.bin", "sha256": shaHex, "size": len(blob), "mime": "application/octet-stream", "recorded_at": time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeA.RecordLocal(ctx, KindItemPut, "item-1", map[string]string{"body": "from A"}); err != nil {
		t.Fatal(err)
	}

	// Wait for real-time propagation A -> B -> C via SSE!
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		stateC.mu.Lock()
		gotBody := stateC.items["item-1"].body
		gotBlob := string(stateC.blobs[shaHex])
		stateC.mu.Unlock()
		if gotBody == "from A" && gotBlob == "mesh-wiki-content" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	stateB.mu.Lock()
	bodyB := stateB.items["item-1"].body
	stateB.mu.Unlock()
	stateC.mu.Lock()
	bodyC := stateC.items["item-1"].body
	blobC := string(stateC.blobs[shaHex])
	stateC.mu.Unlock()
	if bodyB != "from A" || bodyC != "from A" {
		t.Fatalf("expected multi-hop real-time convergence, got B=%q C=%q", bodyB, bodyC)
	}
	if blobC != "mesh-wiki-content" {
		t.Fatalf("expected wiki blob to propagate to C, got %q", blobC)
	}

	// Concurrent offline/mesh writes on A and C must converge identically on all 3 nodes.
	if _, err := nodeA.RecordLocal(ctx, KindItemPut, "shared", map[string]string{"body": "write-A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeC.RecordLocal(ctx, KindItemPut, "shared", map[string]string{"body": "write-C"}); err != nil {
		t.Fatal(err)
	}
	// Apply locally on originators too (mirrors app.App write path).
	opsA, _ := nodeA.OpsAfter(ctx, 0, 50)
	for _, op := range opsA {
		_ = nodeA.applyOp(ctx, op)
	}
	opsC, _ := nodeC.OpsAfter(ctx, 0, 50)
	for _, op := range opsC {
		_ = nodeC.applyOp(ctx, op)
	}
	_ = nodeB.SyncAll(ctx)
	_ = nodeC.SyncAll(ctx)
	_ = nodeB.SyncAll(ctx)

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stateA.mu.Lock()
		aVal := stateA.items["shared"].body
		stateA.mu.Unlock()
		stateB.mu.Lock()
		bVal := stateB.items["shared"].body
		stateB.mu.Unlock()
		stateC.mu.Lock()
		cVal := stateC.items["shared"].body
		stateC.mu.Unlock()
		if aVal != "" && aVal == bVal && bVal == cVal {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("nodes did not converge identically: A=%q B=%q C=%q",
		stateA.items["shared"].body, stateB.items["shared"].body, stateC.items["shared"].body)
}

func TestDeltaPushCursorAndPeerGossip(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	key := GenerateKey()

	nodeA, srvA, stateA := newTestNode(t, "node-a", key)
	nodeA.nodeName = "MacBook"
	nodeB, srvB, stateB := newTestNode(t, "node-b", key)
	nodeB.nodeName = "HomeServer"
	nodeC, _, stateC := newTestNode(t, "node-c", key)
	nodeC.nodeName = "BackupVPS"

	// B connects to A; C only knows B.
	if _, err := nodeB.AddPeer(ctx, srvA.URL, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeC.AddPeer(ctx, srvB.URL, "", ""); err != nil {
		t.Fatal(err)
	}

	// Batch publish on A and sync B -> A.
	n, err := nodeA.RecordLocalBatch(ctx, []LocalOp{
		{Kind: KindItemPut, EntityID: "batch-1", Payload: map[string]string{"body": "one"}},
		{Kind: KindItemPut, EntityID: "batch-2", Payload: map[string]string{"body": "two"}},
	})
	if err != nil || n != 2 {
		t.Fatalf("RecordLocalBatch: n=%d err=%v", n, err)
	}

	if err := nodeB.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	// Verify peer name auto-populated and pushed_seq advanced.
	peersB, err := nodeB.Peers(ctx)
	if err != nil || len(peersB) != 1 {
		t.Fatalf("expected 1 peer on B, got %+v err=%v", peersB, err)
	}
	if peersB[0].Name != "MacBook" {
		t.Fatalf("expected remote node name MacBook, got %q", peersB[0].Name)
	}
	if peersB[0].PushedSeq < 3 {
		t.Fatalf("expected pushed_seq>=3 after sync (including genesis identity), got %d", peersB[0].PushedSeq)
	}

	// C syncs with B: C should both receive ops AND auto-discover A via peer gossip!
	if err := nodeC.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	peersC, err := nodeC.Peers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundA := false
	for _, p := range peersC {
		if p.URL == srvA.URL {
			foundA = true
		}
	}
	if !foundA {
		t.Fatalf("expected C to discover A (%s) via peer gossip, got %+v", srvA.URL, peersC)
	}

	// Verify state converged across all 3 nodes.
	stateB.mu.Lock()
	b2 := stateB.items["batch-2"].body
	stateB.mu.Unlock()
	stateC.mu.Lock()
	c2 := stateC.items["batch-2"].body
	stateC.mu.Unlock()
	if b2 != "two" || c2 != "two" {
		t.Fatalf("expected batch-2='two' on B and C, got B=%q C=%q", b2, c2)
	}

	// Write on C and verify delta push advances cursor and propagates back to A.
	if _, err := nodeC.RecordLocal(ctx, KindItemPut, "from-c", map[string]string{"body": "hello-a"}); err != nil {
		t.Fatal(err)
	}
	if err := nodeC.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	stateA.mu.Lock()
	aGot := stateA.items["from-c"].body
	stateA.mu.Unlock()
	if aGot != "hello-a" {
		t.Fatalf("expected A to receive C's write via gossiped direct peer link, got %q", aGot)
	}
}

func TestTrustProtocolHashChainKeyRebindAndEquivocationRejection(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()
	nodeA, _, _ := newTestNode(t, "node-a", key)
	nodeB, _, _ := newTestNode(t, "node-b", key)

	op1, err := nodeA.RecordLocal(ctx, KindItemPut, "note-1", map[string]string{"body": "before rotation"})
	if err != nil {
		t.Fatal(err)
	}
	if op1.Author != nodeA.AuthorID() || op1.Prev != nodeA.AuthorID() {
		t.Fatalf("expected op1 to chain from genesis author %s, got author=%s prev=%s", nodeA.AuthorID(), op1.Author, op1.Prev)
	}

	// Rotate identity key via signed rebind entry, then append another op under the new key.
	rebind, err := nodeA.RebindIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rebind.Prev != op1.ID || rebind.Author != nodeA.AuthorID() {
		t.Fatalf("expected rebind chained from op1, got prev=%s author=%s", rebind.Prev, rebind.Author)
	}
	op2, err := nodeA.RecordLocal(ctx, KindItemPut, "note-2", map[string]string{"body": "after rotation"})
	if err != nil {
		t.Fatal(err)
	}
	if op2.Prev != rebind.ID {
		t.Fatalf("expected op2 chained from rebind, got prev=%s", op2.Prev)
	}

	// Verify full chain locally across key rotation.
	report, err := nodeA.Verify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || !report.Checks.Signatures || !report.Checks.Chain || !report.Checks.Inclusion {
		t.Fatalf("expected valid verification across key rebind, got %+v", report)
	}

	// Replicate to nodeB and confirm nodeB verifies the rotated chain.
	opsA, err := nodeA.OpsAfter(ctx, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nodeB.Receive(ctx, opsA, ""); err != nil {
		t.Fatalf("nodeB failed to accept key-rebound chain: %v", err)
	}

	// Equivocation test: craft a conflicting entry with the same (author, prev) as op2.
	forked, err := Finalize(Op{
		Author:   nodeA.AuthorID(),
		Prev:     rebind.ID,
		HLC:      nodeA.NextHLC(),
		NodeID:   "node-a",
		Kind:     KindItemPut,
		EntityID: "note-fork",
		Payload:  json.RawMessage(`{"body":"split view"}`),
	}, nodeA.privKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nodeB.Receive(ctx, []Op{forked}, ""); err == nil {
		t.Fatal("expected nodeB to reject equivocation fork")
	}

	// Also confirm stateless VerifyLog catches a fork in an arbitrary entry slice.
	entries, _ := nodeA.AllPublicOps(ctx)
	badReport := VerifyLog(append(entries, forked), nil)
	if badReport.OK || badReport.Checks.Chain {
		t.Fatalf("expected VerifyLog to flag equivocation fork, got %+v", badReport)
	}
}

func TestMerkleProofsPeerWitnessingAndPublicLogIsolation(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()
	nodeA, srvA, _ := newTestNode(t, "node-a", key)
	nodeB, srvB, _ := newTestNode(t, "node-b", key)

	if _, err := nodeB.AddPeer(ctx, srvA.URL, "Node A", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeA.AddPeer(ctx, srvB.URL, "Node B", ""); err != nil {
		t.Fatal(err)
	}

	pubOp, err := nodeA.RecordLocal(ctx, KindItemPut, "public-1", map[string]string{"body": "open record"})
	if err != nil {
		t.Fatal(err)
	}
	secretOp, err := nodeA.RecordLocal(ctx, KindCollectorSecret, "gmail", map[string]string{"ciphertext": "v1:SUPER_SECRET"})
	if err != nil {
		t.Fatal(err)
	}
	prefOp, err := nodeA.RecordLocal(ctx, KindPrefPut, "collectors", map[string]string{"private_pref": "SECRET_PREF"})
	if err != nil {
		t.Fatal(err)
	}

	// Bidirectional sync converges both nodes to the identical Merkle root and exchanges witness cosignatures.
	if err := nodeB.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := nodeA.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}

	headA, err := nodeA.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	headB, err := nodeB.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if headA.Root != headB.Root || headA.TreeSize != headB.TreeSize {
		t.Fatalf("expected identical Merkle roots after sync: A=(%d,%s) B=(%d,%s)", headA.TreeSize, headA.Root, headB.TreeSize, headB.Root)
	}
	if len(headA.Witnesses) == 0 || len(headB.Witnesses) == 0 {
		t.Fatalf("expected automatic peer witness cosignatures on both nodes: A=%d B=%d", len(headA.Witnesses), len(headB.Witnesses))
	}

	// Independent remote verification over HTTP without cluster key!
	remoteReport, err := VerifyRemoteLog(ctx, srvA.Client(), srvA.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !remoteReport.OK || remoteReport.Witnesses < 1 || remoteReport.Authors != 2 {
		t.Fatalf("expected remote verification OK with >=1 witness and 2 authors, got %+v", remoteReport)
	}

	// Inclusion proof for public op must verify cleanly.
	res, err := srvA.Client().Get(srvA.URL + "/api/v1/log/proof/" + pubOp.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for public entry proof, got %d", res.StatusCode)
	}
	var ep EntryProof
	if err := json.NewDecoder(res.Body).Decode(&ep); err != nil {
		t.Fatal(err)
	}
	if err := VerifyEntryProof(ep, nodeA.pubKey); err != nil {
		t.Fatalf("expected valid Merkle inclusion proof: %v", err)
	}
	// Tampering with proof root must fail.
	badEP := ep
	badEP.Head.Root = HashBytes([]byte("tampered"))
	if err := VerifyEntryProof(badEP, nodeA.pubKey); err == nil {
		t.Fatal("expected tampered Merkle root to fail proof verification")
	}

	// Privacy check: operational/private ops must NEVER appear in public /api/v1/log/* endpoints.
	entriesRes, err := srvA.Client().Get(srvA.URL + "/api/v1/log/entries?after=0&limit=100")
	if err != nil {
		t.Fatal(err)
	}
	defer entriesRes.Body.Close()
	bodyBytes, _ := io.ReadAll(entriesRes.Body)
	bodyText := string(bodyBytes)
	if strings.Contains(bodyText, "SUPER_SECRET") || strings.Contains(bodyText, "SECRET_PREF") ||
		strings.Contains(bodyText, secretOp.ID) || strings.Contains(bodyText, prefOp.ID) {
		t.Fatalf("private operational ops leaked into public log: %s", bodyText)
	}
	for _, privID := range []string{secretOp.ID, prefOp.ID} {
		r, err := srvA.Client().Get(srvA.URL + "/api/v1/log/proof/" + privID)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for private op proof %s, got %d", privID, r.StatusCode)
		}
	}
}

func TestPayloadCompressionAndCompactStoragePreservesMerkleRoot(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	node, err := New(Config{
		DB:         store.DB,
		KeyDir:     t.TempDir(),
		NodeID:     "node-compact",
		ClusterKey: GenerateKey(),
	})
	if err != nil {
		t.Fatal(err)
	}

	largeBody := strings.Repeat("open-source-life verifiable archive payload ", 40)
	op1, err := node.RecordLocal(ctx, KindItemPut, "doc-1", map[string]string{"body": largeBody})
	if err != nil {
		t.Fatal(err)
	}
	// Verify newly written large payload was stored compressed as BLOB.
	var storedType string
	if err := store.DB.QueryRowContext(ctx, "SELECT typeof(payload) FROM mesh_ops WHERE id=?", op1.ID).Scan(&storedType); err != nil || storedType != "blob" {
		t.Fatalf("expected compressed payload stored as blob, got %q err=%v", storedType, err)
	}

	// Simulate a legacy uncompressed TEXT row in mesh_ops and verify CompactStorage compacts it losslessly.
	op2, err := node.RecordLocal(ctx, KindItemPut, "doc-2", map[string]string{"body": largeBody + " v2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.ExecContext(ctx, "UPDATE mesh_ops SET payload = ? WHERE id = ?", string(op2.Payload), op2.ID); err != nil {
		t.Fatal(err)
	}

	headBefore, err := node.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}

	report, err := node.CompactStorage(ctx, dir+"/open-source-life.sqlite")
	if err != nil {
		t.Fatalf("CompactStorage failed: %v", err)
	}
	if report.CompressedOps != 1 {
		t.Fatalf("expected 1 legacy op compressed, got %+v", report)
	}

	headAfter, err := node.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if headAfter.Root != headBefore.Root || headAfter.TreeSize != headBefore.TreeSize {
		t.Fatalf("compaction changed tree head: before=(%d,%s) after=(%d,%s)", headBefore.TreeSize, headBefore.Root, headAfter.TreeSize, headAfter.Root)
	}
	verifyReport, err := node.Verify(ctx)
	if err != nil || !verifyReport.OK {
		t.Fatalf("expected Verify OK after compaction, got %+v err=%v", verifyReport, err)
	}
}

func TestZeroTrustReceiveRejectsOrphansGapsAndDuplicateGenesis(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()
	nodeA, _, _ := newTestNode(t, "node-a", key)
	nodeB, _, _ := newTestNode(t, "node-b", key)

	// Replicate nodeA's genesis identity to nodeB.
	opsA, err := nodeA.OpsAfter(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nodeB.Receive(ctx, opsA, ""); err != nil {
		t.Fatal(err)
	}

	// 1. Reject non-genesis public op with empty prev (orphan).
	orphan, err := Finalize(Op{
		Author:   nodeA.AuthorID(),
		Prev:     "",
		HLC:      nodeA.NextHLC(),
		NodeID:   "node-a",
		Kind:     KindItemPut,
		EntityID: "orphan-1",
		Payload:  json.RawMessage(`{"body":"orphan"}`),
	}, nodeA.privKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nodeB.Receive(ctx, []Op{orphan}, ""); err == nil || !strings.Contains(err.Error(), "missing prev") {
		t.Fatalf("expected orphan public op rejection, got %v", err)
	}

	// 2. Reject public op whose prev does not exist in local log (omission/gap).
	gapped, err := Finalize(Op{
		Author:   nodeA.AuthorID(),
		Prev:     HashBytes([]byte("non-existent-parent")),
		HLC:      nodeA.NextHLC(),
		NodeID:   "node-a",
		Kind:     KindItemPut,
		EntityID: "gap-1",
		Payload:  json.RawMessage(`{"body":"gapped"}`),
	}, nodeA.privKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nodeB.Receive(ctx, []Op{gapped}, ""); err == nil || !strings.Contains(err.Error(), "chain discontinuity") {
		t.Fatalf("expected chain discontinuity rejection, got %v", err)
	}

	// 3. Reject witness equivocation (same witness signing two different roots at same tree_size).
	root1 := HashBytes([]byte("root-1"))
	root2 := HashBytes([]byte("root-2"))
	w1 := SignWitness(nodeA.privKey, nodeA.pubKey, nodeA.AuthorID(), 5, root1, time.Now().UTC().Format(time.RFC3339Nano))
	w2 := SignWitness(nodeA.privKey, nodeA.pubKey, nodeA.AuthorID(), 5, root2, time.Now().UTC().Format(time.RFC3339Nano))
	if err := nodeB.AddWitness(ctx, 5, root1, w1); err != nil {
		t.Fatalf("expected first witness accepted: %v", err)
	}
	if err := nodeB.AddWitness(ctx, 5, root2, w2); err == nil || !strings.Contains(err.Error(), "witness equivocation") {
		t.Fatalf("expected witness equivocation rejection, got %v", err)
	}
}

func TestZeroTrustSyncRejectsTamperedHeadRollbackSplitViewAndBadBlob(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()

	// Part 1: Tampered signed tree head on /api/v1/mesh/info must be rejected.
	nodeGood, _, _ := newTestNode(t, "node-good", key)
	badInfo, err := nodeGood.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tamperedInfo := badInfo
	tamperedHead := *badInfo.Head
	tamperedHead.Root = HashBytes([]byte("forged-root"))
	tamperedInfo.Head = &tamperedHead

	var mode string
	var mu sync.Mutex
	setMode := func(m string) { mu.Lock(); mode = m; mu.Unlock() }
	getMode := func() string { mu.Lock(); defer mu.Unlock(); return mode }

	// Malicious peer server that can switch between valid, tampered head, rollback, split-view, identity swap, and bad blob.
	nodePeer, _, _ := newTestNode(t, "node-peer", key)
	nodeImpostor, _, _ := newTestNode(t, "node-impostor", key)
	peerMux := http.NewServeMux()
	nodePeer.RegisterHTTP(peerMux, func(r *http.Request) bool { return true })

	maliciousSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := getMode()
		if r.URL.Path == "/api/v1/mesh/info" {
			switch m {
			case "tampered_head":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(tamperedInfo)
				return
			case "impostor":
				impInfo, _ := nodeImpostor.Info(r.Context())
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(impInfo)
				return
			case "rollback":
				cur, _ := nodePeer.Info(r.Context())
				rolled := *cur.Head
				rolled.TreeSize = 1
				rolled.Witnesses = nil
				rolled = SignTreeHead(nodePeer.privKey, rolled)
				cur.Head = &rolled
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(cur)
				return
			case "split_view":
				cur, _ := nodePeer.Info(r.Context())
				split := *cur.Head
				split.Root = HashBytes([]byte("split-view-root"))
				split.Witnesses = nil
				split = SignTreeHead(nodePeer.privKey, split)
				cur.Head = &split
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(cur)
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/mesh/blobs/") && m == "bad_blob" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("CORRUPTED-MALICIOUS-BYTES"))
			return
		}
		peerMux.ServeHTTP(w, r)
	}))
	defer maliciousSrv.Close()

	nodeClient, _, _ := newTestNode(t, "node-client", key)
	peer, err := nodeClient.AddPeer(ctx, maliciousSrv.URL, "Peer", "")
	if err != nil {
		t.Fatal(err)
	}

	// Tampered head signature must be rejected.
	setMode("tampered_head")
	if err := nodeClient.SyncPeerOnce(ctx, peer.ID, peer.URL); err == nil || !strings.Contains(err.Error(), "signature invalid") {
		t.Fatalf("expected tampered tree head rejection, got %v", err)
	}

	// Normal sync pins peer's identity and verified (tree_size, root).
	setMode("normal")
	if _, err := nodePeer.RecordLocal(ctx, KindItemPut, "k1", map[string]string{"body": "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := nodeClient.SyncPeerOnce(ctx, peer.ID, peer.URL); err != nil {
		t.Fatalf("expected valid sync to succeed: %v", err)
	}
	peers, _ := nodeClient.Peers(ctx)
	if len(peers) != 1 || peers[0].RemoteAuthorID != nodePeer.AuthorID() || peers[0].VerifiedTreeSize < 3 {
		t.Fatalf("expected pinned author and verified tree_size>=3, got %+v", peers)
	}

	// Rollback (advertising smaller tree_size) must be rejected.
	setMode("rollback")
	if err := nodeClient.SyncPeerOnce(ctx, peer.ID, peer.URL); err == nil || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("expected rollback rejection, got %v", err)
	}

	// Split-view (advertising conflicting root at same tree_size) must be rejected.
	setMode("split_view")
	if err := nodeClient.SyncPeerOnce(ctx, peer.ID, peer.URL); err == nil || !strings.Contains(err.Error(), "equivocation") {
		t.Fatalf("expected split-view equivocation rejection, got %v", err)
	}

	// Silent server identity swap behind pinned peer URL must be rejected.
	setMode("impostor")
	if err := nodeClient.SyncPeerOnce(ctx, peer.ID, peer.URL); err == nil || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("expected unexpected identity swap rejection, got %v", err)
	}

	// Tampered wiki blob bytes (SHA-256 mismatch) must be rejected.
	setMode("bad_blob")
	goodBytes := []byte("authentic-wiki-content")
	sum := sha256.Sum256(goodBytes)
	wantHex := hex.EncodeToString(sum[:])
	if _, err := nodePeer.RecordLocal(ctx, KindWikiFile, "doc.md", map[string]any{
		"path": "doc.md", "sha256": wantHex, "size": len(goodBytes), "mime": "text/markdown",
	}); err != nil {
		t.Fatal(err)
	}
	if err := nodeClient.SyncPeerOnce(ctx, peer.ID, peer.URL); err == nil || !strings.Contains(err.Error(), "blob hash mismatch") {
		t.Fatalf("expected tampered blob SHA-256 rejection, got %v", err)
	}
}

func TestNATClientPushesWikiBlobsAndMergesGracefully(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()

	// Server B acts as a reachable hosted node.
	nodeServer, srvB, stateB := newTestNode(t, "node-server", key)
	nodeServer.selfURL = "https://orest.example"

	// Node A (Mac) and Node C (Android) simulate unreachable loopback/NAT clients.
	nodeA, _, stateA := newTestNode(t, "node-mac", key)
	nodeA.selfURL = "http://127.0.0.1:1"
	nodeC, _, stateC := newTestNode(t, "node-android", key)
	nodeC.selfURL = "http://127.0.0.1:2"

	// Offline data created independently on all 3 nodes before connecting.
	if _, err := nodeServer.RecordLocal(ctx, KindItemPut, "week-2026-w53", map[string]string{"body": "hypothesis"}); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeA.RecordLocal(ctx, KindItemPut, "time_entries-mac-1", map[string]string{"body": "mac-study-2h"}); err != nil {
		t.Fatal(err)
	}
	macNote := []byte("# Question\nCan I do laundry before 6h?\n")
	macSum := sha256.Sum256(macNote)
	macSHA := hex.EncodeToString(macSum[:])
	stateA.blobs[macSHA] = macNote
	if _, err := nodeA.RecordLocal(ctx, KindWikiFile, "Question.md", map[string]any{
		"path": "Question.md", "sha256": macSHA, "size": len(macNote), "mime": "text/markdown",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := nodeC.RecordLocal(ctx, KindItemPut, "time_entries-android-1", map[string]string{"body": "android-study-1h"}); err != nil {
		t.Fatal(err)
	}
	androidNote := []byte("# Mobile Note\nLogged while offline\n")
	androidSum := sha256.Sum256(androidNote)
	androidSHA := hex.EncodeToString(androidSum[:])
	stateC.blobs[androidSHA] = androidNote
	if _, err := nodeC.RecordLocal(ctx, KindWikiFile, "Mobile.md", map[string]any{
		"path": "Mobile.md", "sha256": androidSHA, "size": len(androidNote), "mime": "text/markdown",
	}); err != nil {
		t.Fatal(err)
	}

	// Sync NAT clients with hosted server (server cannot dial 127.0.0.1:1 or 127.0.0.1:2).
	peerA, err := nodeA.AddPeer(ctx, srvB.URL, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeA.SyncPeerOnce(ctx, peerA.ID, peerA.URL); err != nil {
		t.Fatalf("NAT node A sync failed: %v", err)
	}

	peerC, err := nodeC.AddPeer(ctx, srvB.URL, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeC.SyncPeerOnce(ctx, peerC.ID, peerC.URL); err != nil {
		t.Fatalf("NAT node C sync failed: %v", err)
	}

	// Node A catches up C's ops and blobs from Server B.
	if err := nodeA.SyncPeerOnce(ctx, peerA.ID, peerA.URL); err != nil {
		t.Fatalf("NAT node A catch-up sync failed: %v", err)
	}

	// Verify all remote stopwatch items and wiki blobs merged gracefully across all 3 nodes.
	expectedRemoteItems := map[string][]string{
		"server":  {"time_entries-mac-1", "time_entries-android-1"},
		"mac":     {"week-2026-w53", "time_entries-android-1"},
		"android": {"week-2026-w53", "time_entries-mac-1"},
	}
	for name, st := range map[string]*testState{"server": stateB, "mac": stateA, "android": stateC} {
		for _, itemID := range expectedRemoteItems[name] {
			if _, ok := st.items[itemID]; !ok {
				t.Fatalf("%s missing merged item %s", name, itemID)
			}
		}
		if string(st.blobs[macSHA]) != string(macNote) {
			t.Fatalf("%s missing mac wiki blob", name)
		}
		if string(st.blobs[androidSHA]) != string(androidNote) {
			t.Fatalf("%s missing android wiki blob", name)
		}
	}

	// Verify all 3 nodes converged to the identical cryptographic Merkle root.
	headB, err := nodeServer.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for name, n := range map[string]*Node{"mac": nodeA, "android": nodeC} {
		h, err := n.TreeHead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if h.TreeSize != headB.TreeSize || h.Root != headB.Root {
			t.Fatalf("%s tree head mismatch: got (%d,%s) want (%d,%s)", name, h.TreeSize, h.Root, headB.TreeSize, headB.Root)
		}
		rep, err := n.Verify(ctx)
		if err != nil || !rep.OK {
			t.Fatalf("%s log verify failed: err=%v rep=%+v", name, err, rep)
		}
	}
}

func TestPeerAuthRecoveryOnKeyUpdate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverKey := GenerateKey()
	wrongKey := GenerateKey()

	nodeServer, srv, _ := newTestNode(t, "node-server", serverKey)
	if _, err := nodeServer.RecordLocal(ctx, KindItemPut, "item-1", map[string]string{"body": "from-server"}); err != nil {
		t.Fatal(err)
	}

	nodeClient, _, stateClient := newTestNode(t, "node-client", wrongKey)
	nodeClient.Start(ctx)

	peer, err := nodeClient.AddPeer(ctx, srv.URL, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	err = nodeClient.SyncPeerOnce(ctx, peer.ID, peer.URL)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected HTTP 401 auth error, got %v", err)
	}
	peers, _ := nodeClient.Peers(ctx)
	if len(peers) != 1 || peers[0].Status != "error" || !strings.Contains(peers[0].LastError, "401") {
		t.Fatalf("expected peer status=error with 401 detail, got %+v", peers)
	}

	// Re-adding the same peer with the correct cluster key resets error state and immediately reconnects.
	if _, err := nodeClient.AddPeer(ctx, srv.URL, "Server", serverKey); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		peers, _ = nodeClient.Peers(ctx)
		stateClient.mu.Lock()
		_, hasItem := stateClient.items["item-1"]
		stateClient.mu.Unlock()
		if len(peers) == 1 && peers[0].Status == "connected" && peers[0].LastError == "" && hasItem {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("peer failed to recover after cluster key update: %+v", peers)
}

func TestStreamBurstNoDropsPushRetryAndWatchdogReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	key := GenerateKey()

	// 1. Burst of 120 ops (> previous 64-op channel buffer) must stream over SSE with zero drops.
	nodeHub, srvHub, _ := newTestNode(t, "node-hub", key)
	nodeHub.ssePingInterval = 100 * time.Millisecond
	nodeClient, _, stateClient := newTestNode(t, "node-client", key)
	nodeClient.streamIdleTimeout = 400 * time.Millisecond
	nodeClient.streamReconnect = 40 * time.Millisecond
	nodeHub.Start(ctx)
	nodeClient.Start(ctx, srvHub.URL)

	waitConnected := func(n *Node) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			peers, _ := n.Peers(ctx)
			if len(peers) > 0 && peers[0].Status == "connected" {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("node did not connect in time")
	}
	waitConnected(nodeClient)

	ops := make([]LocalOp, 120)
	for i := range ops {
		ops[i] = LocalOp{
			Kind:     KindItemPut,
			EntityID: "burst-" + strings.Repeat("x", i%5) + "-" + string(rune('a'+i%26)) + "-" + time.Duration(i).String(),
			Payload:  map[string]string{"body": "ok"},
		}
	}
	if _, err := nodeHub.RecordLocalBatch(ctx, ops); err != nil {
		t.Fatal(err)
	}
	lastID := ops[len(ops)-1].EntityID
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stateClient.mu.Lock()
		got := stateClient.items[lastID].body
		stateClient.mu.Unlock()
		if got == "ok" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	stateClient.mu.Lock()
	if stateClient.items[lastID].body != "ok" {
		stateClient.mu.Unlock()
		t.Fatalf("client missed op after 120-op burst")
	}
	stateClient.mu.Unlock()

	// 2. Transient push failure must be retried automatically by pushLoop without another write,
	// and a silently stalled SSE stream must be recovered by the idle watchdog.
	var (
		mu          sync.Mutex
		failPushCnt = 0
		stallFirst  = true
		streamReqs  = 0
	)
	hubMux := http.NewServeMux()
	nodeHub.RegisterHTTP(hubMux, func(*http.Request) bool { return true })
	flakySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/mesh/ops" {
			mu.Lock()
			if failPushCnt > 0 {
				failPushCnt--
				mu.Unlock()
				http.Error(w, "temporary outage", http.StatusServiceUnavailable)
				return
			}
			mu.Unlock()
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/mesh/stream" {
			mu.Lock()
			streamReqs++
			shouldStall := stallFirst
			stallFirst = false
			mu.Unlock()
			if shouldStall {
				w.Header().Set("Content-Type", "text/event-stream")
				if f, ok := w.(http.Flusher); ok {
					_, _ = w.Write([]byte(": connected\n\n"))
					f.Flush()
				}
				<-r.Context().Done()
				return
			}
		}
		hubMux.ServeHTTP(w, r)
	}))
	defer flakySrv.Close()

	nodeMobile, _, stateMobile := newTestNode(t, "node-mobile", key)
	nodeMobile.streamIdleTimeout = 350 * time.Millisecond
	nodeMobile.pushRetryInitial = 60 * time.Millisecond
	nodeMobile.streamReconnect = 40 * time.Millisecond
	nodeMobile.Start(ctx, flakySrv.URL)
	waitConnected(nodeMobile)

	// Push from mobile while server rejects first two POST /api/v1/mesh/ops with 503.
	mu.Lock()
	failPushCnt = 2
	mu.Unlock()
	if _, err := nodeMobile.RecordLocal(ctx, KindItemPut, "retry-timer", map[string]string{"body": "started"}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	foundRetry := false
	for time.Now().Before(deadline) {
		opsOnHub, _ := nodeHub.OpsAfter(ctx, 0, 500)
		for _, op := range opsOnHub {
			if op.EntityID == "retry-timer" {
				foundRetry = true
				break
			}
		}
		if foundRetry {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !foundRetry {
		t.Fatal("hub never received retry-timer after transient 503 push failures")
	}

	// Confirm the stalled first SSE connection timed out via watchdog, reconnected, and receives a new hub op.
	if _, err := nodeHub.RecordLocal(ctx, KindItemPut, "after-stall", map[string]string{"body": "stopped"}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stateMobile.mu.Lock()
		got := stateMobile.items["after-stall"].body
		stateMobile.mu.Unlock()
		mu.Lock()
		reqs := streamReqs
		mu.Unlock()
		if got == "stopped" && reqs >= 2 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("mobile node did not recover stalled SSE stream via watchdog (streamReqs=%d)", streamReqs)
}

func TestSyncPolicyLocalOnlyAndInboundFiltering(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()
	nodeA, srvA, _ := newTestNode(t, "node-a", key)
	nodeB, srvB, stateB := newTestNode(t, "node-b", key)

	// Node A keeps time_entries and wiki local-only.
	if _, err := nodeA.SetSyncExclude(ctx, []string{"time_entries", ScopeWiki}); err != nil {
		t.Fatal(err)
	}
	// Verify local-only ops never enter mesh_ops on Node A.
	if op, err := nodeA.RecordLocal(ctx, KindItemPut, "local-timer", map[string]string{"stream_id": "time_entries", "body": "secret-timer"}); err != nil || op.ID != "" {
		t.Fatalf("expected excluded time_entries op to stay local-only, got id=%q err=%v", op.ID, err)
	}
	blobData := []byte("private wiki content")
	blobSum := sha256.Sum256(blobData)
	blobSHA := hex.EncodeToString(blobSum[:])
	if op, err := nodeA.RecordLocal(ctx, KindWikiFile, "private.md", map[string]any{"path": "private.md", "sha256": blobSHA}); err != nil || op.ID != "" {
		t.Fatalf("expected excluded wiki op to stay local-only, got id=%q err=%v", op.ID, err)
	}
	// Allowed stream still emits and syncs normally.
	if op, err := nodeA.RecordLocal(ctx, KindItemPut, "hyp-1", map[string]string{"stream_id": "hypotheses", "body": "synced-hyp"}); err != nil || op.ID == "" {
		t.Fatalf("expected hypotheses op to emit, got id=%q err=%v", op.ID, err)
	}

	peerOnB, err := nodeB.AddPeer(ctx, srvA.URL, "node-a", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeB.SyncPeerOnce(ctx, peerOnB.ID, srvA.URL); err != nil {
		t.Fatalf("SyncPeerOnce: %v", err)
	}
	stateB.mu.Lock()
	if stateB.items["hyp-1"].body != "synced-hyp" {
		stateB.mu.Unlock()
		t.Fatalf("expected hyp-1 on B, got %+v", stateB.items)
	}
	if _, exists := stateB.items["local-timer"]; exists {
		stateB.mu.Unlock()
		t.Fatal("excluded local-timer leaked to B")
	}
	stateB.mu.Unlock()

	// Now Node A enables all scopes and writes a wiki file + time_entries item,
	// while Node B excludes time_entries and wiki via PATCH /api/v1/mesh/node.
	if _, err := nodeA.SetSyncExclude(ctx, nil); err != nil {
		t.Fatal(err)
	}
	// Seed wiki blob on Node A.
	if err := nodeA.ReceiveBlob(ctx, blobSHA, strings.NewReader(string(blobData))); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeA.RecordLocal(ctx, KindWikiFile, "notes.md", map[string]any{"path": "notes.md", "sha256": blobSHA}); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeA.RecordLocal(ctx, KindItemPut, "timer-2", map[string]string{"stream_id": "time_entries", "body": "from-a-timer"}); err != nil {
		t.Fatal(err)
	}

	patchReq, err := http.NewRequestWithContext(ctx, http.MethodPatch, srvB.URL+"/api/v1/mesh/node", strings.NewReader(`{"sync_exclude":["time_entries","wiki"]}`))
	if err != nil {
		t.Fatal(err)
	}
	patchReq.Header.Set("Content-Type", "application/json")
	patchRes, err := srvB.Client().Do(patchReq)
	if err != nil {
		t.Fatal(err)
	}
	var statusAfterPatch Status
	if err := json.NewDecoder(patchRes.Body).Decode(&statusAfterPatch); err != nil {
		t.Fatal(err)
	}
	patchRes.Body.Close()
	if patchRes.StatusCode != http.StatusOK || len(statusAfterPatch.SyncExclude) != 2 {
		t.Fatalf("unexpected PATCH status=%d exclude=%v", patchRes.StatusCode, statusAfterPatch.SyncExclude)
	}

	if err := nodeB.SyncPeerOnce(ctx, peerOnB.ID, srvA.URL); err != nil {
		t.Fatalf("SyncPeerOnce with B exclusions: %v", err)
	}

	// Verify Merkle log on B remains 100% valid while excluded ops were NOT applied locally.
	report, err := nodeB.Verify(ctx)
	if err != nil || !report.OK {
		t.Fatalf("expected valid Merkle log on B, got ok=%v err=%v errors=%v", report.OK, err, report.Errors)
	}
	stateB.mu.Lock()
	if _, exists := stateB.items["timer-2"]; exists {
		stateB.mu.Unlock()
		t.Fatal("excluded inbound time_entries op should be held, not applied locally")
	}
	if _, hasBlob := stateB.blobs[blobSHA]; hasBlob {
		stateB.mu.Unlock()
		t.Fatal("excluded inbound wiki op should not download blob")
	}
	stateB.mu.Unlock()

	// Re-enabling on Node B immediately promotes held timer-2 and pulls skipped wiki op on next sync.
	if _, err := nodeB.SetSyncExclude(ctx, nil); err != nil {
		t.Fatal(err)
	}
	stateB.mu.Lock()
	if stateB.items["timer-2"].body != "from-a-timer" {
		stateB.mu.Unlock()
		t.Fatalf("expected held timer-2 to project on re-enable, got %+v", stateB.items)
	}
	stateB.mu.Unlock()

	if err := nodeB.SyncPeerOnce(ctx, peerOnB.ID, srvA.URL); err != nil {
		t.Fatalf("SyncPeerOnce after re-enable: %v", err)
	}
	stateB.mu.Lock()
	if string(stateB.blobs[blobSHA]) != string(blobData) {
		stateB.mu.Unlock()
		t.Fatalf("expected wiki blob to sync after re-enable")
	}
	stateB.mu.Unlock()
}

func TestReceiveUsesMeshOpsPrevPartialIndex(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	// Regression test: SQLite ignores partial index mesh_ops_prev (WHERE prev != '')
	// unless the query explicitly includes `prev != ''`, which caused O(N) full table
	// scans on multi-million-row mesh_ops tables during Receive().
	rows, err := store.DB.QueryContext(ctx,
		"EXPLAIN QUERY PLAN SELECT id FROM mesh_ops WHERE prev=? AND prev != '' AND author=? AND kind IN "+publicKindsSQL+" LIMIT 1",
		"sha256:parent", "sha256:author",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	plan := strings.Join(details, " | ")
	if !strings.Contains(plan, "USING INDEX mesh_ops_prev") {
		t.Fatalf("expected Receive equivocation check to use partial index mesh_ops_prev, got plan: %s", plan)
	}
}

func TestMerklePeaksMatchRecursiveRoot(t *testing.T) {
	sizes := make([]int, 0, 270)
	for n := 0; n <= 257; n++ {
		sizes = append(sizes, n)
	}
	sizes = append(sizes, 511, 512, 513, 1024)
	for _, n := range sizes {
		ids := make([]string, n)
		var peaks []merklePeak
		for i := 0; i < n; i++ {
			ids[i] = fmt.Sprintf("sha256:%064x", i+1)
			peaks = pushMerklePeak(peaks, hashLeaf(ids[i]))
		}
		got := formatDigest(rootFromMerklePeaks(peaks))
		want := MerkleRoot(ids)
		if got != want {
			t.Fatalf("n=%d: peak root %s != recursive root %s", n, got, want)
		}
	}
}

func TestIncrementalTreeHeadMatchesFullRecompute(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()
	node, _, _ := newTestNode(t, "node-inc", key)

	verifyMatchesFull := func(step string) {
		t.Helper()
		head, err := node.TreeHead(ctx)
		if err != nil {
			t.Fatalf("%s: TreeHead: %v", step, err)
		}
		ops, err := node.AllPublicOps(ctx)
		if err != nil {
			t.Fatalf("%s: AllPublicOps: %v", step, err)
		}
		ids := make([]string, len(ops))
		for i, op := range ops {
			ids[i] = op.ID
		}
		wantRoot := MerkleRoot(ids)
		if head.TreeSize != int64(len(ids)) || head.Root != wantRoot {
			t.Fatalf("%s: got (%d, %s), want (%d, %s)", step, head.TreeSize, head.Root, len(ids), wantRoot)
		}
	}

	verifyMatchesFull("genesis")

	// Append in-order public ops (fast O(delta) path).
	for i := 0; i < 15; i++ {
		if _, err := node.RecordLocal(ctx, KindItemPut, fmt.Sprintf("item-%d", i), map[string]int{"i": i}); err != nil {
			t.Fatal(err)
		}
		if i%3 == 0 {
			verifyMatchesFull(fmt.Sprintf("inorder-%d", i))
		}
	}

	// Mix in private operational ops (must not alter tree_size or root).
	if _, err := node.RecordLocal(ctx, KindPrefPut, "preferences", map[string]any{"theme": "dark"}); err != nil {
		t.Fatal(err)
	}
	verifyMatchesFull("after-private-op")

	// Insert out-of-order historical HLCs (merge path during archive backfill).
	for i := 0; i < 5; i++ {
		oldHLC := fmt.Sprintf("2020-01-01T00:00:0%d.000000000Z-0000-node-inc", i)
		if _, err := node.RecordLocalWithHLC(ctx, oldHLC, KindArchivePut, fmt.Sprintf("arch-%d", i), map[string]int{"a": i}); err != nil {
			t.Fatal(err)
		}
	}
	verifyMatchesFull("after-out-of-order-hlc")

	// Invalidate cache via ObserveDB and confirm full reload matches.
	node.ObserveDB(ctx)
	verifyMatchesFull("after-observe-db")
}

func TestSyncPeerOnceInterleavesPushDuringLargePull(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()

	nodeServer, _, stateServer := newTestNode(t, "node-server", key)
	// Seed > 2 pull batches (1,200 archive ops) on the server to simulate a large backfill.
	batch := make([]LocalOp, 1200)
	for i := range batch {
		batch[i] = LocalOp{
			Kind:     KindArchivePut,
			EntityID: fmt.Sprintf("arch-%04d", i),
			Payload:  map[string]int{"i": i},
		}
	}
	if _, err := nodeServer.RecordLocalBatch(ctx, batch); err != nil {
		t.Fatal(err)
	}

	// Wrap server HTTP handler to record the exact sequence of GET/POST /api/v1/mesh/ops.
	mux := http.NewServeMux()
	nodeServer.RegisterHTTP(mux, func(r *http.Request) bool { return true })
	var mu sync.Mutex
	var events []string
	var pushedOpsTotal int
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/mesh/ops" {
			mu.Lock()
			events = append(events, r.Method)
			mu.Unlock()
			if r.Method == http.MethodPost {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				raw := body
				if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
					if gr, err := gzip.NewReader(bytes.NewReader(body)); err == nil {
						raw, _ = io.ReadAll(gr)
						gr.Close()
					}
				}
				var req struct {
					Ops []Op `json:"ops"`
				}
				if json.Unmarshal(raw, &req) == nil {
					mu.Lock()
					pushedOpsTotal += len(req.Ops)
					mu.Unlock()
				}
			}
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(wrapped.Close)

	// Client (e.g. Android) has a local running timer and starts from last_seq=0.
	nodeClient, _, _ := newTestNode(t, "node-phone", key)
	if _, err := nodeClient.RecordLocal(ctx, KindItemPut, "timer-live-1", map[string]string{"body": "running-timer"}); err != nil {
		t.Fatal(err)
	}

	peer, err := nodeClient.AddPeer(ctx, wrapped.URL, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeClient.SyncPeerOnce(ctx, peer.ID, peer.URL); err != nil {
		t.Fatalf("SyncPeerOnce: %v", err)
	}

	// Verify server received the phone's live timer.
	stateServer.mu.Lock()
	gotTimer := stateServer.items["timer-live-1"].body
	stateServer.mu.Unlock()
	if gotTimer != "running-timer" {
		t.Fatalf("server missing live timer: got %q", gotTimer)
	}

	// Verify the client pushed its timer BEFORE finishing all 3 GET pull batches
	// and did NOT echo the 1,200 pulled archive ops back to the server.
	mu.Lock()
	evCopy := append([]string(nil), events...)
	pushed := pushedOpsTotal
	mu.Unlock()
	firstPost := -1
	lastGet := -1
	for i, m := range evCopy {
		if m == http.MethodPost && firstPost == -1 {
			firstPost = i
		}
		if m == http.MethodGet {
			lastGet = i
		}
	}
	if firstPost == -1 || lastGet == -1 || firstPost >= lastGet {
		t.Fatalf("expected live timer POST to interleave before final GET pull; sequence=%v", evCopy)
	}
	if pushed > 50 {
		t.Fatalf("expected client not to echo pulled ops back to server; pushed=%d ops (sequence=%v)", pushed, evCopy)
	}

	// Verify both nodes converged to the exact same Merkle root.
	hServer, err := nodeServer.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hClient, err := nodeClient.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if hServer.TreeSize != hClient.TreeSize || hServer.Root != hClient.Root {
		t.Fatalf("tree head mismatch after interleaved sync: server=(%d,%s) client=(%d,%s)", hServer.TreeSize, hServer.Root, hClient.TreeSize, hClient.Root)
	}
}

func TestSyncPeerOnceFastForwardsOwnOpsToReceiveRemoteTimer(t *testing.T) {
	ctx := context.Background()
	key := GenerateKey()

	nodeServer, srvServer, _ := newTestNode(t, "node-server", key)
	nodeLaptop, _, stateLaptop := newTestNode(t, "node-laptop", key)
	nodePhone, _, _ := newTestNode(t, "node-phone", key)

	// Laptop pushes 1,100 archive ops to server, then simulates a lagging last_seq
	// (like after a restart mid-backfill) while still having 1,100 more ops to push.
	firstHalf := make([]LocalOp, 1100)
	for i := range firstHalf {
		firstHalf[i] = LocalOp{Kind: KindArchivePut, EntityID: fmt.Sprintf("a-%04d", i), Payload: map[string]int{"i": i}}
	}
	if _, err := nodeLaptop.RecordLocalBatch(ctx, firstHalf); err != nil {
		t.Fatal(err)
	}
	peerLaptop, err := nodeLaptop.AddPeer(ctx, srvServer.URL, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeLaptop.SyncPeerOnce(ctx, peerLaptop.ID, srvServer.URL); err != nil {
		t.Fatal(err)
	}

	// Phone pushes a live running timer to server at the tail of server's log.
	if _, err := nodePhone.RecordLocal(ctx, KindItemPut, "timer-phone-live", map[string]string{"body": "Improving OSL"}); err != nil {
		t.Fatal(err)
	}
	peerPhone, err := nodePhone.AddPeer(ctx, srvServer.URL, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := nodePhone.SyncPeerOnce(ctx, peerPhone.ID, srvServer.URL); err != nil {
		t.Fatal(err)
	}

	// Queue 1,100 more local archive ops on laptop and rewind laptop's last_seq behind
	// its own 1,100 already-pushed ops on the server.
	secondHalf := make([]LocalOp, 1100)
	for i := range secondHalf {
		secondHalf[i] = LocalOp{Kind: KindArchivePut, EntityID: fmt.Sprintf("b-%04d", i), Payload: map[string]int{"i": i}}
	}
	if _, err := nodeLaptop.RecordLocalBatch(ctx, secondHalf); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeLaptop.db.ExecContext(ctx, "UPDATE mesh_peers SET last_seq=1 WHERE id=?", peerLaptop.ID); err != nil {
		t.Fatal(err)
	}

	// Wrap server to verify laptop pulls phone's timer BEFORE sending any POST push batch.
	mux := http.NewServeMux()
	nodeServer.RegisterHTTP(mux, func(r *http.Request) bool { return true })
	var mu sync.Mutex
	var timerReceivedBeforeFirstPost bool
	var sawPost bool
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/mesh/ops" && r.Method == http.MethodPost {
			mu.Lock()
			if !sawPost {
				sawPost = true
				stateLaptop.mu.Lock()
				timerReceivedBeforeFirstPost = stateLaptop.items["timer-phone-live"].body == "Improving OSL"
				stateLaptop.mu.Unlock()
			}
			mu.Unlock()
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(wrapped.Close)

	if err := nodeLaptop.SyncPeerOnce(ctx, peerLaptop.ID, wrapped.URL); err != nil {
		t.Fatalf("SyncPeerOnce: %v", err)
	}

	mu.Lock()
	gotEarly := timerReceivedBeforeFirstPost
	mu.Unlock()
	if !gotEarly {
		t.Fatalf("expected laptop to fast-forward past its own ops and receive phone's live timer before pushing more backfill batches")
	}
}

func TestPriorityLiveTimerSyncsInstantlyAheadOfArchiveBackfill(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	key := GenerateKey()

	nodeServer, srvServer, stateServer := newTestNode(t, "node-server", key)
	nodeLaptop, _, _ := newTestNode(t, "node-laptop", key)
	nodeTablet, _, stateTablet := newTestNode(t, "node-tablet", key)

	// Verify SQLite uses partial index mesh_ops_live for live-lane queries.
	rows, err := nodeServer.db.QueryContext(ctx,
		"EXPLAIN QUERY PLAN SELECT seq, id FROM mesh_ops WHERE seq > 0 AND kind != 'archive.put' ORDER BY seq ASC LIMIT 500",
	)
	if err != nil {
		t.Fatal(err)
	}
	var planParts []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err == nil {
			planParts = append(planParts, detail)
		}
	}
	rows.Close()
	if plan := strings.Join(planParts, " | "); !strings.Contains(plan, "USING INDEX mesh_ops_live") {
		t.Fatalf("expected LiveOpsAfter to use partial index mesh_ops_live, got plan: %s", plan)
	}

	// Sync initial genesis identities across Laptop <-> Server <-> Tablet.
	peerLaptop, err := nodeLaptop.AddPeer(ctx, srvServer.URL, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeLaptop.SyncPeerOnce(ctx, peerLaptop.ID, srvServer.URL); err != nil {
		t.Fatal(err)
	}
	peerTablet, err := nodeTablet.AddPeer(ctx, srvServer.URL, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeTablet.SyncPeerOnce(ctx, peerTablet.ID, srvServer.URL); err != nil {
		t.Fatal(err)
	}

	// Laptop records 1,200 archive.put ops locally (NOT yet pushed to Server!),
	// then starts a running timer chained AFTER all 1,200 archive ops.
	archBatch := make([]LocalOp, 1200)
	for i := range archBatch {
		archBatch[i] = LocalOp{Kind: KindArchivePut, EntityID: fmt.Sprintf("arch-bulk-%04d", i), Payload: map[string]int{"i": i}}
	}
	if _, err := nodeLaptop.RecordLocalBatch(ctx, archBatch); err != nil {
		t.Fatal(err)
	}
	if _, err := nodeLaptop.RecordLocal(ctx, KindItemPut, "time_entries:live-priority-1", map[string]string{"body": "Priority Timer"}); err != nil {
		t.Fatal(err)
	}

	// Push ONLY the live lane from Laptop -> Server (simulating instant push while
	// archive backfill hasn't caught up yet).
	if err := nodeLaptop.pushLivePeerOnce(ctx, peerLaptop.ID, srvServer.URL); err != nil {
		t.Fatalf("pushLivePeerOnce: %v", err)
	}

	// Server must project the Ed25519-verified running timer IMMEDIATELY without
	// receiving any of the 1,200 archive.put ops, AND keep its public log 100% valid.
	stateServer.mu.Lock()
	serverBody := stateServer.items["time_entries:live-priority-1"].body
	stateServer.mu.Unlock()
	if serverBody != "Priority Timer" {
		t.Fatalf("expected server to project priority timer immediately, got %q", serverBody)
	}
	if rep, err := nodeServer.Verify(ctx); err != nil || !rep.OK {
		t.Fatalf("server public log verification failed while holding pending live op: err=%v rep=%+v", err, rep)
	}

	// Tablet pulls ONLY the live lane from Server and must receive the timer immediately
	// without pulling any archive.put ops.
	if err := nodeTablet.syncLivePeerOnce(ctx, peerTablet.ID, srvServer.URL); err != nil {
		t.Fatalf("tablet syncLivePeerOnce: %v", err)
	}
	stateTablet.mu.Lock()
	tabletBody := stateTablet.items["time_entries:live-priority-1"].body
	stateTablet.mu.Unlock()
	if tabletBody != "Priority Timer" {
		t.Fatalf("expected tablet to receive priority timer immediately via live lane, got %q", tabletBody)
	}
	if rep, err := nodeTablet.Verify(ctx); err != nil || !rep.OK {
		t.Fatalf("tablet public log verification failed while holding pending live op: err=%v rep=%+v", err, rep)
	}

	// Once Laptop finishes full archive backfill, Server clears pendingLiveOps and
	// converges cleanly into unbroken mesh_ops + identical Merkle root.
	if err := nodeLaptop.SyncPeerOnce(ctx, peerLaptop.ID, srvServer.URL); err != nil {
		t.Fatalf("full SyncPeerOnce: %v", err)
	}
	if len(nodeServer.pendingLiveOpsSnapshot("")) != 0 {
		t.Fatalf("expected server pendingLiveOps to clear once backfill landed, remaining=%d", len(nodeServer.pendingLiveOpsSnapshot("")))
	}
	if err := nodeTablet.SyncPeerOnce(ctx, peerTablet.ID, srvServer.URL); err != nil {
		t.Fatalf("tablet full SyncPeerOnce: %v", err)
	}
	if len(nodeTablet.pendingLiveOpsSnapshot("")) != 0 {
		t.Fatalf("expected tablet pendingLiveOps to clear once backfill landed, remaining=%d", len(nodeTablet.pendingLiveOpsSnapshot("")))
	}
	hL, _ := nodeLaptop.TreeHead(ctx)
	hT, _ := nodeTablet.TreeHead(ctx)
	if hL.TreeSize != hT.TreeSize || hL.Root != hT.Root {
		t.Fatalf("merkle root mismatch after backfill convergence: laptop=(%d,%s) tablet=(%d,%s)", hL.TreeSize, hL.Root, hT.TreeSize, hT.Root)
	}
}

func TestParseHLCAcceptsVariableFractionalPrecisionAndRejectsMalformed(t *testing.T) {
	valid := []string{
		"2026-12-30T13:21:35.000000000Z-000b-import",
		"2026-11-26T06:52:19.071Z-02d4-import",
		"2026-11-24T13:20:45.76Z-02d1-import",
		"2026-11-24T13:20:45Z-0000-node1",
	}
	for _, s := range valid {
		if ns, _, ok := parseHLC(s); !ok || ns <= 0 {
			t.Fatalf("expected parseHLC(%q) to succeed", s)
		}
	}
	invalid := []string{
		"",
		"not-a-timestamp",
		"2026-11-26T06:52:19.071Z-02d-import",
		"2026-11-26T06:52:19.071Z-zzzz-import",
		"2026-11-26T06:52:19.071Z-02d4-",
	}
	for _, s := range invalid {
		if _, _, ok := parseHLC(s); ok {
			t.Fatalf("expected parseHLC(%q) to fail", s)
		}
	}
}

func TestPersistedCheckpointsSurviveRestartAndStayExact(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	key := GenerateKey()

	st1, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	n1, err := New(Config{
		DB:         st1.DB,
		KeyDir:     dir + "/private",
		NodeID:     "node-persist",
		NodeName:   "Persist",
		ClusterKey: key,
	})
	if err != nil {
		st1.Close()
		t.Fatal(err)
	}
	if _, err := n1.RecordLocal(ctx, KindItemPut, "item-1", map[string]any{"title": "One"}); err != nil {
		t.Fatal(err)
	}
	if _, err := n1.RecordLocal(ctx, KindItemPut, "item-2", map[string]any{"title": "Two"}); err != nil {
		t.Fatal(err)
	}
	h1, err := n1.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seq1, cnt1, err := n1.OpCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cnt1 != 3 || h1.TreeSize != 3 {
		t.Fatalf("expected 3 ops & tree_size 3, got count=%d tree=%d", cnt1, h1.TreeSize)
	}
	wantHeadID := n1.headPublicOpID
	st1.Close()

	// Reopen on the same DB: headPublicOpID, OpCount, and TreeHead must hydrate from meta.
	st2, err := storage.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	n2, err := New(Config{
		DB:         st2.DB,
		KeyDir:     dir + "/private",
		NodeID:     "node-persist",
		NodeName:   "Persist",
		ClusterKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !n2.headPublicOpResolved || n2.headPublicOpID != wantHeadID {
		t.Fatalf("expected instant persisted headPublicOpID=%s, got resolved=%v id=%s", wantHeadID, n2.headPublicOpResolved, n2.headPublicOpID)
	}
	seq2, cnt2, err := n2.OpCount(ctx)
	if err != nil || seq2 != seq1 || cnt2 != cnt1 {
		t.Fatalf("expected persisted OpCount=(%d,%d), got (%d,%d) err=%v", seq1, cnt1, seq2, cnt2, err)
	}
	h2, err := n2.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if h2.Root != h1.Root || h2.TreeSize != h1.TreeSize {
		t.Fatalf("persisted TreeHead mismatch: got (%d,%s) want (%d,%s)", h2.TreeSize, h2.Root, h1.TreeSize, h1.Root)
	}
	// Disk-checkpoint hydration keeps treeLeaves nil until an out-of-order op requires rebuild.
	if n2.treeLeaves != nil {
		t.Fatalf("expected disk-hydrated TreeHead to avoid loading full leaf slice")
	}

	// Incremental append after restart must chain onto wantHeadID and match full Verify().
	op3, err := n2.RecordLocal(ctx, KindItemPut, "item-3", map[string]any{"title": "Three"})
	if err != nil {
		t.Fatal(err)
	}
	if op3.Prev != wantHeadID {
		t.Fatalf("expected op3.Prev=%s, got %s", wantHeadID, op3.Prev)
	}
	seq3, cnt3, err := n2.OpCount(ctx)
	if err != nil || seq3 <= seq2 || cnt3 != 4 {
		t.Fatalf("expected incremental OpCount=4, got (%d,%d) err=%v", seq3, cnt3, err)
	}
	h3, err := n2.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := n2.Verify(ctx)
	if err != nil || !rep.OK || h3.Root != rep.Root || h3.TreeSize != 4 {
		t.Fatalf("incremental TreeHead after restart diverged from Verify: head=(%d,%s) rep=%+v err=%v", h3.TreeSize, h3.Root, rep, err)
	}

	// Out-of-order historical leaf arriving after peaks-only disk hydration must rebuild cleanly.
	if _, err := n2.RecordLocalWithHLC(ctx, "2020-01-01T00:00:00.000000000Z-0001-node-persist", KindItemPut, "item-old", map[string]any{"title": "Old"}); err != nil {
		t.Fatal(err)
	}
	h4, err := n2.TreeHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rep4, err := n2.Verify(ctx)
	if err != nil || !rep4.OK || h4.Root != rep4.Root || h4.TreeSize != 5 {
		t.Fatalf("out-of-order TreeHead rebuild diverged from Verify: head=(%d,%s) rep=%+v err=%v", h4.TreeSize, h4.Root, rep4, err)
	}

	// ObserveDB clears checkpoints so external imports recompute accurately.
	n2.ObserveDB(ctx)
	if n2.headPublicOpResolved {
		t.Fatalf("expected ObserveDB to clear headPublicOpResolved")
	}
	if _, err := n2.RecordLocal(ctx, KindItemPut, "item-4", map[string]any{"title": "Four"}); err != nil {
		t.Fatal(err)
	}
	if rep5, err := n2.Verify(ctx); err != nil || !rep5.OK || rep5.Entries != 6 {
		t.Fatalf("log verification failed after ObserveDB + write: rep=%+v err=%v", rep5, err)
	}
}
