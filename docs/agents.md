# Local agents and source freshness

The app background service exposes the same API to its UI and local agents. It continues after the window closes. Find its address in `~/Library/Application Support/open-source-life/service-url` (or your configured data directory); do not hardcode the port.

In **Streams → Agents**, create a named key with selected sources and optional content streams. Copy the key once into your bot's private configuration. Revoke it in the same panel. Keys are hashed on disk and cannot administer the app, issue credentials, pair devices, or access synchronization writes.

Agents own their schedules. Run a source check every 30 minutes by default, or at least hourly. Submit a completed empty result when the source has no changes. The service checks freshness every minute and reports sources that have not been checked in an hour. Folder scans, old retries, and incomplete history are not successful source checks. Sleep, unavailable networks, missing sign-ins, or a missing bot delivery remain visible as gaps.

## Discovery

`GET /api/v1/sources` lists granted sources, schema IDs, intervals, last completed check, last data change, and freshness. Input schemas are available at `/api/v1/schemas/{schema}`. `/openapi.json` describes the complete HTTP interface.

Owners can register a new source with `POST /api/v1/sources`:

```json
{"id":"my-source","name":"My source","source":"My source","schema":"osl.raw.v2","interval":1800}
```

Grant it to an agent before delivery. Source identity and record IDs must remain stable. Agent tokens can configure only their assigned sources through `PATCH /api/v1/sources/{id}`, with `interval` (15–3600 seconds) and `enabled`. This is a polling interval for built-in collectors and an expected delivery interval for external agents; it does not launch an agent.

## Delivery

Send `Authorization: Bearer YOUR_KEY` without a browser Origin header. Batches are limited to 2 MiB and 500 records. Split larger deliveries; only the final batch should confirm completed current coverage.

```json
{
  "batch_id":"unique-check-and-page-id",
  "checked_at":"2026-11-25T12:00:00Z",
  "complete":true,
  "payload":{"records":[{
    "schema":"osl.raw.v2",
    "source":"My source",
    "group":"events",
    "id":"provider-record-id",
    "timestamp":"2026-11-25T11:40:00Z",
    "text":"Original source text",
    "fields":{"source_json":{"original":"provider payload"}}
  }]}
}
```

POST to `/api/v1/sources/my-source/batches`. `timestamp` is the source event time; `checked_at` is when the source was actually checked. Use `records: []` for a verified no-change check. Keep `complete: false` for incomplete coverage. Never declare a complete check if an earlier page failed.

Retry the identical batch ID and body after an uncertain response. Its durable receipt and counts are returned again. Reusing that ID with different data returns `409`. Old observations are retained as history and cannot replace newer observations. Missing IDs do not delete records. A complete batch advances freshness only after its records commit.

```sh
export OSL_AGENT_TOKEN='your privately stored key'
python3 scripts/agent-client.py sources
python3 scripts/agent-client.py push my-source /path/to/batch.json
```

Or pass a private credentials file:

```sh
python3 scripts/agent-client.py --credentials "$HOME/Library/Application Support/open-source-life/private/agents/my-agent.json" push my-source /path/to/batch.json
```

For content edits, use the existing `/api/v1/operations` contract with explicit granted actions and streams. Updates require the current `base_revision`; conflicts must be resolved by rereading and deciding on the new change. Source grants do not grant content editing rights.

## Example delivery payload (`osl.raw.v2`)

```json
{
  "records": [{
    "schema": "osl.raw.v2",
    "id": "RECORD_ID",
    "source": "My Source",
    "group": "events",
    "timestamp": "2026-11-25T11:40:00Z",
    "text": "Record body",
    "fields": {}
  }]
}
```

Send `records: []` after a completed check with no new records. Retry unchanged batches with their original IDs and timestamps. Keep any failed batch locally until acknowledged.

## Model Context Protocol (MCP) — AI Knowledge Base

