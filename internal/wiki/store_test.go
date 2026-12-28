package wiki_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/storage"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

func openTestStore(t *testing.T) (*wiki.Store, string, *storage.Store) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	st, err := storage.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root := filepath.Join(dataDir, "vault")
	ks, err := wiki.New(wiki.Config{
		DB:       st.DB,
		RootDir:  root,
		BlobsDir: filepath.Join(dataDir, "wiki-blobs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return ks, root, st
}

func TestWikiSnapshotsTimeTravelRestoreAndZip(t *testing.T) {
	ctx := context.Background()
	ks, root, _ := openTestStore(t)

	// External Obsidian-style hidden config must be ignored.
	if err := os.MkdirAll(filepath.Join(root, ".obsidian"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".obsidian", "app.json"), []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}

	// T1: write first note and an audio file.
	if _, err := ks.WriteFile(ctx, "notes/daily.md", strings.NewReader("# Day 1\nHello"), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	if _, err := ks.WriteFile(ctx, "audio/memo.m4a", bytes.NewReader([]byte("FAKE-M4A-V1")), "audio/mp4"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	t1 := time.Now().UTC().Format(time.RFC3339Nano)
	time.Sleep(15 * time.Millisecond)

	// T2: edit note externally (like Obsidian) and add a second note.
	if err := os.WriteFile(filepath.Join(root, "notes", "daily.md"), []byte("# Day 1\nUpdated in Obsidian"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ks.WriteFile(ctx, "projects/roadmap.md", strings.NewReader("# Roadmap"), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	if _, err := ks.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	t2 := time.Now().UTC().Format(time.RFC3339Nano)
	time.Sleep(15 * time.Millisecond)

	// T3: delete audio/memo.m4a.
	if err := ks.Delete(ctx, "audio/memo.m4a"); err != nil {
		t.Fatal(err)
	}

	// Live tree should have notes/daily.md and projects/roadmap.md, no .obsidian, no audio/memo.m4a.
	live, err := ks.ListTree(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, it := range live.Items {
		if strings.Contains(it.Path, ".obsidian") {
			t.Fatalf("hidden obsidian config leaked: %s", it.Path)
		}
		if !it.IsDir {
			paths[it.Path] = true
		}
	}
	if !paths["notes/daily.md"] || !paths["projects/roadmap.md"] || paths["audio/memo.m4a"] {
		t.Fatalf("unexpected live files: %+v", paths)
	}

	// Snapshot at T1: has notes/daily.md (v1) and audio/memo.m4a, does NOT have projects/roadmap.md.
	snap1, err := ks.ListTree(ctx, t1)
	if err != nil {
		t.Fatal(err)
	}
	snap1Files := map[string]bool{}
	for _, it := range snap1.Items {
		if !it.IsDir {
			snap1Files[it.Path] = true
		}
	}
	if !snap1Files["notes/daily.md"] || !snap1Files["audio/memo.m4a"] || snap1Files["projects/roadmap.md"] {
		t.Fatalf("unexpected T1 snapshot files: %+v", snap1Files)
	}

	// Reading notes/daily.md at T1 returns v1 content.
	rc, _, err := ks.OpenFile(ctx, "notes/daily.md", t1)
	if err != nil {
		t.Fatal(err)
	}
	v1Bytes, _ := io.ReadAll(rc)
	rc.Close()
	if string(v1Bytes) != "# Day 1\nHello" {
		t.Fatalf("T1 daily.md got %q", string(v1Bytes))
	}

	// Reading notes/daily.md at T2 returns v2 content.
	rc2, _, err := ks.OpenFile(ctx, "notes/daily.md", t2)
	if err != nil {
		t.Fatal(err)
	}
	v2Bytes, _ := io.ReadAll(rc2)
	rc2.Close()
	if string(v2Bytes) != "# Day 1\nUpdated in Obsidian" {
		t.Fatalf("T2 daily.md got %q", string(v2Bytes))
	}

	// Restore deleted audio/memo.m4a from T1 back to live folder.
	if _, err := ks.RestoreFile(ctx, "audio/memo.m4a", t1); err != nil {
		t.Fatal(err)
	}
	restoredDisk, err := os.ReadFile(filepath.Join(root, "audio", "memo.m4a"))
	if err != nil || string(restoredDisk) != "FAKE-M4A-V1" {
		t.Fatalf("restored file mismatch: %q err=%v", string(restoredDisk), err)
	}

	// ZIP snapshot at T1 should contain exact T1 files.
	var zipBuf bytes.Buffer
	if err := ks.WriteSnapshotZip(ctx, t1, &zipBuf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	zipNames := map[string]bool{}
	for _, f := range zr.File {
		zipNames[f.Name] = true
	}
	if !zipNames["notes/daily.md"] || !zipNames["audio/memo.m4a"] || zipNames["projects/roadmap.md"] {
		t.Fatalf("unexpected T1 zip contents: %+v", zipNames)
	}
}

func TestWikiFilesAndSafePathBoundaries(t *testing.T) {
	ctx := context.Background()
	ks, root, _ := openTestStore(t)

	payload := []byte("voice recording bytes")
	entry, err := ks.WriteFile(ctx, "media/voice-note.webm", bytes.NewReader(payload), "audio/webm")
	if err != nil {
		t.Fatal(err)
	}
	diskBytes, err := os.ReadFile(filepath.Join(root, "media", "voice-note.webm"))
	if err != nil || !bytes.Equal(diskBytes, payload) {
		t.Fatalf("uploaded media not saved inside wiki folder: err=%v", err)
	}
	rc, gotEntry, err := ks.OpenFile(ctx, "media/voice-note.webm", "")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, payload) || gotEntry.SHA256 != entry.SHA256 {
		t.Fatalf("OpenFile mismatch: got=%q entry=%+v", string(got), gotEntry)
	}

	if _, err := ks.WriteFile(ctx, "notes/Meeting Ideas.md", strings.NewReader("# Meeting Ideas\n\nDiscuss architecture\n"), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	noteDisk, err := os.ReadFile(filepath.Join(root, "notes", "Meeting Ideas.md"))
	if err != nil || !strings.Contains(string(noteDisk), "Discuss architecture") {
		t.Fatalf("note not saved inside wiki folder: %q err=%v", string(noteDisk), err)
	}

	// Path traversal and dotfiles are rejected.
	for _, bad := range []string{"../escape.md", "/etc/passwd", ".obsidian/secret.json", "dir/../escape.md"} {
		if _, err := wiki.SafeRelPath(bad); err == nil {
			t.Fatalf("expected SafeRelPath to reject %q", bad)
		}
	}
}

func TestObsidianVaultFormatsAndCaseOnlyRename(t *testing.T) {
	ctx := context.Background()
	ks, root, _ := openTestStore(t)

	canvasJSON := `{"nodes":[{"id":"1","type":"text","text":"Idea"}],"edges":[]}`
	entry, err := ks.WriteFile(ctx, "Boards/System.canvas", strings.NewReader(canvasJSON), "")
	if err != nil {
		t.Fatal(err)
	}
	if entry.MIME != "application/json" {
		t.Fatalf("expected application/json for .canvas, got %q", entry.MIME)
	}

	baseEntry, err := ks.WriteFile(ctx, "Views/Projects.base", strings.NewReader("views:\n  - type: table\n"), "")
	if err != nil {
		t.Fatal(err)
	}
	if baseEntry.MIME != "text/plain" {
		t.Fatalf("expected text/plain for .base, got %q", baseEntry.MIME)
	}

	// Case-only rename must succeed even on case-insensitive macOS/Windows filesystems.
	if _, err := ks.WriteFile(ctx, "notes/daily.md", strings.NewReader("# Daily"), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	if err := ks.Rename(ctx, "notes/daily.md", "notes/Daily.md"); err != nil {
		t.Fatalf("case-only rename failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "notes", "Daily.md")); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}

	// PopulateMetadata parses frontmatter properties, tags, and outgoing wikilinks for Bases.
	noteWithFM := "---\nstatus: In Progress\npriority: 2\ntags: [project, active]\n---\n\nSee [[Daily]] #inline/tag\n"
	if _, err := ks.WriteFile(ctx, "projects/alpha.md", strings.NewReader(noteWithFM), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	tree, err := ks.ListTree(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	ks.PopulateMetadata(ctx, &tree, "")
	var alpha *wiki.FileEntry
	for i := range tree.Items {
		if tree.Items[i].Path == "projects/alpha.md" {
			alpha = &tree.Items[i]
		}
	}
	if alpha == nil || alpha.Properties["status"] != "In Progress" {
		t.Fatalf("expected frontmatter properties on alpha.md, got %+v", alpha)
	}
	if len(alpha.Tags) != 3 || len(alpha.Links) != 1 || alpha.Links[0] != "Daily" {
		t.Fatalf("unexpected tags/links on alpha.md: tags=%v links=%v", alpha.Tags, alpha.Links)
	}
}

func TestSearchAppliesMetadataBeforeLimit(t *testing.T) {
	s, _, _ := openTestStore(t)
	ctx := context.Background()
	for _, v := range []struct{ name, tags, status string }{{"z", "focus, Study", "Open"}, {"a", "focus, studynotes", "open"}, {"b", "focus, study", "closed"}} {
		if _, err := s.WriteFile(ctx, v.name+".md", strings.NewReader("---\ntags: ["+v.tags+"]\nstatus: "+v.status+"\n---\nresearch"), "text/markdown"); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := s.Search(ctx, wiki.SearchQuery{Query: "research", Limit: 1, Status: "OPEN", Tags: []string{"#study", "focus"}})
	if err != nil || len(hits) != 1 || hits[0].Entry.Path != "z.md" {
		t.Fatalf("metadata filters: %+v %v", hits, err)
	}
}

func TestWriteUniqueFileAvoidsOverwrites(t *testing.T) {
	ctx := context.Background()
	ks, root, _ := openTestStore(t)

	first, err := ks.WriteUniqueFile(ctx, "Untitled.md", strings.NewReader("Note 1"), "text/markdown")
	if err != nil {
		t.Fatal(err)
	}
	if first.Path != "Untitled.md" {
		t.Fatalf("first path = %q, want Untitled.md", first.Path)
	}

	second, err := ks.WriteUniqueFile(ctx, "Untitled.md", strings.NewReader("Note 2"), "text/markdown")
	if err != nil {
		t.Fatal(err)
	}
	if second.Path != "Untitled 2.md" {
		t.Fatalf("second path = %q, want Untitled 2.md", second.Path)
	}

	third, err := ks.WriteUniqueFile(ctx, "Untitled.md", strings.NewReader("Note 3"), "text/markdown")
	if err != nil {
		t.Fatal(err)
	}
	if third.Path != "Untitled 3.md" {
		t.Fatalf("third path = %q, want Untitled 3.md", third.Path)
	}

	// Case-insensitive collision avoidance protects macOS/Windows mesh peers too.
	fourth, err := ks.WriteUniqueFile(ctx, "untitled.md", strings.NewReader("Note 4"), "text/markdown")
	if err != nil {
		t.Fatal(err)
	}
	if fourth.Path != "untitled 4.md" {
		t.Fatalf("fourth path = %q, want untitled 4.md", fourth.Path)
	}

	// Verify none of the earlier notes were overwritten.
	for path, want := range map[string]string{
		"Untitled.md":   "Note 1",
		"Untitled 2.md": "Note 2",
		"Untitled 3.md": "Note 3",
		"untitled 4.md": "Note 4",
	} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil || string(raw) != want {
			t.Fatalf("%s = %q (err=%v), want %q", path, string(raw), err, want)
		}
	}

	// Nested directories preserve folder prefix and extension.
	if _, err := ks.WriteUniqueFile(ctx, "Notes/Draft.md", strings.NewReader("A"), "text/markdown"); err != nil {
		t.Fatal(err)
	}
	nested, err := ks.WriteUniqueFile(ctx, "Notes/Draft.md", strings.NewReader("B"), "text/markdown")
	if err != nil {
		t.Fatal(err)
	}
	if nested.Path != "Notes/Draft 2.md" {
		t.Fatalf("nested path = %q, want Notes/Draft 2.md", nested.Path)
	}
}

func TestSetRootDirResolvesAndroidStorageRootAndPreservesFiles(t *testing.T) {
	ctx := context.Background()
	ks, _, _ := openTestStore(t)

	// Seed a tracked note in the initial app-internal vault folder.
	if _, err := ks.WriteFile(ctx, "Notes/Welcome.md", strings.NewReader("# Welcome\nFrom mesh"), "text/markdown"); err != nil {
		t.Fatal(err)
	}

	appPrivateHome := t.TempDir()
	storageRoot := t.TempDir()
	resolvedStorageRoot, err := filepath.EvalSymlinks(storageRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", appPrivateHome)
	t.Setenv("OSL_STORAGE_ROOT", storageRoot)

	// Relative paths, ~/ paths, and Android prefixes must resolve inside OSL_STORAGE_ROOT,
	// never inside app-private HOME or process working directory.
	cases := []struct {
		input string
		want  string
	}{
		{"~/Documents/ObsidianVault", filepath.Join(resolvedStorageRoot, "Documents", "ObsidianVault")},
		{"Documents/SecondVault", filepath.Join(resolvedStorageRoot, "Documents", "SecondVault")},
		{"Internal storage/Obsidian", filepath.Join(resolvedStorageRoot, "Obsidian")},
		{"/Internal storage/NotesVault", filepath.Join(resolvedStorageRoot, "NotesVault")},
		{"primary:Vaults/Main", filepath.Join(resolvedStorageRoot, "Vaults", "Main")},
	}
	for _, tc := range cases {
		got, err := ks.SetRootDir(ctx, tc.input)
		if err != nil {
			t.Fatalf("SetRootDir(%q) failed: %v", tc.input, err)
		}
		if got != tc.want {
			t.Fatalf("SetRootDir(%q) = %q, want %q", tc.input, got, tc.want)
		}
		if strings.HasPrefix(got, appPrivateHome) {
			t.Fatalf("SetRootDir(%q) unexpectedly landed in app-private HOME: %q", tc.input, got)
		}
		// Previously tracked note must be materialized in the new folder rather than deleted.
		raw, err := os.ReadFile(filepath.Join(got, "Notes", "Welcome.md"))
		if err != nil || string(raw) != "# Welcome\nFrom mesh" {
			t.Fatalf("SetRootDir(%q) lost tracked note: raw=%q err=%v", tc.input, string(raw), err)
		}
	}

	// Switching to an existing vault with its own version of a file must preserve the existing file.
	existingVault := filepath.Join(resolvedStorageRoot, "ExistingObsidian")
	if err := os.MkdirAll(filepath.Join(existingVault, "Notes"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existingVault, "Notes", "Welcome.md"), []byte("# Local Obsidian edit"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ks.SetRootDir(ctx, existingVault); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(existingVault, "Notes", "Welcome.md"))
	if err != nil || string(raw) != "# Local Obsidian edit" {
		t.Fatalf("SetRootDir overwrote existing vault file: raw=%q err=%v", string(raw), err)
	}
}

func TestSetRootDirRejectsBareRelativePathWithoutStorageRoot(t *testing.T) {
	ctx := context.Background()
	ks, _, _ := openTestStore(t)
	t.Setenv("OSL_STORAGE_ROOT", "")

	if _, err := ks.SetRootDir(ctx, "Documents/RelativeVault"); err == nil {
		t.Fatal("expected bare relative path to be rejected without OSL_STORAGE_ROOT")
	}
}
