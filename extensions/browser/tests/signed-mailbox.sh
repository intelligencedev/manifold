#!/bin/bash
# Opt-in. Only sign temporary fixture binaries with the verified development identity.
set -euo pipefail
cd "$(dirname "$0")/../safari"
app=${1:?Specify the installed development app}
bash verify-development.sh "$app"
out=$(mktemp -d "${TMPDIR:-/tmp}/manifold-mailbox.XXXXXXXX")
trap 'rm -rf "$out"' EXIT
codesign -d --extract-certificates="$out/cert" "$app"
identity=$(shasum -a 1 "$out/cert0" | awk '{print $1}')
sed "s/\$(DEVELOPMENT_TEAM)/$DEVELOPMENT_TEAM/g" Development.entitlements > "$out/groups.plist"
swiftc -parse-as-library Mailbox.swift Handler.swift ../tests/SignedMailbox.swift -o "$out/fixture"
for role in sender receiver; do
  bundle="$out/$role.app"
  mkdir -p "$bundle/Contents/MacOS"
  cp "$out/fixture" "$bundle/Contents/MacOS/Companion"
  plutil -replace CFBundleIdentifier -string "dev.manifold.browserprobe.test.$role" \
    -o "$bundle/Contents/Info.plist" Companion.plist
  codesign --force --timestamp=none --options runtime --sign "$identity" \
    --entitlements "$out/groups.plist" "$bundle"
  codesign --verify --strict "$bundle"
done
/usr/bin/python3 - "$out" <<'PY'
from subprocess import Popen, PIPE, run
from pathlib import Path
import sys, select
out = Path(sys.argv[1])
with Popen([out/'sender.app/Contents/MacOS/Companion','start'], stdout=PIPE, stdin=PIPE, text=True) as sender:
    try:
        if not select.select([sender.stdout], [], [], 8)[0]:
            sys.exit('Signed sender timed out')
        response = sender.stdout.readline().split()
        if len(response) != 2:
            sys.exit('Signed sender exited without a challenge')
        request, profile = response
        run([out/'receiver.app/Contents/MacOS/Companion','respond',request,profile], check=True, timeout=5)
        output, _ = sender.communicate('check\n',timeout=5)
        if sender.returncode:
            sys.exit(sender.returncode)
        print(output.strip())
    finally:
        if sender.poll() is None:
            sender.kill()
PY
