# Data dictionary and HTTP contract

The source of truth is [`contracts/openapi.yaml`](../contracts/openapi.yaml).
Bundled stream definitions are in `contracts/streams`; payload JSON Schemas are in
`contracts/schemas`. `internal/model` is the shared application vocabulary.
Definitions are immutable by `(id, revision)`, where `revision` is a SHA-256
content hash. `definition_version` is a display sequence and can overlap between
disconnected replicas. New items, records and check-ins pin `definition_revision`
so both historical interpretations survive a conflict. Legacy integer-only refs
are backfilled only from a locally known interpretation. A label change never
changes the stable stream ID. Exact lookup is `/streams/{id}/definitions/{revision}`.

## Portable values

- IDs, revisions, source checkpoints and potentially large integer values are
  strings. They must survive a JavaScript round trip without rounding.
- Instants are UTC RFC 3339 strings. `event_time` is the source event time,
  `collected_at` is collection time, `updated_at` is authored edit time, and
  `accepted_at` is server acceptance time. These are different facts.
- Unknown record instants are JSON `null`. Unknown legacy item creation/edit times are omitted as well.
  Coverage counts are decimal strings or explicit `unknown`, never fabricated zero.
  Original date-only, ambiguous or offset values never create a
  precise instant. Authored events can retain the input offset in `original_time`.
- All intervals are half-open `[start, end)`.
- Zero is a measurement. Missing (`null`), unavailable, pending and estimated
  values retain distinct quality metadata. Units are declared in a stream field
  or the payload's explicit `unit`; mixed units must not be summed.
- Unknown structured payload fields and legacy metadata are preserved. Source paths, credentials,
  sessions and executable adapter configuration are not public metadata.

## Row grains

| Object | One row represents |
| --- | --- |
| Record | One imported, authored or derived source envelope at a retained revision |
| Item | The current authored document and its typed field projection |
| Event | One immutable change and the exact revision it references |
| Definition | One immutable interpretation of a stable stream |
| Media | One original or derivative identified independently of a filesystem path |

A historical event does not mean current item content existed at that time.
An unavailable retained version returns `historical_unavailable`, with a current
item link when known. A source checkpoint describes that store only; checkpoints
across stores are not a simultaneous observation.

## Registry primitives

The bundled default streams are `hypotheses`, `time_entries`, and `observations`:

- `hypotheses` is the core weekly engine (`1 week = 1 hypothesis`). Items progress Draft → Action → Testing → Inference, then resolve as Confirmed or Refuted; their Markdown body records observations.
- `time_entries` tracks live and completed stopwatch intervals (`start_time`, `end_time`, `project`).
- `observations` is a measurement stream exercising numeric units and rollups through existing primitives.

User notes, audio/video recordings, images, and attachments live directly as real files in the Obsidian-compatible **Wiki directory** (`/api/v1/wiki/*`) with immutable CAS snapshots and real-time mesh sync (`wiki.file`) — there is no duplicated `notes` or owned `media` SQLite table.

Status values and transitions are supplied by each stream definition; no definition can name executable code or arbitrary SQL.
Unknown display hints use the structured renderer. Schema lookup accepts local
allowlisted IDs only, never network URLs or relative filesystem traversal.

## Operation payloads

All mutations carry `id`, `device_id`, `kind`, `item_id`, `base_revision`,
`schema_version`, `edited_at`, `dependencies`, and `payload`. Exact retries return
the stored result. Reusing an ID for different content is an error. Stale edits
retain the current and proposed values for explicit resolution.

| Kind | Payload |
| --- | --- |
| `item.create` | `stream_id`, `definition_version`, `fields`, optional plain Markdown `body` |
| `item.update` | Changed structured `fields`, literal Markdown `body`/`markdown` |
| `item.delete` | Reviewed tombstone request against the current revision |
| `status.change` | `status`, applied to the configured status behavior field |
| `definition.update` | A new immutable stream definition version |
| `preferences.update` | Owner preference fields keyed by stable stream identity |
| `draft.save` | Draft identity, base revision and working fields/body |

The server applies authorization, schema validation, transition validation and
protected-source rules to every command. Changed or newly supplied fields must be declared editable in the exact referenced definition. Unknown legacy fields remain readable and are preserved unchanged; equivalent JSON numeric encodings are accepted without permitting a value change. Markdown is literal document text: YAML-looking
text does not set metadata, status or protection. The legacy `frontmatter` object
is read-only migration provenance; frontmatter writes are rejected. Local save
commits item, revision, event and signed mesh op in SQLite. There are no authored
Markdown files, content mirrors or Markdown-file exports. Markdown is only the body
format used by the editor. Portable JSONL/CSV exports carry content and structured
metadata with their documented row grains.

## Pagination and exports

List endpoints return `{items, next_cursor}`. Cursors bind to filters and a read
generation; `cursor_expired` requests a fresh first page. Timeline uses event-time
ordering with a stable-ID tie-breaker. Live pages are not frozen research data.

Frozen exports include complete UTF-8 JSONL and, where requested, rectangular
CSV. The manifest defines each row grain, exact field types, units, missing-value
encoding, quote/escape rules, time precision, schema and calculation versions,
per-source checkpoints, coverage, row counts and SHA-256 checksums. Pending local
operations and incomplete media are explicit. Operational tables are excluded.

Owner browser uploads, notes, and audio/video recordings save directly into the Wiki directory via `PUT /api/v1/wiki/file?path=…` with the session cookie and `X-CSRF-Token`. Files exceeding `MediaMaxSize` return JSON `413 payload_too_large`. Read responses (`GET`/`HEAD /api/v1/wiki/file`) support byte ranges, sandbox CSP, and attachment disposition for active content. Full live or point-in-time snapshots download as ZIP via `GET /api/v1/wiki/snapshot.zip`. External read-only collector archive media remains served through `GET /api/v1/media/{id}`.

## Mesh synchronization

All nodes synchronize in real time over SSE + peer gossip (`internal/mesh`) using
Ed25519-signed (`ed25519:…`), canonical-JSON content-addressed (`sha256:…`),
per-author hash-chained (`prev`), HLC-ordered operations committed to a
peer-witnessed RFC 6962 Merkle tree. Concurrent edits converge deterministically by
HLC while preserving every historical revision. Public verifiable entries are
exposed at `/api/v1/log/*` and verified with `open-source-life verify`; operational
ops (`collector.file`, `preferences.put`, AES-256-GCM `collector.secret`) sync only
between authenticated cluster peers.

The Go server loads `contracts/openapi.yaml` directly for request/response validation. The frontend generates TypeScript from the same OpenAPI document using its pinned `openapi-typescript` build dependency. Node is not a runtime dependency.

Folder, tags, and explicit item relationships are retired. Existing snapshots remain readable, but these values cannot be changed or used as collection filters. The relationship index is removed; authored search indexes omit folder and tag metadata. Ordinary Markdown links remain document content.
