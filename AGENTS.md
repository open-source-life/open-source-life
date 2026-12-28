# Open Source Life (OSL) — Project Instructions

## Core Architecture Principles

1. **Every app and client is a universal mesh node**
   - Every deployment, desktop app, and mobile app (Linux, Docker, macOS app, Android app, and any future client) **must** run the exact same universal `open-source-life` Go node binary (`cmd/open-source-life`) with its own local SQLite database and real-time signed op-log mesh engine (`internal/mesh`).
   - Native shells (macOS Wails, Android Kotlin launcher/widgets/WebView) own only OS integration and lifecycle; they talk to their local loopback node (`127.0.0.1`) rather than duplicating domain logic or requiring a remote server to work offline.

2. **DRY, universal, minimal, and zero legacy**
   - Keep one universal binary, one clean schema (`internal/storage/migrations/00001_schema.sql`), and one single source of truth for contracts (`contracts/openapi.yaml`) and UI (`web/` embedded into the binary).
   - Do not add legacy migration shims, duplicate sync engines, or platform-specific business logic. Prefer simple, minimal, deterministic, and easy-to-maintain code.

3. **Real-time verifiable mesh sync for all data**
   - All user state syncs identically across every mesh node in real time over SSE + peer gossip using Ed25519-signed (`ed25519:…`), canonical-JSON content-addressed (`sha256:…`), per-author hash-chained (`prev`), HLC-ordered ops (`internal/mesh`) committed to a peer-witnessed RFC 6962 Merkle tree (inspired by `n1.community/protocol/`):
     - Public verifiable log (`/api/v1/log/*` and `open-source-life verify`): genesis/rebind `identity`, authored items, revisions, definitions, archive records (`archive.put`), and SHA-256 verified media
     - Cluster-private operational ops (signed and synced between peers, never exposed in `/api/v1/log/*`): user collector scripts & manifests (`collector.file`), preferences (`preferences.put`), and AES-256-GCM cluster-encrypted per-collector secrets (`collector.secret`, injected only as subprocess env vars, never returned in APIs or exports)

4. **Universal drop-in collectors (no hardcoded integrations)**
   - Never hardcode third-party collector integrations in the repository.
   - All collectors are user-supplied scripts/manifests managed through the universal collector engine (`internal/processing/collectors.go`), assignable per-node and configurable with encrypted secrets in the UI.

5. **Live-streaming freshness everywhere (zero stale derived state)**
   - Every view, calculation, aggregation, hypothesis metric/formula, timeline, summary, chart, widget, API endpoint, and MCP query **must** stay continuously up to date in real time like a live stream — never waiting for a timer to stop, a manual refresh, or a daily cache rollover.
   - Running timers (`time_entries` with empty/null `end_time`) must always contribute their live elapsed duration up to `now` across all backends, caches, formulas, timelines, cards, detail views, native widgets, and read-only SQL views; caches must never serve stale time-dependent results while a timer is active.

6. **Material 3 Expressive UI everywhere, minimum components (DRY, universal)**
   - Every user-facing page, dialog, settings panel, auth/OAuth flow, and surface **must** follow Material 3 Expressive using the shared design system (`web/src/app.scss`) and existing shared components (`web/src/lib/components/` such as `Switch`, `Select`, `Chip`, `Disclosure`, `ConfirmSheet`, `OwnerSignIn`, `Icon`, `Skeleton`).
   - Never serve ad-hoc standalone HTML pages or inline-styled form controls from Go handlers when a user-facing screen can be rendered by the embedded SvelteKit app (`web/`).
   - Keep the component and CSS surface minimal, DRY, and universal: reuse or promote shared M3 Expressive components and global SCSS primitives (`.surface-card`, `.m3-group-list`, `.list-box`, `.btn`, `.pill`, `.chip`, `.notice-*`, `.gate-shell`) instead of creating one-off components or duplicating styles across views.
