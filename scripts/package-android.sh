#!/usr/bin/env bash
set -euo pipefail

repo_dir="$(cd "$(dirname "$0")/.." && pwd)"
if [ -z "${JAVA_HOME:-}" ] && [ -d /opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home ]; then
  export JAVA_HOME=/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home
fi
if [ -z "${ANDROID_HOME:-}" ] && [ -d /opt/homebrew/share/android-commandlinetools/platforms ]; then
  export ANDROID_HOME=/opt/homebrew/share/android-commandlinetools
fi

# Bundle the universal Go mesh node directly inside the APK so Android runs
# as a full offline-first mesh node (identical to macOS, Linux, and Docker).
if [ ! -f "$repo_dir/internal/webui/dist/index.html" ]; then
  echo "Embedded web UI missing. Run: (cd web && npm ci && npm run build:embed)" >&2
  exit 1
fi
export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"
jni_dir="$repo_dir/mobile-app/app/src/main/jniLibs"
mkdir -p "$jni_dir/arm64-v8a"
(
  cd "$repo_dir"
  build_time="$(date -u '+%Y-%m-%d %H:%M UTC')"
  version_ldflags="-s -w -X 'github.com/open-source-life/open-source-life/internal/model.BuildTime=${build_time}'"
  if [ -n "${OSL_VERSION:-}" ]; then
    version_ldflags="$version_ldflags -X 'github.com/open-source-life/open-source-life/internal/model.Version=${OSL_VERSION}'"
  fi
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$version_ldflags" \
    -o "$jni_dir/arm64-v8a/libosl.so" ./cmd/open-source-life
  if [ "${OSL_ANDROID_INCLUDE_X86_64:-0}" = "1" ]; then
    mkdir -p "$jni_dir/x86_64"
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$version_ldflags" \
      -o "$jni_dir/x86_64/libosl.so" ./cmd/open-source-life
  fi
)

# Keep one personal signing identity outside the checkout so updates install over
# previous APKs. CI/distribution may supply its own OSL_ANDROID_* environment.
if [ -z "${OSL_ANDROID_KEYSTORE:-}" ]; then
  signing_dir="${XDG_DATA_HOME:-$HOME/.local/share}/open-source-life/android-signing"
  umask 077
  mkdir -p "$signing_dir"
  export OSL_ANDROID_KEYSTORE="$signing_dir/release.jks"
  if [ ! -f "$OSL_ANDROID_KEYSTORE" ]; then
    if [ ! -f "$signing_dir/password" ]; then openssl rand -hex 32 > "$signing_dir/password"; fi
    "${JAVA_HOME:+$JAVA_HOME/bin/}keytool" -genkeypair -keystore "$OSL_ANDROID_KEYSTORE" \
      -storepass:file "$signing_dir/password" -keypass:file "$signing_dir/password" \
      -alias osl -keyalg RSA -keysize 3072 -validity 10000 -dname 'CN=Open Source Life Android personal build' -noprompt
  fi
  export OSL_ANDROID_STORE_PASSWORD="$(cat "$signing_dir/password")"
fi

cd "$repo_dir/mobile-app"
./gradlew --no-daemon :app:testDebugUnitTest :app:lintRelease :app:assembleRelease
mkdir -p "$repo_dir/dist"
cp app/build/outputs/apk/release/app-release.apk "$repo_dir/dist/open-source-life-android.apk"
chmod 644 "$repo_dir/dist/open-source-life-android.apk"
python3 - "$repo_dir/dist/open-source-life-android.apk" <<'PY'
import hashlib, pathlib, sys
p = pathlib.Path(sys.argv[1])
digest = hashlib.sha256(p.read_bytes()).hexdigest()
p.with_suffix('.apk.sha256').write_text(f'{digest}  {p.name}\n')
print(f'Built {p} ({p.stat().st_size:,} bytes)')
print(f'SHA-256: {digest}')
PY
