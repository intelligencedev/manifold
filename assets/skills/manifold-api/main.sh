#!/usr/bin/env bash
set -euo pipefail

# Manifold API helper script
#
# Discovers the live desktop backend endpoint and its process-local access token
# from ~/.manifold/desktop-api.json (written atomically by the desktop app), so
# calls hit the correct ephemeral loopback port and authenticate automatically.

DISCOVERY_FILE="${MANIFOLD_DESKTOP_API_FILE:-${HOME}/.manifold/desktop-api.json}"

resolve_api() {
  # An explicit server URL bypasses desktop discovery.
  if [[ -n "${MANIFOLD_DESKTOP_BACKEND_URL:-}" ]]; then
    API_URL="${MANIFOLD_DESKTOP_BACKEND_URL%/}"
    API_TOKEN=""
    return
  fi
  local record pid port
  if [[ ! -r "$DISCOVERY_FILE" ]]; then
    printf 'Cannot read %s. Open Manifold Desktop and retry.\n' "$DISCOVERY_FILE" >&2
    return 1
  fi
  if ! record="$(jq -er '[.base_url, .token, .pid] | @tsv' "$DISCOVERY_FILE" 2>/dev/null)"; then
    printf 'Cannot parse Manifold Desktop discovery data.\n' >&2
    return 1
  fi
  IFS=$'\t' read -r API_URL API_TOKEN pid <<< "$record"
  if [[ ! "$API_URL" =~ ^http://127\.0\.0\.1:[1-9][0-9]{0,4}$ || ! "$API_TOKEN" =~ ^[A-Za-z0-9_-]+$ ]]; then
    printf 'Invalid Manifold Desktop URL or token in discovery data.\n' >&2
    return 1
  fi
  port="${API_URL##*:}"
  if [[ "$port" -gt 65535 || ! "$pid" =~ ^[1-9][0-9]*$ ]] || ! kill -0 "$pid" 2>/dev/null; then
    printf 'Invalid or stale Manifold Desktop discovery data. Open the app and retry.\n' >&2
    return 1
  fi
}

curl_api() {
  local path="$1"
  shift
  local -a args=(--fail --silent --show-error --connect-timeout 5 "$@" "${API_URL}${path}")
  if [[ -z "$API_TOKEN" ]]; then
    curl --disable "${args[@]}"
  else
    printf 'X-Manifold-Desktop-Token: %s\n' "$API_TOKEN" |
      curl --disable --noproxy '*' --header @- "${args[@]}"
  fi
}

show_help() {
  echo "Usage: $0 <command> [arguments]"
  echo ""
  echo "Commands:"
  echo "  discover           Check API health and print the live base URL with its port"
  echo "  healthz             Check API health"
  echo "  readyz              Check API readiness"
  echo "  status              Get overall API status (/api/status)"
  echo "  spec-path <path>    Get OpenAPI definition for a specific path (e.g., /api/projects)"
  echo "  spec-tags           List paths and methods defined in the OpenAPI spec"
  echo "  run-specialist <name> <prompt>"
  echo "                     Run a named specialist and print only its final text"
}

if [ $# -lt 1 ]; then
  show_help
  exit 1
fi

COMMAND=$1
case "$COMMAND" in
  help|-h|--help)
    show_help
    exit 0
    ;;
esac

resolve_api

case "$COMMAND" in
  discover)
    curl_api "/healthz" --max-time 5 >/dev/null
    printf '%s\n' "$API_URL"
    ;;
  healthz)
    curl_api "/healthz"
    ;;
  readyz)
    curl_api "/readyz"
    ;;
  status)
    curl_api "/api/status"
    ;;
  spec-path)
    if [ $# -lt 2 ]; then
      echo "Error: spec-path requires a path argument." >&2
      exit 1
    fi
    # Filter the OpenAPI JSON for the specific path to prevent huge outputs
    curl_api "/openapi.json" | jq -e --arg path "$2" '.paths[$path]'
    ;;
  spec-tags)
    # Extract just the top-level tags and paths summary
    curl_api "/openapi.json" | jq '.paths | to_entries | map({path: .key, methods: (.value | keys)})'
    ;;
  run-specialist)
    if [[ $# -ne 3 || -z "$2" || -z "$3" ]]; then
      echo "Usage: $0 run-specialist <name> <prompt>" >&2
      exit 1
    fi
    target="$(jq -nr --arg name "$2" '$name | @uri')"
    payload="$(jq -cn --arg prompt "$3" '{prompt: $prompt}')"
    curl_api "/agent/run?specialist=$target" \
      --header 'Content-Type: application/json' --header 'Accept: application/json' \
      --data "$payload" |
      jq -er '.result | if type == "string" then . else error("Manifold returned no final response text") end'
    ;;
  *)
    echo "Unknown command: $COMMAND"
    show_help
    exit 1
    ;;
esac
