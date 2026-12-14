# durable

Background task queue of the desktop app: tasks, attempts (runs), checkpoints, waits and per-task event logs.
`MemoryStore` serves tests and runs without a database. `SQLiteStore` is the store the app uses.
`store_postgres*.go` is retired and is deleted by task P05; nothing below describes it.

## Where the store contract is tested

| File | Holds |
|---|---|
| `store_contract_test.go` | Behavior both stores share. Every test runs against memory and a temporary SQLite file, some after closing and reopening that file. |
| `completion_test.go` | The attempt guard on `CompleteTask` (D01) and the helpers that run one test against every store. |
| `store_difference_test.go` | What each store does today where the two disagree. One test per row of the first table below. |
| `lease_test.go` | Reject stale worker writes, renewal and shutdown under a controlled clock. |

Tests that need a lease to run out run inside a `testing/synctest` bubble and sleep past it. No clock is injected
into the stores.

## Terminal events and child waits

A local task ends with one `task_completed`, `task_failed` or `task_cancelled` event. The task, attempt, event,
SQLite outbox entry and parent wakeups change under the same transaction or memory lock. Repeating a cancellation
returns only newly cancelled IDs. Automatic retries leave the parent waiting. An explicit retry starts another
generation and keeps the earlier events. Queue events from `EmitEvent` stay separate from the task log.

Registering a child wait checks the current child state in the same write. A wakeup during a live attempt
fires the wait. `MarkTaskWaiting` requeues that attempt's task on suspension. A retried child can be awaited
again if the parent has yet to checkpoint a terminal result.

The tests in `terminal_test.go` interrupt event, outbox and wakeup writes. After rollback and a restart,
the worker can reclaim an expired attempt. A previously saved `Step` checkpoint lets it finish without
repeating the action. Effects interrupted before their checkpoint still need application-level recovery.

## Differences between the stores

These are pinned, not endorsed. "Open" means nobody has decided yet which side is right; the recommendation is the
author's.

| Topic | Memory | SQLite | Test | Settled by |
|---|---|---|---|---|
| Claim order within a queue | By task id compared as text (`dtask_10` before `dtask_2`); the time a task became runnable is ignored | By `available_at`, then `created_at` | `TestStoreDifferenceClaimOrder` | Open (D02). Recommend the SQLite order. |
| `EmitEvent` when an answer is already checkpointed | Replaces it | Keeps the first | `TestStoreDifferenceEmitEventOverAnExistingAnswer` | Open (D02). Recommend keeping the first, as `SaveCheckpoint` does. |
| Empty params, headers, payload, checkpoint value | `nil` map, empty value, answer `null` | Empty map, `{}`, answer `{}` | `TestStoreDifferenceEmptyValues` | Open (D02). Only visible to Go callers that compare with `nil`. |
| `FailTask` with a retry left | Does not store failure and error | Stores them on the queued task; a later completion does not clear them | `TestStoreDifferenceFailTask` | Open (D02) |
| `FireDueTimers` with limit 0 | No limit | 100 | `TestStoreDifferenceFireDueTimersWithoutLimit` | Open (D02) |
| `ClaimNext` queue argument | Left alone | Copied before normalization | `TestStoreContractClaimLeavesQueuesUnchanged` | Concurrent workers share an immutable filter. |
| Trimming of event names and task ids | Not trimmed | Trimmed | `TestStoreDifferenceTrimmedArguments` | Open (D02) |
| `ListTasksPage` offset past the end | Reports the clamped offset | Reports the requested offset | `TestStoreDifferenceOffsetBeyondTheLastTask` | Open (D02) |
| Time comparison | `time.Time` | RFC 3339 text of varying length, compared as text: exact to the second only | `TestSQLiteStoreComparesTimesAsText` | Open (D02). Affects claim order, timers and pruning by less than a second. |
| Task and attempt ids | `dtask_1`, `drun_1`, counted per store | Random hex | — | Intended |

## Attempt ownership

The worker renews each claim every third of its lease, including during chat, Pulse and Warpp handlers.
It cancels the handler on renewal failure and joins the watcher before publication or shutdown.
A locally expired lease is invalid immediately, even before another worker reclaims it.

Pass the original worker context to event, checkpoint, child and wait operations. Its task and run
identify the writer. Both local stores check that identity and the lease inside the write transaction
or lock. Manual control events such as closing an approval use a separate controller context.
`CheckAttempt` guards the start of external work and adapter callbacks. It cannot roll back an
action already sent to another service, so keep checkpoint and replay policy explicit.

## Shared behavior that still needs a decision

Both stores agree here, and the contract tests pin it, but it was never chosen on purpose.

- A reclaim after an expired lease does not count against `RetryPolicy.MaxAttempts`: a task with one allowed attempt
  runs a second time (`TestStoreContractExpiredLeaseIsReclaimed`). Task L02 decides what may be retried after sleep.
- `CancelTaskTree` skips completed and already cancelled tasks. A failed task becomes cancelled.
- A finished task keeps its idempotency key until it is pruned.

## Read in the code, not pinned by a test

- `SQLiteStore.PruneTerminalTasks` selects the ids and deletes them in separate statements without a transaction. A
  task retried between the two is deleted although it is queued again.
- `SQLiteStore` runs its whole schema (`CREATE ... IF NOT EXISTS`) at the start of every call.
- `durable_outbox` receives a row for every event. Nothing reads it or sets `delivered_at`; rows leave only when
  their task is pruned, and rows of queue events never do.
