#!/bin/bash
# Opt-in development test. Run with DEVELOPMENT_TEAM and a signed probe path.
set -euo pipefail
cd "$(dirname "$0")/../safari"
app=${1:?Pass the absolute path of a verified development build}
bash verify-development.sh "$app"
out=$(mktemp -d "${TMPDIR:-/tmp}/manifold-broker.XXXXXXXX")
out=$(cd "$out" && pwd -P)
trap 'rm -rf "$out"' EXIT
codesign -d --extract-certificates="$out/cert" "$app"
identity=$(shasum -a 1 "$out/cert0" | awk '{print $1}')
fixture="$out/BrokerFixture.app"
mkdir -p "$fixture/Contents/MacOS"
plutil -replace CFBundleIdentifier -string dev.manifold.browserprobe.test.broker \
  -o "$fixture/Contents/Info.plist" Companion.plist
swiftc -parse-as-library Mailbox.swift ../tests/BrokerFixture.swift -o "$fixture/Contents/MacOS/Companion"
codesign --timestamp=none --options runtime --sign "$identity" "$fixture"
fingerprint() {
  codesign -dv --verbose=4 "$1" 2>&1 | sed -n 's/^CDHash=//p'
}
export MANIFOLD_TEST_SAFARI_APP="$app" MANIFOLD_TEST_SAFARI_PIN="$(fingerprint "$app")"
export MANIFOLD_TEST_BROKER_APP="$fixture" MANIFOLD_TEST_BROKER_PIN="$(fingerprint "$fixture")"
cd ../../..
go test -v -count=1 ./internal/browser -run TestSafariSignedBuild
