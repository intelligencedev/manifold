# Input is the package-local Go cover profile from make test.
# Keep the adapter profile separate. It also counts calls from the router.
BEGIN {
    target = 80
    n = split("extensions/browser internal/agentd/durableapi internal/agentd/fleetapi internal/agentd/mcpapi internal/agentd/observability internal/agentd/onboarding internal/agentd/specialistsapi internal/agentd/teamsapi internal/browser internal/skills internal/credentials internal/desktopauth internal/fleet internal/httpapi internal/observability internal/observability/rollup internal/providerauth internal/secrets internal/signals internal/textsplitters internal/tools/imagetool internal/tools/textsplitter internal/warpp internal/warpp/runtime internal/warpp/service", packages, " ")
    for (i = 1; i <= n; ++i) floorFor[packages[i]] = target
    # Legacy floors rounded down to the last whole percent. Raise as owners
    # add meaningful failure and cancellation cases.
    floorFor["internal/browser/chromium"] = 15
    floorFor["internal/constitution"] = 50
    floorFor["internal/trust"] = 60
}
NR == 1 {
    if ($0 !~ /^mode: (atomic|count|set)$/) failed = 1
    next
}
{
    if (NF != 3 || $2 !~ /^[0-9]+$/ || $3 !~ /^[0-9]+$/) failed = 1
    pkg = $1
    sub(/^manifold\//, "", pkg)
    sub(/\/[^\/]+$/, "", pkg)
    if (!(pkg in floorFor)) next
    total[pkg] += $2
    if ($3 > 0) hits[pkg] += $2
}
END {
    for (pkg in floorFor) {
        if (total[pkg] == 0) {
            print pkg, "missing coverage"
            failed = 1
            continue
        }
        if (hits[pkg] * 100 < floorFor[pkg] * total[pkg]) {
            printf "%s %.2f%% below %d%% floor\n", pkg, hits[pkg] * 100 / total[pkg], floorFor[pkg]
            failed = 1
        }
    }
    exit failed
}
