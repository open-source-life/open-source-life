package wiki

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/open-source-life/open-source-life/internal/media"
)

const (
	ConceptsMIME             = "application/vnd.tophatch.concepts"
	MaxConceptsFileBytes     = 64 << 20 // 64 MiB max .concepts/.concept archive read
	maxConceptsEntryBytes    = 32 << 20 // 32 MiB max single ZIP entry read
	maxConceptsStrokes       = 100000
	maxConceptsDecodeDepth   = 64
	conceptsDefaultWidth     = 2.0
	conceptsTransformEpsilon = 1e-4
)

// ConceptsDrawing is a unified representation of a TopHatch Concepts file,
// supporting both Android/Windows (.concepts, MessagePack tree.pack) and
// iOS/iPadOS (.concept, binary plist Strokes.plist), plus embedded thumbnails.
type ConceptsDrawing struct {
	Format     string           `json:"format"` // "messagepack" | "plist" | "thumbnail"
	Background string           `json:"background,omitempty"`
	Thumbnail  string           `json:"thumbnail,omitempty"`
	CreatedAt  string           `json:"created_at,omitempty"`
	ModifiedAt string           `json:"modified_at,omitempty"`
	LayerCount int              `json:"layer_count,omitempty"`
	Strokes    []ConceptsStroke `json:"strokes"`
	Images     []ConceptsImage  `json:"images,omitempty"`
	Texts      []ConceptsText   `json:"texts,omitempty"`
}

// ConceptsStroke is a single vector stroke in Concepts bottom-left coordinates.
// Points is a flat [x0, y0, x1, y1, ...] coordinate list for compact serialization.
type ConceptsStroke struct {
	Points    []float64  `json:"points"`
	Width     float64    `json:"width"`
	Color     string     `json:"color"`
	Closed    bool       `json:"closed,omitempty"`
	Transform *[6]float64 `json:"transform,omitempty"` // [a, b, c, d, tx, ty]
}

// ConceptsImage is an embedded raster image placed on the Concepts canvas.
type ConceptsImage struct {
	UUID      string     `json:"uuid"`
	Resource  string     `json:"resource"`
	X         float64    `json:"x"`
	Y         float64    `json:"y"`
	Width     float64    `json:"width"`
	Height    float64    `json:"height"`
	Transform *[6]float64 `json:"transform,omitempty"`
}

// ConceptsText is a text label placed on the Concepts canvas.
type ConceptsText struct {
	Text      string     `json:"text"`
	X         float64    `json:"x"`
	Y         float64    `json:"y"`
	Color     string     `json:"color,omitempty"`
	FontSize  float64    `json:"font_size,omitempty"`
	Transform *[6]float64 `json:"transform,omitempty"`
}

// IsConceptsPath reports whether relPath has a .concepts or .concept extension.
func IsConceptsPath(relPath string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(relPath)))
	return ext == ".concepts" || ext == ".concept"
}

