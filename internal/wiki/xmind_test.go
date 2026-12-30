package wiki_test

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/open-source-life/open-source-life/internal/wiki"
)

func buildTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sampleModernXMind(t *testing.T) []byte {
	t.Helper()
	contentJSON := `[
		{
			"id": "sheet-1",
			"title": "Architecture",
			"rootTopic": {
				"id": "root-1",
				"title": "Open Source Life",
				"labels": ["core", "mesh"],
				"notes": { "plain": { "content": "Universal local-first node" } },
				"children": {
					"attached": [
						{
							"id": "t-sync",
							"title": "Mesh Sync",
							"href": "https://example.com/mesh",
							"markers": [{ "markerId": "priority-1" }],
							"image": { "src": "xap:resources/diagram.png" },
							"children": {
								"attached": [
									{
										"id": "t-hlc",
										"title": "HLC Ordering",
										"notes": { "ops": { "ops": [{ "insert": "Causal clock notes\n" }] } }
									},
									{
										"id": "t-badhref",
										"title": "Untrusted Link",
										"href": "javascript:alert(1)"
									}
								]
							}
						},
						{
							"id": "t-wiki",
							"title": "Wiki Vault",
							"labels": ["obsidian"],
							"notes": { "realHTML": { "content": "<p>Supports <b>Markdown</b> &amp; XMind</p>" } }
						}
					],
					"detached": [
						{ "id": "t-float", "title": "Future Ideas" }
					],
					"callout": [
						{ "id": "t-call", "title": "Zero Legacy" }
					]
				}
			},
			"relationships": [
				{ "id": "rel-1", "end1Id": "t-sync", "end2Id": "t-wiki", "title": "replicates" }
			]
		},
		{
			"id": "sheet-2",
			"title": "Roadmap",
			"rootTopic": {
				"id": "root-2",
				"title": "Q1 Milestones"
			}
		}
	]`
	// Minimal valid PNG header bytes for MIME detection.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	return buildTestZip(t, map[string][]byte{
		"content.json":          []byte(contentJSON),
		"resources/diagram.png": pngBytes,
	})
}

func sampleLegacyXMindXML(t *testing.T) []byte {
	t.Helper()
	contentXML := `<?xml version="1.0" encoding="UTF-8"?>
	<xmap-content xmlns="urn:xmind:xmap:xmlns:content:2.0" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:xhtml="http://www.w3.org/1999/xhtml">
		<sheet id="s1">
			<title>Legacy Map</title>
			<topic id="r1">
				<title>Project Plan</title>
				<labels><label>legacy</label></labels>
				<notes><plain>Root summary</plain></notes>
				<children>
					<topics type="attached">
						<topic id="c1" xlink:href="https://example.org/spec">
							<title>Design</title>
							<marker-refs><marker-ref marker-id="task-done"/></marker-refs>
							<xhtml:img xhtml:src="xap:resources/sketch.png"/>
						</topic>
					</topics>
					<topics type="detached">
						<topic id="d1"><title>Parking Lot</title></topic>
					</topics>
				</children>
			</topic>
			<relationships>
				<relationship id="rel1" end1="c1" end2="d1"><title>defers</title></relationship>
			</relationships>
		</sheet>
	</xmap-content>`
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	return buildTestZip(t, map[string][]byte{
		"content.xml":          []byte(contentXML),
		"resources/sketch.png": pngBytes,
	})
}

