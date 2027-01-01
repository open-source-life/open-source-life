// Package wiki manages a real Obsidian-compatible directory on each node,
// with content-addressed immutable snapshots for point-in-time browsing and
// real-time mesh synchronization across devices.
package wiki

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/open-source-life/open-source-life/internal/media"
	"github.com/open-source-life/open-source-life/internal/mesh"
)

const MetaWikiDirKey = "wiki_dir"

// FileEntry describes one file or directory in the wiki folder or snapshot.
type FileEntry struct {
	Path       string         `json:"path"`
	Name       string         `json:"name"`
	IsDir      bool           `json:"is_dir"`
	Size       int64          `json:"size"`
	MIME       string         `json:"mime,omitempty"`
	SHA256     string         `json:"sha256,omitempty"`
	ModifiedAt string         `json:"modified_at,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`
	Tags       []string       `json:"tags,omitempty"`
	Links      []string       `json:"links,omitempty"`
}

// TreeResponse is returned for live or point-in-time folder listing.
type TreeResponse struct {
	Directory string      `json:"directory,omitempty"`
	At        string      `json:"at,omitempty"`
	Items     []FileEntry `json:"items"`
	Earliest  string      `json:"earliest,omitempty"`
	Latest    string      `json:"latest,omitempty"`
}

// SnapshotPoint represents a recorded point in time in folder or file history.
type SnapshotPoint struct {
	At      string   `json:"at"`
	Summary string   `json:"summary"`
	Count   int      `json:"count"`
	Paths   []string `json:"paths"`
	SHA256  string   `json:"sha256,omitempty"`
	Size    int64    `json:"size,omitempty"`
	Deleted bool     `json:"deleted,omitempty"`
}

// SnapshotsResponse lists available snapshot points and time bounds.
type SnapshotsResponse struct {
	Earliest  string          `json:"earliest,omitempty"`
	Latest    string          `json:"latest,omitempty"`
	Snapshots []SnapshotPoint `json:"snapshots"`
}

// FilePayload is the signed mesh operation payload for KindWikiFile.
type FilePayload struct {
	Path       string `json:"path"`
	SHA256     string `json:"sha256,omitempty"`
	Size       int64  `json:"size,omitempty"`
	MIME       string `json:"mime,omitempty"`
	RecordedAt string `json:"recorded_at"`
	Deleted    bool   `json:"deleted,omitempty"`
}

// Config configures a Store.
type Config struct {
	DB       *sql.DB
	RootDir  string
	BlobsDir string
	NextHLC  func() string
	EmitMesh func(ctx context.Context, hlc, entityID string, payload FilePayload)
	OnChange func(ctx context.Context, path string)
}

// Store owns the node's real wiki folder, CAS blob store, and snapshot history.
type Store struct {
	db       *sql.DB
	blobsDir string
	nextHLC  func() string
	emitMesh func(ctx context.Context, hlc, entityID string, payload FilePayload)
	onChange func(ctx context.Context, path string)

	rootMu  sync.RWMutex
	rootDir string

	mu sync.Mutex
}

func New(cfg Config) (*Store, error) {
	if cfg.DB == nil {
		return nil, errors.New("wiki store requires DB")
	}
	if cfg.RootDir == "" {
		return nil, errors.New("wiki store requires RootDir")
	}
	if cfg.BlobsDir == "" {
		return nil, errors.New("wiki store requires BlobsDir")
	}
	rootAbs, err := prepareDir(cfg.RootDir, 0755)
	if err != nil {
		return nil, fmt.Errorf("prepare wiki dir: %w", err)
	}
	blobsAbs, err := prepareDir(cfg.BlobsDir, 0700)
	if err != nil {
		return nil, fmt.Errorf("prepare wiki blobs dir: %w", err)
	}
	s := &Store{
		db:       cfg.DB,
		rootDir:  rootAbs,
		blobsDir: blobsAbs,
		nextHLC:  cfg.NextHLC,
		emitMesh: cfg.EmitMesh,
		onChange: cfg.OnChange,
	}
	return s, nil
}

// SetMeshHooks wires HLC and mesh emission after the mesh node is initialized.
func (s *Store) SetMeshHooks(nextHLC func() string, emit func(ctx context.Context, hlc, entityID string, payload FilePayload)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextHLC = nextHLC
	s.emitMesh = emit
}

func (s *Store) RootDir() string {
	s.rootMu.RLock()
	defer s.rootMu.RUnlock()
	return s.rootDir
}

// SetRootDir switches the live wiki directory (e.g. to point at an Obsidian vault)
// and persists it in the local node's meta table.
func (s *Store) SetRootDir(ctx context.Context, dir string) (string, error) {
	resolvedInput, err := resolveRootDirInput(dir)
	if err != nil {
		return "", err
	}
	abs, err := prepareDir(resolvedInput, 0755)
	if err != nil {
		return "", formatDirAccessError(resolvedInput, err)
	}
	if err := verifyDirAccessible(abs); err != nil {
		return "", formatDirAccessError(abs, err)
	}
	s.mu.Lock()
	prevRoot := s.rootDir
	s.rootMu.Lock()
	s.rootDir = abs
	s.rootMu.Unlock()
	_, err = s.db.ExecContext(ctx, "INSERT OR REPLACE INTO meta(key,value) VALUES(?,?)", MetaWikiDirKey, abs)
	if err != nil {
		s.rootMu.Lock()
		s.rootDir = prevRoot
		s.rootMu.Unlock()
		s.mu.Unlock()
		return "", err
	}
	if prevRoot != abs {
		s.materializeMissingLocked(ctx, abs)
	}
	s.mu.Unlock()
	_, _ = s.Scan(ctx)
	s.notify(ctx, "")
	return abs, nil
}

