#!/bin/sh
# Compile and verify only. No installation, extension registration or app launch.
set -eu
cd "$(dirname "$0")"
out=$(mktemp -d "${TMPDIR:-/tmp}/manifold-safari.XXXXXXXX")
app="$out/Probe.app"
ext="$app/Contents/PlugIns/Health.appex"
mkdir -p "$app/Contents/MacOS" "$ext/Contents/MacOS" "$ext/Contents/Resources"
cp Companion.plist "$app/Contents/Info.plist"
cp Handler.plist "$ext/Contents/Info.plist"
cp worker.js manifest.json health.html health.js "$ext/Contents/Resources/"
plutil -lint Companion.plist Handler.plist Probe.entitlements
swiftc -target "$(uname -m)-apple-macosx14.0" -parse-as-library Mailbox.swift MailboxTests.swift -o "$out/Tests"
"$out/Tests"
swiftc -target "$(uname -m)-apple-macosx14.0" -parse-as-library Mailbox.swift Companion.swift -o "$app/Contents/MacOS/Companion"
swiftc -target "$(uname -m)-apple-macosx14.0" -application-extension -Xlinker -e -Xlinker _NSExtensionMain \
    Mailbox.swift Handler.swift -o "$ext/Contents/MacOS/Handler"
for bundle in "$ext" "$app"; do
  codesign --force --sign - --timestamp=none --entitlements Probe.entitlements "$bundle"
  codesign --verify --strict --deep "$bundle"
done
echo "Ad hoc build only: $app"
