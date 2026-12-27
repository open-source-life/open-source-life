#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
[ "$(uname -s)" = Darwin ] || { echo 'Build the native app on macOS.' >&2; exit 1; }
[ -f internal/webui/dist/index.html ] || { echo 'Build web assets first.' >&2; exit 1; }
export MACOSX_DEPLOYMENT_TARGET=13.0
export CGO_CFLAGS="${CGO_CFLAGS:-} -mmacosx-version-min=13.0"
export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=13.0"
arch="$(uname -m)"
sdk_path="$(xcrun --sdk macosx --show-sdk-path)"
swift_target="${arch}-apple-macosx13.0"
bundle="$PWD/dist/Open Source Life.app"
widget_bundle="$bundle/Contents/PlugIns/OpenSourceLifeWidgets.appex"
widget_tmp="$(mktemp -d)"
trap 'rm -rf "$widget_tmp"' EXIT
rm -rf "$bundle"
mkdir -p "$bundle/Contents/MacOS" "$bundle/Contents/Resources" "$widget_bundle/Contents/MacOS" "$widget_bundle/Contents/Resources"
build_time="$(date -u '+%Y-%m-%d %H:%M UTC')"
version_ldflags="-s -w -X 'github.com/open-source-life/open-source-life/internal/model.BuildTime=${build_time}'"
if [ -n "${OSL_VERSION:-}" ]; then
  version_ldflags="$version_ldflags -X 'github.com/open-source-life/open-source-life/internal/model.Version=${OSL_VERSION}'"
fi
(cd cmd/open-source-life-desktop && go build -tags desktop,production -trimpath -ldflags '-s -w' -o "$bundle/Contents/MacOS/open-source-life-desktop" .)
go build -trimpath -ldflags "$version_ldflags" -o "$bundle/Contents/MacOS/open-source-life" ./cmd/open-source-life
toolchain_dir="$(dirname "$(dirname "$(xcrun -f swiftc)")")"
const_protocols_src="$toolchain_dir/share/swift/SwiftConstantValues/AppIntents.json"
if [ -f "$const_protocols_src" ] && xcrun -f appintentsmetadataprocessor >/dev/null 2>&1; then
  python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); json.dump(d["constValueProtocols"], open(sys.argv[2],"w"))' "$const_protocols_src" "$widget_tmp/protocols.json"
  swiftc -O -wmo -parse-as-library \
    -module-name OpenSourceLifeWidgets \
    -target "$swift_target" \
    -sdk "$sdk_path" \
    -application-extension \
    -emit-const-values \
    -emit-const-values-path "$widget_tmp/OpenSourceLifeWidgets.swiftconstvalues" \
    -Xfrontend -const-gather-protocols-file -Xfrontend "$widget_tmp/protocols.json" \
    -framework Foundation \
    -framework WidgetKit \
    -framework SwiftUI \
    -framework AppIntents \
    -Xlinker -e -Xlinker _NSExtensionMain \
    -Xlinker -rpath -Xlinker @executable_path/../../../../Frameworks \
    macos-widgets/*.swift \
    -o "$widget_bundle/Contents/MacOS/OpenSourceLifeWidgets"
  printf '%s\n' "$PWD"/macos-widgets/*.swift > "$widget_tmp/sources.txt"
  printf '%s\n' "$widget_tmp/OpenSourceLifeWidgets.swiftconstvalues" > "$widget_tmp/constvals.txt"
  xcode_build="$(plutil -extract ProductBuildVersion raw "$(xcode-select -p)/../version.plist" 2>/dev/null || echo 17F113)"
  rm -rf "$widget_bundle/Contents/Resources/Metadata.appintents"
  xcrun appintentsmetadataprocessor \
    --output "$widget_bundle/Contents/Resources" \
    --toolchain-dir "$toolchain_dir" \
    --module-name OpenSourceLifeWidgets \
    --sdk-root "$sdk_path" \
    --xcode-version "$xcode_build" \
    --platform-family macOS \
    --deployment-target 13.0 \
    --target-triple "$swift_target" \
    --source-file-list "$widget_tmp/sources.txt" \
    --swift-const-vals-list "$widget_tmp/constvals.txt" \
    --force
else
  swiftc -O -wmo -parse-as-library \
    -module-name OpenSourceLifeWidgets \
    -target "$swift_target" \
    -sdk "$sdk_path" \
    -application-extension \
    -framework Foundation \
    -framework WidgetKit \
    -framework SwiftUI \
    -framework AppIntents \
    -Xlinker -e -Xlinker _NSExtensionMain \
    -Xlinker -rpath -Xlinker @executable_path/../../../../Frameworks \
    macos-widgets/*.swift \
    -o "$widget_bundle/Contents/MacOS/OpenSourceLifeWidgets"
fi
cp macos-widgets/Info.plist "$widget_bundle/Contents/Info.plist"
swiftc -O \
  -target "$swift_target" \
  -sdk "$sdk_path" \
  -framework WidgetKit \
  macos-widgets/reload-helper/main.swift \
  -o "$bundle/Contents/MacOS/open-source-life-widget-reload"
cp deploy/Info.plist "$bundle/Contents/Info.plist"
swift scripts/icon-macos.swift "$PWD/dist/open-source-life.iconset"
iconutil -c icns "$PWD/dist/open-source-life.iconset" -o "$bundle/Contents/Resources/open-source-life.icns"
if [ -n "${OSL_SIGN_IDENTITY:-}" ]; then
 codesign --force --options runtime --timestamp --entitlements macos-widgets/OpenSourceLifeWidgets.entitlements --sign "$OSL_SIGN_IDENTITY" "$widget_bundle"
 codesign --force --options runtime --timestamp --sign "$OSL_SIGN_IDENTITY" "$bundle/Contents/MacOS/open-source-life-widget-reload"
 codesign --force --options runtime --timestamp --sign "$OSL_SIGN_IDENTITY" "$bundle/Contents/MacOS/open-source-life"
 codesign --force --options runtime --timestamp --entitlements deploy/recorder.entitlements.plist --sign "$OSL_SIGN_IDENTITY" "$bundle"
 codesign --verify --deep --strict "$bundle"
 ditto -c -k --keepParent "$bundle" dist/open-source-life-macos.zip
 if [ -n "${OSL_NOTARY_PROFILE:-}" ]; then
  xcrun notarytool submit dist/open-source-life-macos.zip --keychain-profile "$OSL_NOTARY_PROFILE" --wait
  xcrun stapler staple "$bundle"
  xcrun stapler validate "$bundle"
  ditto -c -k --keepParent "$bundle" dist/open-source-life-macos.zip
 fi
else
 codesign --force --entitlements macos-widgets/OpenSourceLifeWidgets.entitlements --sign - "$widget_bundle"
 codesign --force --sign - "$bundle/Contents/MacOS/open-source-life-widget-reload"
 codesign --force --sign - "$bundle/Contents/MacOS/open-source-life"
 codesign --force --entitlements deploy/recorder.entitlements.plist --sign - "$bundle"
 codesign --verify --deep --strict "$bundle"
 ditto -c -k --keepParent "$bundle" dist/open-source-life-macos.zip
 echo 'Created an ad-hoc signed local build. Set OSL_SIGN_IDENTITY and OSL_NOTARY_PROFILE for distribution.'
fi