func resolveRootDirInput(raw string) (string, error) {
	dir := strings.TrimSpace(raw)
	if len(dir) >= 2 && ((dir[0] == '"' && dir[len(dir)-1] == '"') || (dir[0] == '\'' && dir[len(dir)-1] == '\'')) {
		dir = strings.TrimSpace(dir[1 : len(dir)-1])
	}
	if dir == "" {
		return "", errors.New("directory path is required")
	}

	storageRoot := strings.TrimSpace(os.Getenv("OSL_STORAGE_ROOT"))
	if storageRoot != "" {
		storageRoot = filepath.Clean(storageRoot)
		switch {
		case dir == "~":
			return storageRoot, nil
		case strings.HasPrefix(dir, "~/"):
			return filepath.Clean(filepath.Join(storageRoot, dir[2:])), nil
		case dir == "/sdcard":
			return storageRoot, nil
		case strings.HasPrefix(dir, "/sdcard/"):
			return filepath.Clean(filepath.Join(storageRoot, dir[len("/sdcard/"):])), nil
		}
		lower := strings.ToLower(dir)
		if strings.HasPrefix(lower, "primary:") {
			rest := strings.TrimPrefix(dir[len("primary:"):], "/")
			if rest == "" {
				return storageRoot, nil
			}
			return filepath.Clean(filepath.Join(storageRoot, rest)), nil
		}
		for _, prefix := range []string{"/internal storage", "internal storage", "/internal shared storage", "internal shared storage"} {
			if lower == prefix {
				return storageRoot, nil
			}
			if strings.HasPrefix(lower, prefix+"/") {
				rest := strings.TrimPrefix(dir[len(prefix)+1:], "/")
				if rest == "" {
					return storageRoot, nil
				}
				return filepath.Clean(filepath.Join(storageRoot, rest)), nil
			}
		}
		if !filepath.IsAbs(dir) {
			return filepath.Clean(filepath.Join(storageRoot, dir)), nil
		}
		return filepath.Clean(dir), nil
	}

	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", errors.New("could not determine home directory")
		}
		if dir == "~" {
			dir = home
		} else {
			dir = filepath.Join(home, dir[2:])
		}
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("use an absolute path (for example ~/Documents/ObsidianVault)")
	}
	return filepath.Clean(dir), nil
}

func formatDirAccessError(dir string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrPermission) {
		if strings.TrimSpace(os.Getenv("OSL_STORAGE_ROOT")) != "" {
			return fmt.Errorf("permission denied for %s — allow All files access for Open Source Life in Android settings: %w", dir, err)
		}
		return fmt.Errorf("permission denied for %s: %w", dir, err)
	}
	return err
}

func verifyDirAccessible(dir string) error {
	if _, err := os.ReadDir(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".osl-access-*")
	if err != nil {
		return err
	}
	probe := f.Name()
	_ = f.Close()
	_ = os.Remove(probe)
	return nil
}

// materializeMissingLocked writes currently tracked non-deleted wiki files that
// are not yet present in root from local CAS blobs, without overwriting existing
// files in an Obsidian vault and without losing synced files when pointing to a
// fresh folder.
func (s *Store) materializeMissingLocked(ctx context.Context, root string) {
	tracked, err := s.loadTrackedLocked(ctx)
	if err != nil || len(tracked) == 0 {
		return
	}
	for rel, cur := range tracked {
		if cur.deleted || !s.HasBlob(cur.sha) {
			continue
		}
		full, err := resolveInRoot(root, rel, true)
		if err != nil {
			continue
		}
		if _, err := os.Lstat(full); err == nil {
			continue
		}
		fi, err := s.copyBlobToFile(cur.sha, full)
		if err != nil {
			continue
		}
		mtime := fi.ModTime().UTC().Format(time.RFC3339Nano)
		_, _ = s.db.ExecContext(ctx, "UPDATE wiki_files SET mtime=? WHERE path=?", mtime, rel)
	}
}

func prepareDir(dir string, perm os.FileMode) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, perm); err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil {
		return resolved, nil
	}
	if errors.Is(err, os.ErrPermission) {
		// On Android, Lstat on an ancestor component (e.g. /storage/emulated) may
		// return EACCES even when the vault folder itself is fully accessible.
		return filepath.Clean(abs), nil
	}
	return "", err
}

func (s *Store) hlc() string {
	if s.nextHLC != nil {
		return s.nextHLC()
	}
	return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") + "-0000-local"
}

func (s *Store) notify(ctx context.Context, rel string) {
	if s.onChange != nil {
		s.onChange(ctx, rel)
	}
}

func isIgnoredSegment(seg string) bool {
	return seg == "" ||
		strings.HasPrefix(seg, ".") ||
		strings.HasSuffix(seg, ".tmp") ||
		strings.HasSuffix(seg, ".part")
}

// SafeRelPath validates and normalizes a slash-separated relative path inside the wiki root.
func SafeRelPath(rel string) (string, error) {
	rel = strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	rel = strings.TrimPrefix(rel, "./")
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsRune(rel, '\x00') {
		return "", errors.New("invalid wiki path")
	}
	for _, rawSeg := range strings.Split(rel, "/") {
		if rawSeg == ".." {
			return "", errors.New("path escapes wiki folder")
		}
	}
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") || strings.HasPrefix(cleaned, "/") {
		return "", errors.New("path escapes wiki folder")
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if isIgnoredSegment(seg) {
			return "", fmt.Errorf("invalid path segment %q", seg)
		}
		for _, r := range seg {
			if unicode.IsControl(r) {
				return "", errors.New("control characters not allowed in path")
			}
		}
	}
	return cleaned, nil
}

func resolveInRoot(root, rel string, forWrite bool) (string, error) {
	clean, err := SafeRelPath(rel)
	if err != nil {
		return "", err
	}
	full := filepath.Join(root, filepath.FromSlash(clean))
	check := full
	if forWrite {
		check = filepath.Dir(full)
		if err := os.MkdirAll(check, 0755); err != nil {
			return "", err
		}
	}
	real, err := filepath.EvalSymlinks(check)
	if err == nil {
		relReal, rerr := filepath.Rel(root, real)
		if rerr != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) {
			return "", errors.New("path escapes wiki folder")
		}
	} else if errors.Is(err, os.ErrPermission) {
		// On Android, EvalSymlinks walks from / and may hit EACCES on /storage/emulated
		// even when the vault root and its descendants are accessible. Verify every
		// path component inside root directly.
		if verr := verifyNoSymlinksUnderRoot(root, check); verr != nil {
			return "", verr
		}
	} else {
		return "", err
	}
	if forWrite {
		if info, e := os.Lstat(full); e == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("refusing to write through symlink")
		}
	}
	return full, nil
}

