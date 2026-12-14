#!/bin/bash
# Explicit existing local Linux Docker engine only. Does not start Docker Desktop.
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${DOCKER_HOST:?set DOCKER_HOST to the lab Unix socket}"
[[ $DOCKER_HOST == unix://* && -S ${DOCKER_HOST#unix://} ]]
engine=(docker --host "$DOCKER_HOST")
image=${PROBE_IMAGE:-manifold-probe:lab}
arch=$("${engine[@]}" image inspect --format '{{.Architecture}}' "$image")
[[ "$arch" == arm64 || "$arch" == amd64 ]]
opts=()
if [[ -n ${PROBE_SECCOMP:-} ]]; then
  [[ -f $PROBE_SECCOMP ]]
  opts+=(--security-opt "seccomp=$PROBE_SECCOMP")
fi
temp=$(mktemp -d)
trap 'rm -f "$temp/host"; rmdir "$temp"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$temp/host" ./tests/browserprobe/testdata/host
cd extensions/browser
COPYFILE_DISABLE=1 tar -cf - chrome shared tests -C "$temp" host |
  "${engine[@]}" run --pull=never --rm --network none --memory 1g --cpus 2 --shm-size 256m \
    --cap-drop=ALL --cap-add=SYS_CHROOT --security-opt no-new-privileges \
    "${opts[@]}" -i "$image" timeout 85 sh -c "$(cat tests/container.sh)"
