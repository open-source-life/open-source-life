# Running Open Source Life

The standalone binary serves the embedded UI and HTTP API. Go is a build dependency; enabled collectors/processing also need the configured Python runtime. The Mac bundle keeps data in `~/Library/Application Support/open-source-life`, outside the application. Set `OSL_DATA_DIR` and `OSL_ARCHIVE_PATH` when launching from a terminal to use another location. Finder launches also read an owner-controlled `archive-path` text file in that data directory.

## Local authentication

Local mode listens on loopback. Open the startup bootstrap URL once to establish an owner session. Its capability is also in the private `local-capability` operational file. Never share that URL. Sessions survive a restart and require the bootstrap `csrf_token` as `X-CSRF-Token` on mutations. Host and Origin must match the service origin. A changed port does not change database identity, saved preferences, or drafts.

## Linux deployment

No VPS is required for local use. When a server and custom domain are available:

1. Point your domain's `A`/`AAAA` DNS record at the server.
2. **Fastest option (Docker, automatic HTTPS)**:
   `OSL_DOMAIN=life.example.com OSL_PUBLIC=true docker compose up -d` (omit `OSL_PUBLIC=true` to keep the node private).
3. **Standalone binary / systemd (automatic HTTPS)**:
   - Install `open-source-life` under `/usr/local/bin` and create an `open-source-life` system user.
   - Copy `deploy/open-source-life.env.example` to `/etc/open-source-life.env`, set `OSL_DOMAIN=life.example.com`, `OSL_PUBLIC=true` (or `false` for a private node), and optional `OSL_CLUSTER_KEY` / `OSL_PEERS` / Google OAuth credentials, then `chmod 600 /etc/open-source-life.env`.
   - Install `deploy/open-source-life.service` and run `systemctl enable --now open-source-life`. Automatic Let's Encrypt certificates are stored in `/var/lib/open-source-life/private/certs`.
   - Prefer Caddy instead of built-in TLS? Set `OSL_AUTO_TLS=0` and `OSL_LISTEN=127.0.0.1:8080`, then use `deploy/Caddyfile`.
4. Each node independently controls whether it is **Public** or **Private** via `--public` / `OSL_PUBLIC` or live in **Settings → Mesh node**. Private nodes block all anonymous reads (API, journal, `/api/v1/log/*`, `/mcp`) while keeping owner sign-in, scoped agents, and cluster-key peer sync active.
5. Sign in as the owner with your cluster key (`/var/lib/open-source-life/private/cluster-key`) or configured Google OAuth (`https://YOUR_DOMAIN/auth/callback`).

## Backup, export, and fast node restore

Export a complete, online-consistent, checksum-verified node bundle ZIP (main SQLite database, verifiable `mesh_ops` and `mesh_witnesses`, `Records.sqlite` archive, content-addressed `wiki-blobs/`, and `collectors/` — excluding node-local credentials, sessions, and `identity.key` so the new node generates its own cryptographic identity):

- **CLI export**: `open-source-life export --data-dir DATA --file /private/backups/node-bundle.zip` (or **Settings → Exports → Full node** in the UI; owner-only).
- **One-command deploy**: `open-source-life serve --data-dir NEW_DATA --import /path/to/node-bundle.zip --cluster-key "osl_mesh_..."` (or set `OSL_IMPORT` in Docker). Auto-imports only when `open-source-life.sqlite` does not yet exist, so restarts stay idempotent.
- **Offline import**: `open-source-life import --data-dir NEW_DATA --file /path/to/node-bundle.zip [--force]`.
- **Live import**: Upload the ZIP in **Settings → Exports → Import bundle** (or `POST /api/v1/exports/import`) to merge transactionally into a running node without restarting.
- Single-DB backup (`open-source-life backup --data-dir DATA --file /private/backups/open-source-life.sqlite`) remains available for raw SQLite snapshots. Do not mix SQLite WAL sidecars from different snapshots.

## Native Mac build

The bundle targets macOS 13 or later. Build the static web assets, then run `scripts/package-macos.sh` on macOS with Xcode installed. The separate module in `cmd/open-source-life-desktop` pins Wails v3.1.0. The launcher starts the shared loopback service on an available port, checks readiness, establishes the local owner session, opens one native window, and leaves the launchd service running when the window quits. The same `open-source-life serve --workers` process runs on Linux under systemd. See [shared processing](../README.md#architecture) and [processing guide](processing.md).

Without signing credentials, the script creates an ad-hoc signed local bundle. For distribution, set `OSL_SIGN_IDENTITY` to a configured Developer ID identity and `OSL_NOTARY_PROFILE` to an existing `notarytool` Keychain profile. The script signs with hardened runtime, notarizes, staples, validates, and creates `dist/open-source-life-macos.zip`.

Every node (macOS, Android, Linux, Docker) runs the same universal binary with real-time mesh sync (`internal/mesh`). Connect nodes by sharing `OSL_CLUSTER_KEY` and adding peer URLs in **Settings → Mesh node** (or via `--cluster-key` / `--peers`). Local nodes authenticate their WebView via `GET /auth/local?capability=…` and native widgets via `private/widget-token`; hosted nodes authenticate owners via `POST /auth/key` (cluster key) or optional Google OAuth (`GET /auth/login` → `GET /auth/callback`). Android does not collect phone data.

## Wiki directory & files

All user notes, audio/video recordings, images, and attachments are stored directly as real files in the node's Obsidian-compatible Wiki directory (`--wiki-dir` / `wiki/` inside the data directory, or configurable live via **Wiki → Folder settings**). Content-addressed snapshots (`wiki-blobs/`) power point-in-time browsing, ZIP downloads, and real-time mesh sync (`wiki.file` + `/api/v1/mesh/blobs/{sha256}`). `internal/media.ServeContent` provides range requests, conditional delivery, and sandbox CSP isolation for both Wiki files and read-only external collector archive media.

The GitHub workflow `.github/workflows/release.yml` verifies and packages Linux, macOS, and Android artifacts on a version tag (`v*`) or manual run. It can import a temporary Developer ID certificate from repository secrets; configured Apple credentials enable notarization. It publishes build artifacts only, never private archives or credentials.