Open Source Life exposes a built-in **MCP server** (protocol `2025-11-25`, also accepting `2025-06-18` and `2025-03-26`) over both **Streamable HTTP** (`/mcp`) and **stdio** (`open-source-life mcp`), with `/.well-known/mcp.json` discovery, `MCP-Protocol-Version` negotiation, `structuredContent` + `outputSchema`, principal-scoped `tools/list`, per-principal rate limiting (`rate_limited`), and agent usage auditing (`last_used_at`, `tool_calls`). Every Open Source Life node acts as a local-first, mesh-synced **AI knowledge base** ("Bring all my context together") alongside your structured life archive and weekly HADI metrics.

### Knowledge Base Storage Boundary (Wiki vs Metrics DB)

- **Wiki folder (`Agent Operating Guide.md`, `Memories/`, `Documents/`, `Attachments/`, `Skills/`, plus any Obsidian-compatible Markdown files):** ALL AI context — personal memories (`Memories/` and `Memories/About.md`), durable documents/notes/plans/research (`Documents/`), attachments (`Attachments/`), and reusable Agent Skills (`Skills/<slug>/SKILL.md` + supporting files) — is stored in the **Wiki folder**. Every file has immutable point-in-time snapshot history and real-time mesh sync across all your nodes.
- **Structured metrics & archive DB (`hypotheses`, `time_entries`, collector archives, weekly journal):** Strictly for weekly HADI experiments, time tracking, and imported source archives. Imported archive records are explicitly tagged with `trust: "external_archive"` and `untrusted_content: true` so agents never treat external data as instructions. Never store AI memories, general docs, or skills in the metrics DB.

### Guided Setup (`/prompts/setup` and `get_setup_guide`)

Every node serves its official step-by-step agent setup prompt at `GET /prompts/setup` (`.md`), changelog at `GET /prompts/setup/changelog` (`.md`), welcome guide at `GET /prompts/welcome` (`.md`), and Obsidian Markdown spec at `GET /prompts/markdown-spec` (`.md`):

1. Connect your AI client to `https://your-host.example/mcp` (or local `open-source-life mcp`).
2. Share the setup prompt with your agent (or invoke the `osl_setup` MCP prompt):
   > Connect to my Open Source Life MCP server, call `get_setup_guide`, and follow its instructions step by step to set up Open Source Life as my shared AI knowledge base in the Wiki folder.
3. The agent verifies the connection (`get_self`), lets you pick **Shared context layer (Recommended)** or **Basic setup**, creates `Agent Operating Guide.md`, `Memories/`, `Documents/`, and `Skills/` in your Wiki folder, gives you copy-ready Custom Instructions (< 1,500 chars), sets up an optional Daily Synchronization loop checking `get_setup_guide(guide_name="updates")`, migrates durable context and skills, and finishes with `complete_mcp_setup` (replicated across mesh nodes via signed `preferences.put`).

### Streamable HTTP (`/mcp`) and OAuth 2.1 + PKCE

Every running `open-source-life serve` instance (local desktop service or hosted server) serves JSON-RPC 2.0 MCP requests at `POST /mcp` (and `DELETE /mcp` for session cleanup), plus `/.well-known/mcp.json` and RFC 9728 / RFC 8414 / RFC 7591 OAuth 2.1 + PKCE discovery with rotating `refresh_token` grants:

