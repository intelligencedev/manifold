#!/bin/bash
# Development only. Build in DerivedData and verify before any launch.
set -euo pipefail
cd "$(dirname "$0")"
team=${DEVELOPMENT_TEAM:-}
if [[ ! "$team" =~ ^[A-Z0-9]{10}$ ]]; then
  echo 'Set DEVELOPMENT_TEAM to the ten-character Xcode team ID.' >&2
  exit 2
fi
derived=${PROBE_DERIVED_DATA:-$(mktemp -d "${TMPDIR:-/tmp}/manifold-development.XXXXXXXX")}
if [[ $# == 1 && $1 == --provision ]]; then
  set -- -allowProvisioningUpdates
elif [[ $# != 0 ]]; then
  echo 'Usage: bash signed-build.sh [--provision]' >&2
  exit 2
fi
xcodebuild -quiet -project ManifoldProbe.xcodeproj -scheme ManifoldProbe \
  -configuration Debug -destination "platform=macOS,arch=$(uname -m)" -derivedDataPath "$derived" \
  "$@" DEVELOPMENT_TEAM="$team" build
app="$derived/Build/Products/Debug/ManifoldProbe.app"
bash verify-development.sh "$app"
echo "$app"
