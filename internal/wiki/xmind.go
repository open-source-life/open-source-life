package wiki

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/open-source-life/open-source-life/internal/media"
)

const (
	XMindMIME             = "application/vnd.xmind.workbook"
	MaxXMindFileBytes     = 32 << 20 // 32 MiB max .xmind archive read
	maxXMindContentBytes  = 16 << 20 // 16 MiB max decompressed content.json / content.xml
	maxXMindResourceBytes = 16 << 20 // 16 MiB max embedded image resource
	maxXMindDepth         = 64
	maxXMindTopics        = 50000
)

// XMindWorkbook is a normalized, format-agnostic representation of an .xmind archive
// (supporting both modern content.json and legacy XMind 6/7/8 content.xml).
type XMindWorkbook struct {
	Sheets []XMindSheet `json:"sheets"`
}

// XMindSheet represents one tab/canvas in an XMind workbook.
type XMindSheet struct {
	ID            string              `json:"id"`
	Title         string              `json:"title"`
	RootTopic     XMindTopic          `json:"root_topic"`
	Relationships []XMindRelationship `json:"relationships,omitempty"`
}

// XMindTopic represents a topic node in an XMind sheet.
type XMindTopic struct {
	ID       string       `json:"id"`
	Title    string       `json:"title"`
	Notes    string       `json:"notes,omitempty"`
	Href     string       `json:"href,omitempty"`
	Labels   []string     `json:"labels,omitempty"`
	Markers  []string     `json:"markers,omitempty"`
	Image    string       `json:"image,omitempty"`
	Kind     string       `json:"kind,omitempty"` // "", "detached", "callout", "summary"
	Children []XMindTopic `json:"children,omitempty"`
}

// XMindRelationship represents a cross-topic link inside a sheet.
type XMindRelationship struct {
	ID    string `json:"id,omitempty"`
	End1  string `json:"end1"`
	End2  string `json:"end2"`
	Title string `json:"title,omitempty"`
}

// IsXMindPath reports whether a wiki path or filename has an .xmind extension.
func IsXMindPath(relPath string) bool {
	return strings.EqualFold(path.Ext(strings.TrimSpace(relPath)), ".xmind")
}

