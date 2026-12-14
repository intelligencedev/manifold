# Input is the package-local Go cover profile from make test.
# Keep the adapter profile separate. It also counts calls from the router.
BEGIN {
    if (managed) floorFor["internal/browser/chromium"] = 80
    else packageFloors(80)
}
function packageFloors(target) {
    floorFor["extensions/browser"] = target
    floorFor["internal/agent"] = target
    floorFor["internal/agentd/durableapi"] = target
    floorFor["internal/agentd/fleetapi"] = target
    floorFor["internal/agentd/mcpapi"] = target
    floorFor["internal/agentd/observability"] = target
    floorFor["internal/agentd/onboarding"] = target
    floorFor["internal/agentd/specialistsapi"] = target
    floorFor["internal/agentd/teamsapi"] = target
    floorFor["internal/browser"] = target
    floorFor["internal/constitution"] = target
    floorFor["internal/credentials"] = target
    floorFor["internal/desktop"] = target
    floorFor["internal/desktopauth"] = target
    floorFor["internal/fleet"] = target
    floorFor["internal/httpapi"] = target
    floorFor["internal/observability"] = target
    floorFor["internal/observability/rollup"] = target
    floorFor["internal/persistence/sqlite"] = target
    floorFor["internal/profile"] = target
    floorFor["internal/providerauth"] = target
    floorFor["internal/secrets"] = target
    floorFor["internal/signals"] = target
    floorFor["internal/skills"] = target
    floorFor["internal/textsplitters"] = target
    floorFor["internal/tools/imagetool"] = target
    floorFor["internal/tools/textsplitter"] = target
    floorFor["internal/trust"] = target
    floorFor["internal/warpp"] = target
    floorFor["internal/warpp/runtime"] = target
    floorFor["internal/warpp/service"] = target
    # Browser integration also runs separately against an isolated shell.
    floorFor["internal/browser/chromium"] = 27
}
NR == 1 {
    if ($0 !~ /^mode: (atomic|count|set)$/) failed = 1
    next
}
{
    if (NF != 3 || $1 !~ /^manifold\/.+\.go:[0-9]+\.[0-9]+,[0-9]+\.[0-9]+$/ ||
        $2 !~ /^[0-9]+$/ || $3 !~ /^[0-9]+$/) {
        print "malformed coverage record at line", NR
        failed = 1
        next
    }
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