func verifyNoSymlinksUnderRoot(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("path escapes wiki folder")
	}
	if rel == "." {
		_, err := os.Stat(root)
		return err
	}
	cur := root
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("path escapes wiki folder")
		}
	}
	return nil
}

func isValidSHA256(sha string) bool {
	if len(sha) != 64 {
		return false
	}
	_, err := hex.DecodeString(sha)
	return err == nil
}

func (s *Store) blobPath(sha string) string {
	sha = strings.ToLower(sha)
	return filepath.Join(s.blobsDir, sha[:2], sha)
}

func (s *Store) HasBlob(sha string) bool {
	if !isValidSHA256(sha) {
		return false
	}
	info, err := os.Stat(s.blobPath(sha))
	return err == nil && info.Mode().IsRegular()
}

func (s *Store) OpenBlob(sha string) (*os.File, os.FileInfo, error) {
	if !isValidSHA256(sha) {
		return nil, nil, os.ErrNotExist
	}
	f, err := os.Open(s.blobPath(sha))
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, os.ErrNotExist
	}
	return f, info, nil
}

// storeBlob streams r into the CAS blob directory, returning sha256, size, and up to 512 prefix bytes.
func (s *Store) storeBlob(ctx context.Context, r io.Reader, expectedSHA string) (string, int64, []byte, error) {
	tmp, err := os.CreateTemp(s.blobsDir, ".blob-*")
	if err != nil {
		return "", 0, nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	h := sha256.New()
	var prefix bytes.Buffer
	mw := io.MultiWriter(tmp, h, &limitedWriter{w: &prefix, n: 512})
	n, err := io.Copy(mw, &ctxReader{ctx: ctx, r: r})
	closeErr := tmp.Close()
	if err != nil {
		return "", 0, nil, err
	}
	if closeErr != nil {
		return "", 0, nil, closeErr
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if expectedSHA != "" && !strings.EqualFold(digest, expectedSHA) {
		return "", 0, nil, errors.New("blob sha256 mismatch")
	}
	dst := s.blobPath(digest)
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return "", 0, nil, err
	}
	if _, err := os.Stat(dst); err != nil {
		if err := os.Rename(tmpName, dst); err != nil {
			if _, statErr := os.Stat(dst); statErr != nil {
				return "", 0, nil, err
			}
		}
	}
	return digest, n, prefix.Bytes(), nil
}

// SaveBlob verifies and saves a CAS blob received from a mesh peer.
func (s *Store) SaveBlob(ctx context.Context, expectedSHA string, r io.Reader) error {
	if !isValidSHA256(expectedSHA) {
		return errors.New("invalid blob sha256")
	}
	if s.HasBlob(expectedSHA) {
		_, _ = io.Copy(io.Discard, r)
		return nil
	}
	_, _, _, err := s.storeBlob(ctx, r, expectedSHA)
	return err
}

func (s *Store) copyBlobToFile(sha, fullPath string) (os.FileInfo, error) {
	src, err := os.Open(s.blobPath(sha))
	if err != nil {
		return nil, err
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(fullPath), ".osl-write-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Chmod(0644); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		return nil, err
	}
	return os.Stat(fullPath)
}

func detectFileMIME(name, hint string, prefix []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".md", ".markdown", ".mdown", ".mkd", ".mdx":
		return "text/markdown"
	case ".txt", ".log", ".csv", ".tsv", ".yaml", ".yml", ".toml", ".ini", ".base", ".css", ".html", ".htm", ".xml", ".go", ".py", ".ts", ".tsx", ".js", ".jsx", ".svelte", ".rs", ".sh", ".sql":
		switch ext {
		case ".csv":
			return "text/csv"
		case ".css":
			return "text/css"
		case ".html", ".htm":
			return "text/html"
		case ".xml":
			return "application/xml"
		}
		return "text/plain"
	case ".json", ".jsonl", ".canvas":
		return "application/json"
	case ".webm":
		if strings.HasPrefix(strings.ToLower(hint), "audio/") {
			return "audio/webm"
		}
		return "video/webm"
	case ".m4a":
		return "audio/mp4"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg", ".oga", ".opus":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".mkv":
		return "video/x-matroska"
	case ".ogv":
		return "video/ogg"
	case ".3gp":
		return "video/3gpp"
	case ".pdf":
		return "application/pdf"
	case ".xmind":
		return XMindMIME
	case ".concepts", ".concept":
		return ConceptsMIME
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".bmp":
		return "image/bmp"
	case ".heic":
		return "image/heic"
	case ".svg":
		return "image/svg+xml"
	}
	detected := media.DetectMIME(media.Metadata{Name: name, MIME: hint}, prefix)
	if detected == "" {
		if m := mime.TypeByExtension(ext); m != "" {
			if t, _, err := mime.ParseMediaType(m); err == nil && t != "" {
				return t
			}
		}
		return "application/octet-stream"
	}
	return detected
}

type trackedRow struct {
	sha     string
	size    int64
	mime    string
	mtime   string
	hlc     string
	deleted bool
}

