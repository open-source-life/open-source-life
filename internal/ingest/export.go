package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"time"
)

type SourceCheckpoint struct {
	SourceID   string   `json:"source_id"`
	Revision   string   `json:"revision"`
	Epoch      string   `json:"epoch,omitempty"`
	Sequence   string   `json:"sequence,omitempty"`
	CapturedAt string   `json:"captured_at"`
	Records    int64    `json:"records,string"`
	Revisions  int64    `json:"revisions,string"`
	Events     int64    `json:"events,string"`
	Complete   bool     `json:"complete"`
	Missing    []string `json:"missing"`
}

// ExportSnapshot streams immutable inputs captured in one read transaction per
// source. Callers must write private temporary files, hash them, then publish the
// completed artifact atomically. An error invalidates the entire output artifact.
// A multi-source export has separate checkpoints, never one claimed world time.
// With filters, retained revisions belong to selected current record identities;
// without filters, deleted-identity retained revisions and source events survive.
func (a *Archive) ExportSnapshot(ctx context.Context, q Query, recordsWriter, revisionsWriter io.Writer) ([]SourceCheckpoint, error) {
	if recordsWriter == nil {
		recordsWriter = io.Discard
	}
	if revisionsWriter == nil {
		revisionsWriter = io.Discard
	}
	currentEncoder, historyEncoder := json.NewEncoder(recordsWriter), json.NewEncoder(revisionsWriter)
	checkpoints := []SourceCheckpoint{}
	if a.records == nil {
		return checkpoints, nil
	}
	tx, err := a.records.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	point := SourceCheckpoint{SourceID: "records", CapturedAt: time.Now().UTC().Format(time.RFC3339Nano), Missing: []string{"historical versions only where retained by original collector"}}
	if err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='revision'").Scan(&point.Revision); err != nil {
		tx.Rollback()
		return nil, err
	}
	journalErr := tx.QueryRowContext(ctx, "SELECT value FROM osl_journal_meta WHERE key='epoch'").Scan(&point.Epoch)
	if journalErr == nil {
		if err = tx.QueryRowContext(ctx, "SELECT CAST(coalesce(max(sequence),0) AS TEXT) FROM osl_change_journal").Scan(&point.Sequence); err != nil {
			tx.Rollback()
			return nil, err
		}
	} else {
		point.Missing = append(point.Missing, "complete ordered source-change journal not installed")
	}
	if err = a.exportRecords(ctx, tx, q, currentEncoder, historyEncoder, &point); err != nil {
		tx.Rollback()
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return append(checkpoints, point), nil
}
func (a *Archive) exportRecords(ctx context.Context, tx *sql.Tx, q Query, current, history *json.Encoder, point *SourceCheckpoint) error {
	where, args := a.exportRecordFilter(q, "r.source")
	if q.Search != "" {
		keys, e := a.indexedKeys(ctx, q.Search)
		if e != nil {
			return e
		}
		encoded, _ := json.Marshal(keys)
		where += " AND r.key IN (SELECT value FROM json_each(?))"
		args = append(args, string(encoded))
	}
	rows, err := tx.QueryContext(ctx, "SELECT r.key,r.record,r.fingerprint,i.data,i.start,i.end FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE "+where+" ORDER BY r.key", args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key, raw, revision string
		var data sql.NullString
		var start, end sql.NullFloat64
		if err = rows.Scan(&key, &raw, &revision, &data, &start, &end); err != nil {
			rows.Close()
			return err
		}
		r, e := a.record(key, raw, revision, data.String, start, end)
		if e != nil {
			rows.Close()
			return e
		}
		if e = current.Encode(r); e != nil {
			rows.Close()
			return e
		}
		point.Records++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if q.NoHistory {
		return nil
	}
	filtered := q.Search != "" || q.DatedOnly || q.Undated || !q.Start.IsZero() || !q.End.IsZero() || len(q.Streams) > 0
	query := "SELECT v.key,v.fingerprint,v.record FROM versions v"
	historyArgs := []any{}
	if filtered {
		query += " WHERE v.key IN (SELECT r.key FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE " + where + ")"
		historyArgs = args
	}
	query += " ORDER BY v.key,v.fingerprint"
	rows, err = tx.QueryContext(ctx, query, historyArgs...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key, revision, raw string
		if err = rows.Scan(&key, &revision, &raw); err != nil {
			rows.Close()
			return err
		}
		r, e := a.record(key, raw, revision, "", sql.NullFloat64{}, sql.NullFloat64{})
		if e != nil {
			rows.Close()
			return e
		}
		temporal := obj(obj(obj(r.Payload, "original"), "fields"), "temporal")
		r.EventTime = timestamp(str(temporal, "event_time"))
		r.EndTime = r.EventTime
		if e = history.Encode(r); e != nil {
			rows.Close()
			return e
		}
		point.Revisions++
	}
	err = rows.Err()
	rows.Close()
	return err
}
func (a *Archive) exportRecordFilter(q Query, column string) (string, []any) {
	where := "1=1"
	if q.DatedOnly {
		where += " AND i.start IS NOT NULL"
	}
	args := []any{}
	if q.Undated {
		where += " AND i.start IS NULL"
	} else {
		if !q.Start.IsZero() {
			where += " AND i.start>=?"
			args = append(args, recordBound(q.Start))
		}
		if !q.End.IsZero() {
			where += " AND i.start<?"
			args = append(args, recordBound(q.End))
		}
	}
	sf, sa := a.sourceFilter(q, column)
	return where + sf, append(args, sa...)
}
