#!/bin/sh
# Run ONLY in the disposable test image. Caller streams files into a private home.
set -eu
test -f /.dockerenv
test "$(id -u)" != 0
test -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}"
test "$(ls /sys/class/net)" = lo
export HOME=$(mktemp -d)
cd "$HOME"
tar --warning=no-unknown-keyword -xf -
sed -i 's/"tabGroups"/"tabGroups", "alarms", "scripting", "webNavigation"/' chrome/manifest.json
cp tests/installed.js chrome/worker.js
# Only this throwaway, network-isolated build trusts the test HTTP server.
sed "s|!origin.startsWith('https://')|origin !== 'http://127.0.0.1:49321'|" shared/leases.js > chrome/leases.js
dir="$HOME/.config/chromium/NativeMessagingHosts"
mkdir -p "$dir"
sed "s|@HOST@|$HOME/host|" chrome/host.json.in > "$dir/dev.manifold.probe.json"
node tests/lab.cjs &
server=$!
while [ ! -f /tmp/ready ]; do kill -0 "$server"; sleep .1; done
chromium --version
chromium --headless --user-data-dir="$HOME/.config/chromium" --no-first-run --no-default-browser-check \
  --disable-extensions-except="$HOME/chrome" --load-extension="$HOME/chrome" \
  http://127.0.0.1:49321/green > /tmp/log 2>&1 &
browser=$!
trap 'kill "$browser" 2>/dev/null || true' EXIT
wait "$server" || { grep -Ei 'native|extension|CONSOLE|sandbox' /tmp/log | tail -12 | cut -c1-180; exit 1; }