// Scan observes the real wiki directory on disk, records any external
// additions/edits/deletions (e.g. from Obsidian) into CAS + snapshot history,
// and emits signed mesh operations.
func (s *Store) Scan(ctx context.Context) (int, error) {
	s.mu.Lock()
	root := s.RootDir()
	tracked, err := s.loadTrackedLocked(ctx)
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}

	present := map[string]bool{}
	var pendingOps []struct {
		hlc     string
		payload FilePayload
		mtime   string
	}
	now := time.Now().UTC()

	walkErr := filepath.WalkDir(root, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if full == root {
			return nil
		}
		name := d.Name()
		if isIgnoredSegment(name) {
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
		relOS, err := filepath.Rel(root, full)
		if err != nil {
			return nil
		}
		rel, err := SafeRelPath(filepath.ToSlash(relOS))
		if err != nil {
			return nil
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		present[rel] = true
		mtime := fi.ModTime().UTC().Format(time.RFC3339Nano)
		if cur, ok := tracked[rel]; ok && !cur.deleted && cur.size == fi.Size() && cur.mtime == mtime && s.HasBlob(cur.sha) {
			return nil
		}
		f, err := os.Open(full)
		if err != nil {
			return nil
		}
		shaHex, size, prefix, berr := s.storeBlob(ctx, f, "")
		f.Close()
		if berr != nil {
			return nil
		}
		mimeType := detectFileMIME(name, "", prefix)
		if cur, ok := tracked[rel]; ok && !cur.deleted && cur.sha == shaHex {
			// Only mtime changed, content identical — refresh mtime without adding a duplicate snapshot.
			_, _ = s.db.ExecContext(ctx, "UPDATE wiki_files SET mtime=?, size=?, mime=? WHERE path=?", mtime, size, mimeType, rel)
			return nil
		}
		recordedAt := now.Format(time.RFC3339Nano)
		if _, existed := tracked[rel]; !existed {
			// On first discovery of pre-existing Obsidian files, honor their mtime (capped at now)
			// so past snapshots immediately reflect file history.
			if mt := fi.ModTime().UTC(); !mt.IsZero() && mt.Before(now) {
				recordedAt = mt.Format(time.RFC3339Nano)
			}
		}
		hlc := s.hlc()
		pendingOps = append(pendingOps, struct {
			hlc     string
			payload FilePayload
			mtime   string
		}{
			hlc:   hlc,
			mtime: mtime,
			payload: FilePayload{
				Path:       rel,
				SHA256:     shaHex,
				Size:       size,
				MIME:       mimeType,
				RecordedAt: recordedAt,
			},
		})
		return nil
	})
	if walkErr != nil {
		s.mu.Unlock()
		return 0, walkErr
	}

	var deletedPaths []string
	for p, cur := range tracked {
		if !cur.deleted && !present[p] {
			deletedPaths = append(deletedPaths, p)
		}
	}
	sort.Strings(deletedPaths)
	for _, p := range deletedPaths {
		hlc := s.hlc()
		pendingOps = append(pendingOps, struct {
			hlc     string
			payload FilePayload
			mtime   string
		}{
			hlc: hlc,
			payload: FilePayload{
				Path:       p,
				RecordedAt: now.Format(time.RFC3339Nano),
				Deleted:    true,
			},
		})
	}

	if len(pendingOps) == 0 {
		s.mu.Unlock()
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	defer tx.Rollback()
	for _, item := range pendingOps {
		p := item.payload
		delInt := 0
		if p.Deleted {
			delInt = 1
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO wiki_files(path,sha256,size,mime,mtime,hlc,deleted) VALUES(?,?,?,?,?,?,?)
			 ON CONFLICT(path) DO UPDATE SET sha256=excluded.sha256,size=excluded.size,mime=excluded.mime,mtime=excluded.mtime,hlc=excluded.hlc,deleted=excluded.deleted`,
			p.Path, p.SHA256, p.Size, p.MIME, item.mtime, item.hlc, delInt,
		); err != nil {
			s.mu.Unlock()
			return 0, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO wiki_history(path,sha256,size,mime,recorded_at,hlc,deleted) VALUES(?,?,?,?,?,?,?)`,
			p.Path, p.SHA256, p.Size, p.MIME, p.RecordedAt, item.hlc, delInt,
		); err != nil {
			s.mu.Unlock()
			return 0, err
		}
		if p.Deleted {
			deleteFromIndexExec(ctx, tx, p.Path)
		} else {
			s.indexBlobExec(ctx, tx, p.Path, p.SHA256, p.MIME)
		}
	}
	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return 0, err
	}
	emit := s.emitMesh
	s.mu.Unlock()

	if emit != nil {
		for _, item := range pendingOps {
			emit(ctx, item.hlc, item.payload.Path, item.payload)
		}
	}
	s.notify(ctx, pendingOps[0].payload.Path)
	return len(pendingOps), nil
}

