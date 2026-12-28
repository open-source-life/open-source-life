package runtime_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/internal/wiki"
	runtime "github.com/open-source-life/open-source-life/internal/runtime"
)

func TestWikiHTTPAndMeshSyncAndSnapshots(t *testing.T) {
	ctx := context.Background()
	clusterKey := "osl_mesh_wiki_test_key_1234567890"

	dirA := t.TempDir()
	dirB := t.TempDir()
	vaultA := filepath.Join(dirA, "obsidian-a")
	vaultB := filepath.Join(dirB, "obsidian-b")

	nodeA, err := runtime.Start(ctx, runtime.Config{
		Mode:          "local",
		DataDir:       filepath.Join(dirA, "data"),
		WikiPath: vaultA,
		Listen:        "127.0.0.1:0",
		ClusterKey:    clusterKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeA.Close(ctx)

	nodeB, err := runtime.Start(ctx, runtime.Config{
		Mode:          "local",
		DataDir:       filepath.Join(dirB, "data"),
		WikiPath: vaultB,
		Listen:        "127.0.0.1:0",
		ClusterKey:    clusterKey,
		Peers:         []string{nodeA.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer nodeB.Close(ctx)

	jarA, _ := cookiejar.New(nil)
	fA := &fixture{service: nodeA, owner: &http.Client{Jar: jarA, Timeout: 10 * time.Second}}
	fA.authenticate(t)
	headers := map[string]string{"X-CSRF-Token": fA.csrf, "Origin": nodeA.URL}

	// Upload a markdown note directly via Wiki HTTP API.
	putNote := func(body string) {
		req, _ := http.NewRequest("PUT", nodeA.URL+"/api/v1/wiki/file?path="+url.QueryEscape("journal/today.md"), bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "text/markdown")
		req.Header.Set("X-CSRF-Token", fA.csrf)
		req.Header.Set("Origin", nodeA.URL)
		res, err := fA.owner.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("PUT wiki file failed: %d", res.StatusCode)
		}
	}

	putNote("# Version 1")
	time.Sleep(20 * time.Millisecond)
	snapV1 := time.Now().UTC().Format(time.RFC3339Nano)
	time.Sleep(20 * time.Millisecond)
	putNote("# Version 2")

	// Also upload an audio file directly into the Wiki directory; it must land in vaultA/media/.
	putAudioReq, _ := http.NewRequest("PUT", nodeA.URL+"/api/v1/wiki/file?path="+url.QueryEscape("media/standup.mp3"), bytes.NewBufferString("ID3-AUDIO-BYTES"))
	putAudioReq.Header.Set("Content-Type", "audio/mpeg")
	putAudioReq.Header.Set("X-CSRF-Token", fA.csrf)
	putAudioReq.Header.Set("Origin", nodeA.URL)
	putAudioRes, err := fA.owner.Do(putAudioReq)
	if err != nil {
		t.Fatal(err)
	}
	putAudioRes.Body.Close()
	if putAudioRes.StatusCode != 200 {
		t.Fatalf("PUT wiki audio failed: %d", putAudioRes.StatusCode)
	}
	if raw, err := os.ReadFile(filepath.Join(vaultA, "media", "standup.mp3")); err != nil || string(raw) != "ID3-AUDIO-BYTES" {
		t.Fatalf("uploaded audio not stored in wiki folder: %q err=%v", string(raw), err)
	}

	// Verify real-time mesh sync delivers both journal/today.md (v2) and media/standup.mp3 into vaultB.
	deadline := time.Now().Add(8 * time.Second)
	for {
		bNote, err1 := os.ReadFile(filepath.Join(vaultB, "journal", "today.md"))
		bAudio, err2 := os.ReadFile(filepath.Join(vaultB, "media", "standup.mp3"))
		if err1 == nil && string(bNote) == "# Version 2" && err2 == nil && string(bAudio) == "ID3-AUDIO-BYTES" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("wiki files did not sync to peer vaultB: note=%q(%v) audio=%q(%v)", string(bNote), err1, string(bAudio), err2)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Verify point-in-time snapshot on nodeB returns Version 1 at snapV1 for owner.
	jarB, _ := cookiejar.New(nil)
	fB := &fixture{service: nodeB, owner: &http.Client{Jar: jarB, Timeout: 10 * time.Second}}
	fB.authenticate(t)
	res, raw := request(t, fB.owner, "GET", nodeB.URL+"/api/v1/wiki/file?path="+url.QueryEscape("journal/today.md")+"&at="+url.QueryEscape(snapV1), nil, nil)
	status(t, res, raw, 200)
	if string(raw) != "# Version 1" {
		t.Fatalf("peer snapshot at T1 got %q want %q", string(raw), "# Version 1")
	}

	// Verify anonymous request to wiki tree is blocked (wiki is owner-only).
	res, raw = request(t, http.DefaultClient, "GET", nodeA.URL+"/api/v1/wiki/tree", nil, nil)
	status(t, res, raw, 401)

	// Owner request DOES receive directory path and can restore v1.
	res, raw = request(t, fA.owner, "GET", nodeA.URL+"/api/v1/wiki/tree", nil, nil)
	status(t, res, raw, 200)
	ownerTree := decode[wiki.TreeResponse](t, raw)
	if ownerTree.Directory == "" {
		t.Fatal("owner tree missing directory")
	}

	res, raw = request(t, fA.owner, "POST", nodeA.URL+"/api/v1/wiki/restore", map[string]string{
		"path": "journal/today.md",
		"at":   snapV1,
	}, headers)
	status(t, res, raw, 200)
	restored, err := os.ReadFile(filepath.Join(vaultA, "journal", "today.md"))
	if err != nil || string(restored) != "# Version 1" {
		t.Fatalf("restored disk content mismatch: %q err=%v", string(restored), err)
	}

	// Creating notes with unique=1 must allocate sibling filenames rather than overwriting Untitled.md.
	putUnique := func(body string) wiki.FileEntry {
		req, _ := http.NewRequest("PUT", nodeA.URL+"/api/v1/wiki/file?path="+url.QueryEscape("Untitled.md")+"&unique=1", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "text/markdown")
		req.Header.Set("X-CSRF-Token", fA.csrf)
		req.Header.Set("Origin", nodeA.URL)
		res, err := fA.owner.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		status(t, res, raw, 200)
		out := decode[struct {
			File wiki.FileEntry `json:"file"`
		}](t, raw)
		return out.File
	}
	u1 := putUnique("First untitled")
	u2 := putUnique("Second untitled")
	if u1.Path != "Untitled.md" || u2.Path != "Untitled 2.md" {
		t.Fatalf("unique create paths = %q, %q", u1.Path, u2.Path)
	}
	if raw, err := os.ReadFile(filepath.Join(vaultA, "Untitled.md")); err != nil || string(raw) != "First untitled" {
		t.Fatalf("Untitled.md was overwritten: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(vaultA, "Untitled 2.md")); err != nil || string(raw) != "Second untitled" {
		t.Fatalf("Untitled 2.md mismatch: %q err=%v", string(raw), err)
	}
}
