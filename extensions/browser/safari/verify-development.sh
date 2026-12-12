#!/bin/bash
set -euo pipefail
app=${1:?Pass the built .app path}
team=${DEVELOPMENT_TEAM:-}
[[ $team =~ ^[A-Z0-9]{10}$ ]] || exit 2
ext="$app/Contents/PlugIns/ManifoldProbe Extension.appex"
verify() {
  local bundle=$1 identifier=$2
  codesign --verify --strict --verbose=1 \
    -R="anchor apple generic and identifier \"$identifier\" and certificate leaf[subject.OU] = \"$team\"" "$bundle"
  codesign -dv --verbose=4 "$bundle" 2>&1 | grep '^Authority=Apple Development:' >/dev/null
  codesign -d --entitlements - --xml "$bundle" 2>/dev/null | /usr/bin/python3 -c '
import plistlib,sys
entitlements = plistlib.loads(sys.stdin.buffer.read())
if (entitlements.get("com.apple.security.application-groups") != [sys.argv[1]]
        or entitlements.get("com.apple.security.app-sandbox") is not True):
    sys.exit("Unexpected application group or missing sandbox")
' "$team.dev.manifold.browserprobe"
}
verify "$ext" dev.manifold.browserprobe.extension
verify "$app" dev.manifold.browserprobe
codesign --verify --deep --strict "$app"
