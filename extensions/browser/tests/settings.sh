#!/bin/bash
# Exercise the Settings component through the desktop proxy and a signed fixture.
set -euo pipefail
cd "$(dirname "$0")/../../.."
if [[ "${1:-}" != --fixture ]]; then
  MANIFOLD_SIGNED_SETTINGS_TEST=1 go test -count=1 ./internal/agentd -run '^TestSignedSafariSettings$' -v
  exit
fi
[[ -d "$2" && ! -e "$2/Applications" ]]
app="$2/Applications/ManifoldProbe.app"
mkdir "$2/Applications"
mkdir -p "$app/Contents/MacOS"
cd extensions/browser
cp safari/Companion.plist "$app/Contents/Info.plist"
plutil -replace CFBundleIdentifier -string dev.manifold.browserprobe "$app/Contents/Info.plist"
swiftc -parse-as-library safari/Mailbox.swift tests/BrokerFixture.swift -o "$app/Contents/MacOS/Companion"
identity=$(security find-identity -v -p codesigning | awk '/Apple Development:/{print $2;exit}')
test -n "$identity"
codesign --timestamp=none --options runtime --sign "$identity" "$app"
pin=$(codesign -dv --verbose=4 "$app" 2>&1 | sed -n 's/^CDHash=//p')
printf %s "$pin"
