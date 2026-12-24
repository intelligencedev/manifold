#!/usr/bin/env bash
# Builds dist/Manifold.app, ad-hoc signed for this machine. Run it through
# `make build-desktop-app-macos`, which first builds the frontend and the
# Chrome extension archive that go inside.

set -euo pipefail

architecture="${1:?usage: build-desktop-macos.sh arm64|amd64|universal [TAGS]}"
tags="${2:-forge}"
case "$architecture" in
  arm64 | amd64) architectures=("$architecture") ;;
  universal) architectures=(arm64 amd64) ;;
  *)
    echo "error: unknown architecture: $architecture" >&2
    exit 2
    ;;
esac
if [[ "$tags" == *desktoptest* ]]; then
  echo "error: desktoptest builds must not be packaged" >&2
  exit 1
fi
# The sidebyside tag builds a development edition that runs next to an
# installed Manifold. Its name, bundle ID and Go instance ID differ, and it
# leaves the manifold:// links to the installed app.
if [[ ",$tags," == *,sidebyside,* ]]; then
  app_name="Manifold Refactor"
  bundle_id=com.intelligence.manifold.refactor
else
  app_name=Manifold
  bundle_id=com.intelligence.manifold
fi

cd "$(dirname "${BASH_SOURCE[0]}")/.."
packaging=cmd/manifold-desktop/packaging
version="$(<"$packaging/version.txt")"
chrome=dist/Manifold-for-Chrome.zip
[[ -f "$chrome" ]] || {
  echo "error: $chrome not found; run make package-chrome-extension" >&2
  exit 1
}

work="$(mktemp -d "${TMPDIR:-/tmp}/manifold-app.XXXXXX")"
trap 'rm -rf "$work"' EXIT
contents="$work/$app_name.app/Contents"
mkdir -p "$contents/MacOS" "$contents/Resources"

# Both the deployment target and the linker flag are needed: cgo reads the
# first and the final link only the second.
minimum="$(/usr/libexec/PlistBuddy -c 'Print :LSMinimumSystemVersion' "$packaging/darwin/Info.plist")"
export MACOSX_DEPLOYMENT_TARGET="$minimum" CGO_ENABLED=1
export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=$minimum -framework UniformTypeIdentifiers"
pilot_sign="${MANIFOLD_PILOT_SIGN_ID:-}"
if [[ -n "$pilot_sign" ]]; then
  [[ "$app_name" == "Manifold Refactor" && "$architecture" == arm64 ]] || {
    echo "Use the arm64 sidebyside target for the desktop pilot" >&2; exit 1;
  }
fi
binaries=()
for arch in "${architectures[@]}"; do
  echo "Building Manifold for darwin/$arch"
  GOOS=darwin GOARCH="$arch" go build -trimpath -tags "$tags,production" \
    -ldflags "-w -s" -o "$work/$arch" ./cmd/manifold-desktop
  binaries+=("$work/$arch")
