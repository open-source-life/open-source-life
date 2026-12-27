# Open Source Life

Open Source Life (**OSL**) is a local-first, self-hosted personal archive, weekly hypothesis lab, unified timeline, and real-time multi-node mesh — shipped as one universal binary so your notes, experiments, time entries, collectors, and media stay in sync across every server and device you own.

Website & downloads: **[open-source-life.com](https://open-source-life.com)**  
Repository: **[github.com/open-source-life/open-source-life](https://github.com/open-source-life/open-source-life)**

## Highlights

- **One universal node everywhere** — macOS desktop app, Android app (bundled `libosl.so`), Linux binary, and Docker container all run the exact same universal Go node with full offline SQLite and embedded Web/PWA UI.
- **Real-time verifiable op-log mesh (`internal/mesh`)** — every entry is canonical JSON, content-addressed (`sha256:…`), Ed25519-signed (`ed25519:…`) from a genesis `identity` entry, per-author hash-chained (`prev`), and committed to a continuously peer-witnessed RFC 6962 Merkle tree (inspired by [n1.community/protocol](https://n1.community/protocol/)). Share one `OSL_CLUSTER_KEY` and list peer URLs (`OSL_PEERS` or in **Settings → Mesh node**) to sync items, definitions, preferences, collector archive records (`Records.sqlite`), and SHA-256 verified media in real time over SSE + peer gossip. Anyone can independently verify the public log via `/api/v1/log/{head,entries,proof/{id},stream,verify}` or `open-source-life verify --url https://…`.
- **Weekly HADI experiments & living paper** — publish ISO-week hypotheses (e.g. `/2026-w51/`), baseline comparisons, daily charts, `/data.json`, `/<week>-data.zip`, `/posts/<week>.png`, `/llms.txt`, `/sitemap.xml`, and embeddable node card widgets (`/widget` & `/widget.js`).
- **Universal drop-in collectors** — load arbitrary user collector scripts from your data directory (`collectors/`) with zero hardcoded third-party integrations in the repo, and pick which mesh node runs each collector directly in **Settings → Collectors**.
- **Built-in AI Knowledge Base MCP server** — Streamable HTTP (`/mcp` with OAuth 2.1 + PKCE discovery and `/prompts/setup`) and local stdio (`open-source-life mcp`), bringing all context together in your Obsidian-compatible Wiki folder (`Agent Operating Guide.md`, `Memories/`, `Documents/`, `Skills/`) alongside your structured life archive and weekly HADI journal.
- **Native clients** — macOS desktop wrapper + WidgetKit widgets, Android Material 3 app, and installable PWA.

## Quick start (any server or device)

### Deploy on your server with a custom domain (1 command, automatic HTTPS)

Point your domain's DNS `A`/`AAAA` record to your server, then run with Docker:

```sh
# Public node (read-only site + verifiable log; edits stay owner-only):
OSL_DOMAIN=life.example.com OSL_PUBLIC=true docker compose up -d

# Private node (default — only you and your mesh peers can access it):
OSL_DOMAIN=sync.example.com docker compose up -d
```

Or run the standalone binary directly (automatic Let's Encrypt HTTPS on ports `80` and `443`, certs cached in `<data-dir>/private/certs`):

```sh
# Public server node:
open-source-life serve --domain life.example.com --public --data-dir /var/lib/open-source-life

# Private server node joined to your existing mesh:
open-source-life serve --domain sync.example.com --cluster-key "osl_mesh_..." --peers "https://life.example.com"
```

Each node controls its own **Public / Private** setting independently (`--public` / `OSL_PUBLIC` or live in **Settings → Mesh node**). Sign in as owner on a server node using your cluster key (`<data-dir>/private/cluster-key`) or optional Google OAuth (`OSL_OWNER_EMAIL`, `OSL_GOOGLE_CLIENT_ID`, `OSL_GOOGLE_CLIENT_SECRET`).

### Build and run from source

```sh
cd web && npm ci && npm run build:embed && cd ..
go build -o dist/open-source-life ./cmd/open-source-life
./dist/open-source-life serve --data-dir ./data
```

Add `--workers` (plus optional `python3 scripts/setup-workers.py --data-dir ./data`) to run drop-in collectors and local speech transcription.

Join any additional node via CLI flags or environment variables:

```sh
./dist/open-source-life serve \
  --data-dir ./data \
  --cluster-key "osl_mesh_..." \
  --peers "https://node1.example.com,http://100.64.0.2:8080"
```

Or add/remove peers live from **Settings → Mesh node** in the UI without restarting.

### Fast full-node export & deploy

Export an entire node (database, verifiable mesh log, collector archive, wiki blobs, and drop-in collectors) as one checksum-verified ZIP, then boot or import into a new node in one command:

```sh
# Export full node bundle (or click "Export full node" in Settings → Exports):
open-source-life export --data-dir ./data --file node-bundle.zip

# Deploy a new node directly from the bundle (auto-imports on first boot, idempotent on restart):
open-source-life serve --domain life.example.com --public --data-dir /var/lib/open-source-life --import ./node-bundle.zip --cluster-key "osl_mesh_..."

# Or import offline into a data directory (or upload live in Settings → Exports → Import bundle):
open-source-life import --data-dir /var/lib/open-source-life --file ./node-bundle.zip --cluster-key "osl_mesh_..."
```

With Docker, mount the bundle and set `OSL_IMPORT=/path/inside/container/node-bundle.zip`.

## Download

Prebuilt releases are published on [GitHub Releases](https://github.com/open-source-life/open-source-life/releases/latest):

- **macOS (13+)** — `open-source-life-macos.zip` (native desktop app + launchd service)
- **Android (8+)** — `open-source-life-android.apk`
- **Linux (amd64 / arm64)** — single standalone `open-source-life` binary + `SHA256SUMS`

## Architecture

- **`internal/storage`** — Single clean SQLite schema (`00001_schema.sql`, WAL mode, FTS5 search, `mesh_ops`, `mesh_peers`).
- **`internal/mesh`** — Ed25519-signed, canonical-JSON content-addressed, per-author hash-chained op-log with RFC 6962 Merkle tree heads, automatic peer witness cosigning, public `/api/v1/log/*` verification endpoints, real-time SSE streaming, multi-hop gossip, and hash-verified media pull.
- **`internal/app`** — Authoritative domain logic, immutable revision history, synchronous ZIP exports, and deterministic HLC merge.
- **`internal/processing`** — Universal drop-in collector engine and durable job runner.
- **`internal/mcp`** — Model Context Protocol server over HTTP and stdio.
- **`internal/journal`** — Weekly HADI journal rendering, static exports, and PNG card generation.
- **`web/`** — Svelte 5 + TypeScript SPA/PWA embedded directly into the Go binary.

## Verification

```sh
go test -p 1 ./...
cd web && npm run check && npm test && cd ..
python3 -B -m unittest discover -s workers
```
