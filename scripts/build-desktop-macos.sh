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
contents="$work/Manifold.app/Contents"
mkdir -p "$contents/MacOS" "$contents/Resources"

# Both the deployment target and the linker flag are needed: cgo reads the
# first and the final link only the second.
minimum="$(/usr/libexec/PlistBuddy -c 'Print :LSMinimumSystemVersion' "$packaging/darwin/Info.plist")"
export MACOSX_DEPLOYMENT_TARGET="$minimum" CGO_ENABLED=1
export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=$minimum -framework UniformTypeIdentifiers"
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
plutil -lint "$contents/Info.plist"
cp "$chrome" "$contents/Resources/"
codesign --force --sign - "$work/Manifold.app"

rm -rf dist/Manifold.app
ditto "$work/Manifold.app" dist/Manifold.app
echo "Built dist/Manifold.app $version ($architecture)"
