# Contributing to Manifold

Start with the [review checklist](CODE_REVIEW.md). The product entry point
is `cmd/manifold-desktop`. Wails v3 embeds the [Vue interface](web/agentd-ui/README.md).
Code in `internal/agentd` serves the private desktop transport. Keep the
host credential out of pages, URLs, logs and support reports.

## Build from a clean checkout

Use Go 1.26.3, Node 22, pnpm 9.15.9, Make and the native compiler toolchain.
Use Xcode command line tools on macOS. The Windows build needs WebView2.
The Windows installer step uses NSIS. Use the versions pinned by
[CI](.github/workflows/ci.yml) and [packaging](.github/workflows/release.yml).

```sh
pnpm -C web/agentd-ui install --frozen-lockfile
make build-desktop-app
make check-desktop-package
```

Build on the target OS. The package check inspects embedded assets. A
launch test needs a separate OS account or disposable machine where the
installed app cannot receive a second launch. Keep packaging artifacts private.

## Work on a change

- For a setting, start with the [settings inventory](docs/migration/settings.tsv).
  Trace the control to its validator, writer and consumer. Define the effect
  of cancel, save, conflict and restart. Include missing, invalid, older and
  future schemas. Test recovery without resetting the user's profile.
- For a tool, identify who owns its context and approval. Test denial,
  cancellation and failure. Use the [signal contract](docs/observability/signals.md)
  to track the operation under one run. Check that retries count once per
  attempt and no prompt, credential or tool result reaches diagnostics.
- Update [the migration inventory](docs/migration/README.md) with the code.
  Regenerate native calls with `make bindings` when services change.
  Keep Overview fixed and verify narrow windows and keyboard navigation.

### Follow an existing change through the app

For a next-launch preference, follow **Agent limits and sandbox** from
`web/agentd-ui/src/components/settings/ExecutionSettings.vue` to
`internal/agentd/execution_settings.go`. The request decoder and the saved
document decoder are separate. Both reject unknown fields. Add the typed
default, the active and next-launch projections, the save path and the
restore path in `desktop_settings.go`. Check `import_preferences.go` before
offering a legacy value. Check both a fresh profile and one written by the
previous version. The current run must keep its original settings.

```sh
go test -race ./internal/agentd -run 'ExecutionSettings|ExecutionPreferences'
pnpm -C web/agentd-ui run test:unit --run tests/execution-settings.spec.ts
```

For a read-only local tool, follow `registerBaseTools` in
`internal/agentd/app_init_tools.go`. Start with a small implementation of
`tools.Tool` and test its schema, invalid input and cancelled context.
Keep the default allow-list narrow. Test the filtered registry separately
from discovery. A denied dispatch can return a JSON error and a nil Go
error. Assert the payload and verify the tool did no work.

Build the index from the registered schemas, then test search and promotion
with `internal/tools/discovery/registry_test.go` as a guide. For a scripted
turn, reuse `agentRunScriptedProvider` in the agentd test package. Give
`Engine.Run` a recorder as in `internal/agent/tool_signals_test.go`.
Assert the final reply, tool result and number of `ToolEnded` events. Inspect
the events for sensitive input. Keep fixture providers in tests.

```sh
go test -race ./internal/tools/discovery ./internal/agent ./internal/agentd -run 'DiscoverableRegistry|ToolSignals|AgentRunHandler'
```

## Verify before review

Run `go fmt` on every modified Go file. Use `go tool goimports` for import
ordering. Install the matching golangci-lint with `make tools` if needed.

```sh
make ci
pnpm -C web/agentd-ui run lint
pnpm -C web/agentd-ui run typecheck
pnpm -C web/agentd-ui exec vue-tsc -p tsconfig.vitest.json
pnpm -C web/agentd-ui run test:unit --run
pnpm -C web/agentd-ui run build
pnpm -C web/agentd-ui exec playwright install chromium webkit
pnpm -C web/agentd-ui run test:e2e
```

Use disposable homes, fixture providers, disposable browser profiles and
synthetic data. Inspect changed visual fixtures before accepting them.
Follow [native testing](tests/desktop/README.md) on a signed-in macOS
and Windows desktop, including the required accessibility permissions.
Record skipped checks separately. Cross builds cannot establish native
behavior. For storage changes include a backup, a failed migration and
[rollback](docs/migration/recovery.md). Attach sanitized evidence and
the exact revision to the review.