// PublishUnpublished emits wiki.file mesh ops for tracked wiki files whose
// current HLC is not yet in mesh_ops (e.g. after re-enabling wiki sync).
func (s *Store) PublishUnpublished(ctx context.Context) (int, error) {
	if s == nil {
		return 0, nil
	}
	s.mu.Lock()
	emit := s.emitMesh
	s.mu.Unlock()
	if emit == nil {
		return 0, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT path, sha256, size, mime, mtime, hlc, deleted FROM wiki_files
		 WHERE hlc != '' AND NOT EXISTS (
			SELECT 1 FROM mesh_ops WHERE kind = ? AND entity_id = wiki_files.path AND hlc = wiki_files.hlc
		 ) ORDER BY hlc ASC`,
		mesh.KindWikiFile,
	)
	if err != nil {
		return 0, err
	}
	type pendingWiki struct {
		hlc     string
		payload FilePayload
	}
	var list []pendingWiki
	for rows.Next() {
		var p, sha, mimeType, mtime, hlc string
		var size int64
		var del int
		if err := rows.Scan(&p, &sha, &size, &mimeType, &mtime, &hlc, &del); err != nil {
			rows.Close()
			return 0, err
		}
		recAt := mtime
		if recAt == "" {
			recAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
		list = append(list, pendingWiki{
			hlc: hlc,
			payload: FilePayload{
				Path:       p,
				SHA256:     sha,
				Size:       size,
				MIME:       mimeType,
				RecordedAt: recAt,
				Deleted:    del != 0,
			},
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, item := range list {
		emit(ctx, item.hlc, item.payload.Path, item.payload)
	}
	return len(list), nil
}

// Observe periodically scans the wiki directory to pick up external edits (e.g. Obsidian).
func (s *Store) Observe(ctx context.Context) {
	if s == nil {
		return
	}
	initTimer := time.NewTimer(1 * time.Second)
	select {
	case <-ctx.Done():
		initTimer.Stop()
		return
	case <-initTimer.C:
	}
	_, _ = s.Scan(ctx)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.Scan(ctx)
		}
	}
}

func (s *Store) loadTrackedLocked(ctx context.Context) (map[string]trackedRow, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT path, sha256, size, mime, mtime, hlc, deleted FROM wiki_files")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]trackedRow{}
	for rows.Next() {
		var p string
		var r trackedRow
		var del int
		if err := rows.Scan(&p, &r.sha, &r.size, &r.mime, &r.mtime, &r.hlc, &del); err != nil {
			return nil, err
		}
		r.deleted = del != 0
		out[p] = r
	}
	return out, rows.Err()
}

// WriteFile writes a file directly into the wiki folder, stores its CAS blob,
// records a snapshot history row, and emits a mesh op.
func (s *Store) WriteFile(ctx context.Context, relPath string, r io.Reader, mimeHint string) (FileEntry, error) {
	return s.writeFile(ctx, relPath, r, mimeHint, false)
}

// WriteUniqueFile writes a new file into the wiki folder without overwriting an
// existing file, allocating a sibling filename (e.g. "Untitled 2.md") on collision.
func (s *Store) WriteUniqueFile(ctx context.Context, relPath string, r io.Reader, mimeHint string) (FileEntry, error) {
	return s.writeFile(ctx, relPath, r, mimeHint, true)
}

func (s *Store) pathExistsLocked(ctx context.Context, root, clean string) (bool, string, error) {
	full, err := resolveInRoot(root, clean, true)
	if err != nil {
		return false, "", err
	}
	if _, err := os.Lstat(full); err == nil {
		return true, full, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, "", err
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, "SELECT 1 FROM wiki_files WHERE deleted = 0 AND lower(path) = lower(?) LIMIT 1", clean).Scan(&exists); err == nil {
		return true, full, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, "", err
	}
	return false, full, nil
}

func (s *Store) uniquePathLocked(ctx context.Context, root, clean string) (string, string, error) {
	exists, full, err := s.pathExistsLocked(ctx, root, clean)
	if err != nil || !exists {
		return clean, full, err
	}
	dir := path.Dir(clean)
	base := path.Base(clean)
	ext := path.Ext(base)
	stem := base
	if ext != "" && ext != base {
		stem = strings.TrimSuffix(base, ext)
	} else {
		ext = ""
	}
	for n := 2; n <= 10000; n++ {
		name := fmt.Sprintf("%s %d%s", stem, n, ext)
		cand := name
		if dir != "." {
			cand = dir + "/" + name
		}
		candClean, err := SafeRelPath(cand)
		if err != nil {
			return "", "", err
		}
		exists, full, err = s.pathExistsLocked(ctx, root, candClean)
		if err != nil {
			return "", "", err
		}
		if !exists {
			return candClean, full, nil
		}
	}
	return "", "", os.ErrExist
}

func (s *Store) writeFile(ctx context.Context, relPath string, r io.Reader, mimeHint string, unique bool) (FileEntry, error) {
	clean, err := SafeRelPath(relPath)
	if err != nil {
		return FileEntry{}, err
	}
	shaHex, size, prefix, err := s.storeBlob(ctx, r, "")
	if err != nil {
		return FileEntry{}, err
	}

	s.mu.Lock()
	root := s.RootDir()
	var full string
	if unique {
		clean, full, err = s.uniquePathLocked(ctx, root, clean)
	} else {
		full, err = resolveInRoot(root, clean, true)
	}
	if err != nil {
		s.mu.Unlock()
		return FileEntry{}, err
	}
	mimeType := detectFileMIME(path.Base(clean), mimeHint, prefix)
	fi, err := s.copyBlobToFile(shaHex, full)
	if err != nil {
		s.mu.Unlock()
		return FileEntry{}, err
	}
	mtime := fi.ModTime().UTC().Format(time.RFC3339Nano)
	recordedAt := time.Now().UTC().Format(time.RFC3339Nano)
	hlc := s.hlc()

	var curSHA string
	var curDel int
	err = s.db.QueryRowContext(ctx, "SELECT sha256, deleted FROM wiki_files WHERE path=?", clean).Scan(&curSHA, &curDel)
	sameContent := err == nil && curDel == 0 && curSHA == shaHex

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return FileEntry{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO wiki_files(path,sha256,size,mime,mtime,hlc,deleted) VALUES(?,?,?,?,?,?,0)
		 ON CONFLICT(path) DO UPDATE SET sha256=excluded.sha256,size=excluded.size,mime=excluded.mime,mtime=excluded.mtime,hlc=excluded.hlc,deleted=0`,
		clean, shaHex, size, mimeType, mtime, hlc,
	); err != nil {
		s.mu.Unlock()
		return FileEntry{}, err
	}
	if !sameContent {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO wiki_history(path,sha256,size,mime,recorded_at,hlc,deleted) VALUES(?,?,?,?,?,?,0)`,
			clean, shaHex, size, mimeType, recordedAt, hlc,
		); err != nil {
			s.mu.Unlock()
			return FileEntry{}, err
		}
	}
	s.indexBlobExec(ctx, tx, clean, shaHex, mimeType)
	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return FileEntry{}, err
	}
	emit := s.emitMesh
	s.mu.Unlock()

	if !sameContent && emit != nil {
		emit(ctx, hlc, clean, FilePayload{
			Path:       clean,
			SHA256:     shaHex,
			Size:       size,
			MIME:       mimeType,
			RecordedAt: recordedAt,
		})
	}
	s.notify(ctx, clean)
	return FileEntry{
		Path:       clean,
		Name:       path.Base(clean),
		IsDir:      false,
		Size:       size,
		MIME:       mimeType,
		SHA256:     shaHex,
		ModifiedAt: mtime,
	}, nil
}

// CreateDir creates a directory inside the wiki folder.
func (s *Store) CreateDir(ctx context.Context, relPath string) error {
	clean, err := SafeRelPath(relPath)
	if err != nil {
		return err
	}
	s.mu.Lock()
	root := s.RootDir()
	full, err := resolveInRoot(root, clean, true)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	err = os.MkdirAll(full, 0755)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.notify(ctx, clean)
	return nil
}

// Rename moves a file or folder inside the wiki folder and records the change.
func (s *Store) Rename(ctx context.Context, fromRel, toRel string) error {
	fromClean, err := SafeRelPath(fromRel)
	if err != nil {
		return err
	}
	toClean, err := SafeRelPath(toRel)
	if err != nil {
		return err
	}
	if fromClean == toClean {
		return nil
	}
	s.mu.Lock()
	root := s.RootDir()
	fromFull, err := resolveInRoot(root, fromClean, false)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	toFull, err := resolveInRoot(root, toClean, true)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	fromInfo, statFromErr := os.Stat(fromFull)
	if statFromErr != nil {
		s.mu.Unlock()
		return statFromErr
	}
	if toInfo, statErr := os.Stat(toFull); statErr == nil {
		// Allow case-only renames on case-insensitive filesystems (e.g. macOS APFS).
		if !(strings.EqualFold(fromClean, toClean) && os.SameFile(fromInfo, toInfo)) {
			s.mu.Unlock()
			return os.ErrExist
		}
	}
	if err := os.Rename(fromFull, toFull); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	_, err = s.Scan(ctx)
	s.notify(ctx, toClean)
	return err
}

// Delete removes a file or directory recursively from the wiki folder and records tombstones.
func (s *Store) Delete(ctx context.Context, relPath string) error {
	clean, err := SafeRelPath(relPath)
	if err != nil {
		return err
	}
	s.mu.Lock()
	root := s.RootDir()
	full, err := resolveInRoot(root, clean, false)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if err := os.RemoveAll(full); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	_, err = s.Scan(ctx)
	s.notify(ctx, clean)
	return err
}

// RestoreFile restores a file from snapshot timestamp `at` back into the live wiki folder.
func (s *Store) RestoreFile(ctx context.Context, relPath, at string) (FileEntry, error) {
	rc, entry, err := s.OpenFile(ctx, relPath, at)
	if err != nil {
		return FileEntry{}, err
	}
	defer rc.Close()
	return s.WriteFile(ctx, relPath, rc, entry.MIME)
}

func (s *Store) timeBounds(ctx context.Context) (string, string) {
	var earliest, latest sql.NullString
	_ = s.db.QueryRowContext(ctx, "SELECT min(recorded_at), max(recorded_at) FROM wiki_history").Scan(&earliest, &latest)
	return earliest.String, latest.String
}

// ListTree returns the full tree of files and folders either live (at == "")
// or as it existed at any past RFC3339 timestamp `at`.
func (s *Store) ListTree(ctx context.Context, at string) (TreeResponse, error) {
	at = strings.TrimSpace(at)
	if at == "" {
		_, _ = s.Scan(ctx)
		root := s.RootDir()
		items := []FileEntry{}
		tracked, _ := s.loadTrackedLocked(ctx)
		walkErr := filepath.WalkDir(root, func(full string, d fs.DirEntry, err error) error {
			if err != nil || full == root {
				return nil
			}
			name := d.Name()
			if isIgnoredSegment(name) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			relOS, err := filepath.Rel(root, full)
			if err != nil {
				return nil
			}
			rel, err := SafeRelPath(filepath.ToSlash(relOS))
			if err != nil {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			if d.IsDir() {
				items = append(items, FileEntry{
					Path:       rel,
					Name:       name,
					IsDir:      true,
					ModifiedAt: fi.ModTime().UTC().Format(time.RFC3339Nano),
				})
				return nil
			}
			if !fi.Mode().IsRegular() {
				return nil
			}
			entry := FileEntry{
				Path:       rel,
				Name:       name,
				IsDir:      false,
				Size:       fi.Size(),
				MIME:       detectFileMIME(name, "", nil),
				ModifiedAt: fi.ModTime().UTC().Format(time.RFC3339Nano),
			}
			if tr, ok := tracked[rel]; ok && !tr.deleted {
				entry.SHA256 = tr.sha
				if tr.mime != "" {
					entry.MIME = tr.mime
				}
			}
			items = append(items, entry)
			return nil
		})
		if walkErr != nil {
			return TreeResponse{}, walkErr
		}
		sortEntries(items)
		earliest, latest := s.timeBounds(ctx)
		return TreeResponse{
			Items:    items,
			Earliest: earliest,
			Latest:   latest,
		}, nil
	}

	parsed, err := parseTimestamp(at)
	if err != nil {
		return TreeResponse{}, err
	}
	canonicalAt := parsed.UTC().Format(time.RFC3339Nano)
	rows, err := s.db.QueryContext(ctx,
		`SELECT path, sha256, size, mime, recorded_at, hlc, seq, deleted
		 FROM wiki_history
		 WHERE recorded_at <= ?
		 ORDER BY path ASC, recorded_at DESC, hlc DESC, seq DESC`,
		canonicalAt,
	)
	if err != nil {
		return TreeResponse{}, err
	}
	defer rows.Close()

	seen := map[string]bool{}
	dirs := map[string]string{}
	items := []FileEntry{}
	for rows.Next() {
		var p, sha, mimeType, recAt, hlc string
		var size, seq int64
		var del int
		if err := rows.Scan(&p, &sha, &size, &mimeType, &recAt, &hlc, &seq, &del); err != nil {
			return TreeResponse{}, err
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		if del != 0 {
			continue
		}
		items = append(items, FileEntry{
			Path:       p,
			Name:       path.Base(p),
			IsDir:      false,
			Size:       size,
			MIME:       mimeType,
			SHA256:     sha,
			ModifiedAt: recAt,
		})
		// Synthesize parent folders for the snapshot tree.
		dir := path.Dir(p)
		for dir != "." && dir != "/" && dir != "" {
			if prev, ok := dirs[dir]; !ok || recAt > prev {
				dirs[dir] = recAt
			}
			dir = path.Dir(dir)
		}
	}
	if err := rows.Err(); err != nil {
		return TreeResponse{}, err
	}
	for d, modAt := range dirs {
		items = append(items, FileEntry{
			Path:       d,
			Name:       path.Base(d),
			IsDir:      true,
			ModifiedAt: modAt,
		})
	}
	sortEntries(items)
	earliest, latest := s.timeBounds(ctx)
	return TreeResponse{
		At:       canonicalAt,
		Items:    items,
		Earliest: earliest,
		Latest:   latest,
	}, nil
}

func sortEntries(items []FileEntry) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		li, lj := strings.ToLower(items[i].Path), strings.ToLower(items[j].Path)
		if li != lj {
			return li < lj
		}
		return items[i].Path < items[j].Path
	})
}

// OpenFile opens a wiki file either live (at == "") or at any past timestamp `at`.
func (s *Store) OpenFile(ctx context.Context, relPath, at string) (media.ReadSeekCloser, FileEntry, error) {
	clean, err := SafeRelPath(relPath)
	if err != nil {
		return nil, FileEntry{}, err
	}
	at = strings.TrimSpace(at)
	if at == "" {
		root := s.RootDir()
		full, err := resolveInRoot(root, clean, false)
		if err != nil {
			return nil, FileEntry{}, err
		}
		f, err := os.Open(full)
		if err != nil {
			return nil, FileEntry{}, err
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			f.Close()
			return nil, FileEntry{}, os.ErrNotExist
		}
		prefix := make([]byte, 512)
		n, _ := f.Read(prefix)
		_, _ = f.Seek(0, io.SeekStart)
		mimeType := detectFileMIME(fi.Name(), "", prefix[:n])
		var sha string
		_ = s.db.QueryRowContext(ctx, "SELECT sha256 FROM wiki_files WHERE path=? AND deleted=0", clean).Scan(&sha)
		return f, FileEntry{
			Path:       clean,
			Name:       path.Base(clean),
			IsDir:      false,
			Size:       fi.Size(),
			MIME:       mimeType,
			SHA256:     sha,
			ModifiedAt: fi.ModTime().UTC().Format(time.RFC3339Nano),
		}, nil
	}

	parsed, err := parseTimestamp(at)
	if err != nil {
		return nil, FileEntry{}, err
	}
	canonicalAt := parsed.UTC().Format(time.RFC3339Nano)
	var sha, mimeType, recAt string
	var size int64
	var del int
	err = s.db.QueryRowContext(ctx,
		`SELECT sha256, size, mime, recorded_at, deleted
		 FROM wiki_history
		 WHERE path = ? AND recorded_at <= ?
		 ORDER BY recorded_at DESC, hlc DESC, seq DESC
		 LIMIT 1`,
		clean, canonicalAt,
	).Scan(&sha, &size, &mimeType, &recAt, &del)
	if errors.Is(err, sql.ErrNoRows) || del != 0 {
		return nil, FileEntry{}, os.ErrNotExist
	}
	if err != nil {
		return nil, FileEntry{}, err
	}
	f, _, err := s.OpenBlob(sha)
	if err != nil {
		return nil, FileEntry{}, err
	}
	return f, FileEntry{
		Path:       clean,
		Name:       path.Base(clean),
		IsDir:      false,
		Size:       size,
		MIME:       mimeType,
		SHA256:     sha,
		ModifiedAt: recAt,
	}, nil
}

// Snapshots lists recorded snapshot points (either for one file if pathFilter != "" or for the whole folder).
func (s *Store) Snapshots(ctx context.Context, pathFilter string, limit int) (SnapshotsResponse, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	earliest, latest := s.timeBounds(ctx)
	pathFilter = strings.TrimSpace(pathFilter)
	if pathFilter != "" {
		clean, err := SafeRelPath(pathFilter)
		if err != nil {
			return SnapshotsResponse{}, err
		}
		rows, err := s.db.QueryContext(ctx,
			`SELECT recorded_at, sha256, size, deleted
			 FROM wiki_history
			 WHERE path = ?
			 ORDER BY recorded_at DESC, seq DESC
			 LIMIT ?`,
			clean, limit,
		)
		if err != nil {
			return SnapshotsResponse{}, err
		}
		defer rows.Close()
		points := []SnapshotPoint{}
		for rows.Next() {
			var recAt, sha string
			var size int64
			var del int
			if err := rows.Scan(&recAt, &sha, &size, &del); err != nil {
				return SnapshotsResponse{}, err
			}
			summary := "Updated " + path.Base(clean)
			if del != 0 {
				summary = "Deleted " + path.Base(clean)
			}
			points = append(points, SnapshotPoint{
				At:      recAt,
				Summary: summary,
				Count:   1,
				Paths:   []string{clean},
				SHA256:  sha,
				Size:    size,
				Deleted: del != 0,
			})
		}
		return SnapshotsResponse{Earliest: earliest, Latest: latest, Snapshots: points}, rows.Err()
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT recorded_at, path, deleted
		 FROM wiki_history
		 ORDER BY recorded_at DESC, seq DESC
		 LIMIT ?`,
		limit*4,
	)
	if err != nil {
		return SnapshotsResponse{}, err
	}
	defer rows.Close()

	points := []SnapshotPoint{}
	var cur *SnapshotPoint
	var curTime time.Time
	var curPathSet map[string]bool
	var curDelCount int

	flush := func() {
		if cur == nil {
			return
		}
		if cur.Count == 1 {
			action := "Updated"
			if curDelCount == 1 {
				action = "Deleted"
			}
			cur.Summary = action + " " + cur.Paths[0]
		} else {
			cur.Summary = fmt.Sprintf("%d file changes", cur.Count)
		}
		points = append(points, *cur)
		cur = nil
	}

	for rows.Next() {
		var recAt, p string
		var del int
		if err := rows.Scan(&recAt, &p, &del); err != nil {
			return SnapshotsResponse{}, err
		}
		t, err := time.Parse(time.RFC3339Nano, recAt)
		if err != nil {
			continue
		}
		// Group rapid bursts within 2 seconds into one clean snapshot point.
		if cur != nil && curTime.Sub(t) <= 2*time.Second && curTime.Sub(t) >= -2*time.Second {
			if !curPathSet[p] {
				curPathSet[p] = true
				cur.Count++
				if len(cur.Paths) < 5 {
					cur.Paths = append(cur.Paths, p)
				}
				if del != 0 {
					curDelCount++
				}
			}
			continue
		}
		flush()
		if len(points) >= limit {
			break
		}
		curTime = t
		curPathSet = map[string]bool{p: true}
		curDelCount = 0
		if del != 0 {
			curDelCount = 1
		}
		cur = &SnapshotPoint{
			At:    recAt,
			Count: 1,
			Paths: []string{p},
		}
	}
	flush()
	if err := rows.Err(); err != nil {
		return SnapshotsResponse{}, err
	}
	return SnapshotsResponse{Earliest: earliest, Latest: latest, Snapshots: points}, nil
}

