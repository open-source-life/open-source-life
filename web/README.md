# Open Source Life Frontend (`web/`)

Static SvelteKit + Svelte 5 + TypeScript + Vite SPA compiled with `@sveltejs/adapter-static` and embedded into the Go application (`internal/webui/dist/`).

## Prerequisites

- Node.js 22+ and npm for frontend builds. Enabled server-side collectors and transcription use the configured Python worker runtime.

## Commands

```bash
cd web
npm install

# Regenerate TypeScript API types from backend-owned OpenAPI contract
npm run gen:api

# Run unit tests (registry, markdown, timeline geometry/layout, HTTP client)
npm test

# Typecheck and Svelte diagnostics
npm run check

# Development server (proxies /api and /auth to http://127.0.0.1:8080)
npm run dev

# Build static assets and copy into ../internal/webui/dist/ for Go embed
npm run build:embed
```

## UI screenshots

Run `npm run capture:ui` with Open Source Life running to capture its screens at five desktop,
tablet, and phone sizes in light/dark themes. Output goes to `../screenshots/` with
full-resolution viewport, full-page, and full-height panel PNGs, an HTML gallery,
and an agent-readable manifest. Run `npx playwright install chromium` once first.
See [capture options and other apps](../docs/ui-capture.md).

## Install as an app

Production builds include a web app manifest, home-screen icons, and a service worker.
Serve the Go app through HTTPS (or localhost for development), then use the browser's
**Install app** action. On iPhone/iPad, use **Share → Add to Home Screen**. The app opens
in its own window, and its icon menu offers Timeline and Columns shortcuts.

Only built JavaScript, CSS, icons, and the offline page are cached. Timeline data,
sign-in, edits, and media still require the service. Opening the app without a connection
shows a retry page, which reconnects automatically when the device comes online.
Updates activate after all open app windows/tabs close, without interrupting edits or
recordings. Development mode and the native Mac shell do not register the worker.

The committed PNG icons come from `static/icons/icon.svg`; regenerate with
`node scripts/generate-pwa-icons.mjs` (requires Playwright Chromium).
After `npm run build:embed`, run `npm run test:pwa -- http://127.0.0.1:8080`
against a running build to check installability, cache boundaries, and offline recovery.
Run `npm run test:layout -- http://127.0.0.1:8080` to check navigation, retry,
keyboard and sheet behavior at five window sizes. Use the local service URL
and set `OSL_CAPTURE_DATA_DIR` to its data directory for owner-only checks.
The layout test blocks application writes and requests to other origins.

## Architecture

- **Main** is the weekly hypothesis engine (`1 week = 1 hypothesis`) showing the active week's question, hypothesis, daily metrics, and journal. The workspace switch remembers your selection and supports `?workspace=main|timeline|columns|wiki`.
- **Timeline and Columns** mount nearby content, pinned columns, and playing media. They fetch priority sources first, page small groups, and reuse complete time ranges. Placeholders give way to actual records. Failed panel imports can be retried in place.
- **Google Sheets–style column drag**: pointer-driven column reordering with floating translucent preview, vertical drop insertion bar, and horizontal edge auto-scroll, persisted by immutable `stream_id`.
- **Registry-driven UI (`src/lib/registry/`)**: columns, filters, collections, renderers (`text`, `markdown`, `media`, `metric`, `location`, generic `structured`), status transitions, and `results_by_kind` manual check-ins derive strictly from `GET /api/v1/streams` with zero stream-ID conditionals.
- **One shared sidebar (`src/lib/components/Sidebar.svelte`)**: houses Collections, Search, Item/Record details, History, Editor, Streams, and Mesh/Settings without stacking drawers; becomes a bottom sheet below 768 px.
- **DRY structured display (`StructuredValue.svelte` + `StructuredContent.svelte`)**: renders nested objects, arrays, dates, and URLs cleanly while omitting empty/`null` values (preserving explicit missingness for scientific measurements and on-demand raw JSON inspection).
- **Offline & native desktop**: mutations submit idempotent `POST /api/v1/operations` requests with `X-CSRF-Token`, durable drafts persist via `draft.save` / `GET /api/v1/drafts`, and every client talks to its local universal mesh node (`127.0.0.1`).