// IsConceptsFile reports whether a file path or MIME type represents a Concepts drawing.
func IsConceptsFile(mimeType, relPath string) bool {
	if IsConceptsPath(relPath) {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	return low == ConceptsMIME || low == "application/x-concepts"
}

// ParseConceptsBytes parses a raw .concepts / .concept ZIP payload.
func ParseConceptsBytes(data []byte) (*ConceptsDrawing, error) {
	return ParseConcepts(bytes.NewReader(data), int64(len(data)))
}

// ParseConcepts parses a .concepts / .concept ZIP archive into a unified ConceptsDrawing.
func ParseConcepts(r io.ReaderAt, size int64) (*ConceptsDrawing, error) {
	if size <= 0 {
		return nil, errors.New("empty concepts archive")
	}
	if size > MaxConceptsFileBytes {
		return nil, fmt.Errorf("concepts archive exceeds %d byte limit", MaxConceptsFileBytes)
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("invalid concepts archive: %w", err)
	}

	var (
		treeFile     *zip.File
		strokesFile  *zip.File
		metaJSONFile *zip.File
		thumbName    string
	)
	entries := make(map[string]*zip.File)
	entriesLower := make(map[string]string)

	for _, f := range zr.File {
		clean := cleanZipEntryName(f.Name)
		if clean == "" {
			continue
		}
		low := strings.ToLower(clean)
		entries[clean] = f
		entriesLower[low] = clean
		switch low {
		case "tree.pack":
			treeFile = f
		case "strokes.plist":
			strokesFile = f
		case "metadata.json":
			metaJSONFile = f
		case "thumb.jpg", "thumb.jpeg", "thumb.png", "thumbnail.jpg", "thumbnail.jpeg", "thumbnail.png":
			if thumbName == "" {
				thumbName = clean
			}
		}
	}

	drawing := &ConceptsDrawing{
		Thumbnail: thumbName,
		Strokes:   []ConceptsStroke{},
	}

	if metaJSONFile != nil {
		if raw, rerr := readZipEntryBounded(metaJSONFile, 1<<20); rerr == nil {
			var meta struct {
				BackgroundSolidColor string `json:"backgroundSolidColor"`
				CreationTime         string `json:"creationTime"`
				ModificationTime     string `json:"modificationTime"`
			}
			if json.Unmarshal(raw, &meta) == nil {
				drawing.Background = strings.TrimSpace(meta.BackgroundSolidColor)
				drawing.CreatedAt = strings.TrimSpace(meta.CreationTime)
				drawing.ModifiedAt = strings.TrimSpace(meta.ModificationTime)
			}
		}
	}

	var parseErr error
	if treeFile != nil {
		raw, rerr := readZipEntryBounded(treeFile, maxConceptsEntryBytes)
		if rerr != nil {
			parseErr = fmt.Errorf("read tree.pack: %w", rerr)
		} else if err := parseConceptsMessagePack(raw, drawing); err != nil {
			parseErr = err
		} else {
			drawing.Format = "messagepack"
		}
	} else if strokesFile != nil {
		raw, rerr := readZipEntryBounded(strokesFile, maxConceptsEntryBytes)
		if rerr != nil {
			parseErr = fmt.Errorf("read Strokes.plist: %w", rerr)
		} else if err := parseConceptsPlist(raw, drawing, entriesLower); err != nil {
			parseErr = err
		} else {
			drawing.Format = "plist"
		}
	}

	if drawing.Format == "" {
		if drawing.Thumbnail != "" {
			drawing.Format = "thumbnail"
		} else if parseErr != nil {
			return nil, parseErr
		} else {
			return nil, errors.New("concepts archive missing tree.pack, Strokes.plist, and thumbnail")
		}
	}

	return drawing, nil
}

// OpenConceptsResource extracts a safe preview thumbnail or imported image from a
// .concepts / .concept ZIP archive.
func OpenConceptsResource(data []byte, resourcePath string) ([]byte, string, error) {
	want := normalizeConceptsResourcePath(resourcePath)
	if want == "" {
		return nil, "", errors.New("invalid concepts resource path")
	}
	if len(data) > MaxConceptsFileBytes {
		return nil, "", fmt.Errorf("concepts archive exceeds %d byte limit", MaxConceptsFileBytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", fmt.Errorf("invalid concepts archive: %w", err)
	}
	for _, f := range zr.File {
		clean := cleanZipEntryName(f.Name)
		if clean == want || strings.EqualFold(clean, want) {
			raw, err := readZipEntryBounded(f, maxConceptsEntryBytes)
			if err != nil {
				return nil, "", err
			}
			prefix := raw
			if len(prefix) > 512 {
				prefix = prefix[:512]
			}
			mimeType := media.DetectMIME(media.Metadata{Name: path.Base(clean)}, prefix)
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}
			return raw, mimeType, nil
		}
	}
	return nil, "", errors.New("concepts resource not found")
}

// ExtractConceptsThumbnail returns the embedded thumbnail image bytes and MIME type if present.
func ExtractConceptsThumbnail(data []byte) ([]byte, string, string, error) {
	if len(data) > MaxConceptsFileBytes {
		return nil, "", "", fmt.Errorf("concepts archive exceeds %d byte limit", MaxConceptsFileBytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", "", fmt.Errorf("invalid concepts archive: %w", err)
	}
	for _, f := range zr.File {
		clean := cleanZipEntryName(f.Name)
		switch strings.ToLower(clean) {
		case "thumb.jpg", "thumb.jpeg", "thumb.png", "thumbnail.jpg", "thumbnail.jpeg", "thumbnail.png":
			raw, err := readZipEntryBounded(f, maxConceptsEntryBytes)
			if err != nil {
				return nil, "", "", err
			}
			prefix := raw
			if len(prefix) > 512 {
				prefix = prefix[:512]
			}
			mimeType := media.DetectMIME(media.Metadata{Name: path.Base(clean)}, prefix)
			return raw, mimeType, clean, nil
		}
	}
	return nil, "", "", errors.New("concepts thumbnail not found")
}

func normalizeConceptsResourcePath(raw string) string {
	clean := cleanZipEntryName(raw)
	if clean == "" {
		return ""
	}
	low := strings.ToLower(clean)
	switch low {
	case "thumb.jpg", "thumb.jpeg", "thumb.png", "thumbnail.jpg", "thumbnail.jpeg", "thumbnail.png":
		return clean
	}
	if strings.HasPrefix(low, "importedimages/") || strings.HasPrefix(low, "resources/") {
		return clean
	}
	return ""
}

// PlainText returns searchable text extracted from a Concepts drawing.
func (d *ConceptsDrawing) PlainText() string {
	if d == nil {
		return ""
	}
	var b strings.Builder
	for _, t := range d.Texts {
		if s := strings.TrimSpace(t.Text); s != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(s)
		}
	}
	return b.String()
}

// Markdown renders a concise summary of the Concepts drawing for MCP fetch.
func (d *ConceptsDrawing) Markdown(name string) string {
	title := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if title == "" {
		title = "Concepts Drawing"
	}
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "- Format: Concepts (`%s`)\n", d.Format)
	fmt.Fprintf(&b, "- Strokes: %d\n", len(d.Strokes))
	if d.LayerCount > 0 {
		fmt.Fprintf(&b, "- Layers: %d\n", d.LayerCount)
	}
	if len(d.Images) > 0 {
		fmt.Fprintf(&b, "- Embedded images: %d\n", len(d.Images))
	}
	if d.Background != "" {
		fmt.Fprintf(&b, "- Background: `%s`\n", d.Background)
	}
	if d.Thumbnail != "" {
		b.WriteString("- Visual preview: available via `get_wiki_file_content`\n")
	}
	if len(d.Texts) > 0 {
		b.WriteString("\n## Text\n\n")
		for _, t := range d.Texts {
			if s := strings.TrimSpace(t.Text); s != "" {
				b.WriteString("- ")
				b.WriteString(strings.ReplaceAll(s, "\n", " "))
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

// --- Shared geometry helpers ---

func formatConceptsColor(r, g, b, a float64) string {
	clamp := func(v float64) float64 {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0
		}
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	ri := int(math.Round(clamp(r) * 255))
	gi := int(math.Round(clamp(g) * 255))
	bi := int(math.Round(clamp(b) * 255))
	ac := clamp(a)
	if ac >= 0.999 {
		return fmt.Sprintf("#%02x%02x%02x", ri, gi, bi)
	}
	return fmt.Sprintf("rgba(%d,%d,%d,%.3f)", ri, gi, bi, ac)
}

func decodeConceptsTransform64(buf []byte) *[6]float64 {
	if len(buf) < 64 {
		return nil
	}
	f32 := func(off int) float64 {
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[off : off+4])))
	}
	t := [6]float64{
		f32(0),  // a
		f32(4),  // b
		f32(16), // c
		f32(20), // d
		f32(48), // tx
		f32(52), // ty
	}
	for _, v := range t {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
	}
	if math.Abs(t[0]-1) < conceptsTransformEpsilon &&
		math.Abs(t[1]) < conceptsTransformEpsilon &&
		math.Abs(t[2]) < conceptsTransformEpsilon &&
		math.Abs(t[3]-1) < conceptsTransformEpsilon &&
		math.Abs(t[4]) < conceptsTransformEpsilon &&
		math.Abs(t[5]) < conceptsTransformEpsilon {
		return nil
	}
	return &t
}

func roundCoord(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

// --- Zero-dependency MessagePack decoder for Android/Windows .concepts (tree.pack) ---

type msgpackExt struct {
	Type int8
	Data []byte
}

type msgpackReader struct {
	data []byte
	pos  int
}

func (r *msgpackReader) readByte() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, io.ErrUnexpectedEOF
	}
	b := r.data[r.pos]
	r.pos++
	return b, nil
}