// IsXMindFile reports whether a file path or MIME type represents an XMind workbook.
func IsXMindFile(mimeType, relPath string) bool {
	if IsXMindPath(relPath) {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	return low == XMindMIME || low == "application/x-xmind"
}

// ParseXMindBytes parses a raw .xmind ZIP payload into a normalized XMindWorkbook.
func ParseXMindBytes(data []byte) (*XMindWorkbook, error) {
	return ParseXMind(bytes.NewReader(data), int64(len(data)))
}

// ParseXMind parses an .xmind ZIP archive from r into a normalized XMindWorkbook.
func ParseXMind(r io.ReaderAt, size int64) (*XMindWorkbook, error) {
	if size <= 0 {
		return nil, errors.New("empty xmind archive")
	}
	if size > MaxXMindFileBytes {
		return nil, fmt.Errorf("xmind archive exceeds %d byte limit", MaxXMindFileBytes)
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("invalid xmind archive: %w", err)
	}

	var jsonFile, xmlFile *zip.File
	resources := make(map[string]bool)
	for _, f := range zr.File {
		clean := cleanZipEntryName(f.Name)
		if clean == "" {
			continue
		}
		resources[clean] = true
		switch strings.ToLower(clean) {
		case "content.json":
			jsonFile = f
		case "content.xml":
			xmlFile = f
		}
	}

	if jsonFile != nil {
		raw, err := readZipEntryBounded(jsonFile, maxXMindContentBytes)
		if err != nil {
			return nil, fmt.Errorf("read content.json: %w", err)
		}
		wb, err := parseXMindJSON(raw, resources)
		if err == nil && len(wb.Sheets) > 0 {
			return wb, nil
		}
		if xmlFile == nil {
			return nil, err
		}
	}
	if xmlFile != nil {
		raw, err := readZipEntryBounded(xmlFile, maxXMindContentBytes)
		if err != nil {
			return nil, fmt.Errorf("read content.xml: %w", err)
		}
		return parseXMindXML(raw, resources)
	}
	return nil, errors.New("xmind archive missing content.json and content.xml")
}

// OpenXMindResource extracts an embedded asset (such as resources/<hash>.png)
// from an .xmind ZIP archive and returns its bytes and detected MIME type.
func OpenXMindResource(data []byte, resourcePath string) ([]byte, string, error) {
	want := normalizeXMindResourcePath(resourcePath)
	if want == "" {
		return nil, "", errors.New("invalid xmind resource path")
	}
	if len(data) > MaxXMindFileBytes {
		return nil, "", fmt.Errorf("xmind archive exceeds %d byte limit", MaxXMindFileBytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", fmt.Errorf("invalid xmind archive: %w", err)
	}
	for _, f := range zr.File {
		clean := cleanZipEntryName(f.Name)
		if clean == want || strings.EqualFold(clean, want) {
			raw, err := readZipEntryBounded(f, maxXMindResourceBytes)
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
	return nil, "", errors.New("xmind resource not found")
}

func cleanZipEntryName(name string) string {
	s := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"), "/")
	if s == "" || strings.ContainsRune(s, '\x00') {
		return ""
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	return cleaned
}

func normalizeXMindResourcePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "xap:") {
		s = s[4:]
	}
	s = strings.TrimPrefix(s, "./")
	clean := cleanZipEntryName(s)
	if clean == "" {
		return ""
	}
	lowClean := strings.ToLower(clean)
	if !strings.HasPrefix(lowClean, "resources/") && !strings.HasPrefix(lowClean, "thumbnails/") {
		return ""
	}
	return clean
}

func readZipEntryBounded(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("entry %q exceeds %d byte limit", f.Name, limit)
	}
	return data, nil
}

func sanitizeXMindHref(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "mailto:") {
		return s
	}
	// Reject active URI schemes (javascript:, data:, vbscript:, file:, etc.).
	if idx := strings.IndexByte(low, ':'); idx > 0 {
		return ""
	}
	return s
}

var htmlTagRe = regexp.MustCompile(`<[^>]*>`)

func stripHTMLText(raw string) string {
	if raw == "" {
		return ""
	}
	s := strings.ReplaceAll(raw, "<br>", "\n")
	s = strings.ReplaceAll(s, "<br/>", "\n")
	s = strings.ReplaceAll(s, "<br />", "\n")
	s = strings.ReplaceAll(s, "</p>", "\n")
	s = strings.ReplaceAll(s, "</div>", "\n")
	s = strings.ReplaceAll(s, "</li>", "\n")
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

// --- Modern XMind content.json parser ---

type xmindJSONSheet struct {
	ID            string            `json:"id"`
	Title         string            `json:"title"`
	RootTopic     xmindJSONTopic    `json:"rootTopic"`
	Relationships []xmindJSONRel    `json:"relationships"`
}

type xmindJSONRel struct {
	ID     string `json:"id"`
	End1ID string `json:"end1Id"`
	End2ID string `json:"end2Id"`
	Title  string `json:"title"`
}

type xmindJSONTopic struct {
	ID       string             `json:"id"`
	Title    string             `json:"title"`
	Href     string             `json:"href"`
	Labels   []string           `json:"labels"`
	Markers  []xmindJSONMarker  `json:"markers"`
	Notes    *xmindJSONNotes    `json:"notes"`
	Image    *xmindJSONImage    `json:"image"`
	Children *xmindJSONChildren `json:"children"`
}

type xmindJSONMarker struct {
	MarkerID string `json:"markerId"`
}

type xmindJSONImage struct {
	Src string `json:"src"`
}

type xmindJSONNotes struct {
	Plain    *xmindJSONNoteContent `json:"plain"`
	RealHTML *xmindJSONNoteContent `json:"realHTML"`
	Ops      *xmindJSONNoteOps     `json:"ops"`
}

type xmindJSONNoteContent struct {
	Content string `json:"content"`
}

type xmindJSONNoteOps struct {
	Ops []struct {
		Insert any `json:"insert"`
	} `json:"ops"`
}

type xmindJSONChildren struct {
	Attached []xmindJSONTopic `json:"attached"`
	Detached []xmindJSONTopic `json:"detached"`
	Callout  []xmindJSONTopic `json:"callout"`
	Summary  []xmindJSONTopic `json:"summary"`
}

func parseXMindJSON(raw []byte, resources map[string]bool) (*XMindWorkbook, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("empty content.json")
	}
	var rawSheets []xmindJSONSheet
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &rawSheets); err != nil {
			return nil, fmt.Errorf("decode content.json: %w", err)
		}
	} else {
		var single xmindJSONSheet
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, fmt.Errorf("decode content.json: %w", err)
		}
		rawSheets = []xmindJSONSheet{single}
	}

	counter := 0
	wb := &XMindWorkbook{Sheets: make([]XMindSheet, 0, len(rawSheets))}
	for i, rs := range rawSheets {
		id := strings.TrimSpace(rs.ID)
		if id == "" {
			id = fmt.Sprintf("sheet-%d", i+1)
		}
		root := convertJSONTopic(rs.RootTopic, "", 0, &counter, resources)
		title := strings.TrimSpace(rs.Title)
		if title == "" {
			title = root.Title
		}
		if title == "" {
			title = fmt.Sprintf("Sheet %d", i+1)
		}
		var rels []XMindRelationship
		for _, r := range rs.Relationships {
			e1 := strings.TrimSpace(r.End1ID)
			e2 := strings.TrimSpace(r.End2ID)
			if e1 == "" || e2 == "" {
				continue
			}
			rels = append(rels, XMindRelationship{
				ID:    strings.TrimSpace(r.ID),
				End1:  e1,
				End2:  e2,
				Title: strings.TrimSpace(r.Title),
			})
		}
		wb.Sheets = append(wb.Sheets, XMindSheet{
			ID:            id,
			Title:         title,
			RootTopic:     root,
			Relationships: rels,
		})
	}
	return wb, nil
}

