package mesh

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ProofStep is one sibling hash along an RFC 6962 Merkle inclusion proof path.
type ProofStep struct {
	Side string `json:"side"` // "left" or "right"
	Hash string `json:"hash"` // "sha256:<hex>"
}

// WitnessSig is a peer witness cosignature over a Merkle tree head.
type WitnessSig struct {
	Author    string `json:"author"`
	PublicKey string `json:"public_key"`
	Timestamp string `json:"timestamp"`
	Sig       string `json:"sig"`
}

// TreeHead is a signed commitment to the append-only Merkle tree of public log entries.
type TreeHead struct {
	TreeSize  int64        `json:"tree_size"`
	Root      string       `json:"root"`
	Timestamp string       `json:"timestamp"`
	Author    string       `json:"author"`
	PublicKey string       `json:"public_key,omitempty"`
	Sig       string       `json:"sig"`
	Witnesses []WitnessSig `json:"witnesses,omitempty"`
}

func hashLeaf(entryID string) [32]byte {
	var buf [128]byte
	if len(entryID) < len(buf) {
		buf[0] = 0x00
		n := 1 + copy(buf[1:], entryID)
		return sha256.Sum256(buf[:n])
	}
	b := make([]byte, 1+len(entryID))
	b[0] = 0x00
	copy(b[1:], entryID)
	return sha256.Sum256(b)
}

func hashNode(left, right [32]byte) [32]byte {
	var buf [65]byte
	buf[0] = 0x01
	copy(buf[1:33], left[:])
	copy(buf[33:65], right[:])
	return sha256.Sum256(buf[:])
}

type merklePeak struct {
	size int
	hash [32]byte
}

func pushMerklePeak(peaks []merklePeak, leaf [32]byte) []merklePeak {
	cur := merklePeak{size: 1, hash: leaf}
	for len(peaks) > 0 && peaks[len(peaks)-1].size == cur.size {
		left := peaks[len(peaks)-1]
		peaks = peaks[:len(peaks)-1]
		cur = merklePeak{size: cur.size << 1, hash: hashNode(left.hash, cur.hash)}
	}
	return append(peaks, cur)
}

func rootFromMerklePeaks(peaks []merklePeak) [32]byte {
	if len(peaks) == 0 {
		return sha256.Sum256(nil)
	}
	acc := peaks[len(peaks)-1].hash
	for i := len(peaks) - 2; i >= 0; i-- {
		acc = hashNode(peaks[i].hash, acc)
	}
	return acc
}

func formatDigest(d [32]byte) string {
	return hashPrefixSHA256 + hex.EncodeToString(d[:])
}

func parseDigest(tagged string) ([32]byte, error) {
	var out [32]byte
	if !strings.HasPrefix(tagged, hashPrefixSHA256) {
		return out, errors.New("unsupported hash algorithm")
	}
	raw, err := hex.DecodeString(strings.TrimPrefix(tagged, hashPrefixSHA256))
	if err != nil || len(raw) != 32 {
		return out, errors.New("invalid sha256 digest")
	}
	copy(out[:], raw)
	return out, nil
}

func largestPowerOfTwoLessThan(n int) int {
	k := 1
	for k<<1 < n {
		k <<= 1
	}
	return k
}

func merkleRootDigests(leaves [][32]byte) [32]byte {
	switch len(leaves) {
	case 0:
		return sha256.Sum256(nil)
	case 1:
		return leaves[0]
	default:
		k := largestPowerOfTwoLessThan(len(leaves))
		return hashNode(merkleRootDigests(leaves[:k]), merkleRootDigests(leaves[k:]))
	}
}

func merkleAuditPath(leaves [][32]byte, index int) []ProofStep {
	n := len(leaves)
	if n <= 1 {
		return nil
	}
	k := largestPowerOfTwoLessThan(n)
	if index < k {
		path := merkleAuditPath(leaves[:k], index)
		sib := merkleRootDigests(leaves[k:])
		return append(path, ProofStep{Side: "right", Hash: formatDigest(sib)})
	}
	path := merkleAuditPath(leaves[k:], index-k)
	sib := merkleRootDigests(leaves[:k])
	return append(path, ProofStep{Side: "left", Hash: formatDigest(sib)})
}