func (r *msgpackReader) readBytes(n int) ([]byte, error) {
	if n < 0 || r.pos+n > len(r.data) {
		return nil, io.ErrUnexpectedEOF
	}
	out := r.data[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *msgpackReader) readU16() (uint16, error) {
	b, err := r.readBytes(2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b), nil
}

func (r *msgpackReader) readU32() (uint32, error) {
	b, err := r.readBytes(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b), nil
}

func (r *msgpackReader) readU64() (uint64, error) {
	b, err := r.readBytes(8)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(b), nil
}

func (r *msgpackReader) decode(depth int) (any, error) {
	if depth > maxConceptsDecodeDepth {
		return nil, errors.New("msgpack nesting limit exceeded")
	}
	tag, err := r.readByte()
	if err != nil {
		return nil, err
	}
	switch {
	case tag <= 0x7f:
		return int64(tag), nil
	case tag >= 0xe0:
		return int64(int8(tag)), nil
	case tag >= 0x80 && tag <= 0x8f:
		return r.decodeMap(int(tag&0x0f), depth+1)
	case tag >= 0x90 && tag <= 0x9f:
		return r.decodeArray(int(tag&0x0f), depth+1)
	case tag >= 0xa0 && tag <= 0xbf:
		b, err := r.readBytes(int(tag & 0x1f))
		return string(b), err
	}

	switch tag {
	case 0xc0:
		return nil, nil
	case 0xc2:
		return false, nil
	case 0xc3:
		return true, nil
	case 0xc4: // bin 8
		n, err := r.readByte()
		if err != nil {
			return nil, err
		}
		return r.readBytes(int(n))
	case 0xc5: // bin 16
		n, err := r.readU16()
		if err != nil {
			return nil, err
		}
		return r.readBytes(int(n))
	case 0xc6: // bin 32
		n, err := r.readU32()
		if err != nil {
			return nil, err
		}
		return r.readBytes(int(n))
	case 0xc7: // ext 8
		n, err := r.readByte()
		if err != nil {
			return nil, err
		}
		return r.decodeExt(int(n))
	case 0xc8: // ext 16
		n, err := r.readU16()
		if err != nil {
			return nil, err
		}
		return r.decodeExt(int(n))
	case 0xc9: // ext 32
		n, err := r.readU32()
		if err != nil {
			return nil, err
		}
		return r.decodeExt(int(n))
	case 0xca: // float32
		u, err := r.readU32()
		return float64(math.Float32frombits(u)), err
	case 0xcb: // float64
		u, err := r.readU64()
		return math.Float64frombits(u), err
	case 0xcc: // uint8
		b, err := r.readByte()
		return int64(b), err
	case 0xcd: // uint16
		u, err := r.readU16()
		return int64(u), err
	case 0xce: // uint32
		u, err := r.readU32()
		return int64(u), err
	case 0xcf: // uint64
		u, err := r.readU64()
		return u, err
	case 0xd0: // int8
		b, err := r.readByte()
		return int64(int8(b)), err
	case 0xd1: // int16
		u, err := r.readU16()
		return int64(int16(u)), err
	case 0xd2: // int32
		u, err := r.readU32()
		return int64(int32(u)), err
	case 0xd3: // int64
		u, err := r.readU64()
		return int64(u), err
	case 0xd4: // fixext 1
		return r.decodeExt(1)
	case 0xd5: // fixext 2
		return r.decodeExt(2)
	case 0xd6: // fixext 4
		return r.decodeExt(4)
	case 0xd7: // fixext 8
		return r.decodeExt(8)
	case 0xd8: // fixext 16
		return r.decodeExt(16)
	case 0xd9: // str 8
		n, err := r.readByte()
		if err != nil {
			return nil, err
		}
		b, err := r.readBytes(int(n))
		return string(b), err
	case 0xda: // str 16
		n, err := r.readU16()
		if err != nil {
			return nil, err
		}
		b, err := r.readBytes(int(n))
		return string(b), err
	case 0xdb: // str 32
		n, err := r.readU32()
		if err != nil {
			return nil, err
		}
		b, err := r.readBytes(int(n))
		return string(b), err
	case 0xdc: // array 16
		n, err := r.readU16()
		if err != nil {
			return nil, err
		}
		return r.decodeArray(int(n), depth+1)
	case 0xdd: // array 32
		n, err := r.readU32()
		if err != nil {
			return nil, err
		}
		return r.decodeArray(int(n), depth+1)
	case 0xde: // map 16
		n, err := r.readU16()
		if err != nil {
			return nil, err
		}
		return r.decodeMap(int(n), depth+1)
	case 0xdf: // map 32
		n, err := r.readU32()
		if err != nil {
			return nil, err
		}
		return r.decodeMap(int(n), depth+1)
	default:
		return nil, fmt.Errorf("unknown msgpack tag 0x%02x", tag)
	}
}

func (r *msgpackReader) decodeExt(n int) (msgpackExt, error) {
	t, err := r.readByte()
	if err != nil {
		return msgpackExt{}, err
	}
	b, err := r.readBytes(n)
	if err != nil {
		return msgpackExt{}, err
	}
	return msgpackExt{Type: int8(t), Data: b}, nil
}

func (r *msgpackReader) decodeArray(n, depth int) ([]any, error) {
	if n > len(r.data)-r.pos {
		return nil, io.ErrUnexpectedEOF
	}
	out := make([]any, n)
	for i := 0; i < n; i++ {
		v, err := r.decode(depth)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (r *msgpackReader) decodeMap(n, depth int) (map[string]any, error) {
	if n > len(r.data)-r.pos {
		return nil, io.ErrUnexpectedEOF
	}
	out := make(map[string]any, n)
	for i := 0; i < n; i++ {
		k, err := r.decode(depth)
		if err != nil {
			return nil, err
		}
		v, err := r.decode(depth)
		if err != nil {
			return nil, err
		}
		out[fmt.Sprint(k)] = v
	}
	return out, nil
}

func asInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case uint64:
		return int64(x), true
	case float64:
		return int64(x), true
	default:
		return 0, false
	}
}

func asFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	default:
		return 0, false
	}
}

