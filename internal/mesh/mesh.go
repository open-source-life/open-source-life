// Package mesh implements real-time, peer-to-peer signed op-log synchronization
// and a publicly verifiable append-only Merkle transparency log across identical
// Open Source Life nodes over HTTP + SSE (inspired by n1.community/protocol).
package mesh

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var publicKindsSQL = func() string {
	quoted := make([]string, len(publicKinds))
	for i, k := range publicKinds {
		quoted[i] = "'" + k + "'"
	}
	return "(" + strings.Join(quoted, ",") + ")"
}()

type Peer struct {
	ID               string `json:"id"`
	URL              string `json:"url"`
	Name             string `json:"name,omitempty"`
	RemoteNodeID     string `json:"remote_node_id,omitempty"`
	RemoteAuthorID   string `json:"remote_author_id,omitempty"`
	VerifiedTreeSize int64  `json:"verified_tree_size,omitempty"`
	VerifiedRoot     string `json:"verified_root,omitempty"`
	Public           *bool  `json:"public,omitempty"`
	LastSeq          int64  `json:"last_seq"`
	PushedSeq        int64  `json:"pushed_seq"`
	LastSeen         string `json:"last_seen,omitempty"`
	Status           string `json:"status"`
	LastError        string `json:"last_error,omitempty"`
}

type LocalOp struct {
	HLC      string
	Kind     string
	EntityID string
	Payload  any
}

type Info struct {
	NodeID    string    `json:"node_id"`
	NodeName  string    `json:"node_name,omitempty"`
	Public    bool      `json:"public"`
	AuthorID  string    `json:"author_id,omitempty"`
	PublicKey string    `json:"public_key,omitempty"`
	HeadSeq   int64     `json:"head_seq"`
	OpCount   int64     `json:"op_count"`
	Head      *TreeHead `json:"head,omitempty"`
	PeerURLs  []string  `json:"peer_urls,omitempty"`
	LiveSync  bool      `json:"live_sync,omitempty"`
}

type Status struct {
	NodeID             string    `json:"node_id"`
	NodeName           string    `json:"node_name,omitempty"`
	Public             bool      `json:"public"`
	AuthorID           string    `json:"author_id"`
	PublicKey          string    `json:"public_key"`
	ClusterFingerprint string    `json:"cluster_fingerprint"`
	ClusterKey         string    `json:"cluster_key,omitempty"`
	SelfURL            string    `json:"self_url,omitempty"`
	HeadSeq            int64     `json:"head_seq"`
	OpCount            int64     `json:"op_count"`
	TreeHead           *TreeHead `json:"tree_head,omitempty"`
	SyncExclude        []string  `json:"sync_exclude,omitempty"`
	Peers              []Peer    `json:"peers"`
}

type Config struct {
	DB            *sql.DB
	KeyDir        string
	NodeID        string
	NodeName      string
	ClusterKey    string
	SelfURL       string
	HTTP          *http.Client
	ApplyOp       func(ctx context.Context, op Op) error
	ApplyOpsBatch func(ctx context.Context, ops []Op) error
	HasBlob       func(sha256 string) bool
	SaveBlob      func(ctx context.Context, sha256 string, body io.Reader) error
	OpenBlob      func(ctx context.Context, sha256 string) (io.ReadCloser, error)
	IsPublic            func() bool
	SetPublic           func(ctx context.Context, public bool) error
	OnSyncPolicyChanged func(ctx context.Context, reenabled []string)
}

type Node struct {
	db            *sql.DB
	keyPath       string
	identityKey   string
	nodeID        string
	nodeName      string
	selfURL       string
	http          *http.Client
	clock         *Clock
	applyOp       func(ctx context.Context, op Op) error
	applyOpsBatch func(ctx context.Context, ops []Op) error
	hasBlob       func(sha256 string) bool
	saveBlob      func(ctx context.Context, sha256 string, body io.Reader) error
	openBlob      func(ctx context.Context, sha256 string) (io.ReadCloser, error)
	isPublic            func() bool
	setPublic           func(ctx context.Context, public bool) error
	onSyncPolicyChanged func(ctx context.Context, reenabled []string)

	receiveMu            sync.Mutex
	writeMu              sync.Mutex
	authorID             string
	pubKey               ed25519.PublicKey
	privKey              ed25519.PrivateKey
	headPublicOpID       string
	headPublicOpResolved bool

	mu               sync.RWMutex
	clusterKey       string
	syncExclude      map[string]bool
	peerPublic        map[string]bool
	peerLiveSync      map[string]bool
	peerLiveLastSeq   map[string]int64
	peerLivePushSeq   map[string]int64
	pendingLiveOps    map[string]Op
	subscribers       map[chan struct{}]struct{}
	peerCancel        map[string]context.CancelFunc
	peerSyncMu        map[string]*sync.Mutex
	peerLivePushMu    map[string]*sync.Mutex
	runCtx            context.Context
	pushWake          chan struct{}
	livePushWake      chan struct{}
	treeMu            sync.Mutex
	treeLeaves        []treeLeaf
	treePeaks         []merklePeak
	treeCacheValid    bool
	treeCacheHeadSeq  int64
	treeCacheRoot     string
	treeCacheSize     int64
	treeCacheLastHLC  string
	treeCacheLastID   string
	opCountMu         sync.Mutex
	opCountValid      bool
	opCountSeq        int64
	opCountVal        int64
	ssePingInterval   time.Duration
	streamIdleTimeout time.Duration
	pushRetryInitial  time.Duration
	pushRetryMax      time.Duration
	streamReconnect   time.Duration
}