func extractJSONNotes(n *xmindJSONNotes) string {
	if n == nil {
		return ""
	}
	if n.Plain != nil && strings.TrimSpace(n.Plain.Content) != "" {
		return strings.TrimSpace(strings.ReplaceAll(n.Plain.Content, "\r\n", "\n"))
	}
	if n.Ops != nil && len(n.Ops.Ops) > 0 {
		var b strings.Builder
		for _, op := range n.Ops.Ops {
			if s, ok := op.Insert.(string); ok {
				b.WriteString(s)
			}
		}
		if out := strings.TrimSpace(strings.ReplaceAll(b.String(), "\r\n", "\n")); out != "" {
			return out
		}
	}
	if n.RealHTML != nil && strings.TrimSpace(n.RealHTML.Content) != "" {
		return stripHTMLText(n.RealHTML.Content)
	}
	return ""
}

func convertJSONTopic(t xmindJSONTopic, kind string, depth int, counter *int, resources map[string]bool) XMindTopic {
	*counter++
	id := strings.TrimSpace(t.ID)
	if id == "" {
		id = fmt.Sprintf("topic-%d", *counter)
	}
	out := XMindTopic{
		ID:    id,
		Title: strings.TrimSpace(t.Title),
		Notes: extractJSONNotes(t.Notes),
		Href:  sanitizeXMindHref(t.Href),
		Kind:  kind,
	}
	for _, lbl := range t.Labels {
		if s := strings.TrimSpace(lbl); s != "" {
			out.Labels = append(out.Labels, s)
		}
	}
	for _, m := range t.Markers {
		if s := strings.TrimSpace(m.MarkerID); s != "" {
			out.Markers = append(out.Markers, s)
		}
	}
	if t.Image != nil {
		if img := normalizeXMindResourcePath(t.Image.Src); img != "" && resources[img] {
			out.Image = img
		}
	}
	if t.Children != nil && depth < maxXMindDepth && *counter < maxXMindTopics {
		appendGroup := func(list []xmindJSONTopic, childKind string) {
			for _, child := range list {
				if *counter >= maxXMindTopics {
					return
				}
				out.Children = append(out.Children, convertJSONTopic(child, childKind, depth+1, counter, resources))
			}
		}
		appendGroup(t.Children.Attached, "")
		appendGroup(t.Children.Callout, "callout")
		appendGroup(t.Children.Summary, "summary")
		appendGroup(t.Children.Detached, "detached")
	}
	return out
}

// --- Legacy XMind 6/7/8 content.xml parser ---

type xmindXMLContent struct {
	Sheets []xmindXMLSheet `xml:"sheet"`
}

type xmindXMLSheet struct {
	ID            string         `xml:"id,attr"`
	Title         string         `xml:"title"`
	RootTopic     xmindXMLTopic  `xml:"topic"`
	Relationships []xmindXMLRel  `xml:"relationships>relationship"`
}

type xmindXMLRel struct {
	ID    string `xml:"id,attr"`
	End1  string `xml:"end1,attr"`
	End2  string `xml:"end2,attr"`
	Title string `xml:"title"`
}

type xmindXMLTopic struct {
	ID       string             `xml:"id,attr"`
	Attrs    []xml.Attr         `xml:",any,attr"`
	Title    string             `xml:"title"`
	Notes    *xmindXMLNotes     `xml:"notes"`
	Labels   []string           `xml:"labels>label"`
	Markers  []xmindXMLMarker   `xml:"marker-refs>marker-ref"`
	Images   []xmindXMLImg      `xml:"img"`
	Children []xmindXMLTopics   `xml:"children>topics"`
}

type xmindXMLNotes struct {
	Plain string `xml:"plain"`
	HTML  struct {
		Inner string `xml:",innerxml"`
	} `xml:"html"`
}

type xmindXMLMarker struct {
	MarkerID string `xml:"marker-id,attr"`
}

type xmindXMLImg struct {
	Attrs []xml.Attr `xml:",any,attr"`
}

type xmindXMLTopics struct {
	Type   string          `xml:"type,attr"`
	Topics []xmindXMLTopic `xml:"topic"`
}

func parseXMindXML(raw []byte, resources map[string]bool) (*XMindWorkbook, error) {
	var doc xmindXMLContent
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode content.xml: %w", err)
	}
	if len(doc.Sheets) == 0 {
		return nil, errors.New("content.xml contains no sheets")
	}

	counter := 0
	wb := &XMindWorkbook{Sheets: make([]XMindSheet, 0, len(doc.Sheets))}
	for i, rs := range doc.Sheets {
		id := strings.TrimSpace(rs.ID)
		if id == "" {
			id = fmt.Sprintf("sheet-%d", i+1)
		}
		root := convertXMLTopic(rs.RootTopic, "", 0, &counter, resources)
		title := strings.TrimSpace(rs.Title)
		if title == "" {
			title = root.Title
		}
		if title == "" {
			title = fmt.Sprintf("Sheet %d", i+1)
		}
		var rels []XMindRelationship
		for _, r := range rs.Relationships {
			e1 := strings.TrimSpace(r.End1)
			e2 := strings.TrimSpace(r.End2)
			if e1 == "" || e2 == "" {
				continue
			}
			rels = append(rels, XMindRelationship{
				ID:    strings.TrimSpace(r.ID),
				End1:  e1,
				End2:  e2,
				Title: strings.TrimSpace(r.Title),
			})
		}
		wb.Sheets = append(wb.Sheets, XMindSheet{
			ID:            id,
			Title:         title,
			RootTopic:     root,
			Relationships: rels,
		})
	}
	return wb, nil
}