func parseConceptsMessagePack(raw []byte, drawing *ConceptsDrawing) error {
	mr := &msgpackReader{data: raw}
	val, err := mr.decode(0)
	if err != nil {
		return fmt.Errorf("decode tree.pack: %w", err)
	}
	top, ok := val.([]any)
	if !ok || len(top) < 2 {
		return errors.New("invalid tree.pack root structure")
	}
	rootData, ok := top[1].([]any)
	if !ok || len(rootData) <= 4 {
		return errors.New("invalid tree.pack rootData")
	}
	layers, ok := rootData[4].([]any)
	if !ok {
		return errors.New("invalid tree.pack layers")
	}
	drawing.LayerCount = len(layers)

	for _, layerAny := range layers {
		layer, ok := layerAny.([]any)
		if !ok || len(layer) < 3 {
			continue
		}
		items, ok := layer[2].([]any)
		if !ok {
			continue
		}
		collectMsgPackStrokes(items, drawing, 0)
	}
	return nil
}

func collectMsgPackStrokes(items []any, drawing *ConceptsDrawing, depth int) {
	if depth > 20 || len(drawing.Strokes) >= maxConceptsStrokes {
		return
	}
	for _, itemAny := range items {
		if len(drawing.Strokes) >= maxConceptsStrokes {
			return
		}
		item, ok := itemAny.([]any)
		if !ok || len(item) < 2 {
			continue
		}
		tag, ok := asInt64(item[0])
		if !ok {
			continue
		}
		if tag == 4 {
			if st, ok := parseMsgPackStrokeItem(item); ok {
				drawing.Strokes = append(drawing.Strokes, st)
				continue
			}
		}
		// Recurse into grouped items (e.g. group containers inside a layer).
		if len(item) >= 3 {
			if sub, ok := item[2].([]any); ok {
				collectMsgPackStrokes(sub, drawing, depth+1)
			}
		}
	}
}

