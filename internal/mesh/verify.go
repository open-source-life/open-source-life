package mesh

import (
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// VerificationCheck records the four independent protocol checks from n1.community/protocol:
// 1. Signatures & content addressing, 2. Per-author hash chain & continuity,
// 3. Merkle tree inclusion & signed head, 4. Peer witness cosignatures.
type VerificationCheck struct {
	Signatures bool `json:"signatures"`
	Chain      bool `json:"chain"`
	Inclusion  bool `json:"inclusion"`
	Witnesses  bool `json:"witnesses"`
}

// VerificationReport summarizes independent verification of a public log.
type VerificationReport struct {
	OK        bool              `json:"ok"`
	Entries   int               `json:"entries"`
	Authors   int               `json:"authors"`
	TreeSize  int64             `json:"tree_size"`
	Root      string            `json:"root"`
	Witnesses int               `json:"witnesses"`
	Checks    VerificationCheck `json:"checks"`
	Errors    []string          `json:"errors,omitempty"`
}

// EntryProof bundles one public entry with its RFC 6962 Merkle inclusion proof.
type EntryProof struct {
	Entry    Op          `json:"entry"`
	Index    int         `json:"index"`
	TreeSize int64       `json:"tree_size"`
	Proof    []ProofStep `json:"proof"`
	Head     TreeHead    `json:"head"`
}

// VerifyLog runs all four verification checks purely over public entries and an
// optional Signed Tree Head — requiring zero private keys or server trust.
func VerifyLog(entries []Op, head *TreeHead) VerificationReport {
	report := VerificationReport{
		Entries: len(entries),
		Checks: VerificationCheck{
			Signatures: true,
			Chain:      true,
			Inclusion:  true,
			Witnesses:  true,
		},
	}
	fail := func(which *bool, msg string) {
		*which = false
		report.Errors = append(report.Errors, msg)
	}

	// Group entries by author and validate each author's unbroken hash chain.
	byAuthor := map[string][]Op{}
	seenIDs := map[string]bool{}
	for _, op := range entries {
		if seenIDs[op.ID] {
			fail(&report.Checks.Chain, fmt.Sprintf("duplicate entry id %s", op.ID))
			continue
		}
		seenIDs[op.ID] = true
		byAuthor[op.Author] = append(byAuthor[op.Author], op)
	}
	report.Authors = len(byAuthor)

	activeKeys := map[string]ed25519.PublicKey{}
	authorList := make([]string, 0, len(byAuthor))
	for author := range byAuthor {
		authorList = append(authorList, author)
	}
	sort.Strings(authorList)

	for _, author := range authorList {
		list := byAuthor[author]
		var genesis []Op
		nextByPrev := map[string][]Op{}
		for _, op := range list {
			if op.Prev == "" {
				genesis = append(genesis, op)
			} else {
				nextByPrev[op.Prev] = append(nextByPrev[op.Prev], op)
			}
		}
		if len(genesis) != 1 || !genesis[0].IsGenesisIdentity() {
			fail(&report.Checks.Chain, fmt.Sprintf("author %s must have exactly one genesis identity entry (found %d)", author, len(genesis)))
			continue
		}
		visited := 0
		cur := genesis[0]
		var pub ed25519.PublicKey
		for {
			if err := VerifyOp(cur, pub); err != nil {
				fail(&report.Checks.Signatures, fmt.Sprintf("entry %s: %v", cur.ID, err))
				break
			}
			if cur.Kind == KindIdentity {
				var idp IdentityPayload
				if err := json.Unmarshal(cur.Payload, &idp); err != nil {
					fail(&report.Checks.Signatures, fmt.Sprintf("identity %s: invalid payload", cur.ID))
					break
				}
				nextPub, err := ParsePublicKey(idp.PublicKey)
				if err != nil {
					fail(&report.Checks.Signatures, fmt.Sprintf("identity %s: %v", cur.ID, err))
					break
				}
				pub = nextPub
			}
			visited++
			next := nextByPrev[cur.ID]
			if len(next) == 0 {
				break
			}
			if len(next) > 1 {
				fail(&report.Checks.Chain, fmt.Sprintf("equivocation fork for author %s after %s (%d branches)", author, cur.ID, len(next)))
				break
			}
			cur = next[0]
		}
		if len(pub) > 0 {
			activeKeys[author] = pub
		}
		if visited != len(list) {
			fail(&report.Checks.Chain, fmt.Sprintf("author %s chain discontinuity (%d/%d entries reachable from genesis)", author, visited, len(list)))
		}
	}

	// Deterministic canonical order (hlc ASC, id ASC) for Merkle tree commitment.
	ordered := make([]Op, len(entries))
	copy(ordered, entries)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].HLC != ordered[j].HLC {
			return ordered[i].HLC < ordered[j].HLC
		}
		return ordered[i].ID < ordered[j].ID
	})
	ids := make([]string, len(ordered))
	for i, op := range ordered {
		ids[i] = op.ID
	}
	report.TreeSize = int64(len(ids))
	report.Root = MerkleRoot(ids)

	if head != nil {
		if head.TreeSize != report.TreeSize || head.Root != report.Root {
			fail(&report.Checks.Inclusion, fmt.Sprintf("tree head mismatch: head=(size=%d root=%s) computed=(size=%d root=%s)", head.TreeSize, head.Root, report.TreeSize, report.Root))
		}
		pub := activeKeys[head.Author]
		if err := VerifyTreeHead(*head, pub); err != nil {
			fail(&report.Checks.Inclusion, err.Error())
		}
		for _, w := range head.Witnesses {
			if err := VerifyWitness(head.TreeSize, head.Root, w); err != nil {
				fail(&report.Checks.Witnesses, fmt.Sprintf("witness %s: %v", w.Author, err))
				continue
			}
			if known, ok := activeKeys[w.Author]; ok && FormatPublicKey(known) != w.PublicKey {
				fail(&report.Checks.Witnesses, fmt.Sprintf("witness %s public key does not match log identity", w.Author))
				continue
			}
			report.Witnesses++
		}
	}

	report.OK = report.Checks.Signatures && report.Checks.Chain && report.Checks.Inclusion && report.Checks.Witnesses
	return report
}