func attrByLocalName(attrs []xml.Attr, local string) string {
	for _, a := range attrs {
		if strings.EqualFold(a.Name.Local, local) {
			return a.Value
		}
	}
	return ""
}

func convertXMLTopic(t xmindXMLTopic, kind string, depth int, counter *int, resources map[string]bool) XMindTopic {
	*counter++
	id := strings.TrimSpace(t.ID)
	if id == "" {
		id = fmt.Sprintf("topic-%d", *counter)
	}
	var notes string
	if t.Notes != nil {
		if s := strings.TrimSpace(strings.ReplaceAll(t.Notes.Plain, "\r\n", "\n")); s != "" {
			notes = s
		} else if t.Notes.HTML.Inner != "" {
			notes = stripHTMLText(t.Notes.HTML.Inner)
		}
	}
	out := XMindTopic{
		ID:    id,
		Title: strings.TrimSpace(t.Title),
		Notes: notes,
		Href:  sanitizeXMindHref(attrByLocalName(t.Attrs, "href")),
		Kind:  kind,
	}
	for _, lbl := range t.Labels {
		if s := strings.TrimSpace(lbl); s != "" {
			out.Labels = append(out.Labels, s)
		}
	}
	for _, m := range t.Markers {
		if s := strings.TrimSpace(m.MarkerID); s != "" {
			out.Markers = append(out.Markers, s)
		}
	}
	for _, img := range t.Images {
		if src := normalizeXMindResourcePath(attrByLocalName(img.Attrs, "src")); src != "" && resources[src] {
			out.Image = src
			break
		}
	}
	if depth < maxXMindDepth && *counter < maxXMindTopics {
		for _, grp := range t.Children {
			childKind := ""
			switch strings.ToLower(strings.TrimSpace(grp.Type)) {
			case "detached", "callout", "summary":
				childKind = strings.ToLower(strings.TrimSpace(grp.Type))
			}
			for _, child := range grp.Topics {
				if *counter >= maxXMindTopics {
					return out
				}
				out.Children = append(out.Children, convertXMLTopic(child, childKind, depth+1, counter, resources))
			}
		}
	}
	return out
}

// --- Projections: Title, Labels, TopicCount, PlainText, Markdown ---

// Title returns the workbook's primary display title, falling back to fallback.
func (wb *XMindWorkbook) Title(fallback string) string {
	if wb != nil && len(wb.Sheets) > 0 {
		if t := strings.TrimSpace(wb.Sheets[0].RootTopic.Title); t != "" {
			return t
		}
		if t := strings.TrimSpace(wb.Sheets[0].Title); t != "" {
			return t
		}
	}
	return fallback
}

// TopicCount returns the total number of topics across all sheets.
func (wb *XMindWorkbook) TopicCount() int {
	if wb == nil {
		return 0
	}
	n := 0
	var walk func(t XMindTopic)
	walk = func(t XMindTopic) {
		n++
		for _, c := range t.Children {
			walk(c)
		}
	}
	for _, sh := range wb.Sheets {
		walk(sh.RootTopic)
	}
	return n
}

// Labels returns unique topic labels across all sheets in encounter order.
func (wb *XMindWorkbook) Labels() []string {
	if wb == nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	var walk func(t XMindTopic)
	walk = func(t XMindTopic) {
		for _, lbl := range t.Labels {
			clean := strings.TrimSpace(strings.TrimPrefix(lbl, "#"))
			if clean == "" {
				continue
			}
			key := strings.ToLower(clean)
			if !seen[key] {
				seen[key] = true
				out = append(out, clean)
			}
		}
		for _, c := range t.Children {
			walk(c)
		}
	}
	for _, sh := range wb.Sheets {
		walk(sh.RootTopic)
	}
	return out
}

// PlainText flattens all sheet titles, topics, labels, notes, and relationships for FTS/embeddings.
func (wb *XMindWorkbook) PlainText() string {
	if wb == nil || len(wb.Sheets) == 0 {
		return ""
	}
	var b strings.Builder
	writeLine := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s)
	}
	var walk func(t XMindTopic)
	walk = func(t XMindTopic) {
		writeLine(t.Title)
		if len(t.Labels) > 0 {
			writeLine(strings.Join(t.Labels, " "))
		}
		writeLine(t.Notes)
		for _, c := range t.Children {
			walk(c)
		}
	}
	for _, sh := range wb.Sheets {
		if !strings.EqualFold(strings.TrimSpace(sh.Title), strings.TrimSpace(sh.RootTopic.Title)) {
			writeLine(sh.Title)
		}
		walk(sh.RootTopic)
		for _, rel := range sh.Relationships {
			writeLine(rel.Title)
		}
	}
	return b.String()
}

