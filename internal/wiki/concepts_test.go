package wiki_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/wiki"
)

// Minimal MessagePack encoder helper for building synthetic .concepts fixtures in tests.
type mpBuf struct{ bytes.Buffer }

func (m *mpBuf) fixArray(n int) { m.WriteByte(byte(0x90 | n)) }
func (m *mpBuf) fixInt(v byte)  { m.WriteByte(v) }
func (m *mpBuf) boolVal(v bool) {
	if v {
		m.WriteByte(0xc3)
	} else {
		m.WriteByte(0xc2)
	}
}
func (m *mpBuf) float32Val(v float32) {
	m.WriteByte(0xca)
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], math.Float32bits(v))
	m.Write(b[:])
}
func (m *mpBuf) bin(data []byte) {
	m.WriteByte(0xc4)
	m.WriteByte(byte(len(data)))
	m.Write(data)
}
func (m *mpBuf) ext(typ int8, data []byte) {
	m.WriteByte(0xc7)
	m.WriteByte(byte(len(data)))
	m.WriteByte(byte(typ))
	m.Write(data)
}

func sampleMessagePackConcepts(t *testing.T) []byte {
	t.Helper()
	// 16-byte RGBA color (0.2, 0.4, 0.8, 1.0)
	colorBuf := make([]byte, 16)
	binary.LittleEndian.PutUint32(colorBuf[0:4], math.Float32bits(0.2))
	binary.LittleEndian.PutUint32(colorBuf[4:8], math.Float32bits(0.4))
	binary.LittleEndian.PutUint32(colorBuf[8:12], math.Float32bits(0.8))
	binary.LittleEndian.PutUint32(colorBuf[12:16], math.Float32bits(1.0))

	// 64-byte 4x4 column-major transform with translation (15, 25)
	txBuf := make([]byte, 64)
	binary.LittleEndian.PutUint32(txBuf[0:4], math.Float32bits(1))
	binary.LittleEndian.PutUint32(txBuf[20:24], math.Float32bits(1))
	binary.LittleEndian.PutUint32(txBuf[40:44], math.Float32bits(1))
	binary.LittleEndian.PutUint32(txBuf[48:52], math.Float32bits(15))
	binary.LittleEndian.PutUint32(txBuf[52:56], math.Float32bits(25))
	binary.LittleEndian.PutUint32(txBuf[60:64], math.Float32bits(1))

	// 2 stroke points (16 bytes each): (10, 20) -> (110, 80)
	ptsBuf := make([]byte, 32)
	binary.LittleEndian.PutUint32(ptsBuf[0:4], math.Float32bits(10))
	binary.LittleEndian.PutUint32(ptsBuf[4:8], math.Float32bits(20))
	binary.LittleEndian.PutUint32(ptsBuf[16:20], math.Float32bits(110))
	binary.LittleEndian.PutUint32(ptsBuf[20:24], math.Float32bits(80))

	// Build tree.pack: [1, [0,0,0,0, [ [1, 0, [ [4, [0, strokeData]] ]] ]]]
	var mp mpBuf
	mp.fixArray(2)
	mp.fixInt(1) // version
	mp.fixArray(5)
	mp.fixInt(0)
	mp.fixInt(0)
	mp.fixInt(0)
	mp.fixInt(0)
	// layers (1 layer)
	mp.fixArray(1)
	mp.fixArray(3)
	mp.fixInt(1) // layerType
	mp.fixInt(0) // layerInfo
	// layer items (1 stroke item)
	mp.fixArray(1)
	mp.fixArray(2)
	mp.fixInt(4) // stroke item tag
	mp.fixArray(2)
	mp.fixInt(0)
	// strokeData (18 elements, indices 0..17)
	mp.WriteByte(0xdc) // array16
	mp.Write([]byte{0, 18})
	mp.fixInt(6) // [0] stroke kind
	// [1] brushInfo (8 elements)
	mp.fixArray(8)
	mp.fixInt(0)
	mp.fixArray(2) // level1
	mp.fixInt(0)
	mp.fixArray(4) // level2
	mp.fixInt(0)
	mp.fixArray(4) // level3
	mp.fixInt(0)
	mp.fixInt(0)
	mp.ext(4, colorBuf) // [2] color
	mp.float32Val(0.5)  // [3] alpha multiplier
	mp.fixInt(0)
	mp.float32Val(4.0) // brushWidth
	mp.fixInt(0)       // brushInfo[2]
	mp.fixInt(0)       // brushInfo[3]
	mp.fixInt(0)       // brushInfo[4]
	mp.fixInt(0)       // brushInfo[5]
	mp.fixInt(0)       // brushInfo[6]
	mp.ext(7, txBuf)   // brushInfo[7] transform
	mp.fixInt(2)       // [2]
	mp.float32Val(3.5) // [3] displayWidth
	mp.fixInt(0)       // [4]
	mp.boolVal(true)   // [5] closed
	for i := 6; i < 17; i++ {
		mp.fixInt(0)
	}
	mp.bin(ptsBuf) // [17] points

	// Minimal JPEG header bytes for thumb.jpg
	jpgBytes := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	metaJSON := `{"backgroundSolidColor":"#F9F9F9","creationTime":"2026-12-30T10:00:00Z"}`

	return buildTestZip(t, map[string][]byte{
		"metadata.json": []byte(metaJSON),
		"tree.pack":     mp.Bytes(),
		"thumb.jpg":     jpgBytes,
	})
}

