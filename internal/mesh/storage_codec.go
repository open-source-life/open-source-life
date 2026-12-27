package mesh

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// compressedPayloadMagic prefixes raw-deflate compressed JSON payloads stored
// in mesh_ops.payload. Valid UTF-8 canonical JSON never begins with 0x01.
var compressedPayloadMagic = []byte{0x01, 'F'}

const minCompressPayloadBytes = 128

func encodeStoredPayload(raw json.RawMessage) any {
	if len(raw) < minCompressPayloadBytes {
		return string(raw)
	}
	var buf bytes.Buffer
	buf.Grow(len(raw)/2 + 2)
	buf.Write(compressedPayloadMagic)
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		return string(raw)
	}
	if _, err := w.Write(raw); err != nil {
		return string(raw)
	}
	if err := w.Close(); err != nil {
		return string(raw)
	}
	if buf.Len() >= len(raw) {
		return string(raw)
	}
	return buf.Bytes()
}

func decodeStoredPayload(raw []byte) (json.RawMessage, error) {
	if len(raw) >= 2 && raw[0] == compressedPayloadMagic[0] && raw[1] == compressedPayloadMagic[1] {
		r := flate.NewReader(bytes.NewReader(raw[2:]))
		defer r.Close()
		out, err := io.ReadAll(io.LimitReader(r, 32<<20))
		if err != nil {
			return nil, fmt.Errorf("decompress mesh payload: %w", err)
		}
		return json.RawMessage(out), nil
	}
	out := make([]byte, len(raw))
	copy(out, raw)
	return json.RawMessage(out), nil
}

// CompactReport summarizes lossless storage compaction of mesh_ops.
type CompactReport struct {
	CompressedOps int64 `json:"compressed_ops"`
	BytesBefore   int64 `json:"bytes_before"`
	BytesAfter    int64 `json:"bytes_after"`
	SavedBytes    int64 `json:"saved_bytes"`
}

// CompactStorage losslessly compresses any uncompressed mesh_ops payloads in
// bounded batches and runs VACUUM to reclaim freed SQLite pages without
// altering any op ID, signature, hash chain, or Merkle root.
func (n *Node) CompactStorage(ctx context.Context, dbFilePath string) (CompactReport, error) {
	var report CompactReport
	if dbFilePath != "" {
		if info, err := os.Stat(dbFilePath); err == nil {
			report.BytesBefore = info.Size()
		}
	}

	var lastSeq int64
	for {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		type pendingRow struct {
			seq int64
			raw []byte
		}
		rows, err := n.db.QueryContext(ctx,
			"SELECT seq, payload FROM mesh_ops WHERE seq > ? AND typeof(payload) = 'text' AND length(payload) >= ? ORDER BY seq ASC LIMIT 2000",
			lastSeq, minCompressPayloadBytes,
		)
		if err != nil {
			return report, err
		}
		batch := make([]pendingRow, 0, 2000)
		for rows.Next() {
			var r pendingRow
			if err := rows.Scan(&r.seq, &r.raw); err != nil {
				rows.Close()
				return report, err
			}
			lastSeq = r.seq
			batch = append(batch, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return report, err
		}
		if len(batch) == 0 {
			break
		}

		n.writeMu.Lock()
		tx, err := n.db.BeginTx(ctx, nil)
		if err != nil {
			n.writeMu.Unlock()
			return report, err
		}
		stmt, err := tx.PrepareContext(ctx, "UPDATE mesh_ops SET payload = ? WHERE seq = ?")
		if err != nil {
			tx.Rollback()
			n.writeMu.Unlock()
			return report, err
		}
		var updated int64
		for _, r := range batch {
			encoded := encodeStoredPayload(json.RawMessage(r.raw))
			if blob, ok := encoded.([]byte); ok {
				if _, err := stmt.ExecContext(ctx, blob, r.seq); err != nil {
					stmt.Close()
					tx.Rollback()
					n.writeMu.Unlock()
					return report, err
				}
				updated++
			}
		}
		stmt.Close()
		if err := tx.Commit(); err != nil {
			n.writeMu.Unlock()
			return report, err
		}
		n.writeMu.Unlock()
		report.CompressedOps += updated
	}

	n.writeMu.Lock()
	_, _ = n.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	_, err := n.db.ExecContext(ctx, "VACUUM")
	if err == nil {
		_, _ = n.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	}
	n.writeMu.Unlock()
	if err != nil {
		return report, fmt.Errorf("vacuum database: %w", err)
	}

	if dbFilePath != "" {
		if info, err := os.Stat(dbFilePath); err == nil {
			report.BytesAfter = info.Size()
			if report.BytesBefore > report.BytesAfter {
				report.SavedBytes = report.BytesBefore - report.BytesAfter
			}
		}
	}
	return report, nil
}