// Markdown renders the workbook as a clean, readable Markdown outline suitable for
// AI agents (MCP fetch), section slicing, and text previews.
func (wb *XMindWorkbook) Markdown() string {
	if wb == nil || len(wb.Sheets) == 0 {
		return ""
	}
	var b strings.Builder

	formatTitle := func(t XMindTopic) string {
		title := t.Title
		if title == "" {
			title = "(untitled)"
		}
		title = strings.ReplaceAll(title, "\n", " ")
		if t.Href != "" {
			title = fmt.Sprintf("[%s](%s)", title, t.Href)
		}
		if t.Kind != "" {
			title = fmt.Sprintf("[%s] %s", t.Kind, title)
		}
		if len(t.Labels) > 0 {
			tags := make([]string, len(t.Labels))
			for i, l := range t.Labels {
				tags[i] = "`" + l + "`"
			}
			title += " " + strings.Join(tags, " ")
		}
		return title
	}

	writeNotes := func(indent, notes string) {
		if notes == "" {
			return
		}
		for _, line := range strings.Split(notes, "\n") {
			b.WriteString(indent)
			b.WriteString("> ")
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}

	writeImage := func(indent, img string) {
		if img == "" {
			return
		}
		b.WriteString(indent)
		b.WriteString("![image](xap:")
		b.WriteString(img)
		b.WriteString(")\n")
	}

	var writeBullets func(children []XMindTopic, depth int)
	writeBullets = func(children []XMindTopic, depth int) {
		indent := strings.Repeat("  ", depth)
		for _, child := range children {
			b.WriteString(indent)
			b.WriteString("- ")
			b.WriteString(formatTitle(child))
			b.WriteByte('\n')
			if child.Image != "" {
				writeImage(indent+"  ", child.Image)
			}
			if child.Notes != "" {
				writeNotes(indent+"  ", child.Notes)
			}
			if len(child.Children) > 0 {
				writeBullets(child.Children, depth+1)
			}
		}
	}

	for si, sh := range wb.Sheets {
		if si > 0 {
			b.WriteByte('\n')
		}
		if sh.Title != "" && !strings.EqualFold(strings.TrimSpace(sh.Title), strings.TrimSpace(sh.RootTopic.Title)) {
			b.WriteString("<!-- sheet: ")
			b.WriteString(strings.ReplaceAll(strings.TrimSpace(sh.Title), "-->", ""))
			b.WriteString(" -->\n")
		}
		b.WriteString("# ")
		b.WriteString(formatTitle(sh.RootTopic))
		b.WriteString("\n\n")
		if sh.RootTopic.Image != "" {
			writeImage("", sh.RootTopic.Image)
			b.WriteByte('\n')
		}
		if sh.RootTopic.Notes != "" {
			writeNotes("", sh.RootTopic.Notes)
			b.WriteByte('\n')
		}
		for _, child := range sh.RootTopic.Children {
			if child.Kind == "" && (len(child.Children) > 0 || child.Notes != "" || child.Image != "") {
				b.WriteString("## ")
				b.WriteString(formatTitle(child))
				b.WriteString("\n\n")
				if child.Image != "" {
					writeImage("", child.Image)
					b.WriteByte('\n')
				}
				if child.Notes != "" {
					writeNotes("", child.Notes)
					b.WriteByte('\n')
				}
				if len(child.Children) > 0 {
					writeBullets(child.Children, 0)
					b.WriteByte('\n')
				}
			} else {
				writeBullets([]XMindTopic{child}, 0)
			}
		}

		if len(sh.Relationships) > 0 {
			titles := make(map[string]string)
			var collectTitles func(t XMindTopic)
			collectTitles = func(t XMindTopic) {
				if t.ID != "" {
					titles[t.ID] = t.Title
				}
				for _, c := range t.Children {
					collectTitles(c)
				}
			}
			collectTitles(sh.RootTopic)

			b.WriteString("\n## Relationships\n\n")
			for _, rel := range sh.Relationships {
				a := titles[rel.End1]
				if a == "" {
					a = rel.End1
				}
				c := titles[rel.End2]
				if c == "" {
					c = rel.End2
				}
				b.WriteString("- ")
				b.WriteString(a)
				b.WriteString(" → ")
				b.WriteString(c)
				if rel.Title != "" {
					b.WriteString(": ")
					b.WriteString(rel.Title)
				}
				b.WriteByte('\n')
			}
		}
	}

	return strings.TrimRight(b.String(), "\n") + "\n"
}

// --- Markdown/JSON -> XMindWorkbook parser & ZIP archive encoder ---

var (
	reSheetComment = regexp.MustCompile(`^<!--\s*sheet:\s*(.+?)\s*-->$`)
	reXMindImgLine = regexp.MustCompile(`^!\[[^\]]*\]\(([^)\s]+)\)$`)
	reXMindKind    = regexp.MustCompile(`^\[(detached|callout|summary)\]\s+(.*)$`)
	reXMindLink    = regexp.MustCompile(`^\[([^\]]+)\]\(([^)\s]+)\)$`)
	reTrailingCode = regexp.MustCompile("^(.*?)\\s+`([^`]+)`$")
)

// ParseXMindContent parses either a Markdown outline (as emitted by XMindWorkbook.Markdown)
// or a JSON workbook payload into a normalized XMindWorkbook.
func ParseXMindContent(raw, fallbackTitle string) (*XMindWorkbook, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		title := strings.TrimSpace(fallbackTitle)
		if title == "" {
			title = "Untitled"
		}
		return &XMindWorkbook{
			Sheets: []XMindSheet{{
				ID:        "sheet-1",
				Title:     title,
				RootTopic: XMindTopic{ID: "topic-1", Title: title},
			}},
		}, nil
	}
	// Accept direct JSON (either normalized XMindWorkbook or raw XMind content.json).
	if trimmed[0] == '{' || trimmed[0] == '[' {
		var wb XMindWorkbook
		if trimmed[0] == '{' && json.Unmarshal([]byte(trimmed), &wb) == nil && len(wb.Sheets) > 0 {
			normalizeWorkbookIDs(&wb)
			return &wb, nil
		}
		if parsed, err := parseXMindJSON([]byte(trimmed), nil); err == nil && len(parsed.Sheets) > 0 {
			normalizeWorkbookIDs(parsed)
			return parsed, nil
		}
	}
	return parseXMindMarkdown(raw, fallbackTitle), nil
}

