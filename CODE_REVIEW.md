# Desktop review checklist

Record the base, result, user-visible change and rollback before review.
Use [the contributor guide](CONTRIBUTING.md) for commands. Cite a test,
artifact or source location for each applicable claim. Explain any missing
evidence and its impact.

## Scope and compatibility

- [ ] Inspect the full diff, including deletions, ignored inputs, generated
      bindings, workflows, lockfiles and binary assets. Explain each dependency.
- [ ] Build the Wails v3 host from a clean checkout with Go 1.27.4, Node 22
      and pnpm 9.15.9. Check macOS and Windows packages, contents, licenses,
      application identity and startup. Exclude test drivers and developer tools.
- [ ] Check that a first-time user can set up a model, save it, reopen and
      complete a chat using only the app. Exercise offline and locked-key cases.
- [ ] Trace all affected settings, routes, environment reads and app actions in
      the [migration inventory](docs/migration/README.md). Remove the last
      caller and verify the replacement before removing a compatibility path.

## Design, safety and ownership

- [ ] Give each resource a clear owner and a tested release path. Keep loops
      cancellable, queues bounded and initialization reversible. Exercise partial
      startup, second launch, hide, quit, sleep, interrupted work and shutdown.
- [ ] Review context lifetimes, lock ordering, channel closure, retries, error
      wrapping and cleanup failures. Test races and avoid timing-dependent waits.
- [ ] Check typed input limits, file ownership, links, concurrent writes,
      permissions and atomicity. Test read-only inspection, validated backup,
      corrupt and newer records, stale mixed-owner profiles and rollback.
- [ ] Check the private transport with valid and missing host credentials.
      Verify origin checks, narrowly scoped callbacks, redirects, request
      limits, timeouts, canceled streams and loss of the renderer.
- [ ] Check provider selection, tool approval, delegation, inherited scope and
      revocation. Keep credentials in the credential store. Inspect logs,
      diagnostics, exports and saved UI state with synthetic sensitive values.
- [ ] Use small Go packages and consumer-owned interfaces. Test exported
      behavior. Check error and empty states without broadening permissions.

## User experience and measurement

- [ ] Verify keyboard, focus, contrast, theme, reduced motion, zoom, narrow
      windows and both native webviews. Check that Overview retains the fixed
      layout without drag or resize controls. Include empty and partial data.
- [ ] Follow a run from launch to terminal outcome. Verify correlation, units,
      retry accounting, duplicates, retention, backpressure and history gaps.
      Diagnostics failure must leave chat usable.
- [ ] Measure startup, idle use, latency, allocations, leaks, binary size and
      affected hot paths against the same fixtures at the base revision.

## Evidence

- [ ] Report format, imports, vet, lint, module tidiness, race, unit, contract,
      bindings, UI and package checks. Fuzz parsers and benchmark changed hot
      paths. Check business logic against the 80% target and explain gaps.
- [ ] Check dependencies, notices and reachable vulnerabilities for source
      and artifacts. Record the scanner, database version and limitations.
- [ ] Attach sanitized native macOS and Windows evidence, upgrade and recovery
      outcomes, remaining risks and a precise rollback. Label simulated,
      cross-compiled, skipped and untested results separately.
