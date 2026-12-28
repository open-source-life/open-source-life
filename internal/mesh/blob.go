package mesh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const maxBlobBytes = 256 << 20

func validateBlobSHA(raw string) (string, error) {
	want := strings.ToLower(strings.TrimSpace(raw))
	if len(want) != 64 {
		return "", fmt.Errorf("invalid wiki blob sha256 %q", raw)
	}
	if _, err := hex.DecodeString(want); err != nil {
		return "", fmt.Errorf("invalid wiki blob sha256 %q", raw)
	}
	return want, nil
}

// verifyAndSaveBlob streams body into a temporary file while verifying its SHA-256
// digest so corrupted or spoofed peer bytes are rejected before touching local blob storage.
func (n *Node) verifyAndSaveBlob(ctx context.Context, wantSHA string, body io.Reader) error {
	if n.saveBlob == nil {
		return nil
	}
	wantSHA, err := validateBlobSHA(wantSHA)
	if err != nil {
		return err
	}
	if n.hasBlob != nil && n.hasBlob(wantSHA) {
		return nil
	}
	tmp, err := os.CreateTemp("", "osl-blob-verify-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(body, maxBlobBytes)); err != nil {
		return err
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if gotSHA != wantSHA {
		return fmt.Errorf("peer blob hash mismatch: expected %s got %s", wantSHA, gotSHA)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return n.saveBlob(ctx, wantSHA, tmp)
}

// ReceiveBlob verifies and stores a content-addressed wiki blob pushed by a peer.
func (n *Node) ReceiveBlob(ctx context.Context, rawSHA string, body io.Reader) error {
	return n.verifyAndSaveBlob(ctx, rawSHA, body)
}

func extractWikiBlobSHA(op Op) (string, bool, error) {
	if op.Kind != KindWikiFile {
		return "", false, nil
	}
	var meta struct {
		SHA256  string `json:"sha256"`
		Deleted bool   `json:"deleted"`
	}
	if json.Unmarshal(op.Payload, &meta) != nil || meta.Deleted || meta.SHA256 == "" {
		return "", false, nil
	}
	sha, err := validateBlobSHA(meta.SHA256)
	if err != nil {
		return "", false, err
	}
	return sha, true, nil
}

func (n *Node) maybePullBlob(ctx context.Context, op Op, peerURL string) error {
	if n.saveBlob == nil {
		return nil
	}
	wantSHA, ok, err := extractWikiBlobSHA(op)
	if err != nil || !ok {
		return err
	}
	if n.hasBlob != nil && n.hasBlob(wantSHA) {
		return nil
	}
	if peerURL == "" || (isLoopbackURL(peerURL) && n.selfURL != "" && !isLoopbackURL(n.selfURL)) {
		return fmt.Errorf("wiki blob %s missing locally", wantSHA)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerURL+"/api/v1/mesh/blobs/"+url.PathEscape(wantSHA), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+n.ClusterKey())
	res, err := n.boundedHTTP().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("wiki blob unavailable: %s", res.Status)
	}
	return n.verifyAndSaveBlob(ctx, wantSHA, res.Body)
}

// pushMissingBlobs uploads any content-addressed wiki blobs referenced by ops that the
// remote peer does not yet have, so NAT'd / loopback nodes never rely on peer callbacks.
func (n *Node) pushMissingBlobs(ctx context.Context, peerURL string, ops []Op) error {
	if n.openBlob == nil {
		return nil
	}
	seen := map[string]bool{}
	client := n.boundedHTTP()
	key := n.ClusterKey()
	for _, op := range ops {
		sha, ok, err := extractWikiBlobSHA(op)
		if err != nil || !ok || seen[sha] {
			continue
		}
		seen[sha] = true
		blobEndpoint := peerURL + "/api/v1/mesh/blobs/" + url.PathEscape(sha)

		headReq, err := http.NewRequestWithContext(ctx, http.MethodHead, blobEndpoint, nil)
		if err != nil {
			return err
		}
		headReq.Header.Set("Authorization", "Bearer "+key)
		headRes, err := client.Do(headReq)
		if err != nil {
			return err
		}
		_ = headRes.Body.Close()
		if headRes.StatusCode == http.StatusOK {
			continue
		}
		if headRes.StatusCode != http.StatusNotFound && headRes.StatusCode != http.StatusMethodNotAllowed {
			return meshHTTPError(headRes)
		}

		rc, err := n.openBlob(ctx, sha)
		if err != nil {
			return fmt.Errorf("open local wiki blob %s: %w", sha, err)
		}
		putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, blobEndpoint, rc)
		if err != nil {
			_ = rc.Close()
			return err
		}
		putReq.Header.Set("Authorization", "Bearer "+key)
		putReq.Header.Set("Content-Type", "application/octet-stream")
		putRes, err := client.Do(putReq)
		_ = rc.Close()
		if err != nil {
			return err
		}
		if putRes.StatusCode < 200 || putRes.StatusCode > 299 {
			err := meshHTTPError(putRes)
			_ = putRes.Body.Close()
			return err
		}
		_ = putRes.Body.Close()
	}
	return nil
}
