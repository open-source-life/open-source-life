# Universal collector engine and background processing

The app background service owns user collector script execution, indexing, and local speech transcription. Closing its window does not stop it. On macOS, data and runtimes default to `~/Library/Application Support/open-source-life`. External read-only archives are read without writing to them.

## Universal collector scripts

The repository ships zero hardcoded personal collectors. Instead, the app dynamically discovers and manages user-supplied collector scripts from `<data-dir>/collectors` (overrideable with `OSL_COLLECTORS_DIR`).

Supported layouts inside `<data-dir>/collectors`:
- **Drop-in files:** `<id>.json` + `<id>.py` (managed directly by the UI and HTTP API)
- **Subdirectory bundles:** `<id>/manifest.json` (or `<id>/collector.json`) + `<id>/collector.py`
- **Bulk manifest:** `sources.json` (an array of collector configs) + optional `collectors/*.py` modules
- **Declarative HTTP auth:** optional `auth.json` mapping provider keys to `static`, `oauth2`, or `api_key_or_oauth2` credential specs used by `sync_http.ReadClient`

Each manifest entry declares `id`, `name`, `interval` (15–3600s), `group`, and one execution target:
- `script`: relative path to a Python script (exposing `collect(state)` or `collect(state, request)` or `collect(config, state, request)`)
- `module`: Python module path importable from `<data-dir>/collectors`
- `command`: argv array for any external executable (receives JSON `{config, checkpoint, request}` on stdin and writes a JSON result object to stdout)
- `kind: "external"`: passive monitored source with optional `heartbeat_file` / `heartbeat_mount` / `heartbeat_detail`

Optional fields include `platforms` (e.g. `["darwin"]`), `timeout_seconds`, `enabled`, `monitor`, `confirms_coverage`, and `config`.

Each collector performs bounded work and returns `{checkpoint, changed, records, partial, detail, retry_after}`. The common runner handles scheduling, retries, cancellation, quota deadlines, and restart recovery. Scripts can import generic helpers from `collector_support` (`save`, `Snapshots`, `ReadClient`, `NeedsConnection`, `RetryLater`, `when`, `stamp`, `redact`, `digest`, `PRIVATE`, `COLLECTORS`).

A minute-by-minute health check marks current coverage overdue after one hour. Only a successful completed source check advances `checked_at`; partial history, failed requests, and scanning an export inbox cannot prove current upstream coverage. Data changes and receipt times are tracked separately.

Agent sources use the same canonical writer through authenticated batches. Agents run their own schedules; source configuration records their expected delivery interval. See [the agent API guide](agents.md).

## Managing collectors at runtime

Owner-only HTTP endpoints (and the **Collectors** section in Settings) let you manage scripts without rebuilding or restarting the app:
- `GET /api/v1/collectors` — list loaded scripts, runtime state, and scripts directory path
- `POST /api/v1/collectors/reload` — re-scan `<data-dir>/collectors` and sync sources & scheduled jobs
- `POST /api/v1/collectors` — install a drop-in manifest and optional `script_content`
- `PATCH /api/v1/collectors/{id}` — update interval, enabled state, config, or script content
- `DELETE /api/v1/collectors/{id}` — remove a collector and prune its job/source

## Storage

- `collectors/`: user-installed collector manifests, scripts, modules, and optional `auth.json`.
- `archive/Data/Records.sqlite`: canonical imported records and versions, atomic agent receipts, derived Timeline index.
- `archive/Data/Transcriptions.sqlite`: transcription work and retained results.
- `archive/Data`, `archive/Knowledge`, `archive/Time`: source files and media.
- `archive/mounts.json`: optional read-only external archive mounts.
- `archive/locations.json`: relocated path mappings used to resolve original asset references without changing media identities.
- `runtimes`: app-owned Python, packages, and inference models.
- `private/collectors`, `private/agents.json`: provider credentials and hashed agent grants.
- `inbox`, `quotas`, `collector-state`, `deletions`: app-owned imports and operational state.

Worker extraction replaces bundled engine code only; user collectors and runtime state live outside that bundle.

## Processing and ownership

`internal/processing` owns fair job admission, collector scheduling, and persisted checkpoints. Reusable transcripts enter the application operation log before a job checkpoint advances; their stable content identities make replay safe.

Host paths, credentials, source configuration, and provider quotas are private operational state. Replicated source databases reject collection. Shared AI processing respects the assigned host and the configured daily allowance. Ownership changes require draining the previous host; there is no automatic takeover that could duplicate inference.

## Adding a collector

1. Open **Settings → Collectors → Add script** (or drop `<id>.json` and `<id>.py` into `<data-dir>/collectors`).
2. Implement `collect(state, request=None)` using `collector_support.save(...)` or `Snapshots(...)`, returning `{records, changed, checkpoint, detail}` — or configure `command` to invoke any executable in any language.
3. Click **Reload scripts** (or call `POST /api/v1/collectors/reload`). No app rebuild is required.

Install base worker dependencies through `scripts/setup-workers.py` (and install any extra packages needed by your personal scripts into the worker venv). Transcription models are an explicit `--transcription` setup step. Originals, deterministic parsing, editing, and search work independently of optional AI processing.