func parseMsgPackStrokeItem(item []any) (ConceptsStroke, bool) {
	content, ok := item[1].([]any)
	if !ok || len(content) < 2 {
		return ConceptsStroke{}, false
	}
	strokeData, ok := content[1].([]any)
	if !ok || len(strokeData) <= 17 {
		return ConceptsStroke{}, false
	}
	kind, ok := asInt64(strokeData[0])
	if !ok || kind != 6 {
		return ConceptsStroke{}, false
	}
	ptsBuf, ok := strokeData[17].([]byte)
	if !ok || len(ptsBuf) < 16 {
		return ConceptsStroke{}, false
	}

	const pointSize = 16
	count := len(ptsBuf) / pointSize
	points := make([]float64, 0, count*2)
	for i := 0; i < count; i++ {
		off := i * pointSize
		x := float64(math.Float32frombits(binary.LittleEndian.Uint32(ptsBuf[off : off+4])))
		y := float64(math.Float32frombits(binary.LittleEndian.Uint32(ptsBuf[off+4 : off+8])))
		if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
			continue
		}
		points = append(points, roundCoord(x), roundCoord(y))
	}
	if len(points) < 2 {
		return ConceptsStroke{}, false
	}

	width := conceptsDefaultWidth
	if w, ok := asFloat64(strokeData[3]); ok && w > 0 && !math.IsNaN(w) && !math.IsInf(w, 0) {
		width = roundCoord(w)
	}
	closed, _ := strokeData[5].(bool)

	color := "#000000"
	var transform *[6]float64
	if brushData, ok := strokeData[1].([]any); ok {
		color, transform = extractMsgPackBrush(brushData)
	}

	return ConceptsStroke{
		Points:    points,
		Width:     width,
		Color:     color,
		Closed:    closed,
		Transform: transform,
	}, true
}

func extractMsgPackBrush(brushData []any) (string, *[6]float64) {
	color := "#000000"
	var transform *[6]float64

	if len(brushData) > 1 {
		if l1, ok := brushData[1].([]any); ok && len(l1) > 1 {
			if l2, ok := l1[1].([]any); ok && len(l2) > 1 {
				if l3, ok := l2[1].([]any); ok && len(l3) > 2 {
					alpha := 1.0
					if len(l3) > 3 {
						if a, ok := asFloat64(l3[3]); ok {
							alpha = a
						}
					}
					if ext, ok := l3[2].(msgpackExt); ok && len(ext.Data) == 16 {
						r := float64(math.Float32frombits(binary.LittleEndian.Uint32(ext.Data[0:4])))
						g := float64(math.Float32frombits(binary.LittleEndian.Uint32(ext.Data[4:8])))
						b := float64(math.Float32frombits(binary.LittleEndian.Uint32(ext.Data[8:12])))
						a := float64(math.Float32frombits(binary.LittleEndian.Uint32(ext.Data[12:16]))) * alpha
						color = formatConceptsColor(r, g, b, a)
					}
				}
			}
		}
	}
	if len(brushData) > 7 {
		if ext, ok := brushData[7].(msgpackExt); ok && len(ext.Data) == 64 {
			transform = decodeConceptsTransform64(ext.Data)
		}
	}
	return color, transform
}