// VerifyEntryProof checks a single entry's content ID, signature, signed tree head,
// and RFC 6962 Merkle inclusion proof in O(log N).
func VerifyEntryProof(ep EntryProof, authorPub ed25519.PublicKey) error {
	if err := VerifyOp(ep.Entry, authorPub); err != nil {
		return err
	}
	if err := VerifyTreeHead(ep.Head, nil); err != nil {
		return err
	}
	if !VerifyMerkleProof(ep.Entry.ID, ep.Proof, ep.Head.Root) {
		return fmt.Errorf("merkle inclusion proof failed for %s", ep.Entry.ID)
	}
	return nil
}

// VerifyRemoteLog fetches a node's public log head and entries over HTTP and
// runs all four independent verification checks locally.
func VerifyRemoteLog(ctx context.Context, client *http.Client, baseURL string) (VerificationReport, error) {
	if client == nil {
		client = http.DefaultClient
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	getJSON := func(endpoint string, out any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept-Encoding", "gzip")
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("GET %s: HTTP %d", endpoint, res.StatusCode)
		}
		var reader io.Reader = io.LimitReader(res.Body, 32<<20)
		if strings.EqualFold(res.Header.Get("Content-Encoding"), "gzip") {
			gr, err := gzip.NewReader(reader)
			if err != nil {
				return err
			}
			defer gr.Close()
			reader = io.LimitReader(gr, 32<<20)
		}
		return json.NewDecoder(reader).Decode(out)
	}

	var head TreeHead
	if err := getJSON(base+"/api/v1/log/head", &head); err != nil {
		return VerificationReport{}, err
	}
	var all []Op
	var after int64
	for {
		var page struct {
			Entries []Op `json:"entries"`
		}
		if err := getJSON(fmt.Sprintf("%s/api/v1/log/entries?after=%d&limit=500", base, after), &page); err != nil {
			return VerificationReport{}, err
		}
		if len(page.Entries) == 0 {
			break
		}
		all = append(all, page.Entries...)
		after = page.Entries[len(page.Entries)-1].Seq
		if len(page.Entries) < 500 {
			break
		}
	}
	return VerifyLog(all, &head), nil
}
