package mesh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const (
	KindIdentity        = "identity"
	KindItemPut         = "item.put"
	KindArchivePut      = "archive.put"
	KindCollectorFile   = "collector.file"
	KindCollectorSecret = "collector.secret"
	KindWikiFile        = "wiki.file"
	KindDefinitionPut   = "definition.put"
	KindPrefPut         = "preferences.put"
	KindAlertPut        = "alert.put"
)

var publicKinds = []string{KindIdentity, KindItemPut, KindArchivePut, KindDefinitionPut}

const (
	hashPrefixSHA256 = "sha256:"
	sigPrefixEd25519 = "ed25519:"
	pubPrefixEd25519 = "ed25519:"
)

// IsPublicKind reports whether ops of kind belong to the publicly verifiable
// append-only transparency log and per-author hash chain. Operational cluster
// ops (preferences, collector scripts, encrypted secrets) stay Ed25519-signed
// and synced across peers, but are never exposed in the public log.
func IsPublicKind(kind string) bool {
	for _, k := range publicKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// Op is one immutable, canonical-JSON content-addressed, Ed25519-signed,
// hash-chained log entry.
type Op struct {
	Seq      int64           `json:"seq,omitempty"`
	ID       string          `json:"id"`
	Author   string          `json:"author"`
	Prev     string          `json:"prev,omitempty"`
	HLC      string          `json:"hlc"`
	NodeID   string          `json:"node_id"`
	Kind     string          `json:"kind"`
	EntityID string          `json:"entity_id"`
	Payload  json.RawMessage `json:"payload"`
	Sig      string          `json:"sig"`
}

// IdentityPayload is the body of a genesis or key-rebind identity entry.
type IdentityPayload struct {
	PublicKey string `json:"public_key"`
	NodeID    string `json:"node_id"`
	NodeName  string `json:"node_name,omitempty"`
}

func GenerateKey() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "osl_mesh_" + base64.RawURLEncoding.EncodeToString(b)
}

func ClusterFingerprint(clusterKey string) string {
	if clusterKey == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(clusterKey))
	return hex.EncodeToString(sum[:6])
}

func GenerateIdentityKey() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

func FormatPublicKey(pub ed25519.PublicKey) string {
	return pubPrefixEd25519 + hex.EncodeToString(pub)
}

func ParsePublicKey(tagged string) (ed25519.PublicKey, error) {
	if !strings.HasPrefix(tagged, pubPrefixEd25519) {
		return nil, fmt.Errorf("unsupported public key algorithm")
	}
	raw, err := hex.DecodeString(strings.TrimPrefix(tagged, pubPrefixEd25519))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("invalid ed25519 public key")
	}
	return ed25519.PublicKey(raw), nil
}

func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hashPrefixSHA256 + hex.EncodeToString(sum[:])
}

func SignBytes(priv ed25519.PrivateKey, data []byte) string {
	return sigPrefixEd25519 + hex.EncodeToString(ed25519.Sign(priv, data))
}

func VerifyBytes(pub ed25519.PublicKey, data []byte, taggedSig string) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid ed25519 public key")
	}
	if !strings.HasPrefix(taggedSig, sigPrefixEd25519) {
		return errors.New("unsupported signature algorithm")
	}
	sig, err := hex.DecodeString(strings.TrimPrefix(taggedSig, sigPrefixEd25519))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("malformed signature")
	}
	if !ed25519.Verify(pub, data, sig) {
		return errors.New("invalid signature")
	}
	return nil
}

