# Shared operation fixtures

Executed by **both** reducers:

- Go — `internal/studio/ops/conformance_test.go`
- TypeScript — `web/agentd-ui/tests/studio/ops.spec.ts`

## Why these exist

The operation vocabulary is implemented twice: once on the server, where agent
tools and autosave apply edits, and once in the browser, where the UI applies
them optimistically before the server confirms. If the two ever disagree, an
agent and a user performing the same edit produce different songs, and the
divergence surfaces later as a sync conflict with no obvious cause.

So the fixtures — not either implementation — are the contract. Neither reducer
is the reference; both are held to these files.

## Case shape

```json
{
  "name": "short description",
  "why": "what breaking this would mean",
  "doc": { ...a complete project document... },
  "ops": [ { "op": "...", "args": { ... } } ],

  "expect_doc": { ...the resulting document... },
  "expect_inverse": [ ... ],

  "expect_error": "substring of the expected failure message"
}
```

A case gives either `expect_doc` (a success) or `expect_error` (a rejection).
`expect_inverse` is optional; **every** success case is additionally required to
round-trip — apply, then apply the inverse, and get the original document back —
whether or not it names the inverse explicitly.

`why` is required. Fixtures outlive the person who wrote them, and an
input/output pair alone does not say what breaking it would mean.

## Adding a case

Prefer cases a musician could verify by reading them. The most valuable ones are
the asymmetric edits, where a plausible implementation gets the forward
direction right and the inverse subtly wrong — restoring a removed note at the
end of the list instead of its original position, or leaving a canvas entry at
the origin where there had been none. Both of those were real bugs caught by
this suite.
