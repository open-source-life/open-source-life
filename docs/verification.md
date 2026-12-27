# Verification

Run the automated checks from the repository root before cutting a release:

## Backend & race tests

```sh
go test ./...
go test -race ./internal/app ./internal/mesh ./internal/processing ./internal/ingest ./internal/runtime ./internal/auth ./internal/media
```

Coverage includes mesh op-log signatures, Merkle proofs, HLC merge, historical definitions, frozen exports, media upload resumption/range requests, and weekly journal endpoints.

## Shared workers & collectors

```sh
python3 -B -m unittest discover -s workers
```

## Frontend & PWA

```sh
cd web
npm ci
npm run check
npm test
npm run build:embed
```

With a running service on `http://127.0.0.1:8080`, optionally verify PWA installability and responsive layout:

```sh
(cd web && npm run test:pwa -- http://127.0.0.1:8080)
(cd web && npm run test:layout -- http://127.0.0.1:8080)
```

## Native macOS bundle

```sh
./scripts/package-macos.sh
python3 scripts/test-recording-webkit.py
python3 scripts/smoke-desktop.py
(cd web && OSL_RECORDING_TEST_BINARY="$PWD/../dist/Open Source Life.app/Contents/MacOS/open-source-life" npm test -- save.integration)
```

## Android client

```sh
cd mobile-app
./gradlew :app:testDebugUnitTest :app:lintRelease :app:assembleDebug
```