// --- Zero-dependency Apple Binary Plist (bplist00) decoder for iOS .concept (Strokes.plist) ---

type plistUID uint64

func parseBinaryPlist(data []byte) (any, error) {
	if len(data) < 40 || string(data[:8]) != "bplist00" {
		return nil, errors.New("not a bplist00 binary plist")
	}
	trailer := data[len(data)-32:]
	offsetIntSize := int(trailer[6])
	objectRefSize := int(trailer[7])
	numObjects := binary.BigEndian.Uint64(trailer[8:16])
	topObject := binary.BigEndian.Uint64(trailer[16:24])
	offsetTableOffset := binary.BigEndian.Uint64(trailer[24:32])

	if offsetIntSize < 1 || offsetIntSize > 8 || objectRefSize < 1 || objectRefSize > 8 {
		return nil, errors.New("invalid bplist trailer sizes")
	}
	if numObjects == 0 || numObjects > 1000000 || topObject >= numObjects {
		return nil, errors.New("invalid bplist object count")
	}
	tableEnd := offsetTableOffset + numObjects*uint64(offsetIntSize)
	if offsetTableOffset < 8 || tableEnd > uint64(len(data)-32) {
		return nil, errors.New("invalid bplist offset table bounds")
	}

	readBEUint := func(buf []byte) uint64 {
		var v uint64
		for _, b := range buf {
			v = (v << 8) | uint64(b)
		}
		return v
	}

	offsets := make([]uint64, numObjects)
	for i := uint64(0); i < numObjects; i++ {
		off := offsetTableOffset + i*uint64(offsetIntSize)
		offsets[i] = readBEUint(data[off : off+uint64(offsetIntSize)])
	}

	cache := make([]any, numObjects)
	decoded := make([]bool, numObjects)

	var decodeObj func(idx uint64, depth int) (any, error)
	decodeLength := func(pos int, info byte) (int, int, error) {
		if info != 0x0f {
			return int(info), pos, nil
		}
		if pos >= len(data) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		marker := data[pos]
		pos++
		if marker>>4 != 0x01 {
			return 0, 0, errors.New("expected bplist int length marker")
		}
		nbytes := 1 << (marker & 0x0f)
		if nbytes > 8 || pos+nbytes > len(data) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		val := int(readBEUint(data[pos : pos+nbytes]))
		return val, pos + nbytes, nil
	}

	decodeObj = func(idx uint64, depth int) (any, error) {
		if idx >= numObjects {
			return nil, errors.New("bplist object ref out of range")
		}
		if decoded[idx] {
			return cache[idx], nil
		}
		if depth > maxConceptsDecodeDepth {
			return nil, errors.New("bplist nesting limit exceeded")
		}
		off := int(offsets[idx])
		if off < 8 || off >= len(data)-32 {
			return nil, errors.New("bplist object offset out of range")
		}
		marker := data[off]
		objType := marker >> 4
		objInfo := marker & 0x0f
		pos := off + 1

		var (
			val any
			err error
		)
		switch objType {
		case 0x0: // null / bool
			switch objInfo {
			case 0x00:
				val = nil
			case 0x08:
				val = false
			case 0x09:
				val = true
			}
		case 0x1: // int
			nbytes := 1 << objInfo
			if nbytes > 8 || pos+nbytes > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			u := readBEUint(data[pos : pos+nbytes])
			if nbytes == 8 {
				val = int64(u)
			} else {
				val = int64(u)
			}
		case 0x2: // real
			nbytes := 1 << objInfo
			if pos+nbytes > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			switch nbytes {
			case 4:
				val = float64(math.Float32frombits(binary.BigEndian.Uint32(data[pos : pos+4])))
			case 8:
				val = math.Float64frombits(binary.BigEndian.Uint64(data[pos : pos+8]))
			default:
				return nil, errors.New("unsupported bplist float size")
			}
		case 0x3: // date (8-byte float64)
			if pos+8 > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			val = math.Float64frombits(binary.BigEndian.Uint64(data[pos : pos+8]))
		case 0x4: // data
			n, next, lerr := decodeLength(pos, objInfo)
			if lerr != nil || n < 0 || next+n > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			val = data[next : next+n]
		case 0x5: // ASCII string
			n, next, lerr := decodeLength(pos, objInfo)
			if lerr != nil || n < 0 || next+n > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			val = string(data[next : next+n])
		case 0x6: // UTF-16BE string
			n, next, lerr := decodeLength(pos, objInfo)
			if lerr != nil || n < 0 || next+n*2 > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			units := make([]uint16, n)
			for i := 0; i < n; i++ {
				units[i] = binary.BigEndian.Uint16(data[next+i*2 : next+i*2+2])
			}
			val = string(utf16.Decode(units))
		case 0x8: // UID
			nbytes := int(objInfo) + 1
			if nbytes > 8 || pos+nbytes > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			val = plistUID(readBEUint(data[pos : pos+nbytes]))
		case 0xa, 0xc: // array / set
			n, next, lerr := decodeLength(pos, objInfo)
			if lerr != nil || n < 0 || next+n*objectRefSize > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			arr := make([]any, n)
			for i := 0; i < n; i++ {
				ref := readBEUint(data[next+i*objectRefSize : next+(i+1)*objectRefSize])
				arr[i], err = decodeObj(ref, depth+1)
				if err != nil {
					return nil, err
				}
			}
			val = arr
		case 0xd: // dict
			n, next, lerr := decodeLength(pos, objInfo)
			if lerr != nil || n < 0 || next+n*2*objectRefSize > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			dict := make(map[string]any, n)
			valsOff := next + n*objectRefSize
			for i := 0; i < n; i++ {
				kref := readBEUint(data[next+i*objectRefSize : next+(i+1)*objectRefSize])
				vref := readBEUint(data[valsOff+i*objectRefSize : valsOff+(i+1)*objectRefSize])
				kval, kerr := decodeObj(kref, depth+1)
				if kerr != nil {
					return nil, kerr
				}
				vval, verr := decodeObj(vref, depth+1)
				if verr != nil {
					return nil, verr
				}
				dict[fmt.Sprint(kval)] = vval
			}
			val = dict
		default:
			return nil, fmt.Errorf("unsupported bplist object type 0x%x", objType)
		}

		cache[idx] = val
		decoded[idx] = true
		return val, nil
	}

	return decodeObj(topObject, 0)
}