func parseTopicInline(raw string) XMindTopic {
	s := strings.TrimSpace(raw)
	var labelsRev []string
	for {
		m := reTrailingCode.FindStringSubmatch(s)
		if m == nil {
			break
		}
		if lbl := strings.TrimSpace(m[2]); lbl != "" {
			labelsRev = append(labelsRev, lbl)
		}
		s = strings.TrimSpace(m[1])
	}
	var labels []string
	for i := len(labelsRev) - 1; i >= 0; i-- {
		labels = append(labels, labelsRev[i])
	}

	var kind string
	if m := reXMindKind.FindStringSubmatch(s); m != nil {
		kind = strings.ToLower(m[1])
		s = strings.TrimSpace(m[2])
	}

	var href string
	if m := reXMindLink.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1])
		href = sanitizeXMindHref(m[2])
	}

	return XMindTopic{
		Title:  s,
		Href:   href,
		Labels: labels,
		Kind:   kind,
	}
}

func parseXMindMarkdown(md, fallbackTitle string) *XMindWorkbook {
	type node struct {
		topic    XMindTopic
		children []*node
	}
	type sheetBuilder struct {
		id         string
		title      string
		root       *node
		relLines   []string
	}

	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var sheets []*sheetBuilder
	var curSheet *sheetBuilder
	var headingStack []struct {
		level int
		n     *node
	}
	var bulletStack []struct {
		indent int
		n      *node
	}
	var lastNode *node
	var pendingSheetTitle string
	inRelationships := false
	topicSeq := 0

	newNode := func(t XMindTopic) *node {
		topicSeq++
		t.ID = fmt.Sprintf("topic-%d", topicSeq)
		return &node{topic: t}
	}
	ensureSheet := func(rootTopic XMindTopic) {
		sheetTitle := pendingSheetTitle
		pendingSheetTitle = ""
		if sheetTitle == "" {
			sheetTitle = rootTopic.Title
		}
		if sheetTitle == "" {
			sheetTitle = fmt.Sprintf("Sheet %d", len(sheets)+1)
		}
		root := newNode(rootTopic)
		curSheet = &sheetBuilder{
			id:    fmt.Sprintf("sheet-%d", len(sheets)+1),
			title: sheetTitle,
			root:  root,
		}
		sheets = append(sheets, curSheet)
		headingStack = []struct {
			level int
			n     *node
		}{{level: 1, n: root}}
		bulletStack = nil
		lastNode = root
		inRelationships = false
	}

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		if m := reSheetComment.FindStringSubmatch(trimmed); m != nil {
			pendingSheetTitle = strings.TrimSpace(m[1])
			continue
		}
		// ATX Heading (# .. ######)
		if strings.HasPrefix(trimmed, "#") {
			lvl := 0
			for lvl < len(trimmed) && lvl < 6 && trimmed[lvl] == '#' {
				lvl++
			}
			if lvl > 0 && lvl < len(trimmed) && trimmed[lvl] == ' ' {
				headingText := strings.TrimSpace(trimmed[lvl+1:])
				if lvl == 1 {
					ensureSheet(parseTopicInline(headingText))
					continue
				}
				if curSheet == nil {
					title := strings.TrimSpace(fallbackTitle)
					if title == "" {
						title = "Untitled"
					}
					ensureSheet(XMindTopic{Title: title})
				}
				if lvl == 2 && strings.EqualFold(headingText, "Relationships") {
					inRelationships = true
					bulletStack = nil
					lastNode = nil
					continue
				}
				inRelationships = false
				for len(headingStack) > 1 && headingStack[len(headingStack)-1].level >= lvl {
					headingStack = headingStack[:len(headingStack)-1]
				}
				parent := headingStack[len(headingStack)-1].n
				child := newNode(parseTopicInline(headingText))
				parent.children = append(parent.children, child)
				headingStack = append(headingStack, struct {
					level int
					n     *node
				}{level: lvl, n: child})
				bulletStack = nil
				lastNode = child
				continue
			}
		}

		// Relationship lines under ## Relationships
		if inRelationships {
			if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
				curSheet.relLines = append(curSheet.relLines, strings.TrimSpace(trimmed[2:]))
			}
			continue
		}

		// Notes blockquote (> ...)
		if strings.HasPrefix(trimmed, ">") {
			noteLine := strings.TrimPrefix(trimmed, ">")
			noteLine = strings.TrimPrefix(noteLine, " ")
			if lastNode != nil {
				if lastNode.topic.Notes != "" {
					lastNode.topic.Notes += "\n" + noteLine
				} else {
					lastNode.topic.Notes = noteLine
				}
			}
			continue
		}

		// Embedded resource image (![alt](xap:resources/...))
		if m := reXMindImgLine.FindStringSubmatch(trimmed); m != nil {
			if img := normalizeXMindResourcePath(m[1]); img != "" && lastNode != nil {
				lastNode.topic.Image = img
				continue
			}
		}

		// Bullet item (- / * / +)
		indent := 0
		for _, r := range rawLine {
			if r == ' ' {
				indent++
			} else if r == '\t' {
				indent += 2
			} else {
				break
			}
		}
		rest := strings.TrimLeft(rawLine, " \t")
		if len(rest) >= 2 && (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && rest[1] == ' ' {
			if curSheet == nil {
				title := strings.TrimSpace(fallbackTitle)
				if title == "" {
					title = "Untitled"
				}
				ensureSheet(XMindTopic{Title: title})
			}
			child := newNode(parseTopicInline(rest[2:]))
			for len(bulletStack) > 0 && bulletStack[len(bulletStack)-1].indent >= indent {
				bulletStack = bulletStack[:len(bulletStack)-1]
			}
			var parent *node
			if len(bulletStack) > 0 {
				parent = bulletStack[len(bulletStack)-1].n
			} else {
				parent = headingStack[len(headingStack)-1].n
			}
			parent.children = append(parent.children, child)
			bulletStack = append(bulletStack, struct {
				indent int
				n      *node
			}{indent: indent, n: child})
			lastNode = child
			continue
		}

		// Plain paragraph text attaches as note on the current node (or starts a root sheet).
		if lastNode == nil {
			ensureSheet(parseTopicInline(trimmed))
		} else {
			if lastNode.topic.Notes != "" {
				lastNode.topic.Notes += "\n" + trimmed
			} else {
				lastNode.topic.Notes = trimmed
			}
		}
	}

	if len(sheets) == 0 {
		title := strings.TrimSpace(fallbackTitle)
		if title == "" {
			title = "Untitled"
		}
		ensureSheet(XMindTopic{Title: title})
	}

	var toTopic func(n *node) XMindTopic
	toTopic = func(n *node) XMindTopic {
		t := n.topic
		if len(n.children) > 0 {
			t.Children = make([]XMindTopic, len(n.children))
			for i, c := range n.children {
				t.Children[i] = toTopic(c)
			}
		}
		return t
	}

	wb := &XMindWorkbook{Sheets: make([]XMindSheet, 0, len(sheets))}
	for _, sb := range sheets {
		root := toTopic(sb.root)
		var rels []XMindRelationship
		if len(sb.relLines) > 0 {
			idByTitle := make(map[string]string)
			var indexTitles func(t XMindTopic)
			indexTitles = func(t XMindTopic) {
				if key := strings.ToLower(strings.TrimSpace(t.Title)); key != "" {
					if _, exists := idByTitle[key]; !exists {
						idByTitle[key] = t.ID
					}
				}
				for _, c := range t.Children {
					indexTitles(c)
				}
			}
			indexTitles(root)

			for idx, line := range sb.relLines {
				sep := "→"
				if !strings.Contains(line, sep) {
					sep = "->"
				}
				left, right, ok := strings.Cut(line, sep)
				if !ok {
					continue
				}
				left = strings.TrimSpace(left)
				right = strings.TrimSpace(right)
				var relTitle string
				if rEnd, rTitle, hasColon := strings.Cut(right, ":"); hasColon {
					right = strings.TrimSpace(rEnd)
					relTitle = strings.TrimSpace(rTitle)
				}
				e1 := idByTitle[strings.ToLower(left)]
				if e1 == "" {
					e1 = left
				}
				e2 := idByTitle[strings.ToLower(right)]
				if e2 == "" {
					e2 = right
				}
				if e1 != "" && e2 != "" {
					rels = append(rels, XMindRelationship{
						ID:    fmt.Sprintf("rel-%d", idx+1),
						End1:  e1,
						End2:  e2,
						Title: relTitle,
					})
				}
			}
		}
		wb.Sheets = append(wb.Sheets, XMindSheet{
			ID:            sb.id,
			Title:         sb.title,
			RootTopic:     root,
			Relationships: rels,
		})
	}
	return wb
}