// CanonicalJSON serializes arbitrary JSON into deterministic compact UTF-8
// with lexicographically sorted object keys and no HTML escaping (JCS-style).
func CanonicalJSON(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeCanonicalValue(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeCanonicalValue(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		buf.WriteString(string(x))
	case string:
		writeCanonicalString(buf, x)
	case []any:
		buf.WriteByte('[')
		for i, elem := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonicalValue(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeCanonicalString(buf, k)
			buf.WriteByte(':')
			if err := writeCanonicalValue(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	}
	return nil
}

func writeCanonicalString(buf *bytes.Buffer, s string) {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b := tmp.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	buf.Write(b)
}

type canonicalEnvelope struct {
	Author   string          `json:"author,omitempty"`
	EntityID string          `json:"entity_id"`
	HLC      string          `json:"hlc"`
	Kind     string          `json:"kind"`
	NodeID   string          `json:"node_id"`
	Payload  json.RawMessage `json:"payload"`
	Prev     string          `json:"prev,omitempty"`
}

func (op Op) IsGenesisIdentity() bool {
	return op.Kind == KindIdentity && op.Prev == ""
}

// CanonicalEntryBytes returns the canonical unsigned JSON representation of op
// used for both content addressing (id) and Ed25519 signing (sig).
func CanonicalEntryBytes(op Op) ([]byte, error) {
	if len(op.Payload) == 0 {
		return nil, errors.New("empty operation payload")
	}
	canonPayload, err := CanonicalJSON(op.Payload)
	if err != nil {
		return nil, fmt.Errorf("canonicalize payload: %w", err)
	}
	author := op.Author
	// A genesis identity entry's ID *is* its author ID; omit author in its preimage.
	if op.IsGenesisIdentity() {
		author = ""
	}
	env := canonicalEnvelope{
		Author:   author,
		EntityID: op.EntityID,
		HLC:      op.HLC,
		Kind:     op.Kind,
		NodeID:   op.NodeID,
		Payload:  json.RawMessage(canonPayload),
		Prev:     op.Prev,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(env); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

// Finalize canonicalizes op.Payload, computes its algorithm-tagged content ID,
// and signs it with priv (producing an ed25519:<hex> signature).
func Finalize(op Op, priv ed25519.PrivateKey) (Op, error) {
	canonPayload, err := CanonicalJSON(op.Payload)
	if err != nil {
		return Op{}, err
	}
	op.Payload = json.RawMessage(canonPayload)
	raw, err := CanonicalEntryBytes(op)
	if err != nil {
		return Op{}, err
	}
	op.ID = HashBytes(raw)
	if op.IsGenesisIdentity() {
		op.Author = op.ID
	}
	op.Sig = SignBytes(priv, raw)
	return op, nil
}

// VerifyOp verifies an entry's structure, HLC, content-addressed ID, and
// Ed25519 signature against pub (for genesis identity entries, pub may be nil
// and is extracted from the entry payload).
func VerifyOp(op Op, pub ed25519.PublicKey) error {
	if op.ID == "" || op.Author == "" || op.HLC == "" || op.NodeID == "" || op.Kind == "" || op.EntityID == "" || len(op.Payload) == 0 || op.Sig == "" {
		return errors.New("incomplete mesh operation")
	}
	if _, _, ok := parseHLC(op.HLC); !ok {
		return errors.New("invalid HLC timestamp")
	}
	raw, err := CanonicalEntryBytes(op)
	if err != nil {
		return err
	}
	wantID := HashBytes(raw)
	if op.ID != wantID {
		return errors.New("operation id mismatch")
	}
	if op.IsGenesisIdentity() {
		if op.Author != op.ID {
			return errors.New("genesis identity author must equal entry id")
		}
		var idp IdentityPayload
		if err := json.Unmarshal(op.Payload, &idp); err != nil {
			return errors.New("invalid identity payload")
		}
		parsedPub, err := ParsePublicKey(idp.PublicKey)
		if err != nil {
			return err
		}
		if len(pub) > 0 && !bytes.Equal(pub, parsedPub) {
			return errors.New("genesis public key mismatch")
		}
		pub = parsedPub
	}
	if err := VerifyBytes(pub, raw, op.Sig); err != nil {
		return fmt.Errorf("invalid operation signature: %w", err)
	}
	return nil
}
