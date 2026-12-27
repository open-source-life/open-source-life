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

func (n *Node) maybePullBlob(ctx context.Context, op Op, peerURL string) error {
	if n.saveBlob == nil {
		return nil
	}
	var meta struct {
		SHA256  string `json:"sha256"`
		Deleted bool   `json:"deleted"`
	}
	if json.Unmarshal(op.Payload, &meta) != nil || meta.Deleted || meta.SHA256 == "" {
		return nil
	}
	wantSHA := strings.ToLower(strings.TrimSpace(meta.SHA256))
	if len(wantSHA) != 64 {
		return fmt.Errorf("invalid wiki blob sha256 %q", meta.SHA256)
	}
	if _, err := hex.DecodeString(wantSHA); err != nil {
		return fmt.Errorf("invalid wiki blob sha256 %q", meta.SHA256)
	}
	if n.hasBlob != nil && n.hasBlob(wantSHA) {
		return nil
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
	// Zero-trust content verification: stream into a temp file while hashing SHA-256
	// so corrupted or spoofed peer bytes are rejected before touching local blob storage.
	tmp, err := os.CreateTemp("", "osl-blob-verify-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(res.Body, 256<<20)); err != nil {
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