// MerkleRoot computes the RFC 6962 binary Merkle tree root over ordered entry IDs.
func MerkleRoot(entryIDs []string) string {
	leaves := make([][32]byte, len(entryIDs))
	for i, id := range entryIDs {
		leaves[i] = hashLeaf(id)
	}
	return formatDigest(merkleRootDigests(leaves))
}

// MerkleProof computes an O(log N) RFC 6962 inclusion proof for entryIDs[index].
func MerkleProof(entryIDs []string, index int) ([]ProofStep, string, error) {
	if index < 0 || index >= len(entryIDs) {
		return nil, "", errors.New("leaf index out of range")
	}
	leaves := make([][32]byte, len(entryIDs))
	for i, id := range entryIDs {
		leaves[i] = hashLeaf(id)
	}
	root := formatDigest(merkleRootDigests(leaves))
	proof := merkleAuditPath(leaves, index)
	if proof == nil {
		proof = []ProofStep{}
	}
	return proof, root, nil
}

// VerifyMerkleProof verifies that entryID is included in the tree committed to by root.
func VerifyMerkleProof(entryID string, proof []ProofStep, root string) bool {
	cur := hashLeaf(entryID)
	for _, step := range proof {
		sib, err := parseDigest(step.Hash)
		if err != nil {
			return false
		}
		switch step.Side {
		case "left":
			cur = hashNode(sib, cur)
		case "right":
			cur = hashNode(cur, sib)
		default:
			return false
		}
	}
	return formatDigest(cur) == root
}

func treeHeadSignBytes(treeSize int64, root, timestamp, author string) []byte {
	// Fields in strict lexicographical JSON order for deterministic signing.
	payload := struct {
		Author    string `json:"author"`
		Root      string `json:"root"`
		Timestamp string `json:"timestamp"`
		TreeSize  int64  `json:"tree_size"`
	}{
		Author:    author,
		Root:      root,
		Timestamp: timestamp,
		TreeSize:  treeSize,
	}
	raw, _ := json.Marshal(payload)
	return raw
}

func SignTreeHead(priv ed25519.PrivateKey, head TreeHead) TreeHead {
	head.Sig = SignBytes(priv, treeHeadSignBytes(head.TreeSize, head.Root, head.Timestamp, head.Author))
	return head
}

func VerifyTreeHead(head TreeHead, pub ed25519.PublicKey) error {
	if head.Root == "" || head.Timestamp == "" || head.Author == "" || head.Sig == "" {
		return errors.New("incomplete tree head")
	}
	if len(pub) == 0 && head.PublicKey != "" {
		parsed, err := ParsePublicKey(head.PublicKey)
		if err != nil {
			return err
		}
		pub = parsed
	}
	if err := VerifyBytes(pub, treeHeadSignBytes(head.TreeSize, head.Root, head.Timestamp, head.Author), head.Sig); err != nil {
		return fmt.Errorf("invalid tree head signature: %w", err)
	}
	return nil
}

func SignWitness(priv ed25519.PrivateKey, pub ed25519.PublicKey, author string, treeSize int64, root, timestamp string) WitnessSig {
	return WitnessSig{
		Author:    author,
		PublicKey: FormatPublicKey(pub),
		Timestamp: timestamp,
		Sig:       SignBytes(priv, treeHeadSignBytes(treeSize, root, timestamp, author)),
	}
}

func VerifyWitness(treeSize int64, root string, w WitnessSig) error {
	if w.Author == "" || w.PublicKey == "" || w.Timestamp == "" || w.Sig == "" {
		return errors.New("incomplete witness signature")
	}
	pub, err := ParsePublicKey(w.PublicKey)
	if err != nil {
		return err
	}
	return VerifyBytes(pub, treeHeadSignBytes(treeSize, root, w.Timestamp, w.Author), w.Sig)
}