func normalizeWorkbookIDs(wb *XMindWorkbook) {
	topicSeq := 0
	var walk func(t *XMindTopic)
	walk = func(t *XMindTopic) {
		topicSeq++
		if strings.TrimSpace(t.ID) == "" {
			t.ID = fmt.Sprintf("topic-%d", topicSeq)
		}
		t.Href = sanitizeXMindHref(t.Href)
		for i := range t.Children {
			walk(&t.Children[i])
		}
	}
	for i := range wb.Sheets {
		if strings.TrimSpace(wb.Sheets[i].ID) == "" {
			wb.Sheets[i].ID = fmt.Sprintf("sheet-%d", i+1)
		}
		if strings.TrimSpace(wb.Sheets[i].Title) == "" {
			wb.Sheets[i].Title = wb.Sheets[i].RootTopic.Title
		}
		if strings.TrimSpace(wb.Sheets[i].Title) == "" {
			wb.Sheets[i].Title = fmt.Sprintf("Sheet %d", i+1)
		}
		walk(&wb.Sheets[i].RootTopic)
	}
}

// EncodeXMind serializes wb into a standard XMind ZEN/2020+ ZIP archive
// (content.json + manifest.json + metadata.json). When baseZip is non-empty,
// existing non-content entries (such as resources/* and metadata.json) and
// topic markers are preserved cleanly.
func EncodeXMind(wb *XMindWorkbook, baseZip []byte) ([]byte, error) {
	if wb == nil || len(wb.Sheets) == 0 {
		return nil, errors.New("xmind workbook must contain at least one sheet")
	}
	normalizeWorkbookIDs(wb)

	// Carry over existing markers and preserve non-content ZIP entries (resources/*, metadata.json, etc.).
	extraEntries := make(map[string][]byte)
	var existingMarkers map[string][]string
	if len(baseZip) > 0 {
		if oldWB, err := ParseXMindBytes(baseZip); err == nil {
			existingMarkers = make(map[string][]string)
			var collect func(t XMindTopic)
			collect = func(t XMindTopic) {
				if key := strings.ToLower(strings.TrimSpace(t.Title)); key != "" && len(t.Markers) > 0 {
					if _, exists := existingMarkers[key]; !exists {
						existingMarkers[key] = t.Markers
					}
				}
				for _, c := range t.Children {
					collect(c)
				}
			}
			for _, sh := range oldWB.Sheets {
				collect(sh.RootTopic)
			}
		}
		if zr, err := zip.NewReader(bytes.NewReader(baseZip), int64(len(baseZip))); err == nil {
			for _, f := range zr.File {
				clean := cleanZipEntryName(f.Name)
				if clean == "" {
					continue
				}
				low := strings.ToLower(clean)
				if low == "content.json" || low == "content.xml" || low == "manifest.json" {
					continue
				}
				if data, rerr := readZipEntryBounded(f, maxXMindResourceBytes); rerr == nil {
					extraEntries[clean] = data
				}
			}
		}
	}

	var encodeTopic func(t XMindTopic) map[string]any
	encodeTopic = func(t XMindTopic) map[string]any {
		obj := map[string]any{
			"id":    t.ID,
			"class": "topic",
			"title": t.Title,
		}
		if t.Href != "" {
			obj["href"] = t.Href
		}
		if len(t.Labels) > 0 {
			obj["labels"] = t.Labels
		}
		markers := t.Markers
		if len(markers) == 0 && existingMarkers != nil {
			markers = existingMarkers[strings.ToLower(strings.TrimSpace(t.Title))]
		}
		if len(markers) > 0 {
			ms := make([]map[string]string, len(markers))
			for i, m := range markers {
				ms[i] = map[string]string{"markerId": m}
			}
			obj["markers"] = ms
		}
		if t.Notes != "" {
			obj["notes"] = map[string]any{
				"plain": map[string]string{"content": t.Notes},
			}
		}
		if t.Image != "" {
			obj["image"] = map[string]string{"src": "xap:" + t.Image}
		}
		if len(t.Children) > 0 {
			groups := map[string][]map[string]any{}
			for _, c := range t.Children {
				key := "attached"
				switch c.Kind {
				case "detached", "callout", "summary":
					key = c.Kind
				}
				groups[key] = append(groups[key], encodeTopic(c))
			}
			obj["children"] = groups
		}
		return obj
	}

	jsonSheets := make([]map[string]any, 0, len(wb.Sheets))
	for _, sh := range wb.Sheets {
		sObj := map[string]any{
			"id":        sh.ID,
			"class":     "sheet",
			"title":     sh.Title,
			"rootTopic": encodeTopic(sh.RootTopic),
		}
		if len(sh.Relationships) > 0 {
			rels := make([]map[string]any, 0, len(sh.Relationships))
			for idx, rel := range sh.Relationships {
				id := rel.ID
				if id == "" {
					id = fmt.Sprintf("rel-%d", idx+1)
				}
				rObj := map[string]any{
					"id":     id,
					"end1Id": rel.End1,
					"end2Id": rel.End2,
				}
				if rel.Title != "" {
					rObj["title"] = rel.Title
				}
				rels = append(rels, rObj)
			}
			sObj["relationships"] = rels
		}
		jsonSheets = append(jsonSheets, sObj)
	}

	contentBytes, err := json.Marshal(jsonSheets)
	if err != nil {
		return nil, fmt.Errorf("encode content.json: %w", err)
	}

	if _, hasMeta := extraEntries["metadata.json"]; !hasMeta {
		metaBytes, _ := json.Marshal(map[string]any{
			"creator":       map[string]string{"name": "Open Source Life", "version": "1.0"},
			"activeSheetId": wb.Sheets[0].ID,
		})
		extraEntries["metadata.json"] = metaBytes
	}

	manifestEntries := map[string]any{
		"content.json": map[string]any{},
	}
	for name := range extraEntries {
		manifestEntries[name] = map[string]any{}
	}
	manifestBytes, _ := json.Marshal(map[string]any{"file-entries": manifestEntries})

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := writeEntry("content.json", contentBytes); err != nil {
		return nil, err
	}
	if err := writeEntry("manifest.json", manifestBytes); err != nil {
		return nil, err
	}
	extraNames := make([]string, 0, len(extraEntries))
	for name := range extraEntries {
		extraNames = append(extraNames, name)
	}
	sort.Strings(extraNames)
	for _, name := range extraNames {
		if err := writeEntry(name, extraEntries[name]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