func parseConceptsPlist(raw []byte, drawing *ConceptsDrawing, entriesLower map[string]string) error {
	topAny, err := parseBinaryPlist(raw)
	if err != nil {
		return err
	}
	topDict, ok := topAny.(map[string]any)
	if !ok {
		return errors.New("invalid Strokes.plist root")
	}
	objects, ok := topDict["$objects"].([]any)
	if !ok {
		return errors.New("Strokes.plist missing $objects")
	}
	topMap, ok := topDict["$top"].(map[string]any)
	if !ok {
		return errors.New("Strokes.plist missing $top")
	}
	resolve := func(v any) any {
		if uid, ok := v.(plistUID); ok && int(uid) < len(objects) {
			return objects[uid]
		}
		return v
	}

	root, ok := resolve(topMap["root"]).(map[string]any)
	if !ok {
		return errors.New("Strokes.plist missing root object")
	}
	groupLayer, ok := resolve(root["rootGroupLayers"]).(map[string]any)
	if !ok {
		return errors.New("Strokes.plist missing rootGroupLayers")
	}
	groupItems, ok := resolve(groupLayer["NS.objects"]).([]any)
	if !ok {
		return errors.New("Strokes.plist missing group layers NS.objects")
	}
	drawing.LayerCount = len(groupItems)

	for _, layerRef := range groupItems {
		layerObj, ok := resolve(layerRef).(map[string]any)
		if !ok {
			continue
		}
		subContainer, ok := resolve(layerObj["groupItems"]).(map[string]any)
		if !ok {
			continue
		}
		subItems, ok := resolve(subContainer["NS.objects"]).([]any)
		if !ok {
			continue
		}
		for _, itemRef := range subItems {
			obj, ok := resolve(itemRef).(map[string]any)
			if !ok {
				continue
			}
			// 1. Imported image item
			if img, ok := extractPlistImage(obj, resolve, entriesLower); ok {
				drawing.Images = append(drawing.Images, img)
				continue
			}
			// 2. Text item (if present)
			if txt, ok := extractPlistText(obj, resolve); ok {
				drawing.Texts = append(drawing.Texts, txt)
				continue
			}
			// 3. Vector stroke
			if len(drawing.Strokes) < maxConceptsStrokes {
				if st, ok := extractPlistStroke(obj, resolve); ok {
					drawing.Strokes = append(drawing.Strokes, st)
				}
			}
		}
	}
	return nil
}