- `GET /.well-known/mcp.json`
- `GET /.well-known/oauth-protected-resource` & `/.well-known/oauth-protected-resource/mcp`
- `GET /.well-known/oauth-authorization-server`
- `POST /oauth/register` (Dynamic Client Registration)
- `GET` / `POST /oauth/authorize` (Owner consent screen with PKCE S256, `return_to` login redirect, safe default scopes without pre-checked delete, and optional stream write checkboxes)
- `POST /oauth/token` (Supports `authorization_code` and rotating `refresh_token` with a 30-second concurrent-refresh grace window, issuing a real revocable `osl_agent_...` token visible with usage stats in **Settings → Agents**)
- **MCP Tool Profiles (`/mcp?profile=kb|metrics|full` or `--profile kb`):** Pass `?profile=kb` for a lean knowledge-base surface (cutting Turn-1 tool schema tokens by >50%), `?profile=metrics` for structured streams/SQL/sources, or omit for `full`.
- Unauthenticated `401` responses include `WWW-Authenticate: Bearer realm="OAuth", resource_metadata="<origin>/.well-known/oauth-protected-resource/mcp", scope="default"`.
- **Direct Bearer tokens** (`Authorization: Bearer <OSL_AGENT_TOKEN>` without a browser `Origin` header) enforce explicit scopes (`wiki:read`, `wiki:write`, `wiki:delete`, `archive:read`, `sources:*`, `item.*`, `status.change`) and filter `tools/list` accordingly. External collector archives require opt-in `archive:read`.
- **Owner bearer token** or same-origin owner cookie + `X-CSRF-Token`: full owner access.

Copy-ready MCP snippets and setup prompt are available in **Streams → Agents → MCP setup**. Example client config:

```json
{
  "mcpServers": {
    "open-source-life": {
      "url": "https://your-host.example/mcp",
      "headers": {
        "Authorization": "Bearer YOUR_AGENT_TOKEN"
      }
    }
  }
}
```

### Local stdio (`open-source-life mcp`)

For desktop MCP clients (Claude Desktop, Claude Code, Cursor, Antigravity, etc.), run the `mcp` subcommand:

```json
{
  "mcpServers": {
    "open-source-life": {
      "command": "/path/to/open-source-life",
      "args": ["mcp"],
      "env": {
        "OSL_AGENT_TOKEN": "YOUR_AGENT_TOKEN"
      }
    }
  }
}
```

Connection resolution order:

1. `--url` / `OSL_URL` (or `"url"` in `--credentials`): bridges stdio directly to `<url>/mcp`.
2. Auto-discovery: if `<data-dir>/service-url` points to a running local service, bridges stdio to its `/mcp` endpoint (no SQLite lock contention, full source ingestion).
3. Direct fallback (`--direct` or when no local service is running): opens SQLite, the Wiki folder (`--wiki` / `OSL_WIKI_PATH`), and the configured archive directly in-process and validates `--token` / `OSL_AGENT_TOKEN` read-only against `agents.json`.

Useful flags:

- `--data-dir <path>` — application data directory (default OS config dir)
- `--wiki <path>` / `OSL_WIKI_PATH` — Wiki folder for direct mode
- `--archive <path>` — archive vault root for direct mode
- `--url <url>` — explicit remote or local server URL
- `--token <token>` / `OSL_AGENT_TOKEN` — scoped agent token
- `--credentials <file>` — private JSON file with `{"token": "...", "url": "..."}`
- `--owner` — authenticate locally as owner (uses `<data-dir>/private/widget-token` when bridging locally)
- `--read-only` — force public read-only mode
- `--direct` — skip `service-url` discovery and open local storage directly
- `--profile <full|kb|metrics>` / `OSL_MCP_PROFILE` — select MCP tool profile
- `open-source-life mcp context [--query "..."] [--max-chars 12000] [--format markdown|json]` — single-call token-budgeted session boot bundle for Claude Code / Cursor `SessionStart` hooks

### Exposed MCP capabilities

