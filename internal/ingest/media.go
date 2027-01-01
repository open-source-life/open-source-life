package ingest

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
)

// MediaLocations resolves only media references that exist on a stored record.
// Additional roots must be configured by the owner, never supplied in HTTP paths.
var permittedMediaExtensions = map[string]bool{".mp4": true, ".mov": true, ".m4v": true, ".webm": true, ".mp3": true, ".m4a": true, ".wav": true, ".ogg": true, ".opus": true, ".flac": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true, ".pdf": true, ".svg": true, ".ico": true, ".bmp": true, ".tiff": true, ".tif": true, ".avif": true, ".tgs": true, ".vcard": true, ".xmind": true, ".concepts": true, ".concept": true}

type MediaFile struct {
	Media model.Media
	Path  string
}

func mediaID(recordID string, index int, target string) string {
	return "archive-media." + base64.RawURLEncoding.EncodeToString([]byte(recordID)) + "." + strconv.Itoa(index) + "." + hash(target)[:16]
}

// Parse the fragment before decoding. A %23 in a file URL belongs to the name.
func localMediaPath(target string) string {
	if strings.HasPrefix(target, "file://") {
		u, err := url.Parse(target)
		if err != nil {
			return ""
		}
		return u.Path
	}
	path, _, _ := strings.Cut(target, "#")
	return path
}

func mediaMIME(ext string) string {
	switch ext {
	case ".xmind":
		return "application/vnd.xmind.workbook"
	case ".concepts", ".concept":
		return "application/vnd.tophatch.concepts"
	}
	if value := mime.TypeByExtension(ext); value != "" {
		return value
	}
	return "application/octet-stream"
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

func (a *Archive) mediaFromProjection(recordID string, p model.Object) []model.Media {
	out := []model.Media{}
	values, _ := p["media"].([]any)
	for i, value := range values {
		m, _ := value.(map[string]any)
		target := str(m, "target")
		if target == "" {
			continue
		}
		id := mediaID(recordID, i, target)
		item := model.Media{ID: id, Name: str(m, "label"), URL: "/api/v1/media/" + url.PathEscape(id)}
		u, e := url.Parse(target)
		if e == nil && (u.Scheme == "https" || u.Scheme == "http") {
			item.MIME = mediaMIME(strings.ToLower(filepath.Ext(u.Path)))
			item.Remote = true
			item.URL = target
		} else {
			item.MIME = mediaMIME(strings.ToLower(filepath.Ext(localMediaPath(target))))
			if _, size, err := a.resolveMediaPath(target, p); err == nil {
				item.Local = true
				item.Size = strconv.FormatInt(size, 10)
			}
		}
		out = append(out, item)
	}
	return out
}

func (a *Archive) resolveMediaPath(target string, p model.Object) (string, int64, error) {
	if strings.ContainsRune(target, 0) {
		return "", 0, ErrNotFound
	}
	for _, candidate := range candidateMediaPaths(a.Vault, target, p) {
		real, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			continue
		}
		ext := strings.ToLower(filepath.Ext(real))
		if !permittedMediaExtensions[ext] {
			continue
		}
		roots := append([]string{filepath.Join(a.Vault, "Data")}, a.MediaRoots...)
		for _, root := range roots {
			base, e := filepath.EvalSymlinks(root)
			if e != nil {
				continue
			}
			relative, e := filepath.Rel(base, real)
			if e == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				if info, err := os.Stat(real); err == nil && info.Mode().IsRegular() {
					return real, info.Size(), nil
				}
				break
			}
		}
	}
	return "", 0, ErrNotFound
}

func (a *Archive) MediaLocation(ctx context.Context, id string) (MediaFile, error) {
	parts := strings.Split(id, ".")
	if len(parts) != 4 || parts[0] != "archive-media" {
		return MediaFile{}, ErrNotFound
	}
	raw, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return MediaFile{}, ErrNotFound
	}
	index, e := strconv.Atoi(parts[2])
	if e != nil || index < 0 {
		return MediaFile{}, ErrNotFound
	}
	r, e := a.Record(ctx, string(raw), "")
	if e != nil {
		return MediaFile{}, e
	}
	values, _ := r.Payload["media"].([]any)
	if index >= len(values) {
		return MediaFile{}, ErrNotFound
	}
	v, _ := values[index].(map[string]any)
	target := str(v, "target")
	if id != mediaID(r.ID, index, target) {
		return MediaFile{}, ErrNotFound
	}
	path, _, e := a.resolveMediaPath(target, r.Payload)
	if e != nil {
		return MediaFile{}, e
	}
	for _, m := range r.Media {
		if m.ID == id {
			return MediaFile{Media: m, Path: path}, nil
		}
	}
	return MediaFile{}, ErrNotFound
}

// ResolveRecordMediaPath resolves an already-loaded record's media attachment
// without re-querying Records.sqlite.
func (a *Archive) ResolveRecordMediaPath(r model.Record, mediaIDValue string) (string, error) {
	values, _ := r.Payload["media"].([]any)
	for index, raw := range values {
		v, _ := raw.(map[string]any)
		target := str(v, "target")
		if target == "" {
			continue
		}
		if mediaIDValue != mediaID(r.ID, index, target) {
			continue
		}
		path, _, err := a.resolveMediaPath(target, r.Payload)
		return path, err
	}
	return "", ErrNotFound
}

func (a *Archive) transcriptionsDB() (*sql.DB, error) {
	a.transcriptionsMu.Lock()
	defer a.transcriptionsMu.Unlock()
	if a.transcriptions != nil {
		return a.transcriptions, nil
	}
	path := filepath.Join(a.Vault, "Data", "Transcriptions.sqlite")
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := openPointPool(path)
	if err != nil {
		return nil, err
	}
	a.transcriptions = db
	return db, nil
}

// CachedTranscript reads already-created content. It never starts conversion,
// transcription, model calls, or other work while serving a public request.
func (a *Archive) CachedTranscript(ctx context.Context, mediaPath string) (model.Object, error) {
	db, err := a.transcriptionsDB()
	if err != nil {
		return nil, err
	}
	var text, segments, language, modelName string
	var summary *string
	err = db.QueryRowContext(ctx, `SELECT t.text,t.segments,t.language,t.model,s.text FROM media m JOIN transcripts t ON t.digest=m.digest LEFT JOIN summaries s ON s.digest=t.digest AND s.status IN ('complete','done') WHERE m.path IN (?,?) AND t.status IN ('complete','done')`, mediaPath, strings.TrimPrefix(mediaPath, a.Vault+string(filepath.Separator))).Scan(&text, &segments, &language, &modelName, &summary)
	if err != nil {
		return nil, fmt.Errorf("cached transcript: %w", err)
	}
	o := model.Object{"text": text, "segments_json": segments, "language": language, "model": modelName}
	if summary != nil {
		o["summary"] = *summary
	}
	return o, nil
}
