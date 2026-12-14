# Contributor scripts

## Checks

`make ci` runs every check that does not need a browser or a second operating
system: tidy modules, formatting, imports, vet, lint, native bindings, Go tests
with the race detector, the Forge scenarios and the Chrome extension's tests.
Each is also a target of its own; `make help` lists them. `make tools` installs
the linter version that CI uses.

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