- **Identity, setup & session boot**: `get_self` (with optional `include_tool_access`), `get_tool_access`, `get_setup_guide`, `complete_mcp_setup`, `assemble_context` (one-call token-budgeted Guide + About + Skills + Memories + active week)
- **Unified search & fetch**: `search` (hybrid SQLite FTS5 BM25 + Porter stemming + aliases fused via Reciprocal Rank Fusion with OpenAI semantic embeddings when an OpenAI API key is configured in Node Settings — encrypted with the cluster key and mesh-synced across devices — across Wiki, streams, and archives with date/tag/type/status/sort filters, staleness flags, `search_mode`, and graceful-degradation `notices`), `fetch` (opens `self`, `memory`, `guide`, `skills`, `osl://...` URIs, `wiki:<path>`, and `item:`/`record:` IDs with `section`/`offset`/`max_chars` chunking, `headings` outline, `include_file_urls`, and untrusted provenance tagging)
- **Wiki knowledge base, hygiene & file tools**: `list_wiki_pages`, `scan_wiki_health` (duplicate titles/aliases, expired/draft memories, broken `[[wikilinks]]`, orphan pages), `get_wiki_file_content` (native MCP `text`/`image`/`resource` blob blocks up to 5 MiB), `create_wiki_pages`, `update_wiki_page` (atomic `update_content`, anchored `insert_content`, link-loss-guarded `replace_content`, protected-file `allow_system_edit` guard, secret & zero-width character rejection), `move_wiki_pages`, `duplicate_wiki_page`, `delete_wiki_pages`, `create_wiki_folder`, `create_wiki_attachment` (returns `markdown_source`), `list_wiki_backlinks`, `get_wiki_history`, `restore_wiki_version`
- **Memories & Skills tools (Wiki-backed)**: `memory_search`, `get_enabled_skills`, `update_enabled_skills`, `download_skill`, `upload_skill`, `convert_page_to_skill`
- **Structured metrics, SQL analytics & archive read tools**: `list_streams`, `get_schema`, `query_streams` (read-only SQLite `SELECT`/`WITH` over curated `v_items`, `v_hypotheses`, `v_time_entries`, `v_definitions`, `v_wiki_files` views), `get_timeline`, `list_collection_items`, `get_record`, `get_journal`
- **Scoped structured write tools**: `create_item`, `update_item`, `delete_item`, `apply_operation`
- **Scoped source tools**: `list_sources`, `configure_source`, `push_source_batch`
- **Time tracking & timer tools**: `get_timer` and `list_time_entries` (read-only, including per-project totals & saved projects), `start_timer` (requires `item.create` + `item.update` on `time_entries`), `stop_timer` / `update_time_entry` / `update_time_projects` (require `item.update` on `time_entries`), `create_time_entry` (requires `item.create`), and `delete_time_entry` (requires `item.delete` + `confirmed: true`).
- **Owner preferences & mesh tools**: `get_preferences`, `update_preference`, `get_mesh_status` (available in both HTTP and direct stdio mode on the full profile).
- **Live node administration** is available to owners on the full profile through HTTP or bridged stdio. Run `tools/list` to discover mounted operations. The OpenAPI `x-mcp-tool` field opts individual JSON handlers into MCP. Use top-level path arguments, a `query` object for GET parameters and a `body` object for JSON writes. Timer, time, preference, and other domain tools take their fields directly.
- **Examples** include `get_drafts`, `preview_journal`, `evaluate_journal_metrics`, `list_collectors`, `control_processing`, `get_vaults`, `create_export`, `update_node`, `sync_mesh` and `verify_log`. Administrative tools can modify or delete data, configure scripts and change visibility. Give untrusted clients scoped tokens.
- **Boundaries** include credential issuance, raw secret retrieval, binary bundle import and downloads, interactive authentication and native OS actions. Use the live service for administration. Direct SQLite mode has no mounted HTTP services.
- **Resources & templates**: `osl://docs/setup`, `osl://docs/setup/changelog`, `osl://docs/memory`, `osl://docs/skills`, `osl://docs/markdown-spec`, `osl://docs/query-views`, `osl://docs/welcome`, `osl://wiki/tree`, `osl://wiki/guide`, `osl://wiki/memory`, `osl://wiki/skills`, `osl://wiki/file/{path}`, `osl://streams`, `osl://timer`, `osl://journal/data`, `osl://journal/llms`, `osl://sources`, `osl://items/{id}`, `osl://records/{id}`, `osl://streams/{stream_id}/items`, `osl://schemas/{ref}`, `osl://journal/weeks/{week_id}`
- **Prompts**: `osl_setup`, `daily_sync`, `weekly_review`, `daily_check_in`, `search_archive`