func parseCGSize(s string) (float64, float64, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return 0, 0, false
	}
	parts := strings.Split(s[1:len(s)-1], ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	h, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func extractPlistImage(obj map[string]any, resolve func(any) any, entriesLower map[string]string) (ConceptsImage, bool) {
	idRef, exists := obj["imageIdentifier"]
	if !exists {
		return ConceptsImage{}, false
	}
	uuid, ok := resolve(idRef).(string)
	if !ok || strings.TrimSpace(uuid) == "" {
		return ConceptsImage{}, false
	}
	var resPath string
	for _, ext := range []string{"jpeg", "jpg", "png", "gif", "webp"} {
		if hit, found := entriesLower["importedimages/"+strings.ToLower(uuid)+"."+ext]; found {
			resPath = hit
			break
		}
	}
	if resPath == "" {
		return ConceptsImage{}, false
	}
	w, h := 100.0, 100.0
	if sizeStr, ok := resolve(obj["size"]).(string); ok {
		if pw, ph, ok := parseCGSize(sizeStr); ok {
			w, h = pw, ph
		}
	}
	var transform *[6]float64
	if tb, ok := resolve(obj["diSavedTransform"]).([]byte); ok {
		transform = decodeConceptsTransform64(tb)
	}
	x, y := 0.0, 0.0
	if transform != nil {
		x, y = transform[4], transform[5]
	}
	return ConceptsImage{
		UUID:      uuid,
		Resource:  resPath,
		X:         roundCoord(x),
		Y:         roundCoord(y),
		Width:     roundCoord(w),
		Height:    roundCoord(h),
		Transform: transform,
	}, true
}

func extractPlistText(obj map[string]any, resolve func(any) any) (ConceptsText, bool) {
	raw, exists := obj["text"]
	if !exists {
		return ConceptsText{}, false
	}
	s, ok := resolve(raw).(string)
	if !ok || strings.TrimSpace(s) == "" {
		return ConceptsText{}, false
	}
	var transform *[6]float64
	if tb, ok := resolve(obj["diSavedTransform"]).([]byte); ok {
		transform = decodeConceptsTransform64(tb)
	}
	x, y := 0.0, 0.0
	if transform != nil {
		x, y = transform[4], transform[5]
	}
	return ConceptsText{
		Text:      strings.TrimSpace(s),
		X:         roundCoord(x),
		Y:         roundCoord(y),
		Transform: transform,
	}, true
}

func extractPlistStroke(obj map[string]any, resolve func(any) any) (ConceptsStroke, bool) {
	var points []float64
	for _, field := range []string{"strokePoints45", "strokePointsNonOptionalAngles"} {
		if ref, ok := obj[field]; ok {
			if blob, ok := resolve(ref).([]byte); ok && len(blob) >= 16 {
				count := len(blob) / 16
				points = make([]float64, 0, count*2)
				for i := 0; i < count; i++ {
					off := i * 16
					x := float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[off : off+4])))
					y := float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[off+4 : off+8])))
					if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
						continue
					}
					points = append(points, roundCoord(x), roundCoord(y))
				}
				if len(points) >= 2 {
					break
				}
			}
		}
	}
	if len(points) < 2 {
		if kpContainer, ok := resolve(obj["keyPoints"]).(map[string]any); ok {
			if kpList, ok := resolve(kpContainer["NS.objects"]).([]any); ok {
				for _, kpRef := range kpList {
					if kp, ok := resolve(kpRef).(map[string]any); ok {
						if gl, ok := resolve(kp["glPosition"]).([]byte); ok && len(gl) == 8 {
							x := float64(math.Float32frombits(binary.LittleEndian.Uint32(gl[0:4])))
							y := float64(math.Float32frombits(binary.LittleEndian.Uint32(gl[4:8])))
							if !math.IsNaN(x) && !math.IsInf(x, 0) && !math.IsNaN(y) && !math.IsInf(y, 0) {
								points = append(points, roundCoord(x), roundCoord(y))
							}
						}
					}
				}
			}
		}
	}
	if len(points) < 2 {
		return ConceptsStroke{}, false
	}

	width := conceptsDefaultWidth
	color := "#000000"
	if bp, ok := resolve(obj["brushProperties"]).(map[string]any); ok {
		if w, ok := asFloat64(resolve(bp["brushWidth"])); ok && w > 0 && !math.IsNaN(w) && !math.IsInf(w, 0) {
			width = roundCoord(w)
		}
		if col, ok := resolve(bp["brushColor"]).(map[string]any); ok {
			r, _ := asFloat64(resolve(col["UIRed"]))
			g, _ := asFloat64(resolve(col["UIGreen"]))
			b, _ := asFloat64(resolve(col["UIBlue"]))
			a := 1.0
			if av, ok := asFloat64(resolve(col["UIAlpha"])); ok {
				a = av
			}
			color = formatConceptsColor(r, g, b, a)
		}
	}
	var transform *[6]float64
	if tb, ok := resolve(obj["diSavedTransform"]).([]byte); ok {
		transform = decodeConceptsTransform64(tb)
	}
	closed, _ := resolve(obj["closed"]).(bool)

	return ConceptsStroke{
		Points:    points,
		Width:     width,
		Color:     color,
		Closed:    closed,
		Transform: transform,
	}, true
}
