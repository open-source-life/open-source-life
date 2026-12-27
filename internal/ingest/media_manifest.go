package ingest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type MediaSnapshot struct {
	SourceArchive string `json:"source_archive,omitempty"`
	SourceMember  string `json:"source_member,omitempty"`
	ID            string `json:"id"`
	RecordID      string `json:"record_id"`
	Target        string `json:"target"`
	Path          string `json:"realpath,omitempty"`
	Size          int64  `json:"bytes,string"`
	ModifiedAt    string `json:"modified_at,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
	MIME          string `json:"mime"`
	Available     bool   `json:"available"`
	Reason        string `json:"reason,omitempty"`
}
type MediaManifest struct {
	Version          int             `json:"version"`
	CapturedAt       string          `json:"captured_at"`
	SourceCheckpoint string          `json:"source_checkpoint"`
	SourceEpoch      string          `json:"source_epoch,omitempty"`
	SourceSequence   int64           `json:"source_sequence,string"`
	RecordCoverage   string          `json:"record_coverage,omitempty"`
	Entries          []MediaSnapshot `json:"entries"`
}
type MediaManifestSummary struct {
	References    int   `json:"references"`
	UniqueTargets int   `json:"unique_targets"`
	Available     int   `json:"available"`
	Missing       int   `json:"missing"`
	Unsupported   int   `json:"unsupported"`
	Checksummed   int   `json:"checksummed"`
	Bytes         int64 `json:"bytes,string"`
}

func candidateMediaPaths(vault, target string, p map[string]any) []string {
	target = localMediaPath(target)
	if target == "" || strings.ContainsRune(target, 0) {
		return nil
	}
	if filepath.IsAbs(target) {
		return []string{target}
	}
	return []string{filepath.Join(vault, target), filepath.Join(vault, filepath.Dir(str(p, "sourcePath")), target), filepath.Join(vault, filepath.Dir(str(p, "path")), target)}
}
func snapshotMedia(vault, recordID string, index int, entry, p map[string]any) MediaSnapshot {
	target := str(entry, "target")
	ext := strings.ToLower(filepath.Ext(localMediaPath(target)))
	snap := MediaSnapshot{ID: mediaID(recordID, index, target), RecordID: recordID, Target: target, MIME: mediaMIME(ext)}
	if !permittedMediaExtensions[ext] {
		snap.Reason = "unsupported media extension"
		return snap
	}
	for _, candidate := range candidateMediaPaths(vault, target, p) {
		real, e := filepath.EvalSymlinks(candidate)
		if e != nil {
			continue
		}
		info, e := os.Stat(real)
		if e != nil || !info.Mode().IsRegular() {
			continue
		}
		snap.Path = real
		snap.Size = info.Size()
		snap.ModifiedAt = info.ModTime().UTC().Format(time.RFC3339Nano)
		snap.Available = true
		return snap
	}
	snap.Reason = "original file missing"
	return snap
}
func mediaHash(ctx context.Context, path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	sum := sha256.New()
	if _, e = io.Copy(sum, &contextReader{ctx: ctx, r: f}); e != nil {
		return "", e
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
func mediaManifestSummary(m MediaManifest) MediaManifestSummary {
	s := MediaManifestSummary{References: len(m.Entries)}
	seen := map[string]bool{}
	for _, e := range m.Entries {
		if seen[e.Target] {
			continue
		}
		seen[e.Target] = true
		s.UniqueTargets++
		if e.Available {
			s.Available++
			s.Bytes += e.Size
		} else if e.Reason == "unsupported media extension" {
			s.Unsupported++
		} else {
			s.Missing++
		}
		if e.SHA256 != "" {
			s.Checksummed++
		}
	}
	return s
}
func saveMediaManifest(path string, m MediaManifest) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".media-manifest-*.json")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	e = json.NewEncoder(f).Encode(m)
	if e == nil {
		e = f.Sync()
	}
	f.Close()
	if e != nil {
		return e
	}
	return os.Rename(name, path)
}

// WriteMediaManifest is an explicit owner maintenance action. Exact
// original references are authorized individually; no project/Downloads root is
// exposed. HashBudget bounds expensive hashing, and unknown hashes stay unknown.
func (a *Archive) WriteMediaManifest(ctx context.Context, path string, hashBudget int64) (MediaManifestSummary, error) {
	if a.records == nil {
		return MediaManifestSummary{}, errors.New("record source required")
	}
	m := MediaManifest{Version: 1, CapturedAt: time.Now().UTC().Format(time.RFC3339Nano), Entries: []MediaSnapshot{}}
	tx, e := a.records.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return MediaManifestSummary{}, e
	}
	defer tx.Rollback()
	if e = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&m.SourceCheckpoint); e != nil {
		return MediaManifestSummary{}, e
	}
	seen := map[string]MediaSnapshot{}
	var previous MediaManifest
	if raw, e := os.ReadFile(path); e == nil {
		if err := json.Unmarshal(raw, &previous); err != nil {
			return MediaManifestSummary{}, err
		}
	} else if !os.IsNotExist(e) {
		return MediaManifestSummary{}, e
	}
	for _, entry := range previous.Entries {
		if entry.Path != "" {
			seen[entry.Path] = entry
		}
	}
	rows, e := tx.QueryContext(ctx, "SELECT key,data FROM timeline_index WHERE coalesce(json_array_length(json_extract(data,'$.media')),0)>0 ORDER BY key")
	if e != nil {
		return MediaManifestSummary{}, e
	}
	for rows.Next() {
		var key, raw string
		if e = rows.Scan(&key, &raw); e != nil {
			rows.Close()
			return MediaManifestSummary{}, e
		}
		p, e := decode(raw)
		if e != nil {
			rows.Close()
			return MediaManifestSummary{}, e
		}
		for index, value := range values(p["media"]) {
			entry, _ := value.(map[string]any)
			snapshot := snapshotMedia(a.Vault, "record:"+key, index, entry, p)
			if prior, ok := seen[snapshot.Path]; ok && prior.SHA256 != "" && snapshot.Path != "" && snapshot.Size == prior.Size && snapshot.ModifiedAt == prior.ModifiedAt {
				snapshot.SHA256 = prior.SHA256
			} else if snapshot.Available && snapshot.Size <= hashBudget {
				snapshot.SHA256, e = mediaHash(ctx, snapshot.Path)
				if e != nil {
					rows.Close()
					return MediaManifestSummary{}, e
				}
				hashBudget -= snapshot.Size
				info, statErr := os.Stat(snapshot.Path)
				if statErr != nil || info.Size() != snapshot.Size || info.ModTime().UTC().Format(time.RFC3339Nano) != snapshot.ModifiedAt {
					snapshot.Available = false
					snapshot.Reason = "original changed while hashing"
					snapshot.SHA256 = ""
				}
			}
			if snapshot.Path != "" {
				seen[snapshot.Path] = snapshot
			}
			m.Entries = append(m.Entries, snapshot)
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return MediaManifestSummary{}, e
	}
	if e = tx.Commit(); e != nil {
		return MediaManifestSummary{}, e
	}
	if e = saveMediaManifest(path, m); e != nil {
		return MediaManifestSummary{}, e
	}
	return mediaManifestSummary(m), nil
}

// LoadMediaManifest atomically publishes an immutable catalog. Serving validates captured
// realpath/size/mtime; changed originals are unavailable until owner reconciliation.
func (a *Archive) LoadMediaManifest(path string) (MediaManifestSummary, error) {
	raw, e := os.ReadFile(path)
	if e != nil {
		return MediaManifestSummary{}, e
	}
	var m MediaManifest
	if e = json.Unmarshal(raw, &m); e != nil {
		return MediaManifestSummary{}, e
	}
	if m.Version != 1 {
		return MediaManifestSummary{}, errors.New("unsupported media manifest")
	}
	catalog := &mediaCatalog{IDs: map[string]MediaSnapshot{}, Loaded: true}
	for _, entry := range m.Entries {
		catalog.IDs[entry.ID] = entry
	}
	a.catalog.Store(catalog)
	return mediaManifestSummary(m), nil
}

// Each record describes its own version, even when multiple entries share a path.
func (snapshot MediaSnapshot) current() bool {
	if !snapshot.Available || snapshot.Path == "" {
		return false
	}
	info, e := os.Stat(snapshot.Path)
	return e == nil && info.Mode().IsRegular() && info.Size() == snapshot.Size && info.ModTime().UTC().Format(time.RFC3339Nano) == snapshot.ModifiedAt
}
