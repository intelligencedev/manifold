#!/usr/bin/env bash
set -euo pipefail

# Manifold API helper script
#
# Discovers the live desktop backend endpoint and its process-local access token
# from ~/.manifold/desktop-api.json (written atomically by the desktop app), so
# calls hit the correct ephemeral loopback port and authenticate automatically.

DISCOVERY_FILE="${MANIFOLD_DESKTOP_API_FILE:-${HOME}/.manifold/desktop-api.json}"

resolve_api() {
  # 1. Explicit override wins.
  if [[ -n "${MANIFOLD_DESKTOP_BACKEND_URL:-}" ]]; then
    API_URL="${MANIFOLD_DESKTOP_BACKEND_URL}"
    API_TOKEN=""
    return
  fi
  # 2. Live discovery file (pid-liveness is enforced by readers; here we just
  #    require the file to exist and hold a valid URL).
  if [[ -f "${DISCOVERY_FILE}" ]]; then
    local url token pid
    url="$(jq -r '.base_url // empty' "${DISCOVERY_FILE}" 2>/dev/null || true)"
    token="$(jq -r '.token // empty' "${DISCOVERY_FILE}" 2>/dev/null || true)"
    pid="$(jq -r '.pid // 0' "${DISCOVERY_FILE}" 2>/dev/null || true)"
    if [[ -n "${url}" && "${pid}" =~ ^[0-9]+$ && "${pid}" -gt 0 ]] && kill -0 "${pid}" 2>/dev/null; then
      API_URL="${url}"
      API_TOKEN="${token}"
      return
    fi
  fi
  # 3. Non-desktop / unauthenticated fallback.
  API_URL="http://127.0.0.1:32180"
  API_TOKEN=""
}

curl_api() {
  local path="$1"
  if [[ -z "${API_TOKEN:-}" ]]; then
    curl -s "${API_URL}${path}"
  else
    curl -s -H "X-Manifold-Desktop-Token: ${API_TOKEN}" "${API_URL}${path}"
  fi
}

show_help() {
  echo "Usage: $0 <command> [arguments]"
  echo ""
  echo "Commands:"
  echo "  healthz             Check API health"
  echo "  readyz              Check API readiness"
  echo "  status              Get overall API status (/api/status)"
  echo "  spec-path <path>    Get OpenAPI definition for a specific path (e.g., /api/projects)"
  echo "  spec-tags           List all tags defined in the OpenAPI spec"
}

if [ $# -lt 1 ]; then
  show_help
  exit 1
fi

COMMAND=$1
resolve_api

case "$COMMAND" in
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
      echo "Error: spec-path requires a path argument."
      exit 1
    fi
    PATH_ARG=$2
    # Filter the OpenAPI JSON for the specific path to prevent huge outputs
    curl_api "/openapi.json" | jq ".paths[\"${PATH_ARG}\"]"
    ;;
  spec-tags)
    # Extract just the top-level tags and paths summary
    curl_api "/openapi.json" | jq '.paths | to_entries | map({path: .key, methods: (.value | keys)})'
    ;;
  help|-h|--help)
    show_help
    exit 0
    ;;
  *)
    echo "Unknown command: $COMMAND"
    show_help
    exit 1
    ;;
esac