func loadOrCreateIdentityKey(path string) (ed25519.PublicKey, ed25519.PrivateKey, error) {
	const prefix = "ed25519-seed:"
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			s := strings.TrimSpace(string(raw))
			if strings.HasPrefix(s, prefix) {
				seed, err := hex.DecodeString(strings.TrimPrefix(s, prefix))
				if err == nil && len(seed) == ed25519.SeedSize {
					priv := ed25519.NewKeyFromSeed(seed)
					return priv.Public().(ed25519.PublicKey), priv, nil
				}
			}
		}
	}
	pub, priv, err := GenerateIdentityKey()
	if err != nil {
		return nil, nil, err
	}
	if path != "" {
		if err := os.WriteFile(path, []byte(prefix+hex.EncodeToString(priv.Seed())+"\n"), 0600); err != nil {
			return nil, nil, err
		}
	}
	return pub, priv, nil
}

func New(cfg Config) (*Node, error) {
	if cfg.DB == nil || cfg.NodeID == "" {
		return nil, errors.New("mesh requires DB and NodeID")
	}
	keyPath := ""
	identityKeyPath := ""
	if cfg.KeyDir != "" {
		if err := os.MkdirAll(cfg.KeyDir, 0700); err != nil {
			return nil, err
		}
		keyPath = filepath.Join(cfg.KeyDir, "cluster-key")
		identityKeyPath = filepath.Join(cfg.KeyDir, "identity.key")
	}
	key := strings.TrimSpace(cfg.ClusterKey)
	if key == "" && keyPath != "" {
		if b, err := os.ReadFile(keyPath); err == nil {
			key = strings.TrimSpace(string(b))
		}
	}
	if key == "" {
		key = GenerateKey()
	}
	if keyPath != "" {
		if err := os.WriteFile(keyPath, []byte(key+"\n"), 0600); err != nil {
			return nil, err
		}
	}
	pub, priv, err := loadOrCreateIdentityKey(identityKeyPath)
	if err != nil {
		return nil, err
	}
	client := cfg.HTTP
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
		transport.TLSHandshakeTimeout = 10 * time.Second
		transport.ResponseHeaderTimeout = 45 * time.Second
		client = &http.Client{Timeout: 60 * time.Second, Transport: transport}
	}
	nodeName := strings.TrimSpace(cfg.NodeName)
	if nodeName == "" {
		var savedName string
		_ = cfg.DB.QueryRow("SELECT value FROM meta WHERE key='node_name'").Scan(&savedName)
		nodeName = strings.TrimSpace(savedName)
	}
	if nodeName == "" {
		if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
			nodeName = strings.TrimSpace(h)
		} else {
			nodeName = cfg.NodeID
		}
	}
	n := &Node{
		db:            cfg.DB,
		keyPath:       keyPath,
		identityKey:   identityKeyPath,
		nodeID:        cfg.NodeID,
		nodeName:      nodeName,
		selfURL:       normalizePeerURL(cfg.SelfURL),
		http:          client,
		clock:         NewClock(cfg.NodeID),
		applyOp:       cfg.ApplyOp,
		applyOpsBatch: cfg.ApplyOpsBatch,
		hasBlob:       cfg.HasBlob,
		saveBlob:      cfg.SaveBlob,
		openBlob:      cfg.OpenBlob,
		isPublic:            cfg.IsPublic,
		setPublic:           cfg.SetPublic,
		onSyncPolicyChanged: cfg.OnSyncPolicyChanged,
		pubKey:              pub,
		privKey:             priv,
		clusterKey:          key,
		syncExclude:         map[string]bool{},
		peerPublic:          map[string]bool{},
		peerLiveSync:        map[string]bool{},
		peerLiveLastSeq:     map[string]int64{},
		peerLivePushSeq:     map[string]int64{},
		pendingLiveOps:      map[string]Op{},
		subscribers:         map[chan struct{}]struct{}{},
		peerCancel:          map[string]context.CancelFunc{},
		peerSyncMu:          map[string]*sync.Mutex{},
		peerLivePushMu:      map[string]*sync.Mutex{},
		pushWake:            make(chan struct{}, 1),
		livePushWake:        make(chan struct{}, 1),
		ssePingInterval:   15 * time.Second,
		streamIdleTimeout: 45 * time.Second,
		pushRetryInitial:  1 * time.Second,
		pushRetryMax:      15 * time.Second,
		streamReconnect:   250 * time.Millisecond,
	}
	// Ensure partial index for priority live-op queries exists on pre-existing DBs.
	_, _ = cfg.DB.Exec("CREATE INDEX IF NOT EXISTS mesh_ops_live ON mesh_ops(seq) WHERE kind != 'archive.put'")
	// Advance local HLC past any persisted op so restarts stay strictly monotonic.
	var maxHLC string
	_ = cfg.DB.QueryRow("SELECT coalesce(max(hlc), '') FROM mesh_ops").Scan(&maxHLC)
	if maxHLC != "" {
		n.clock.Observe(maxHLC)
	}
	n.loadSyncExclude()
	if err := n.ensureGenesisIdentity(context.Background()); err != nil {
		return nil, err
	}
	return n, nil
}
