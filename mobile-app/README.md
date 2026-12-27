# Android node & launcher

The Android app bundles the exact same universal `open-source-life` Go mesh node binary (`libosl.so` on `127.0.0.1`) as macOS, Linux, and Docker — combined with a minimal Android home screen launcher, realtime stopwatch, and widgets.

- **Full offline-first mesh node**: Runs its own local SQLite database (`filesDir/node`), embedded Web UI, and real-time signed op-log mesh engine (`internal/mesh`). Works 100% offline; open **Settings → Mesh node** to enter your shared `OSL_CLUSTER_KEY` and add peers (your Mac, VPS, Docker nodes, etc.).
- **Optional remote mode**: Under **Connection → Connect to remote server**, you can still connect to an external HTTPS node if preferred.

## Standalone app vs. minimal launcher

- **Standalone app (`MainActivity`, `CATEGORY_LAUNCHER`)**: Opening **Open Source Life** from the app drawer or any other launcher opens the full universal Open Source Life interface directly (local mesh node + embedded web UI, edge-to-edge like macOS and web).
- **Minimal Home launcher (`LauncherActivity`, `CATEGORY_HOME`)**: Active when set as Android's default Home app. Borderless Material 3 Expressive minimal home screen (light & dark mode) with:
  - Top bar with **Apps** search (empty until typed, with compact today-only foreground usage pill via optional `PACKAGE_USAGE_STATS`), a one-tap **OSL** button to open the full app, and **Settings**.
  - Compact realtime weekly hypothesis strip (tap to open that week in OSL).
  - Up to five text-only favorite apps (tap to launch, hold and drag to reorder).
  - Compact realtime synced stopwatch card (one-tap **Start**, **Continue**, **Stop**, or tap to name/edit/pick recent).
  - **Hold-to-record media capture** (Audio / Video toggle, Flip camera in Video mode with compact rounded live preview, 1-second accidental-tap guard): saves locally and uploads directly to OSL's universal Wiki media endpoint (`PUT /api/v1/wiki/file?path=media/...`), syncing across the mesh automatically.

## Archive view

The Archive view (`MainActivity`) opens the existing hosted Open Source Life interface. Timeline, notes, editing, search, and media use the same web app and server APIs as the other clients. The default server is `https://open-source-life.com`; change it under **Connection**.

The native archive shell uses Material 3 Expressive in light and dark mode. It opens the archive directly and shows progress until the first page is visible. A failed page offers **Retry**. Opening and closing **Connection** preserves the current page and unsaved edits.

There is no automatic phone-data collection, background uploader, Health Connect integration, notification listener, or local data archive. Camera and microphone permissions are requested only when you start recording through the shared interface. Usage access (`PACKAGE_USAGE_STATS`) is optional and displayed only locally in App Search; nothing is uploaded. When paired as owner, an optional always-active stopwatch notification stays synced in real time via SSE with quick **Start**, **Continue**, and **Stop** actions (`POST_NOTIFICATIONS` and `FOREGROUND_SERVICE_SPECIAL_USE`). File selection uses Android's system picker.

## Build and install

JDK 17, Android SDK/platform 36 and build-tools are required. The wrapper pins Gradle 9.3.1 and AGP 9.1.0. On this Mac the packaging script detects the Homebrew JDK and SDK.

```sh
./scripts/package-android.sh
adb install -r dist/open-source-life-android.apk
```

The script runs Android unit tests and release lint, creates a signed APK and checksum, and retains the personal signing key outside the repository at `~/.local/share/open-source-life/android-signing/`. Retain that key/password privately to preserve update compatibility. For an existing signing identity, set `OSL_ANDROID_KEYSTORE`, `OSL_ANDROID_STORE_PASSWORD`, and optionally `OSL_ANDROID_KEY_ALIAS`/`OSL_ANDROID_KEY_PASSWORD`.

Android 8 or later is supported. The application ID is `com.opensourcelife.mobile`, separate from the older Flutter launcher.

## Connect

By default the app runs its bundled universal local mesh node (`127.0.0.1`) offline-first, authenticates the WebView via `GET /auth/local`, and signs background API calls with `private/widget-token`. Open **Settings → Mesh node** to configure your shared cluster key and peers.

In optional remote mode, public browsing works without signing in. To edit a remote HTTPS node, open **Connection**, enter the server address and cluster key (`POST /auth/key`), or select **Open public archive** to browse publicly and disconnect the previous account. Credentials are encrypted with Android Keystore and excluded from Android backup, never exposed through a JavaScript bridge, and a server change/disconnect invalidates in-flight responses.

## Verification

```sh
cd mobile-app
./gradlew :app:assembleDebug :app:testDebugUnitTest :app:lintRelease
```

Tests cover the native loading, connection and retry screens, HTTPS origin validation, token-safe HTTP redirects, bounded responses, cookies, and changed connections. A physical phone is still needed to verify installation, owner pairing, file selection and recording on-device.