done
if ((${#binaries[@]} == 1)); then
  mv "${binaries[0]}" "$contents/MacOS/Manifold"
else
  lipo -create "${binaries[@]}" -output "$contents/MacOS/Manifold"
fi

go tool -modfile=tools/wails3.mod wails3 generate icons \
  -input web/agentd-ui/src/assets/images/manifold_logo.png \
  -macfilename "$contents/Resources/iconfile.icns" \
  -windowsfilename "$work/icon.ico"
sed "s/@VERSION@/$version/" "$packaging/darwin/Info.plist" >"$contents/Info.plist"
if [[ "$app_name" != Manifold ]]; then
  for key in CFBundleName CFBundleDisplayName; do
    /usr/libexec/PlistBuddy -c "Set :$key $app_name" "$contents/Info.plist"
  done
  /usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier $bundle_id" \
    -c "Delete :CFBundleURLTypes" "$contents/Info.plist"
fi
plutil -lint "$contents/Info.plist"
cp "$chrome" "$contents/Resources/"
# Bundle the unmodified, signed CuaDriver.app for embedded mode (inherits Manifold's TCC grants).
# The app refuses any other driver when a task starts, so check it here against
# the same pinned values.
driver_pin() {
  sed -n "s/^[[:space:]]*$1[[:space:]]*= \"\(.*\)\"$/\1/p" internal/computeruse/config.go
}
driver_sha="$(driver_pin PinnedReleaseDriverSHA256)"
driver_team="$(driver_pin PinnedReleaseDriverTeamID)"
[[ "$driver_sha" =~ ^[0-9a-f]{64}$ && -n "$driver_team" ]] || {
  echo "error: could not read the pinned driver values from internal/computeruse/config.go" >&2
  exit 1
}
check_driver() {
  local binary="$1/Contents/MacOS/cua-driver" sha details
  [[ -f "$binary" && ! -L "$binary" ]] || {
    echo "$1 has no cua-driver binary" >&2
    return 1
  }
  sha="$(shasum -a 256 "$binary" | cut -d ' ' -f 1)"
  [[ "$sha" == "$driver_sha" ]] || {
    echo "$1 is not the pinned driver (SHA-256 $sha, want $driver_sha)" >&2
    return 1
  }
  codesign --verify --strict "$1" || return 1
  details="$(codesign -dv "$1" 2>&1)" || return 1
  grep -qx "TeamIdentifier=$driver_team" <<<"$details" || {
    echo "$1 is not signed by team $driver_team" >&2
    return 1
  }
}
cua_driver_app="${MANIFOLD_CUA_DRIVER_APP:-}"
if [[ -n "$cua_driver_app" ]]; then
  check_driver "$cua_driver_app" || {
    echo "error: MANIFOLD_CUA_DRIVER_APP cannot be bundled" >&2
    exit 1
  }
else
  rejected=
  for candidate in \
    ".cua-driver/CuaDriver.app" \
    "/Applications/CuaDriver.app" \
    "dist/desktop-pilot/Manifold Refactor.app/Contents/Helpers/CuaDriver.app"; do
    [[ -d "$candidate" ]] || continue
    if check_driver "$candidate"; then
      cua_driver_app="$candidate"
      break
    fi
    rejected=1
  done
  if [[ -z "$cua_driver_app" && -n "$rejected" ]]; then
    echo "error: no usable CuaDriver.app; stage the pinned release at .cua-driver/CuaDriver.app" >&2
    exit 1
  fi
fi
if [[ -n "$cua_driver_app" ]]; then
  mkdir -p "$contents/Helpers"
  ditto "$cua_driver_app" "$contents/Helpers/CuaDriver.app"
  echo "Bundled embedded CuaDriver.app from $cua_driver_app"
elif [[ "${MANIFOLD_REQUIRE_CUA_DRIVER:-}" == 1 ]]; then
  echo "error: CuaDriver.app not found; a release needs it at .cua-driver/CuaDriver.app" >&2
  exit 1
else
  echo "warning: CuaDriver.app not found; building without embedded computer-use driver" >&2
fi
if [[ -n "$pilot_sign" ]]; then
  codesign --force --options runtime --entitlements "$packaging/darwin/Manifold.entitlements" --sign "$pilot_sign" "$work/$app_name.app"
  codesign --verify --strict --deep "$work/$app_name.app"
  target="dist/desktop-pilot"
  mkdir -p "$target"
  ditto "$work/$app_name.app" "$target/$app_name.app"
  cp cmd/manifold-desktop/pilot/Launch.command "$target/Launch.command"
  echo "Built $target/$app_name.app $version ($architecture)"
  exit 0
fi
sign_id="${MANIFOLD_SIGN_ID:-}"
if [[ -z "$sign_id" ]]; then
  detected_id="$(security find-identity -v -p codesigning 2>/dev/null | sed -n 's/.*"\(Apple Development: [^"]*\)".*/\1/p' | head -n 1 || true)"
  if [[ -n "$detected_id" ]]; then
    sign_id="$detected_id"
  else
    sign_id="-"
  fi
fi
if [[ "$sign_id" != "-" ]]; then
  echo "Signing $app_name.app with: $sign_id"
  codesign --force --options runtime --entitlements "$packaging/darwin/Manifold.entitlements" --sign "$sign_id" "$work/$app_name.app"
  codesign --verify --strict --deep "$work/$app_name.app"
else
  echo "warning: no Apple Development identity found; ad-hoc signing (macOS TCC grants will reset on rebuild)" >&2
  codesign --force --sign - "$work/$app_name.app"
fi

rm -rf "dist/$app_name.app"
ditto "$work/$app_name.app" "dist/$app_name.app"
echo "Built dist/$app_name.app $version ($architecture)"