func TestParseConceptsMessagePackAndStore(t *testing.T) {
	raw := sampleMessagePackConcepts(t)
	d, err := wiki.ParseConceptsBytes(raw)
	if err != nil {
		t.Fatalf("ParseConceptsBytes failed: %v", err)
	}
	if d.Format != "messagepack" || d.Background != "#F9F9F9" || d.Thumbnail != "thumb.jpg" || d.LayerCount != 1 {
		t.Fatalf("unexpected drawing header: %+v", d)
	}
	if len(d.Strokes) != 1 {
		t.Fatalf("strokes = %d, want 1", len(d.Strokes))
	}
	st := d.Strokes[0]
	if len(st.Points) != 4 || st.Points[0] != 10 || st.Points[3] != 80 || st.Width != 3.5 || !st.Closed {
		t.Fatalf("unexpected stroke: %+v", st)
	}
	if !strings.HasPrefix(st.Color, "rgba(51,102,204,0.5") {
		t.Fatalf("unexpected color: %q", st.Color)
	}
	if st.Transform == nil || st.Transform[4] != 15 || st.Transform[5] != 25 {
		t.Fatalf("unexpected transform: %+v", st.Transform)
	}

	// Thumbnail and resource extraction enforce safe boundaries.
	thumbData, thumbMIME, thumbName, err := wiki.ExtractConceptsThumbnail(raw)
	if err != nil || len(thumbData) == 0 || thumbMIME != "image/jpeg" || thumbName != "thumb.jpg" {
		t.Fatalf("ExtractConceptsThumbnail failed: mime=%q name=%q err=%v", thumbMIME, thumbName, err)
	}
	for _, bad := range []string{"tree.pack", "metadata.json", "../etc/passwd"} {
		if _, _, err := wiki.OpenConceptsResource(raw, bad); err == nil {
			t.Fatalf("expected OpenConceptsResource to reject %q", bad)
		}
	}

	// Wiki store writes .concepts with standard MIME and populates Bases metadata.
	ctx := context.Background()
	ks, _, _ := openTestStore(t)
	entry, err := ks.WriteFile(ctx, "Sketches/Plan.concepts", bytes.NewReader(raw), "")
	if err != nil {
		t.Fatal(err)
	}
	if entry.MIME != wiki.ConceptsMIME {
		t.Fatalf("MIME = %q, want %q", entry.MIME, wiki.ConceptsMIME)
	}
	tree, err := ks.ListTree(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	ks.PopulateMetadata(ctx, &tree, "")
	var found *wiki.FileEntry
	for i := range tree.Items {
		if tree.Items[i].Path == "Sketches/Plan.concepts" {
			found = &tree.Items[i]
		}
	}
	if found == nil || found.Properties["type"] != "concepts" || found.Properties["strokes"] != 1 {
		t.Fatalf("unexpected concepts metadata: %+v", found)
	}
}

func TestParseConceptsThumbnailFallback(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	raw := buildTestZip(t, map[string][]byte{
		"Thumb.png": pngBytes,
	})
	d, err := wiki.ParseConceptsBytes(raw)
	if err != nil {
		t.Fatalf("thumbnail fallback failed: %v", err)
	}
	if d.Format != "thumbnail" || d.Thumbnail != "Thumb.png" {
		t.Fatalf("unexpected fallback drawing: %+v", d)
	}
}

func TestParseRealConceptsFilesIfPresent(t *testing.T) {
	dir := os.Getenv("OSL_TEST_CONCEPTS_DIR")
	if dir == "" {
		t.Skip("set OSL_TEST_CONCEPTS_DIR to run real Concepts file smoke test")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !wiki.IsConceptsPath(e.Name()) {
			continue
		}
		raw, err := os.ReadFile(dir + "/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		d, err := wiki.ParseConceptsBytes(raw)
		if err != nil {
			t.Fatalf("ParseConceptsBytes(%s) failed: %v", e.Name(), err)
		}
		if len(d.Strokes) == 0 && d.Thumbnail == "" {
			t.Fatalf("%s parsed with 0 strokes and no thumbnail", e.Name())
		}
		t.Logf("OK %s: format=%s bg=%q thumb=%q layers=%d strokes=%d images=%d texts=%d",
			e.Name(), d.Format, d.Background, d.Thumbnail, d.LayerCount, len(d.Strokes), len(d.Images), len(d.Texts))
	}
}
