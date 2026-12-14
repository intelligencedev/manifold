#!/usr/bin/env bash

set -euo pipefail

usage() {
  cat <<'EOF'
Usage:
  package-manifold-macos.sh --local [APP_PATH] [DIST_DIR]
  package-manifold-macos.sh --release [APP_PATH] [DIST_DIR] [ENTITLEMENTS_PATH]

Local mode packages the ad-hoc signed app for testing. Release mode requires:
  MACOS_SIGN_IDENTITY   Developer ID Application certificate name or SHA-1 hash
  MACOS_NOTARY_PROFILE  notarytool keychain profile created with store-credentials
EOF
}

fail() {
  echo "error: $*" >&2
  exit 1
}

require_command() {
  command -v "$1" >/dev/null 2>&1 || fail "required command not found: $1"
}

mode="${1:-}"
case "$mode" in
  --local | --release) ;;
  -h | --help)
    usage
    exit 0
    ;;
  *)
    usage >&2
    exit 2
    ;;
esac
shift

app_path="${1:-dist/Manifold.app}"
dist_dir="${2:-dist}"
entitlements_path="${3:-cmd/manifold-desktop/packaging/darwin/Manifold.entitlements}"

[[ "$(uname -s)" == "Darwin" ]] || fail "macOS packaging must run on macOS"
[[ -d "$app_path" ]] || fail "application bundle not found: $app_path"
[[ -f "$app_path/Contents/Info.plist" ]] || fail "Info.plist not found in $app_path"
[[ -x "$app_path/Contents/MacOS/Manifold" ]] || fail "Manifold executable not found in $app_path"

if LC_ALL=C grep -q MANIFOLD_TEST_SCENARIO "$app_path/Contents/MacOS/Manifold"; then
  fail "$app_path is a desktoptest build and must not be packaged"
fi

require_command go
chrome_bundle="$app_path/Contents/Resources/Manifold-for-Chrome.zip"
check_chrome() {
  local archive
  archive="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
  (cd "$(dirname "${BASH_SOURCE[0]}")/../.." && MANIFOLD_TEST_CHROME_ZIP="$archive" go test -count=1 -run '^(TestPackagedChrome|TestVersionedPayload)$' ./extensions/browser)
}
check_chrome "$chrome_bundle"
require_command codesign
require_command hdiutil
require_command lipo
require_command shasum
require_command /usr/libexec/PlistBuddy

if [[ "$mode" == "--release" ]]; then
  : "${MACOS_SIGN_IDENTITY:?Set MACOS_SIGN_IDENTITY to a Developer ID Application certificate}"
  : "${MACOS_NOTARY_PROFILE:?Set MACOS_NOTARY_PROFILE to a notarytool keychain profile}"
  [[ -f "$entitlements_path" ]] || fail "entitlements file not found: $entitlements_path"
  xcrun --find notarytool >/dev/null
  xcrun --find stapler >/dev/null
fi

mkdir -p "$dist_dir"
version="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app_path/Contents/Info.plist")"
architectures="$(lipo -archs "$app_path/Contents/MacOS/Manifold")"
if [[ "$architectures" == *"arm64"* && "$architectures" == *"x86_64"* ]]; then
  architecture_label="universal"
else
  architecture_label="${architectures// /-}"
fi

artifact_base="Manifold-${version}-macos-${architecture_label}"
dmg_path="$dist_dir/$artifact_base.dmg"
checksum_path="$dmg_path.sha256"
work_dir="$(mktemp -d "${TMPDIR:-/tmp}/manifold-macos.XXXXXX")"
cleanup() {
  rm -rf "$work_dir"
}
trap cleanup EXIT

if [[ "$mode" == "--release" ]]; then
  echo "Signing $app_path with Hardened Runtime"
  codesign \
    --force \
    --options runtime \
    --timestamp \
    --entitlements "$entitlements_path" \
    --sign "$MACOS_SIGN_IDENTITY" \
    "$app_path"
  codesign --verify --deep --strict --verbose=2 "$app_path"

  app_archive="$work_dir/$artifact_base.zip"
  ditto -c -k --keepParent "$app_path" "$app_archive"
  echo "Submitting application for notarization"
  xcrun notarytool submit "$app_archive" \
    --keychain-profile "$MACOS_NOTARY_PROFILE" \
    --wait
  xcrun stapler staple "$app_path"
  xcrun stapler validate "$app_path"
else
  codesign --verify --deep --strict --verbose=2 "$app_path"
fi

dmg_source="$work_dir/dmg"
mkdir -p "$dmg_source"
ditto "$app_path" "$dmg_source/Manifold.app"
check_chrome "$dmg_source/Manifold.app/Contents/Resources/Manifold-for-Chrome.zip"
ln -s /Applications "$dmg_source/Applications"

rm -f "$dmg_path" "$checksum_path"
echo "Creating $dmg_path"
hdiutil create \
  -volname "Manifold" \
  -srcfolder "$dmg_source" \
  -format UDZO \
  -ov \
  "$dmg_path"

if [[ "$mode" == "--release" ]]; then
  codesign --force --timestamp --sign "$MACOS_SIGN_IDENTITY" "$dmg_path"
  codesign --verify --verbose=2 "$dmg_path"
  echo "Submitting disk image for notarization"
  xcrun notarytool submit "$dmg_path" \
    --keychain-profile "$MACOS_NOTARY_PROFILE" \
    --wait
  xcrun stapler staple "$dmg_path"
  xcrun stapler validate "$dmg_path"
fi

hdiutil verify "$dmg_path"
check_chrome "$chrome_bundle"
shasum -a 256 "$dmg_path" >"$checksum_path"

echo "Created $dmg_path"
echo "Created $checksum_path"