// WriteSnapshotZip streams a ZIP archive of the wiki folder at live (at == "")
// or at any past RFC3339 timestamp `at`.
func (s *Store) WriteSnapshotZip(ctx context.Context, at string, w io.Writer) error {
	tree, err := s.ListTree(ctx, at)
	if err != nil {
		return err
	}
	z := zip.NewWriter(w)
	for _, item := range tree.Items {
		if item.IsDir {
			continue
		}
		rc, meta, err := s.OpenFile(ctx, item.Path, at)
		if err != nil {
			continue
		}
		hdr := &zip.FileHeader{
			Name:   item.Path,
			Method: zip.Deflate,
		}
		if t, err := time.Parse(time.RFC3339Nano, meta.ModifiedAt); err == nil {
			hdr.Modified = t
		}
		entry, err := z.CreateHeader(hdr)
		if err != nil {
			rc.Close()
			z.Close()
			return err
		}
		_, copyErr := io.Copy(entry, rc)
		rc.Close()
		if copyErr != nil {
			z.Close()
			return copyErr
		}
	}
	return z.Close()
}

// ApplyMeshOp deterministically merges a signed wiki.file op received from a peer node.
func (s *Store) ApplyMeshOp(ctx context.Context, op mesh.Op) error {
	if s == nil {
		return nil
	}
	var p FilePayload
	if err := json.Unmarshal(op.Payload, &p); err != nil {
		return err
	}
	clean, err := SafeRelPath(p.Path)
	if err != nil {
		return err
	}
	if p.RecordedAt == "" {
		p.RecordedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	delInt := 0
	if p.Deleted {
		delInt = 1
	}

	s.mu.Lock()
	var existsHist int
	_ = s.db.QueryRowContext(ctx, "SELECT count(*) FROM wiki_history WHERE path=? AND hlc=? AND sha256=? AND deleted=?", clean, op.HLC, p.SHA256, delInt).Scan(&existsHist)
	if existsHist == 0 {
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO wiki_history(path,sha256,size,mime,recorded_at,hlc,deleted) VALUES(?,?,?,?,?,?,?)`,
			clean, p.SHA256, p.Size, p.MIME, p.RecordedAt, op.HLC, delInt,
		); err != nil {
			s.mu.Unlock()
			return err
		}
	}

	var curHLC, curSHA string
	var curDel int
	err = s.db.QueryRowContext(ctx, "SELECT hlc, sha256, deleted FROM wiki_files WHERE path=?", clean).Scan(&curHLC, &curSHA, &curDel)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.mu.Unlock()
		return err
	}
	if curHLC != "" && curHLC >= op.HLC {
		s.mu.Unlock()
		return nil
	}

	root := s.RootDir()
	mtime := p.RecordedAt
	if p.Deleted {
		if full, rerr := resolveInRoot(root, clean, false); rerr == nil {
			_ = os.Remove(full)
			pruneEmptyDirs(root, filepath.Dir(full))
		}
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO wiki_files(path,sha256,size,mime,mtime,hlc,deleted) VALUES(?,'',0,'',?,?,1)
			 ON CONFLICT(path) DO UPDATE SET sha256='',size=0,mime='',mtime=excluded.mtime,hlc=excluded.hlc,deleted=1`,
			clean, mtime, op.HLC,
		)
		if err == nil {
			deleteFromIndexExec(ctx, s.db, clean)
		}
	} else {
		if !s.HasBlob(p.SHA256) {
			s.mu.Unlock()
			return fmt.Errorf("missing wiki blob %s for %s", p.SHA256, clean)
		}
		full, rerr := resolveInRoot(root, clean, true)
		if rerr != nil {
			s.mu.Unlock()
			return rerr
		}
		fi, cerr := s.copyBlobToFile(p.SHA256, full)
		if cerr != nil {
			s.mu.Unlock()
			return cerr
		}
		mtime = fi.ModTime().UTC().Format(time.RFC3339Nano)
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO wiki_files(path,sha256,size,mime,mtime,hlc,deleted) VALUES(?,?,?,?,?,?,0)
			 ON CONFLICT(path) DO UPDATE SET sha256=excluded.sha256,size=excluded.size,mime=excluded.mime,mtime=excluded.mtime,hlc=excluded.hlc,deleted=0`,
			clean, p.SHA256, p.Size, p.MIME, mtime, op.HLC,
		)
		if err == nil {
			s.indexBlobExec(ctx, s.db, clean, p.SHA256, p.MIME)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.notify(ctx, clean)
	return nil
}

func pruneEmptyDirs(root, dir string) {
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

func parseTimestamp(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02T15:04", raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return t.UTC().Add(23*time.Hour + 59*time.Minute + 59*time.Second), nil
	}
	return time.Time{}, errors.New("invalid timestamp; use RFC3339")
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

type limitedWriter struct {
	w *bytes.Buffer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if rem := l.n - l.w.Len(); rem > 0 {
		if len(p) > rem {
			l.w.Write(p[:rem])
		} else {
			l.w.Write(p)
		}
	}
	return len(p), nil
}
