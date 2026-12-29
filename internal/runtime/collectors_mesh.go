package runtime

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/processing"
)

const maxCollectorSyncFileBytes = 2 << 20 // 2 MiB per collector script/manifest file

var secretKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

type CollectorFilePayload struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256,omitempty"`
	Content string `json:"content,omitempty"`
	Mode    uint32 `json:"mode,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

type CollectorSecretPayload struct {
	CollectorID string `json:"collector_id"`
	Ciphertext  string `json:"ciphertext,omitempty"`
}

// CollectorBridge synchronizes user collector scripts/manifests and AES-256-GCM
// encrypted per-collector secrets across all mesh nodes in real time.
type CollectorBridge struct {
	mu     sync.Mutex
	app    *app.App
	dir    string
	reload func(ctx context.Context) error
}

func newCollectorBridge(a *app.App, dir string, reload func(ctx context.Context) error) *CollectorBridge {
	return &CollectorBridge{app: a, dir: dir, reload: reload}
}

func isIgnoredCollectorSegment(seg string) bool {
	return seg == "" ||
		strings.HasPrefix(seg, ".") ||
		seg == "__pycache__" ||
		seg == "node_modules" ||
		seg == "venv" ||
		strings.HasSuffix(seg, ".pyc") ||
		strings.HasSuffix(seg, ".pyo") ||
		strings.HasSuffix(seg, ".tmp")
}

func safeCollectorRelPath(rel string) (string, error) {
	rel = strings.TrimSpace(filepath.ToSlash(rel))
	if rel == "" || strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) {
		return "", errors.New("collector file path must be relative")
	}
	cleaned := filepath.ToSlash(filepath.Clean(rel))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", errors.New("collector file path escapes directory")
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if isIgnoredCollectorSegment(seg) {
			return "", fmt.Errorf("disallowed collector file segment %q", seg)
		}
	}
	return cleaned, nil
}

type trackedCollectorFile struct {
	sha     string
	hlc     string
	deleted bool
}

// PublishFiles scans the collectors directory and emits signed collector.file
// ops for any added, modified, or removed scripts/manifests.
func (b *CollectorBridge) PublishFiles(ctx context.Context) (int, error) {
	if b == nil || b.app == nil || b.app.Mesh == nil || b.dir == "" {
		return 0, nil
	}
	if !b.app.Mesh.AllowsScope(mesh.ScopeCollectors) {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	tracked := map[string]trackedCollectorFile{}
	rows, err := b.app.Store.DB.QueryContext(ctx, "SELECT path, sha256, hlc, deleted FROM collector_files")
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var p, sha, hlc string
		var del int
		if err := rows.Scan(&p, &sha, &hlc, &del); err != nil {
			rows.Close()
			return 0, err
		}
		tracked[p] = trackedCollectorFile{sha: sha, hlc: hlc, deleted: del != 0}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	present := map[string]bool{}
	var ops []mesh.LocalOp
	type trackUpdate struct {
		path    string
		sha     string
		hlc     string
		deleted int
	}
	var updates []trackUpdate

	if info, err := os.Stat(b.dir); err == nil && info.IsDir() {
		walkErr := filepath.WalkDir(b.dir, func(full string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if full == b.dir {
				return nil
			}
			name := d.Name()
			if isIgnoredCollectorSegment(name) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(b.dir, full)
			if err != nil {
				return nil
			}
			rel, err = safeCollectorRelPath(rel)
			if err != nil {
				return nil
			}
			fi, err := d.Info()
			if err != nil || fi.Size() > maxCollectorSyncFileBytes {
				return nil
			}
			raw, err := os.ReadFile(full)
			if err != nil {
				return nil
			}
			sum := sha256.Sum256(raw)
			shaHex := hex.EncodeToString(sum[:])
			present[rel] = true
			if cur, ok := tracked[rel]; ok && !cur.deleted && cur.sha == shaHex {
				return nil
			}
			mode := uint32(0600)
			if fi.Mode()&0111 != 0 {
				mode = 0755
			}
			hlc := b.app.Mesh.NextHLC()
			ops = append(ops, mesh.LocalOp{
				HLC:      hlc,
				Kind:     mesh.KindCollectorFile,
				EntityID: rel,
				Payload: CollectorFilePayload{
					Path:    rel,
					SHA256:  shaHex,
					Content: base64.StdEncoding.EncodeToString(raw),
					Mode:    mode,
				},
			})
			updates = append(updates, trackUpdate{path: rel, sha: shaHex, hlc: hlc, deleted: 0})
			return nil
		})
		if walkErr != nil {
			return 0, walkErr
		}
	}

	// Emit deletes for previously synced files that were removed from disk.
	var deletedPaths []string
	for p, cur := range tracked {
		if !cur.deleted && !present[p] {
			deletedPaths = append(deletedPaths, p)
		}
	}
	sort.Strings(deletedPaths)
	for _, p := range deletedPaths {
		hlc := b.app.Mesh.NextHLC()
		ops = append(ops, mesh.LocalOp{
			HLC:      hlc,
			Kind:     mesh.KindCollectorFile,
			EntityID: p,
			Payload: CollectorFilePayload{
				Path:    p,
				Deleted: true,
			},
		})
		updates = append(updates, trackUpdate{path: p, sha: "", hlc: hlc, deleted: 1})
	}

	if len(ops) == 0 {
		return 0, nil
	}
	n, err := b.app.Mesh.RecordLocalBatch(ctx, ops)
	if err != nil {
		return 0, err
	}
	tx, err := b.app.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return n, err
	}
	defer tx.Rollback()
	for _, u := range updates {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO collector_files(path,sha256,hlc,deleted) VALUES(?,?,?,?) ON CONFLICT(path) DO UPDATE SET sha256=excluded.sha256,hlc=excluded.hlc,deleted=excluded.deleted",
			u.path, u.sha, u.hlc, u.deleted,
		); err != nil {
			return n, err
		}
	}
	if err := tx.Commit(); err != nil {
		return n, err
	}
	return n, nil
}

// ApplyFileOp applies an incoming signed collector.file op using deterministic
// HLC ordering and reloads local collectors whenever disk contents change.
func (b *CollectorBridge) ApplyFileOp(ctx context.Context, op mesh.Op) error {
	if b == nil || b.dir == "" {
		return nil
	}
	var p CollectorFilePayload
	if err := json.Unmarshal(op.Payload, &p); err != nil {
		return err
	}
	rel, err := safeCollectorRelPath(p.Path)
	if err != nil {
		return err
	}

	b.mu.Lock()
	var curSHA, curHLC string
	var curDel int
	err = b.app.Store.DB.QueryRowContext(ctx, "SELECT sha256, hlc, deleted FROM collector_files WHERE path=?", rel).Scan(&curSHA, &curHLC, &curDel)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		b.mu.Unlock()
		return err
	}
	if curHLC != "" && curHLC >= op.HLC {
		b.mu.Unlock()
		return nil
	}

	target := filepath.Join(b.dir, filepath.FromSlash(rel))
	diskChanged := false
	if p.Deleted {
		if err := os.Remove(target); err == nil {
			diskChanged = true
		} else if !os.IsNotExist(err) {
			b.mu.Unlock()
			return err
		}
		pruneEmptyCollectorDirs(b.dir, filepath.Dir(target))
		_, err = b.app.Store.DB.ExecContext(ctx,
			"INSERT INTO collector_files(path,sha256,hlc,deleted) VALUES(?, '', ?, 1) ON CONFLICT(path) DO UPDATE SET sha256='',hlc=excluded.hlc,deleted=1",
			rel, op.HLC,
		)
	} else {
		raw, decErr := base64.StdEncoding.DecodeString(p.Content)
		if decErr != nil {
			b.mu.Unlock()
			return decErr
		}
		if len(raw) > maxCollectorSyncFileBytes {
			b.mu.Unlock()
			return errors.New("collector file exceeds size limit")
		}
		sum := sha256.Sum256(raw)
		shaHex := hex.EncodeToString(sum[:])
		if p.SHA256 != "" && shaHex != p.SHA256 {
			b.mu.Unlock()
			return errors.New("collector file checksum mismatch")
		}
		perm := os.FileMode(0600)
		if p.Mode&0111 != 0 {
			perm = 0755
		}
		if curDel != 0 || curSHA != shaHex {
			if mkErr := os.MkdirAll(filepath.Dir(target), 0700); mkErr != nil {
				b.mu.Unlock()
				return mkErr
			}
			tmp := target + ".tmp"
			if wErr := os.WriteFile(tmp, raw, perm); wErr != nil {
				b.mu.Unlock()
				return wErr
			}
			if rErr := os.Rename(tmp, target); rErr != nil {
				_ = os.Remove(tmp)
				b.mu.Unlock()
				return rErr
			}
			diskChanged = true
		}
		_, err = b.app.Store.DB.ExecContext(ctx,
			"INSERT INTO collector_files(path,sha256,hlc,deleted) VALUES(?,?,?,0) ON CONFLICT(path) DO UPDATE SET sha256=excluded.sha256,hlc=excluded.hlc,deleted=0",
			rel, shaHex, op.HLC,
		)
	}
	b.mu.Unlock()
	if err != nil {
		return err
	}
	if diskChanged && b.reload != nil {
		_ = b.reload(ctx)
	}
	return nil
}

func pruneEmptyCollectorDirs(root, dir string) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return
	}
	cur, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	for cur != absRoot && strings.HasPrefix(cur, absRoot+string(os.PathSeparator)) {
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			break
		}
		if err := os.Remove(cur); err != nil {
			break
		}
		cur = filepath.Dir(cur)
	}
}

func (b *CollectorBridge) Observe(ctx context.Context) {
	if b == nil {
		return
	}
	_, _ = b.PublishFiles(ctx)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = b.PublishFiles(ctx)
		}
	}
}

func (b *CollectorBridge) secretAESKey() ([]byte, error) {
	if b == nil || b.app == nil || b.app.Mesh == nil {
		return nil, errors.New("mesh cluster key unavailable")
	}
	clusterKey := b.app.Mesh.ClusterKey()
	if clusterKey == "" {
		return nil, errors.New("mesh cluster key unavailable")
	}
	sum := sha256.Sum256([]byte("osl-collector-secrets-v1:" + clusterKey))
	return sum[:], nil
}

func (b *CollectorBridge) encryptSecrets(secrets map[string]string) (string, error) {
	if len(secrets) == 0 {
		return "", nil
	}
	key, err := b.secretAESKey()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(secrets)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, raw, nil)
	return "v1:" + base64.StdEncoding.EncodeToString(sealed), nil
}

func (b *CollectorBridge) decryptSecrets(ciphertext string) (map[string]string, error) {
	if strings.TrimSpace(ciphertext) == "" {
		return map[string]string{}, nil
	}
	if !strings.HasPrefix(ciphertext, "v1:") {
		return nil, errors.New("unsupported secret ciphertext version")
	}
	key, err := b.secretAESKey()
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, "v1:"))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("corrupt secret ciphertext")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// LoadSecrets returns decrypted KEY->VALUE secrets for collectorID (for worker execution only).
func (b *CollectorBridge) LoadSecrets(ctx context.Context, collectorID string) (map[string]string, error) {
	if b == nil || b.app == nil || collectorID == "" {
		return map[string]string{}, nil
	}
	var ciphertext string
	err := b.app.Store.DB.QueryRowContext(ctx, "SELECT ciphertext FROM collector_secrets WHERE collector_id=?", collectorID).Scan(&ciphertext)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return b.decryptSecrets(ciphertext)
}

// SecretKeys returns the sorted list of configured secret key names (never values).
func (b *CollectorBridge) SecretKeys(ctx context.Context, collectorID string) ([]string, error) {
	secrets, err := b.LoadSecrets(ctx, collectorID)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(secrets))
	for k := range secrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys, nil
}

// SaveSecrets updates encrypted secrets for collectorID and replicates them across the mesh.
func (b *CollectorBridge) SaveSecrets(ctx context.Context, collectorID string, set map[string]string, remove []string) ([]string, error) {
	if b == nil || b.app == nil {
		return nil, errors.New("collector secrets unavailable")
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	cur, err := b.LoadSecrets(ctx, collectorID)
	if err != nil {
		cur = map[string]string{}
	}
	for _, k := range remove {
		delete(cur, strings.TrimSpace(k))
	}
	for k, v := range set {
		key := strings.TrimSpace(k)
		if !secretKeyRe.MatchString(key) {
			return nil, &model.Error{Code: "invalid_request", Message: fmt.Sprintf("Secret name %q must use letters, digits, and underscores", k)}
		}
		if v == "" {
			delete(cur, key)
		} else {
			cur[key] = v
		}
	}

	ciphertext, err := b.encryptSecrets(cur)
	if err != nil {
		return nil, err
	}
	hlc := ""
	if b.app.Mesh != nil {
		hlc = b.app.Mesh.NextHLC()
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := b.app.Store.DB.ExecContext(ctx,
		"INSERT INTO collector_secrets(collector_id,hlc,ciphertext,updated_at) VALUES(?,?,?,?) ON CONFLICT(collector_id) DO UPDATE SET hlc=excluded.hlc,ciphertext=excluded.ciphertext,updated_at=excluded.updated_at",
		collectorID, hlc, ciphertext, now,
	); err != nil {
		return nil, err
	}
	if b.app.Mesh != nil {
		if _, err := b.app.Mesh.RecordLocalWithHLC(ctx, hlc, mesh.KindCollectorSecret, collectorID, CollectorSecretPayload{
			CollectorID: collectorID,
			Ciphertext:  ciphertext,
		}); err != nil {
			return nil, err
		}
	}
	keys := make([]string, 0, len(cur))
	for k := range cur {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys, nil
}

// PublishSecrets emits encrypted collector_secrets rows that are allowed by the
// local sync policy and not yet recorded in mesh_ops (e.g. after re-enabling sync).
func (b *CollectorBridge) PublishSecrets(ctx context.Context) (int, error) {
	if b == nil || b.app == nil || b.app.Mesh == nil {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	rows, err := b.app.Store.DB.QueryContext(ctx,
		`SELECT collector_id, hlc, ciphertext FROM collector_secrets
		 WHERE hlc != '' AND NOT EXISTS (
			SELECT 1 FROM mesh_ops WHERE kind = ? AND entity_id = collector_secrets.collector_id AND hlc = collector_secrets.hlc
		 )`,
		mesh.KindCollectorSecret,
	)
	if err != nil {
		return 0, err
	}
	var ops []mesh.LocalOp
	for rows.Next() {
		var id, hlc, ciphertext string
		if err := rows.Scan(&id, &hlc, &ciphertext); err != nil {
			rows.Close()
			return 0, err
		}
		if !b.app.Mesh.AllowsOp(mesh.KindCollectorSecret, id, nil) {
			continue
		}
		ops = append(ops, mesh.LocalOp{
			HLC:      hlc,
			Kind:     mesh.KindCollectorSecret,
			EntityID: id,
			Payload: CollectorSecretPayload{
				CollectorID: id,
				Ciphertext:  ciphertext,
			},
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(ops) == 0 {
		return 0, nil
	}
	return b.app.Mesh.RecordLocalBatch(ctx, ops)
}

// ApplySecretOp applies an incoming signed collector.secret op using HLC ordering.
func (b *CollectorBridge) ApplySecretOp(ctx context.Context, op mesh.Op) error {
	if b == nil || b.app == nil {
		return nil
	}
	var p CollectorSecretPayload
	if err := json.Unmarshal(op.Payload, &p); err != nil {
		return err
	}
	if p.CollectorID == "" {
		return errors.New("collector_id required")
	}
	if p.Ciphertext != "" {
		if _, err := b.decryptSecrets(p.Ciphertext); err != nil {
			return err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var curHLC string
	err := b.app.Store.DB.QueryRowContext(ctx, "SELECT hlc FROM collector_secrets WHERE collector_id=?", p.CollectorID).Scan(&curHLC)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if curHLC != "" && curHLC >= op.HLC {
		return nil
	}
	_, err = b.app.Store.DB.ExecContext(ctx,
		"INSERT INTO collector_secrets(collector_id,hlc,ciphertext,updated_at) VALUES(?,?,?,?) ON CONFLICT(collector_id) DO UPDATE SET hlc=excluded.hlc,ciphertext=excluded.ciphertext,updated_at=excluded.updated_at",
		p.CollectorID, op.HLC, p.Ciphertext, time.Now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

// SuggestedSecrets returns env var names declared by a collector's script, manifest, or auth.json.
func (b *CollectorBridge) SuggestedSecrets(cfg processing.CollectorConfig) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k != "" && secretKeyRe.MatchString(k) && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, k := range cfg.Secrets {
		add(k)
	}
	if b != nil && b.dir != "" {
		for _, k := range processing.DiscoverScriptSecrets(b.dir, cfg) {
			add(k)
		}
		if len(out) == 0 {
			if raw, err := os.ReadFile(filepath.Join(b.dir, "auth.json")); err == nil {
				var all map[string]map[string]any
				if json.Unmarshal(raw, &all) == nil {
					if entry, ok := all[cfg.ID]; ok {
						if envVar, ok := entry["env_var"].(string); ok {
							add(envVar)
						}
						mode, _ := entry["mode"].(string)
						if len(out) == 0 {
							if mode == "static" {
								add("TOKEN")
							} else if mode != "" {
								add("TOKEN_JSON")
							}
						}
					}
				}
			}
		}
	}
	if len(out) == 0 && cfg.Connection == "token" {
		add("TOKEN")
	}
	return out
}
