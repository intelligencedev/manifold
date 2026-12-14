# Contributor scripts

## Checks

`make ci` runs every check that does not need a browser or a second operating
system: tidy modules, formatting, imports, vet, lint, native bindings, Go tests
with the race detector, the Forge scenarios and the Chrome extension's tests.
Each is also a target of its own; `make help` lists them. `make tools` installs
the linter version that CI uses.

### Package coverage

`make test` checks the race profile against `scripts/package-coverage.awk`.
Each listed package has its own floor. Missing packages, malformed records
and values below the floor fail the check. Raise a legacy floor as its tests
improve. Run `LC_ALL=C awk -f scripts/package-coverage.awk coverage.out` to
recheck an existing profile.

### Managed browser coverage

Set `MANIFOLD_TEST_HEADLESS_SHELL` to the absolute path of the trusted
`chrome-headless-shell` executable installed by Playwright. Run
`make test-managed-browser` from the repository root. It runs isolated
sessions against local test pages with the race detector and requires
80% statement coverage in `internal/browser/chromium`. The regular
`make test` checks the cases that run without a browser. An absent shell
cannot pass the integration gate. Do not use a personal browser profile.

### Private adapter coverage

Run `make test-adapters` to measure the durable, fleet, MCP, specialist and
team handlers through both their unit tests and the private router. Each
package must cover at least 80% of statements. The final table combines
test binaries and counts each statement once. The percentages printed by
individual Go test binaries describe only their own contribution.

Use `go tool cover -func=coverage-adapters.out` for individual functions or
`go tool cover -html=coverage-adapters.out` to inspect missed branches.
The ordinary race-enabled profile remains in `coverage.out`.

## Pre-commit hook

Install it once per clone. It then also covers the clone's worktrees:

```bash
./scripts/install-hooks.sh
```

Before a commit that changes Go code, the hook runs `make fmt-check`,
`make imports-check` and `make vet` on a copy of the staged files. Unstaged and
untracked changes neither hide a problem nor cause one. The copy stays in the
Git directory so that the next run is fast.

The hook replaces an older version of itself, but never another hook. Run the
installer again after `scripts/pre-commit` changes.