func TestParseXMindModernJSONAndResources(t *testing.T) {
	raw := sampleModernXMind(t)
	wb, err := wiki.ParseXMindBytes(raw)
	if err != nil {
		t.Fatalf("ParseXMindBytes failed: %v", err)
	}
	if len(wb.Sheets) != 2 {
		t.Fatalf("sheets = %d, want 2", len(wb.Sheets))
	}
	if wb.Title("fallback") != "Open Source Life" {
		t.Fatalf("title = %q", wb.Title("fallback"))
	}
	if wb.TopicCount() != 8 {
		t.Fatalf("topic count = %d, want 8", wb.TopicCount())
	}

	s0 := wb.Sheets[0]
	if s0.RootTopic.Notes != "Universal local-first node" {
		t.Fatalf("root notes = %q", s0.RootTopic.Notes)
	}
	if len(s0.RootTopic.Children) != 4 {
		t.Fatalf("root children = %d, want 4", len(s0.RootTopic.Children))
	}
	syncTopic := s0.RootTopic.Children[0]
	if syncTopic.Href != "https://example.com/mesh" || syncTopic.Image != "resources/diagram.png" {
		t.Fatalf("unexpected sync topic: %+v", syncTopic)
	}
	if syncTopic.Children[0].Notes != "Causal clock notes" {
		t.Fatalf("quill ops note = %q", syncTopic.Children[0].Notes)
	}
	if syncTopic.Children[1].Href != "" {
		t.Fatalf("expected javascript: href to be stripped, got %q", syncTopic.Children[1].Href)
	}
	wikiTopic := s0.RootTopic.Children[1]
	if wikiTopic.Notes != "Supports Markdown & XMind" {
		t.Fatalf("html note = %q", wikiTopic.Notes)
	}
	if s0.RootTopic.Children[2].Kind != "callout" || s0.RootTopic.Children[3].Kind != "detached" {
		t.Fatalf("unexpected child kinds: %+v", s0.RootTopic.Children[2:])
	}

	md := wb.Markdown()
	for _, want := range []string{"<!-- sheet: Architecture -->", "# Open Source Life", "[Mesh Sync](https://example.com/mesh)", "![image](xap:resources/diagram.png)", "Causal clock notes", "Mesh Sync → Wiki Vault: replicates"} {
		if !strings.Contains(md, want) {
			t.Fatalf("Markdown missing %q:\n%s", want, md)
		}
	}

	resBytes, resMIME, err := wiki.OpenXMindResource(raw, "xap:resources/diagram.png")
	if err != nil || len(resBytes) == 0 || resMIME != "image/png" {
		t.Fatalf("OpenXMindResource failed: len=%d mime=%q err=%v", len(resBytes), resMIME, err)
	}
	for _, bad := range []string{"../etc/passwd", "content.json", "resources/missing.png"} {
		if _, _, err := wiki.OpenXMindResource(raw, bad); err == nil {
			t.Fatalf("expected OpenXMindResource to reject %q", bad)
		}
	}
}

func TestParseXMindLegacyXML(t *testing.T) {
	raw := sampleLegacyXMindXML(t)
	wb, err := wiki.ParseXMindBytes(raw)
	if err != nil {
		t.Fatalf("ParseXMindBytes XML failed: %v", err)
	}
	if len(wb.Sheets) != 1 || wb.Sheets[0].Title != "Legacy Map" || wb.Sheets[0].RootTopic.Title != "Project Plan" {
		t.Fatalf("unexpected legacy workbook: %+v", wb)
	}
	root := wb.Sheets[0].RootTopic
	if len(root.Children) != 2 {
		t.Fatalf("children = %d, want 2", len(root.Children))
	}
	design := root.Children[0]
	if design.Href != "https://example.org/spec" || design.Image != "resources/sketch.png" || len(design.Markers) != 1 || design.Markers[0] != "task-done" {
		t.Fatalf("unexpected legacy child: %+v", design)
	}
	if root.Children[1].Kind != "detached" || root.Children[1].Title != "Parking Lot" {
		t.Fatalf("unexpected detached child: %+v", root.Children[1])
	}
	if len(wb.Sheets[0].Relationships) != 1 || wb.Sheets[0].Relationships[0].Title != "defers" {
		t.Fatalf("unexpected relationships: %+v", wb.Sheets[0].Relationships)
	}
}

