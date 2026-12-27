# Archive storage, backups, and replication

Original databases, authored files, retained revisions, deletion markers, and media remain at the owner-configured archive. The application stores canonical authored content as structured JSON and plain Markdown. Imported YAML frontmatter is read only during import and retained as provenance; no new YAML or note files are required.

## Storage layout

- `Records.sqlite` — canonical imported records, retained versions, and timeline projections.
- `Transcriptions.sqlite` — speech transcription jobs and completed transcripts.

The application reads indexed source tables directly and replicates collector archive records across mesh peers via signed `archive.put` operations. Its separate owned cache contains searchable text (FTS5 unicode61/trigram), identities, and compact aggregation metadata. Records without timeline projections remain accessible through explicit undated browsing and search; unknown times stay unknown.

## Media manifest and integrity

The private media manifest binds stable media IDs to canonical paths, sizes, modification times, and SHA-256 checksums. Changed files are rejected rather than silently serving modified bytes under a historical reference. Browsing serves existing media and completed cached transcription results without triggering background downloads, transcription, or full indexing.

## Replication

Archive records written to `Records.sqlite` by local collectors or push agents are emitted as signed `archive.put` operations on the mesh op-log (`internal/mesh`), so connected peer nodes converge on the same archive records and SHA-256 verified media automatically.

## Query, export, and guarantees

- Time ranges are half-open; cursors bind query parameters and source/index generations.
- History pagination reaches every retained revision; missing revisions never alias current content.
- Scientific JSONL export streams consistent per-source read transactions, current originals, retained history, and explicit per-source checkpoints.
- Calendar aggregation preserves timezone/DST transitions, units, denominators, calculation versions, and wearable-first device semantics.
- Source limitations (retained-history gaps, capture gaps, unavailable media) remain explicit rather than fabricated or silently dropped.
