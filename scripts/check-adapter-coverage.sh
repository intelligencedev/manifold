#!/usr/bin/env bash
# Combine each adapter's unit tests with calls through the private router.
set -euo pipefail
cd "$(dirname "$0")/.."

adapters=(chat durableapi fleetapi mcpapi specialistsapi teamsapi)
packages=()
for adapter in "${adapters[@]}"; do
  packages+=("./internal/agentd/$adapter")
done
coverpkg=$(IFS=,; echo "${packages[*]}")
profile=coverage-adapters.out
go test -covermode=atomic -coverpkg="$coverpkg" -coverprofile="$profile" ./internal/agentd "${packages[@]}"

# The profile can contain the same block once per test binary. Count the
# statements once and accept a hit from any binary, just as go tool cover does.
awk -v packages="${adapters[*]}" '
  NR == 1 { next }
  {
    parts = split($1, path, "/")
    pkg = path[parts - 1]
    if (!($1 in seen)) {
      seen[$1] = 1
      total[pkg] += $2
    }
    if ($3 > 0 && !($1 in hit)) {
      hit[$1] = 1
      covered[pkg] += $2
    }
  }
  END {
    n = split(packages, names, " ")
    for (i = 1; i <= n; i++) {
      pkg = names[i]
      if (!total[pkg]) {
        print pkg ": no coverage data"
        failed = 1
        continue
      }
      printf "%-16s %d/%d statements (%.1f%%)\n", pkg, covered[pkg], total[pkg], 100 * covered[pkg] / total[pkg]
      if (100 * covered[pkg] < 80 * total[pkg]) failed = 1
    }
    exit failed
  }
' "$profile"