func TestWikiStoreXMindSearchAndMetadata(t *testing.T) {
	ctx := context.Background()
	ks, _, _ := openTestStore(t)

	raw := sampleModernXMind(t)
	entry, err := ks.WriteFile(ctx, "Maps/Architecture.xmind", bytes.NewReader(raw), "")
	if err != nil {
		t.Fatal(err)
	}
	if entry.MIME != wiki.XMindMIME {
		t.Fatalf("MIME = %q, want %q", entry.MIME, wiki.XMindMIME)
	}

	// FTS5 search indexes topic titles, notes, and labels.
	hits, err := ks.Search(ctx, wiki.SearchQuery{Query: "Causal clock", Tags: []string{"obsidian"}})
	if err != nil || len(hits) != 1 || hits[0].Entry.Path != "Maps/Architecture.xmind" {
		t.Fatalf("expected xmind FTS hit, got %+v err=%v", hits, err)
	}

	// PopulateMetadata exposes xmind properties and labels for Bases views.
	tree, err := ks.ListTree(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	ks.PopulateMetadata(ctx, &tree, "")
	var found *wiki.FileEntry
	for i := range tree.Items {
		if tree.Items[i].Path == "Maps/Architecture.xmind" {
			found = &tree.Items[i]
		}
	}
	if found == nil || found.Properties["type"] != "xmind" || found.Properties["sheets"] != 2 || len(found.Tags) != 3 {
		t.Fatalf("unexpected xmind metadata: %+v", found)
	}
}

func TestXMindMarkdownAndEncodeRoundTrip(t *testing.T) {
	origBytes := sampleModernXMind(t)
	origWB, err := wiki.ParseXMindBytes(origBytes)
	if err != nil {
		t.Fatal(err)
	}

	md := origWB.Markdown()
	parsed, err := wiki.ParseXMindContent(md, "Architecture")
	if err != nil {
		t.Fatalf("ParseXMindContent failed: %v", err)
	}
	reencoded, err := wiki.EncodeXMind(parsed, origBytes)
	if err != nil {
		t.Fatalf("EncodeXMind failed: %v", err)
	}

	roundWB, err := wiki.ParseXMindBytes(reencoded)
	if err != nil {
		t.Fatalf("ParseXMindBytes(reencoded) failed: %v", err)
	}
	if len(roundWB.Sheets) != 2 || roundWB.Sheets[0].Title != "Architecture" || roundWB.Sheets[0].RootTopic.Title != "Open Source Life" {
		t.Fatalf("round-trip sheets mismatch: %+v", roundWB.Sheets)
	}
	if roundWB.Sheets[1].Title != "Roadmap" || roundWB.Sheets[1].RootTopic.Title != "Q1 Milestones" {
		t.Fatalf("round-trip sheet 2 mismatch: %+v", roundWB.Sheets[1])
	}
	syncTopic := roundWB.Sheets[0].RootTopic.Children[0]
	if syncTopic.Title != "Mesh Sync" || syncTopic.Href != "https://example.com/mesh" || syncTopic.Image != "resources/diagram.png" {
		t.Fatalf("round-trip sync topic mismatch: %+v", syncTopic)
	}
	if len(syncTopic.Markers) != 1 || syncTopic.Markers[0] != "priority-1" {
		t.Fatalf("expected preserved marker priority-1, got %+v", syncTopic.Markers)
	}
	if _, mimeType, err := wiki.OpenXMindResource(reencoded, "resources/diagram.png"); err != nil || mimeType != "image/png" {
		t.Fatalf("expected preserved embedded image resource, got mime=%q err=%v", mimeType, err)
	}
	if len(roundWB.Sheets[0].Relationships) != 1 || roundWB.Sheets[0].Relationships[0].Title != "replicates" {
		t.Fatalf("round-trip relationships mismatch: %+v", roundWB.Sheets[0].Relationships)
	}

	// Creating a brand-new .xmind from JSON also encodes cleanly.
	jsonWB, err := wiki.ParseXMindContent(`{"sheets":[{"id":"s1","title":"Fresh","root_topic":{"id":"r1","title":"Root","children":[{"id":"c1","title":"Child"}]}}]}`, "Fresh")
	if err != nil {
		t.Fatalf("ParseXMindContent JSON failed: %v", err)
	}
	freshZip, err := wiki.EncodeXMind(jsonWB, nil)
	if err != nil {
		t.Fatalf("EncodeXMind fresh failed: %v", err)
	}
	freshParsed, err := wiki.ParseXMindBytes(freshZip)
	if err != nil || len(freshParsed.Sheets) != 1 || freshParsed.Sheets[0].RootTopic.Children[0].Title != "Child" {
		t.Fatalf("fresh xmind round-trip failed: %+v err=%v", freshParsed, err)
	}
}
